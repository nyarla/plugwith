package pwnetpluginhost

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/pluginhost"
	"github.com/nyarla/plugwith/network/proto"
)

func testPluginHostConfig(t *testing.T) config.PluginHostConfig {
	t.Helper()
	cfg := config.DefaultPluginHostConfig()
	cfg.PluginPath = t.TempDir() + "/gain.clap"
	return cfg
}

func mustRequest(t *testing.T, id string, typ pluginhost.MessageType, payload any) *pluginhost.Message {
	t.Helper()
	m, err := pluginhost.NewRequest(id, typ, payload)
	if err != nil {
		t.Fatalf("NewRequest(%q, %s): %v", id, typ, err)
	}
	return m
}

func mustSuccess(t *testing.T, req *pluginhost.Message, id string, result any) *pluginhost.Message {
	t.Helper()
	m, err := pluginhost.NewSuccessResponse(req, id, result)
	if err != nil {
		t.Fatalf("NewSuccessResponse: %v", err)
	}
	return m
}

func frameLine(t *testing.T, m *pluginhost.Message) []byte {
	t.Helper()
	data, err := pluginhost.Encode(m)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	return append(data, '\n')
}

func readAllMessages(t *testing.T, data []byte) []*pluginhost.Message {
	t.Helper()
	r := pluginhost.NewFrameReader(bytes.NewReader(data), pluginhost.DefaultMaxFrameBytes)
	var out []*pluginhost.Message
	for {
		frame, err := r.ReadFrame()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatalf("ReadFrame: %v", err)
		}
		msg, err := pluginhost.Decode(frame)
		if err != nil {
			t.Fatalf("Decode(%q): %v", frame, err)
		}
		out = append(out, msg)
	}
}

