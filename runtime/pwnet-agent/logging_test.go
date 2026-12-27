package pwnetagent

import (
	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nyarla/plugwith/logging"
	"github.com/nyarla/plugwith/network/proto"
)

func waitForLogFileContains(t *testing.T, path, want string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		data, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(data), want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %q in %s (last error: %v)", want, path, err)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestRunCLILogsLifecycleAndHonorsLevels(t *testing.T) {
	pluginPath := filepath.Join(t.TempDir(), "gain.clap")
	if err := os.WriteFile(pluginPath, []byte("fixture"), 0o644); err != nil {
		t.Fatalf("write plugin: %v", err)
	}
	helloCh := make(chan *proto.Hello, 1)
	ts := startTestDaemon(t, func(_ context.Context, req *proto.Message) (any, *proto.Error) {
		switch req.Type {
		case proto.TypeHello:
			hello, ok := req.Payload.(*proto.Hello)
			if !ok || hello == nil {
				return nil, &proto.Error{Code: proto.ErrorCodeInvalidMessage, Message: "hello missing"}
			}
			helloCh <- hello
			return &proto.Welcome{NodeID: "node-agent-cli-log", DaemonID: "daemon-log"}, nil
		case proto.TypeHeartbeat:
			return &proto.HeartbeatAck{}, nil
		default:
			return nil, &proto.Error{Code: proto.ErrorCodeUnsupportedMessage, Message: "unsupported"}
		}
	})
	logPath := filepath.Join(t.TempDir(), "agent.log")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stderr bytes.Buffer
	codeCh := make(chan int, 1)
	go func() {
		codeCh <- runCLIWithOptions(ctx, []string{
			"-daemon-url", ts.url,
			"-node-id", "agent-cli-log",
			"-plugin", pluginPath,
			"-log-level", "debug",
			"-log-file", logPath,
		}, Options{
			HeartbeatInterval: 15 * time.Millisecond,
			HeartbeatTimeout:  200 * time.Millisecond,
		}, &stderr)
	}()

	select {
	case <-helloCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for hello")
	}
	conn := <-ts.conns
	ctxReq, reqCancel := context.WithTimeout(context.Background(), 2*time.Second)
	_, err := conn.Request(ctxReq, proto.TypeInstanceCreate, "sess-cli-log", &proto.InstanceCreate{
		Plugin: proto.PluginSelection{Format: proto.FormatCLAP, Path: "/not/allowed.clap"},
	})
	reqCancel()
	if err == nil {
		t.Fatal("invalid instance.create succeeded")
	}
	waitForLogFileContains(t, logPath, "[DEBUG] heartbeat acknowledged: node=node-agent-cli-log")

	cancel()
	select {
	case code := <-codeCh:
		if code != 0 {
			t.Fatalf("runCLI code after cancel = %d, stderr = %s", code, stderr.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("runCLI hung after cancel")
	}

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	got := string(data)
	for _, want := range []string{
		"[DEBUG] starting agent: daemon-url=" + ts.url + " node-id=agent-cli-log",
		"[INFO] connected to daemon: url=" + ts.url,
		"[INFO] agent registered: node=node-agent-cli-log daemon=daemon-log name=\"agent-cli-log\"",
		"[DEBUG] heartbeat acknowledged: node=node-agent-cli-log",
		"[DEBUG] request received: type=instance.create session=\"sess-cli-log\"",
		"[WARN] request instance.create failed: session=\"sess-cli-log\" code=plugin_not_found",
		"[INFO] agent stopped",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("log file does not contain %q:\n%s", want, got)
		}
	}
}

func TestRunCLIInvalidLogLevel(t *testing.T) {
	var stderr bytes.Buffer
	if code := runCLI(context.Background(), []string{"-log-level", "verbose"}, &stderr); code != 2 {
		t.Fatalf("runCLI code = %d, want 2 (stderr %s)", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "invalid log level") {
		t.Fatalf("stderr = %q, want invalid log level error", stderr.String())
	}
}

func TestRunCLILogsFatalErrorToFileFromEnvironment(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	pluginPath := filepath.Join(t.TempDir(), "gain.clap")
	if err := os.WriteFile(pluginPath, []byte("fixture"), 0o644); err != nil {
		t.Fatalf("write plugin: %v", err)
	}
	logPath := filepath.Join(t.TempDir(), "error.log")
	t.Setenv(logging.EnvLevel, "error")
	t.Setenv(logging.EnvFile, logPath)

	var stderr bytes.Buffer
	if code := runCLI(context.Background(), []string{
		"-daemon-url", "ws://" + addr + "/v1/control",
		"-plugin", pluginPath,
	}, &stderr); code != 1 {
		t.Fatalf("runCLI code = %d, want 1 (stderr %s)", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "pwnet-agent:") {
		t.Fatalf("stderr = %q, want pwnet-agent error", stderr.String())
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	got := string(data)
	if !strings.Contains(got, "[ERROR]") || !strings.Contains(got, "agent: connect daemon") {
		t.Fatalf("log file = %q, want connect error", got)
	}
	for _, unwanted := range []string{"[DEBUG]", "[INFO]", "[WARN]"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("error level log contains %s:\n%s", unwanted, got)
		}
	}
}
