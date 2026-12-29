package pwnetctl

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/ctl"
	"github.com/nyarla/plugwith/network/daemon"
	"github.com/nyarla/plugwith/network/proto"
)

type lockedTestBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedTestBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedTestBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func pwn403ClientArgs(t *testing.T, url, nodeID, pluginPath string, extra ...string) []string {
	t.Helper()
	port := freeUDPPort(t)
	args := []string{
		"-daemon-url", url,
		"-node-id", nodeID,
		"-udp-host", "127.0.0.1",
		"-udp-port-min", fmtUint16(port),
		"-udp-port-max", fmtUint16(port),
		"-plugin", pluginPath,
	}
	return append(args, extra...)
}

func TestPWN403ResolveSelection(t *testing.T) {
	tests := []struct {
		name string
		cfg  struct {
			format string
			path   string
			id     string
		}
		wantFormat proto.PluginFormat
		wantID     string
	}{
		{
			name:       "explicit vst3",
			cfg:        struct{ format, path, id string }{"vst3", "/remote/plugin.so", "class-id"},
			wantFormat: proto.FormatVST3,
			wantID:     "class-id",
		},
		{
			name:       "explicit vst2",
			cfg:        struct{ format, path, id string }{"vst2", "/remote/test.so", ""},
			wantFormat: proto.FormatVST2,
		},
		{
			name:       "local clap extension",
			cfg:        struct{ format, path, id string }{"", "/missing/test.clap", ""},
			wantFormat: proto.FormatCLAP,
		},
		{
			name:       "remote unknown path left empty",
			cfg:        struct{ format, path, id string }{"", "/missing/test.so", "remote-id"},
			wantFormat: "",
			wantID:     "remote-id",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := configForTest(tt.cfg.format, tt.cfg.path, tt.cfg.id)
			selection := resolveSelection(cfg)
			if selection.Format != tt.wantFormat || selection.Path != tt.cfg.path || selection.ID != tt.wantID {
				t.Fatalf("resolveSelection = %+v, want format=%q path=%q id=%q",
					selection, tt.wantFormat, tt.cfg.path, tt.wantID)
			}
		})
	}
}

func configForTest(format, path, id string) config.CtlConfig {
	cfg := config.DefaultCtlConfig()
	cfg.PluginFormat = format
	cfg.PluginPath = path
	cfg.PluginID = id
	return cfg
}

