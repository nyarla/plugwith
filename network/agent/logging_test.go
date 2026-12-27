package agent_test

import (
	"bytes"
	"context"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nyarla/plugwith/logging"
	"github.com/nyarla/plugwith/network/agent"
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/proto"
	"github.com/nyarla/plugwith/network/transport"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func newAgentTestLogger(t *testing.T, level logging.Level, output *lockedBuffer) *logging.Logger {
	t.Helper()
	logger, err := logging.New(logging.Config{Level: level, Output: output})
	if err != nil {
		t.Fatalf("logging.New: %v", err)
	}
	return logger
}

func waitForBufferContains(t *testing.T, output *lockedBuffer, want string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if strings.Contains(output.String(), want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for log %q:\n%s", want, output.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestSupervisorLogsConnectionAndRequestsByLevel(t *testing.T) {
	var output lockedBuffer
	logger := newAgentTestLogger(t, logging.LevelDebug, &output)
	h := startDaemon(t, transport.ServerOptions{
		Handler: func(_ context.Context, req *proto.Message) (any, *proto.Error) {
			switch req.Type {
			case proto.TypeHello:
				return &proto.Welcome{NodeID: "node-agent-log", DaemonID: "daemon-log"}, nil
			case proto.TypeHeartbeat:
				return &proto.HeartbeatAck{}, nil
			default:
				return nil, &proto.Error{Code: proto.ErrorCodeUnsupportedMessage, Message: "unsupported"}
			}
		},
	})
	cfg := testAgentConfig(t, h.url)
	opts := testOptions()
	opts.Logger = logger
	sup, err := agent.Start(context.Background(), cfg, opts)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitForBufferContains(t, &output, "[DEBUG] heartbeat acknowledged: node=node-agent-log")

	conn := h.connection(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	_, err = conn.Request(ctx, proto.TypeInstanceCreate, "sess-log", &proto.InstanceCreate{
		Plugin: proto.PluginSelection{Format: proto.FormatCLAP, Path: "/not/allowed.clap"},
	})
	cancel()
	perr, ok := proto.AsError(err)
	if err == nil || !ok || perr == nil || perr.Code != proto.ErrorCodePluginNotFound {
		t.Fatalf("instance.create error = %v, want plugin_not_found", err)
	}
	ctx, cancel = context.WithTimeout(context.Background(), 2*time.Second)
	if err := conn.SendEvent(ctx, proto.TypeEventStreamState, "sess-log", &proto.EventStreamState{
		StreamID: 1,
		State:    proto.StreamStarted,
	}); err != nil {
		cancel()
		t.Fatalf("SendEvent: %v", err)
	}
	cancel()
	waitForBufferContains(t, &output, "[DEBUG] event received: type=event.stream_state session=\"sess-log\"")

	if err := sup.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	got := output.String()
	for _, want := range []string{
		"[DEBUG] starting agent: daemon-url=" + h.url + " node-id=agent-test",
		"[DEBUG] catalog built: capabilities=[clap] plugins=1",
		"[DEBUG] connecting to daemon: url=" + h.url,
		"[INFO] connected to daemon: url=" + h.url,
		"[DEBUG] sending hello: node-id=agent-test capabilities=[clap] catalog=1",
		"[INFO] agent registered: node=node-agent-log daemon=daemon-log name=\"agent-test\" capabilities=1 catalog=1",
		"[DEBUG] heartbeat loop started:",
		"[DEBUG] sending heartbeat: node=node-agent-log",
		"[DEBUG] heartbeat acknowledged: node=node-agent-log",
		"[DEBUG] request received: type=instance.create session=\"sess-log\"",
		"[WARN] request instance.create failed: session=\"sess-log\" code=plugin_not_found message=plugin clap \"/not/allowed.clap\" is not in the agent catalog",
		"[DEBUG] event loop started",
		"[INFO] agent stopped",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("agent log does not contain %q:\n%s", want, got)
		}
	}
}

func TestSupervisorLoggingRespectsLevelFilter(t *testing.T) {
	var output lockedBuffer
	logger := newAgentTestLogger(t, logging.LevelWarn, &output)
	h := startDaemon(t, transport.ServerOptions{
		Handler: func(_ context.Context, req *proto.Message) (any, *proto.Error) {
			switch req.Type {
			case proto.TypeHello:
				return &proto.Welcome{NodeID: "node-agent-warn"}, nil
			case proto.TypeHeartbeat:
				return &proto.HeartbeatAck{}, nil
			default:
				return nil, &proto.Error{Code: proto.ErrorCodeUnsupportedMessage, Message: "unsupported"}
			}
		},
	})
	opts := testOptions()
	opts.Logger = logger
	sup, err := agent.Start(context.Background(), testAgentConfig(t, h.url), opts)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	conn := h.connection(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	_, err = conn.Request(ctx, proto.TypeInstanceCreate, "sess-warn", &proto.InstanceCreate{
		Plugin: proto.PluginSelection{Format: proto.FormatCLAP, Path: "/missing.clap"},
	})
	cancel()
	if err == nil {
		t.Fatal("instance.create with unknown plugin succeeded")
	}
	if err := sup.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	got := output.String()
	if !strings.Contains(got, "[WARN] request instance.create failed:") {
		t.Fatalf("warn log missing request failure: %q", got)
	}
	for _, unwanted := range []string{"[DEBUG]", "[INFO]", "[ERROR]"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("warn level log contains %s:\n%s", unwanted, got)
		}
	}
}

func TestStartLogsErrors(t *testing.T) {
	t.Run("invalid config", func(t *testing.T) {
		var output lockedBuffer
		logger := newAgentTestLogger(t, logging.LevelError, &output)
		if _, err := agent.Start(context.Background(), config.DefaultAgentConfig(), agent.Options{Logger: logger}); err == nil {
			t.Fatal("Start with invalid config succeeded")
		}
		got := output.String()
		if !strings.Contains(got, "[ERROR] cannot start agent:") {
			t.Fatalf("error log missing config failure: %q", got)
		}
		for _, unwanted := range []string{"[DEBUG]", "[INFO]", "[WARN]"} {
			if strings.Contains(got, unwanted) {
				t.Errorf("error level log contains %s:\n%s", unwanted, got)
			}
		}
	})

	t.Run("connect failure", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		url := "ws://" + ln.Addr().String() + transport.DefaultPath
		_ = ln.Close()

		var output lockedBuffer
		logger := newAgentTestLogger(t, logging.LevelError, &output)
		cfg := testAgentConfig(t, url)
		opts := testOptions()
		opts.Logger = logger
		if _, err := agent.Start(context.Background(), cfg, opts); err == nil {
			t.Fatal("Start to closed port succeeded")
		}
		got := output.String()
		if !strings.Contains(got, "[ERROR] agent: connect daemon:") {
			t.Fatalf("error log missing connect failure: %q", got)
		}
		for _, unwanted := range []string{"[DEBUG]", "[INFO]", "[WARN]"} {
			if strings.Contains(got, unwanted) {
				t.Errorf("error level log contains %s:\n%s", unwanted, got)
			}
		}
	})
}

func TestSupervisorLogsInstanceLifecycleAtInfo(t *testing.T) {
	pluginPath := nativeGainFixture(t)
	pluginHostBinary := builtTestPluginHost(t)
	wrapper, _ := writePIDPluginHostScript(t, pluginHostBinary)
	cfg := config.DefaultAgentConfig()
	cfg.PluginHostPath = wrapper
	cfg.PluginPaths = []string{pluginPath}
	cfg.UDP = freeUDPConfig(t)

	var output lockedBuffer
	logger := newAgentTestLogger(t, logging.LevelInfo, &output)
	opts := testOptions()
	opts.Logger = logger
	opts.PluginHostStartTimeout = 2 * time.Second
	opts.InstanceCreateTimeout = 5 * time.Second
	opts.PluginHostShutdownTimeout = 2 * time.Second
	_, _, conn := startPluginHostTestSupervisor(t, cfg, opts)

	msg := requestOK(t, conn, proto.TypeInstanceCreate, "sess-log", instanceCreatePayload(pluginPath))
	info, ok := msg.Result.(*proto.InstanceInfo)
	if !ok || info == nil {
		t.Fatalf("instance.create result = %#v", msg.Result)
	}
	requestOK(t, conn, proto.TypeStreamOpen, "sess-log", &proto.StreamOpen{
		StreamID:        11,
		Media:           proto.MediaAudio,
		Channels:        2,
		SampleRate:      48000,
		FramesPerPacket: 128,
	})
	requestOK(t, conn, proto.TypeStreamStart, "sess-log", &proto.StreamStart{StreamID: 11})
	requestOK(t, conn, proto.TypeStreamClose, "sess-log", &proto.StreamClose{StreamID: 11, Reason: "done"})
	requestOK(t, conn, proto.TypeInstanceDestroy, "sess-log", &proto.InstanceDestroy{InstanceID: info.InstanceID})

	got := output.String()
	for _, want := range []string{
		"[INFO] instance created: id=inst-1 session=sess-log plugin=clap",
		"[INFO] stream opened: session=sess-log stream=11 media=audio",
		"[INFO] stream started: session=sess-log stream=11",
		"[INFO] stream closed: session=sess-log stream=11 reason=\"done\"",
		"[INFO] instance destroyed: id=inst-1 session=sess-log",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("agent log does not contain %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "[DEBUG]") {
		t.Errorf("info level log contains debug entries:\n%s", got)
	}
}