func TestPluginHostRunLifecycle(t *testing.T) {
	cfg := testPluginHostConfig(t)
	var input bytes.Buffer
	input.Write(frameLine(t, mustRequest(t, "ping-1", pluginhost.TypePing, &pluginhost.Ping{})))
	input.WriteString("{not json\n")
	input.WriteString(`{"v":1,"type":"future.command","id":"unknown-1","payload":{}}` + "\n")
	input.WriteString(`{"v":1,"type":"ping","id":"bad-payload","payload":[]}` + "\n")
	input.Write(frameLine(t, mustRequest(t, "ready-in", pluginhost.TypeReady, &pluginhost.Ready{PID: 1, UDPEndpoint: &pluginhost.UDPEndpoint{Host: "127.0.0.1", Port: 20000}})))
	input.Write(frameLine(t, mustSuccess(t, mustRequest(t, "old", pluginhost.TypePing, &pluginhost.Ping{}), "resp-in", &pluginhost.PingResult{PID: 1})))
	input.Write(frameLine(t, mustRequest(t, "shutdown-1", pluginhost.TypeShutdown, &pluginhost.Shutdown{Reason: "test done"})))
	// Bytes after shutdown must not be processed because shutdown exits the loop.
	input.WriteString("{ignored after shutdown}\n")

	var out bytes.Buffer
	if err := Run(cfg, &input, &out, Options{}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	msgs := readAllMessages(t, out.Bytes())
	if len(msgs) != 8 {
		t.Fatalf("got %d messages, want 8: %#v", len(msgs), msgs)
	}
	ready, ok := msgs[0].Payload.(*pluginhost.Ready)
	if msgs[0].Type != pluginhost.TypeReady || !ok || ready.PID != os.Getpid() {
		t.Fatalf("first message = %#v", msgs[0])
	}
	pingResp := msgs[1]
	if pingResp.Type != pluginhost.TypePing || pingResp.ReplyTo != "ping-1" || pingResp.OK == nil || !*pingResp.OK {
		t.Fatalf("ping response = %#v", pingResp)
	}
	if result, ok := pingResp.Result.(*pluginhost.PingResult); !ok || result.PID != os.Getpid() {
		t.Fatalf("ping result = %#v", pingResp.Result)
	}

	expectedErrors := []struct {
		msg     *pluginhost.Message
		code    proto.ErrorCode
		replyTo string
	}{
		{msg: msgs[2], code: proto.ErrorCodeInvalidMessage, replyTo: ""},
		{msg: msgs[3], code: proto.ErrorCodeUnsupportedMessage, replyTo: "unknown-1"},
		{msg: msgs[4], code: proto.ErrorCodeInvalidMessage, replyTo: "bad-payload"},
		{msg: msgs[5], code: proto.ErrorCodeInvalidMessage, replyTo: "ready-in"},
		{msg: msgs[6], code: proto.ErrorCodeInvalidMessage, replyTo: "resp-in"},
	}
	for i, ae := range expectedErrors {
		m := ae.msg
		if m.Type != pluginhost.TypeError || m.OK == nil || *m.OK || m.Error == nil {
			t.Fatalf("error message %d = %#v", i, m)
		}
		if m.Error.Code != ae.code {
			t.Fatalf("error message %d code = %s, want %s", i, m.Error.Code, ae.code)
		}
		if m.ReplyTo != ae.replyTo {
			t.Fatalf("error message %d replyTo = %q, want %q", i, m.ReplyTo, ae.replyTo)
		}
		if m.ID == "" {
			t.Fatalf("error message %d missing id", i)
		}
	}
	shutdownResp := msgs[7]
	if shutdownResp.Type != pluginhost.TypeShutdown || shutdownResp.ReplyTo != "shutdown-1" ||
		shutdownResp.OK == nil || !*shutdownResp.OK {
		t.Fatalf("shutdown response = %#v", shutdownResp)
	}
	if result, ok := shutdownResp.Result.(*pluginhost.ShutdownResult); !ok || result.State != pluginhost.ShutdownStateStopped {
		t.Fatalf("shutdown result = %#v", shutdownResp.Result)
	}
}

func TestPluginHostRunEOFReturnsCleanly(t *testing.T) {
	var out bytes.Buffer
	if err := Run(testPluginHostConfig(t), strings.NewReader(""), &out, Options{}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	msgs := readAllMessages(t, out.Bytes())
	if len(msgs) != 1 || msgs[0].Type != pluginhost.TypeReady {
		t.Fatalf("messages = %#v", msgs)
	}
}

func TestPluginHostRunOversizedFrameRecovers(t *testing.T) {
	cfg := testPluginHostConfig(t)
	var input bytes.Buffer
	input.WriteString(strings.Repeat("x", 512))
	input.WriteByte('\n')
	input.Write(frameLine(t, mustRequest(t, "shutdown-1", pluginhost.TypeShutdown, &pluginhost.Shutdown{})))
	var out bytes.Buffer
	if err := Run(cfg, &input, &out, Options{MaxFrameBytes: 256}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	msgs := readAllMessages(t, out.Bytes())
	if len(msgs) != 3 {
		t.Fatalf("got %d messages, want 3: %#v", len(msgs), msgs)
	}
	if msgs[1].Type != pluginhost.TypeError || msgs[1].Error == nil || msgs[1].Error.Code != proto.ErrorCodeInvalidMessage {
		t.Fatalf("oversized response = %#v", msgs[1])
	}
	if msgs[2].Type != pluginhost.TypeShutdown || msgs[2].ReplyTo != "shutdown-1" {
		t.Fatalf("shutdown response = %#v", msgs[2])
	}
}

func TestPluginHostRunTruncatedFrame(t *testing.T) {
	var out bytes.Buffer
	err := Run(testPluginHostConfig(t), strings.NewReader(`{"v":1`), &out, Options{})
	if !errors.Is(err, pluginhost.ErrTruncatedFrame) {
		t.Fatalf("Run error = %v, want ErrTruncatedFrame", err)
	}
	msgs := readAllMessages(t, out.Bytes())
	if len(msgs) != 2 || msgs[1].Type != pluginhost.TypeError ||
		msgs[1].Error == nil || msgs[1].Error.Code != proto.ErrorCodeInvalidMessage {
		t.Fatalf("messages = %#v", msgs)
	}
}

func TestPluginHostRunInvalidConfig(t *testing.T) {
	cfg := config.DefaultPluginHostConfig()
	var out bytes.Buffer
	err := Run(cfg, strings.NewReader(""), &out, Options{})
	if !errors.Is(err, config.ErrMissingField) {
		t.Fatalf("Run error = %v, want config.ErrMissingField", err)
	}
	if out.Len() != 0 {
		t.Fatalf("unexpected output: %q", out.String())
	}
}

func TestRunCLI(t *testing.T) {
	cfg := testPluginHostConfig(t)
	shutdown := mustRequest(t, "s1", pluginhost.TypeShutdown, &pluginhost.Shutdown{})
	var input bytes.Buffer
	input.Write(frameLine(t, shutdown))
	var stdout, stderr bytes.Buffer
	code := runCLI([]string{"-plugin", cfg.PluginPath}, &input, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("runCLI code = %d, stderr = %s", code, stderr.String())
	}
	msgs := readAllMessages(t, stdout.Bytes())
	if len(msgs) != 2 || msgs[0].Type != pluginhost.TypeReady || msgs[1].Type != pluginhost.TypeShutdown {
		t.Fatalf("messages = %#v", msgs)
	}

	stdout.Reset()
	stderr.Reset()
	code = runCLI([]string{"-h"}, strings.NewReader(""), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("help code = %d, stderr = %s", code, stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("help wrote stdout: %q", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = runCLI([]string{"-unknown"}, strings.NewReader(""), &stdout, &stderr)
	if code != 2 {
		t.Fatalf("bad flag code = %d, stderr = %s", code, stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = runCLI(nil, strings.NewReader(""), &stdout, &stderr)
	if code != 2 || !strings.Contains(stderr.String(), "plugin") {
		t.Fatalf("missing plugin code = %d, stderr = %s", code, stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = runCLI([]string{"-plugin", cfg.PluginPath}, strings.NewReader(`{"v":1`), &stdout, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "truncated") {
		t.Fatalf("truncated code = %d, stderr = %s", code, stderr.String())
	}
}

func TestPeekMessageID(t *testing.T) {
	for _, raw := range []string{`{"id":"a"}`, `  {"v":1,"id":"b"}`} {
		var v map[string]any
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			t.Fatalf("bad test fixture %q: %v", raw, err)
		}
		if id := peekMessageID([]byte(raw)); id == "" {
			t.Fatalf("peekMessageID(%q) = empty", raw)
		}
	}
	for _, raw := range []string{"", "[]", "{", `{"id":1}`, `{"id":"  "}`} {
		if id := peekMessageID([]byte(raw)); id != "" {
			t.Fatalf("peekMessageID(%q) = %q, want empty", raw, id)
		}
	}
}

func TestPluginHostRunCustomIdentity(t *testing.T) {
	cfg := testPluginHostConfig(t)
	var input bytes.Buffer
	input.Write(frameLine(t, mustRequest(t, "ping-1", pluginhost.TypePing, &pluginhost.Ping{})))
	input.Write(frameLine(t, mustRequest(t, "shutdown-1", pluginhost.TypeShutdown, &pluginhost.Shutdown{})))
	var out bytes.Buffer
	if err := Run(cfg, &input, &out, Options{IDPrefix: "custom-", PID: 4242}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	msgs := readAllMessages(t, out.Bytes())
	if len(msgs) != 3 {
		t.Fatalf("got %d messages, want 3: %#v", len(msgs), msgs)
	}
	if msgs[0].Type != pluginhost.TypeReady || !strings.HasPrefix(msgs[0].ID, "custom-") {
		t.Fatalf("ready = %#v", msgs[0])
	}
	if ready, ok := msgs[0].Payload.(*pluginhost.Ready); !ok || ready.PID != 4242 {
		t.Fatalf("ready payload = %#v", msgs[0].Payload)
	}
	if result, ok := msgs[1].Result.(*pluginhost.PingResult); !ok || result.PID != 4242 {
		t.Fatalf("ping result = %#v", msgs[1].Result)
	}
}

func TestRunCLIMaxFrameBytes(t *testing.T) {
	cfg := testPluginHostConfig(t)
	var input bytes.Buffer
	input.WriteString(strings.Repeat("x", 512))
	input.WriteByte('\n')
	input.Write(frameLine(t, mustRequest(t, "shutdown-1", pluginhost.TypeShutdown, &pluginhost.Shutdown{})))
	var stdout, stderr bytes.Buffer
	code := runCLI([]string{"-plugin", cfg.PluginPath, "-max-frame-bytes", "256"}, &input, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("runCLI code = %d, stderr = %s", code, stderr.String())
	}
	msgs := readAllMessages(t, stdout.Bytes())
	if len(msgs) != 3 || msgs[1].Type != pluginhost.TypeError || msgs[1].Error == nil || msgs[1].Error.Code != proto.ErrorCodeInvalidMessage {
		t.Fatalf("messages = %#v", msgs)
	}
	if msgs[2].Type != pluginhost.TypeShutdown || msgs[2].ReplyTo != "shutdown-1" {
		t.Fatalf("shutdown response = %#v", msgs[2])
	}
}