func TestPWN403ListParamsSetAndThreeFormats(t *testing.T) {
	catalog := []proto.CatalogEntry{
		{Format: proto.FormatCLAP, Name: "gain-clap", Path: "/plugins/gain.clap"},
		{Format: proto.FormatVST3, Name: "gain-vst3", Path: "/plugins/gain.vst3", ID: "com.example.vst3"},
		{Format: proto.FormatVST2, Name: "gain-vst2", Path: "/plugins/gain.so"},
	}
	tests := []struct {
		name       string
		format     string
		path       string
		id         string
		wantFormat proto.PluginFormat
		wantID     string
	}{
		{
			name:       "clap explicit format",
			format:     "clap",
			path:       "/plugins/gain.clap",
			wantFormat: proto.FormatCLAP,
		},
		{
			name:       "vst3 explicit format and id",
			format:     "vst3",
			path:       "/plugins/gain.vst3",
			id:         "com.example.vst3",
			wantFormat: proto.FormatVST3,
			wantID:     "com.example.vst3",
		},
		{
			name:       "vst2 catalog resolution without local probe",
			path:       "/plugins/gain.so",
			wantFormat: proto.FormatVST2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tc := startTestDaemon(t, daemon.Options{})
			agent := startFakeAgentWithCatalog(t, tc.url, catalog)
			extra := []string{"-list-params", "-param", "id:1=0.25"}
			if tt.format != "" {
				extra = append(extra, "-format", tt.format)
			}
			if tt.id != "" {
				extra = append(extra, "-plugin-id", tt.id)
			}
			args := pwn403ClientArgs(t, tc.url, "ctl-pwn403", tt.path, extra...)
			var stdout, stderr bytes.Buffer
			code := runCLIWithWriters(context.Background(), args, ctl.Options{}, &stdout, &stderr)
			if code != 0 {
				t.Fatalf("runCLI code = %d, stderr = %s", code, stderr.String())
			}
			if stderr.Len() != 0 {
				t.Fatalf("stderr = %q, want empty", stderr.String())
			}
			var params []proto.ParamInfo
			if err := json.Unmarshal(stdout.Bytes(), &params); err != nil {
				t.Fatalf("decode -list-params output %q: %v", stdout.String(), err)
			}
			if len(params) != 3 || params[0].ParameterID != "id:1" || params[0].Name != "Gain" ||
				params[0].Unit != "dB" || params[0].Value != 0.5 || params[0].Display != "0.00 dB" {
				t.Fatalf("listed parameters = %+v", params)
			}
			reqs := agent.instanceRequests()
			if len(reqs) != 1 {
				t.Fatalf("agent instance.create requests = %d, want 1", len(reqs))
			}
			gotPlugin := reqs[0].Plugin
			if gotPlugin.Format != tt.wantFormat || gotPlugin.Path != tt.path || gotPlugin.ID != tt.wantID {
				t.Fatalf("instance.create selection = %+v, want format=%q path=%q id=%q",
					gotPlugin, tt.wantFormat, tt.path, tt.wantID)
			}
			setReqs := agent.paramSetRequests()
			if len(setReqs) != 1 || setReqs[0].ParameterID != "id:1" || setReqs[0].Value != 0.25 {
				t.Fatalf("param.set requests = %+v, want id:1=0.25", setReqs)
			}
			calls := agent.callTypes()
			assertCallOrderBefore(t, calls, proto.TypeInstanceCreate, proto.TypeParamList, proto.TypeParamSet, proto.TypeStreamOpen)
			sessions := tc.srv.Sessions()
			if len(sessions) != 1 || sessions[0].State != proto.SessionStopped {
				t.Fatalf("sessions after run = %+v", sessions)
			}
		})
	}
}

func assertCallOrderBefore(t *testing.T, calls []proto.MessageType, want ...proto.MessageType) {
	t.Helper()
	positions := make([]int, len(want))
	for i, typ := range want {
		positions[i] = -1
		for j, got := range calls {
			if got == typ {
				positions[i] = j
				break
			}
		}
		if positions[i] < 0 {
			t.Fatalf("calls = %v, missing %s", calls, typ)
		}
		if i > 0 && positions[i] <= positions[i-1] {
			t.Fatalf("calls = %v, want %s after %s", calls, want[i], want[i-1])
		}
	}
}

func TestPWN403ParamErrorsAndListFailure(t *testing.T) {
	tests := []struct {
		name      string
		extraArgs []string
		listErr   *proto.Error
		wantErr   string
	}{
		{
			name:      "unknown id",
			extraArgs: []string{"-param", "id:999=0.5"},
			wantErr:   "param.set id:999: parameter_not_found",
		},
		{
			name:      "read only",
			extraArgs: []string{"-param", "id:3=0.5"},
			wantErr:   "param.set id:3: parameter_read_only",
		},
		{
			name:      "param list failure",
			extraArgs: []string{"-list-params"},
			listErr:   &proto.Error{Code: proto.ErrorCodeParameterNotFound, Message: "list failed"},
			wantErr:   "param.list: parameter_not_found",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tc := startTestDaemon(t, daemon.Options{})
			agent := startFakeAgent(t, tc.url)
			if tt.listErr != nil {
				agent.setParamError(proto.TypeParamList, tt.listErr)
			}
			args := pwn403ClientArgs(t, tc.url, "ctl-pwn403-err", testPluginPath, tt.extraArgs...)
			var stdout, stderr bytes.Buffer
			code := runCLIWithWriters(context.Background(), args, ctl.Options{}, &stdout, &stderr)
			if code != 1 {
				t.Fatalf("runCLI code = %d, want 1 (stderr %s)", code, stderr.String())
			}
			if !strings.Contains(stderr.String(), tt.wantErr) {
				t.Fatalf("stderr = %q, want %q", stderr.String(), tt.wantErr)
			}
			if stdout.Len() != 0 {
				t.Fatalf("stdout = %q, want empty on failure", stdout.String())
			}
			sessions := tc.srv.Sessions()
			if len(sessions) != 1 || sessions[0].State != proto.SessionStopped {
				t.Fatalf("sessions after failure = %+v", sessions)
			}
			if len(tc.srv.Connections()) != 0 {
				t.Fatalf("connections after failure = %+v", tc.srv.Connections())
			}
		})
	}
}

func TestPWN403ParamChangeEventDuringStream(t *testing.T) {
	tc := startTestDaemon(t, daemon.Options{})
	agent := startFakeAgent(t, tc.url)
	args := pwn403ClientArgs(t, tc.url, "ctl-pwn403-event", testPluginPath, "-duration", "10s", "-log-param-changes")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stdout lockedTestBuffer
	var stderr lockedTestBuffer
	codeCh := make(chan int, 1)
	go func() {
		codeCh <- runCLIWithWriters(ctx, args, ctl.Options{}, &stdout, &stderr)
	}()
	waitUntil(t, "stream started at agent", func() bool {
		for _, typ := range agent.callTypes() {
			if typ == proto.TypeStreamStart {
				return true
			}
		}
		return false
	})
	sessionID := agent.lastSession()
	if sessionID == "" {
		t.Fatal("agent did not observe a session ID")
	}
	index := 0
	if err := agent.conn.SendEvent(context.Background(), proto.TypeEventParamChanged, sessionID,
		&proto.EventParamChanged{
			InstanceID: "agent-inst-1", ParameterID: "id:1", Value: 0.25,
			Index: &index, Display: "-6 dB",
		}); err != nil {
		t.Fatalf("send param_changed event: %v", err)
	}
	waitUntil(t, "param_changed log", func() bool {
		return strings.Contains(stderr.String(),
			"pwnetctl: param_changed id=id:1 index=0 value=0.25 display=\"-6 dB\"")
	})
	cancel()
	select {
	case code := <-codeCh:
		if code != 0 {
			t.Fatalf("runCLI code after cancel = %d, stderr = %s", code, stderr.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("runCLI hung after cancel")
	}
	if len(tc.srv.Connections()) != 0 {
		t.Fatalf("connections after cancel = %+v", tc.srv.Connections())
	}
}

func TestPWN403ParamChangeEventsSilentByDefault(t *testing.T) {
	tc := startTestDaemon(t, daemon.Options{})
	agent := startFakeAgent(t, tc.url)
	args := pwn403ClientArgs(t, tc.url, "ctl-pwn403-silent", testPluginPath, "-duration", "10s")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stdout lockedTestBuffer
	var stderr lockedTestBuffer
	codeCh := make(chan int, 1)
	go func() {
		codeCh <- runCLIWithWriters(ctx, args, ctl.Options{}, &stdout, &stderr)
	}()
	waitUntil(t, "stream started at agent", func() bool {
		for _, typ := range agent.callTypes() {
			if typ == proto.TypeStreamStart {
				return true
			}
		}
		return false
	})
	sessionID := agent.lastSession()
	index := 0
	if err := agent.conn.SendEvent(context.Background(), proto.TypeEventParamChanged, sessionID,
		&proto.EventParamChanged{
			InstanceID: "agent-inst-1", ParameterID: "id:1", Value: 0.25,
			Index: &index, Display: "-6 dB",
		}); err != nil {
		t.Fatalf("send param_changed event: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	if strings.Contains(stderr.String(), "param_changed") {
		t.Fatalf("stderr unexpectedly contains param_changed: %s", stderr.String())
	}
	cancel()
	select {
	case code := <-codeCh:
		if code != 0 {
			t.Fatalf("runCLI code after cancel = %d, stderr = %s", code, stderr.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("runCLI hung after cancel")
	}
}
