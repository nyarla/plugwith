package agent_test

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/nyarla/plugwith/internal/clapfixture"
	"github.com/nyarla/plugwith/network/agent"
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/fixture"
	"github.com/nyarla/plugwith/network/proto"
	"github.com/nyarla/plugwith/network/transport"
)

func TestBuildCatalog(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "first.clap")
	second := filepath.Join(dir, "second.vst3")
	if err := os.WriteFile(first, []byte("not-loaded"), 0o644); err != nil {
		t.Fatalf("write first plugin: %v", err)
	}
	if err := os.Mkdir(second, 0o755); err != nil {
		t.Fatalf("mkdir second plugin: %v", err)
	}
	entries, err := agent.BuildCatalog([]string{first, second})
	if err != nil {
		t.Fatalf("BuildCatalog: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("entries = %#v, want 2", entries)
	}
	if entries[0].Format != proto.FormatCLAP || entries[0].Name != "first" || entries[0].Path != first {
		t.Fatalf("entries[0] = %#v", entries[0])
	}
	if entries[1].Format != proto.FormatVST3 || entries[1].Name != "second" || entries[1].Path != second {
		t.Fatalf("entries[1] = %#v", entries[1])
	}

	for _, paths := range [][]string{nil, {""}, {"   "}, {"bad\x00path.clap"}} {
		if _, err := agent.BuildCatalog(paths); err == nil {
			t.Fatalf("BuildCatalog(%q) succeeded, want error", paths)
		}
	}
	notPlugin := filepath.Join(dir, "not-plugin.so")
	if err := os.WriteFile(notPlugin, []byte("plain text"), 0o644); err != nil {
		t.Fatalf("write not-plugin: %v", err)
	}
	if _, err := agent.BuildCatalog([]string{notPlugin}); err == nil {
		t.Fatalf("BuildCatalog(%q) succeeded for non-plugin", notPlugin)
	}
}

func TestBuildCatalogGainFixture(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping native CLAP fixture in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native CLAP fixture is not available on %s", runtime.GOOS)
	}
	if _, err := clapfixture.Compiler(); err != nil {
		t.Skipf("C compiler not available: %v", err)
	}
	path, err := fixture.BuildGainCLAP(t.TempDir())
	if err != nil {
		t.Fatalf("BuildGainCLAP: %v", err)
	}
	entries, err := agent.BuildCatalog([]string{path})
	if err != nil {
		t.Fatalf("BuildCatalog: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("entries = %#v, want 1", entries)
	}
	entry := entries[0]
	if entry.Format != proto.FormatCLAP || entry.Name != "gain" || entry.Path != path {
		t.Fatalf("entry = %#v, want clap gain at %s", entry, path)
	}
}

type daemonHarness struct {
	t      *testing.T
	url    string
	cancel context.CancelFunc

	mu    sync.Mutex
	conns []*transport.Conn
}

func startDaemon(t *testing.T, opts transport.ServerOptions) *daemonHarness {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	h := &daemonHarness{
		t:      t,
		url:    "ws://" + ln.Addr().String() + transport.DefaultPath,
		cancel: cancel,
	}
	origOnConn := opts.OnConn
	opts.OnConn = func(conn *transport.Conn) {
		h.mu.Lock()
		h.conns = append(h.conns, conn)
		h.mu.Unlock()
		if origOnConn != nil {
			origOnConn(conn)
		}
	}
	srv := transport.NewServer(opts)
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ctx, ln) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-serveErr:
			if err != nil {
				t.Errorf("daemon Serve: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("daemon server did not stop")
		}
	})
	return h
}

func (h *daemonHarness) connection(t *testing.T) *transport.Conn {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		h.mu.Lock()
		if len(h.conns) > 0 {
			conn := h.conns[0]
			h.mu.Unlock()
			return conn
		}
		h.mu.Unlock()
		select {
		case <-deadline:
			t.Fatal("timed out waiting for daemon connection")
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func testAgentConfig(t *testing.T, daemonURL string) config.AgentConfig {
	t.Helper()
	cfg := config.DefaultAgentConfig()
	cfg.DaemonURL = daemonURL
	cfg.NodeID = "agent-test"
	cfg.PluginPaths = []string{filepath.Join(t.TempDir(), "gain.clap")}
	return cfg
}

func testOptions() agent.Options {
	return agent.Options{
		HeartbeatInterval: 15 * time.Millisecond,
		HeartbeatTimeout:  200 * time.Millisecond,
		RequestTimeout:    time.Second,
		ConnectTimeout:    time.Second,
	}
}

func waitChannel(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func TestSupervisorRegistersPublishesCatalogAndHeartbeats(t *testing.T) {
	var (
		mu         sync.Mutex
		hellos     []*proto.Hello
		heartbeats []*proto.Heartbeat
	)
	heartbeatSeen := make(chan struct{})
	var heartbeatSignal sync.Once
	connClosed := make(chan struct{})
	var connClosedSignal sync.Once

	h := startDaemon(t, transport.ServerOptions{
		Handler: func(_ context.Context, req *proto.Message) (any, *proto.Error) {
			switch req.Type {
			case proto.TypeHello:
				hello, ok := req.Payload.(*proto.Hello)
				if !ok || hello == nil {
					return nil, &proto.Error{Code: proto.ErrorCodeInvalidMessage, Message: "hello payload missing"}
				}
				mu.Lock()
				hellos = append(hellos, hello)
				mu.Unlock()
				return &proto.Welcome{NodeID: "node-agent-7", DaemonID: "daemon-test"}, nil
			case proto.TypeHeartbeat:
				hb, ok := req.Payload.(*proto.Heartbeat)
				if !ok || hb == nil {
					return nil, &proto.Error{Code: proto.ErrorCodeInvalidMessage, Message: "heartbeat payload missing"}
				}
				mu.Lock()
				heartbeats = append(heartbeats, hb)
				count := len(heartbeats)
				mu.Unlock()
				if count >= 2 {
					heartbeatSignal.Do(func() { close(heartbeatSeen) })
				}
				return &proto.HeartbeatAck{ActiveStreams: 0}, nil
			default:
				return nil, &proto.Error{Code: proto.ErrorCodeUnsupportedMessage, Message: "unsupported in test daemon"}
			}
		},
		OnConn: func(conn *transport.Conn) {
			go func() {
				<-conn.Done()
				connClosedSignal.Do(func() { close(connClosed) })
			}()
		},
	})

	cfg := testAgentConfig(t, h.url)
	sup, err := agent.Start(context.Background(), cfg, testOptions())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if sup.NodeID() != "node-agent-7" || sup.DaemonID() != "daemon-test" {
		t.Fatalf("node/daemon = %q/%q", sup.NodeID(), sup.DaemonID())
	}
	catalog := sup.Catalog()
	if len(catalog) != 1 || catalog[0].Format != proto.FormatCLAP ||
		catalog[0].Name != "gain" || catalog[0].Path != cfg.PluginPaths[0] {
		t.Fatalf("Catalog = %#v", catalog)
	}
	catalog[0].Path = "mutated"
	if got := sup.Catalog()[0].Path; got != cfg.PluginPaths[0] {
		t.Fatalf("Catalog returned shared slice: %q", got)
	}
	caps := sup.Capabilities()
	if len(caps) != 1 || caps[0] != "clap" {
		t.Fatalf("Capabilities = %#v", caps)
	}
	caps[0] = "mutated"
	if got := sup.Capabilities()[0]; got != "clap" {
		t.Fatalf("Capabilities returned shared slice: %q", got)
	}
	if got := sup.Config(); got.NodeID != cfg.NodeID || len(got.PluginPaths) != 1 || got.PluginPaths[0] != cfg.PluginPaths[0] {
		t.Fatalf("Config = %#v", got)
	}

	waitChannel(t, heartbeatSeen, "heartbeat requests")

	mu.Lock()
	if len(hellos) != 1 {
		mu.Unlock()
		t.Fatalf("hellos = %d, want 1", len(hellos))
	}
	hello := hellos[0]
	if hello.Role != proto.RoleAgent || hello.Name != cfg.NodeID {
		mu.Unlock()
		t.Fatalf("hello = %#v", hello)
	}
	if len(hello.Catalog) != 1 || hello.Catalog[0].Format != proto.FormatCLAP ||
		hello.Catalog[0].Name != "gain" || hello.Catalog[0].Path != cfg.PluginPaths[0] {
		mu.Unlock()
		t.Fatalf("hello.Catalog = %#v", hello.Catalog)
	}
	if len(hello.Capabilities) != 1 || hello.Capabilities[0] != "clap" {
		mu.Unlock()
		t.Fatalf("hello.Capabilities = %#v", hello.Capabilities)
	}
	if hello.Catalog[0].ID != "" {
		mu.Unlock()
		t.Fatalf("hello catalog id = %q, want empty", hello.Catalog[0].ID)
	}
	if hello.UDPEndpoint != nil {
		mu.Unlock()
		t.Fatalf("hello udpEndpoint = %#v, want omitted", hello.UDPEndpoint)
	}
	if len(heartbeats) < 2 || heartbeats[0].NodeID != "node-agent-7" {
		mu.Unlock()
		t.Fatalf("heartbeats = %#v", heartbeats)
	}
	mu.Unlock()

	closeResult := make(chan error, 1)
	go func() { closeResult <- sup.Close() }()
	select {
	case err := <-closeResult:
		if err != nil {
			t.Fatalf("Close: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Close hung")
	}
	waitChannel(t, sup.Done(), "supervisor Done after Close")
	waitChannel(t, connClosed, "daemon connection close")
	if err := sup.Err(); err != nil {
		t.Fatalf("Err after Close = %v", err)
	}
	if err := sup.Wait(context.Background()); err != nil {
		t.Fatalf("Wait after Close = %v", err)
	}
	if err := sup.Close(); err != nil {
		t.Fatalf("second Close = %v", err)
	}

	mu.Lock()
	countAfterClose := len(heartbeats)
	mu.Unlock()
	time.Sleep(4 * testOptions().HeartbeatInterval)
	mu.Lock()
	if len(heartbeats) != countAfterClose {
		mu.Unlock()
		t.Fatalf("heartbeats continued after Close: %d -> %d", countAfterClose, len(heartbeats))
	}
	mu.Unlock()
}

func TestRunStopsCleanlyOnContextCancel(t *testing.T) {
	heartbeatSeen := make(chan struct{})
	var heartbeatSignal sync.Once
	connClosed := make(chan struct{})
	var closeSignal sync.Once
	h := startDaemon(t, transport.ServerOptions{
		Handler: func(_ context.Context, req *proto.Message) (any, *proto.Error) {
			switch req.Type {
			case proto.TypeHello:
				return &proto.Welcome{NodeID: "node-agent-run"}, nil
			case proto.TypeHeartbeat:
				heartbeatSignal.Do(func() { close(heartbeatSeen) })
				return &proto.HeartbeatAck{}, nil
			default:
				return nil, &proto.Error{Code: proto.ErrorCodeUnsupportedMessage, Message: "unsupported"}
			}
		},
		OnConn: func(conn *transport.Conn) {
			go func() {
				<-conn.Done()
				closeSignal.Do(func() { close(connClosed) })
			}()
		},
	})
	cfg := testAgentConfig(t, h.url)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- agent.Run(ctx, cfg, testOptions()) }()
	waitChannel(t, heartbeatSeen, "heartbeat request")
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run after context cancel = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Run hung after context cancel")
	}
	waitChannel(t, connClosed, "daemon connection close")
}

func TestSupervisorConnectionLossCleansUp(t *testing.T) {
	h := startDaemon(t, transport.ServerOptions{
		Handler: func(_ context.Context, req *proto.Message) (any, *proto.Error) {
			if req.Type == proto.TypeHello {
				return &proto.Welcome{NodeID: "node-agent-loss"}, nil
			}
			return &proto.HeartbeatAck{}, nil
		},
	})
	cfg := testAgentConfig(t, h.url)
	sup, err := agent.Start(context.Background(), cfg, testOptions())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	conn := h.connection(t)
	if err := conn.Close(); err != nil {
		t.Fatalf("close daemon side: %v", err)
	}
	waitChannel(t, sup.Done(), "supervisor Done after connection loss")
	if err := sup.Err(); !errors.Is(err, transport.ErrDisconnected) {
		t.Fatalf("Err after connection loss = %v, want transport.ErrDisconnected", err)
	}
	closeResult := make(chan error, 1)
	go func() { closeResult <- sup.Close() }()
	select {
	case err := <-closeResult:
		if !errors.Is(err, transport.ErrDisconnected) {
			t.Fatalf("Close after loss = %v, want ErrDisconnected", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close hung after connection loss")
	}
}

func TestSupervisorHeartbeatTimeoutAndFailure(t *testing.T) {
	t.Run("timeout", func(t *testing.T) {
		heartbeatSeen := make(chan struct{})
		var seen sync.Once
		connClosed := make(chan struct{})
		var closed sync.Once
		h := startDaemon(t, transport.ServerOptions{
			Handler: func(ctx context.Context, req *proto.Message) (any, *proto.Error) {
				switch req.Type {
				case proto.TypeHello:
					return &proto.Welcome{NodeID: "node-agent-hb-timeout"}, nil
				case proto.TypeHeartbeat:
					seen.Do(func() { close(heartbeatSeen) })
					<-ctx.Done()
					return nil, &proto.Error{Code: proto.ErrorCodeTimeout, Message: "daemon closed"}
				default:
					return nil, &proto.Error{Code: proto.ErrorCodeUnsupportedMessage, Message: "unsupported"}
				}
			},
			OnConn: func(conn *transport.Conn) {
				go func() {
					<-conn.Done()
					closed.Do(func() { close(connClosed) })
				}()
			},
		})
		opts := testOptions()
		opts.HeartbeatInterval = 15 * time.Millisecond
		opts.HeartbeatTimeout = 60 * time.Millisecond
		sup, err := agent.Start(context.Background(), testAgentConfig(t, h.url), opts)
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		waitChannel(t, heartbeatSeen, "heartbeat request")
		waitChannel(t, sup.Done(), "supervisor Done after heartbeat timeout")
		err = sup.Err()
		if !errors.Is(err, agent.ErrHeartbeatTimeout) || !errors.Is(err, transport.ErrTimeout) ||
			!errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Err = %v, want ErrHeartbeatTimeout, transport.ErrTimeout, and DeadlineExceeded", err)
		}
		if err := sup.Close(); !errors.Is(err, agent.ErrHeartbeatTimeout) {
			t.Fatalf("Close after timeout = %v, want ErrHeartbeatTimeout", err)
		}
		waitChannel(t, connClosed, "daemon connection close")
	})

	t.Run("error response", func(t *testing.T) {
		h := startDaemon(t, transport.ServerOptions{
			Handler: func(_ context.Context, req *proto.Message) (any, *proto.Error) {
				switch req.Type {
				case proto.TypeHello:
					return &proto.Welcome{NodeID: "node-agent-hb-fail"}, nil
				case proto.TypeHeartbeat:
					return nil, &proto.Error{Code: proto.ErrorCodeNodeUnavailable, Message: "node unavailable"}
				default:
					return nil, &proto.Error{Code: proto.ErrorCodeUnsupportedMessage, Message: "unsupported"}
				}
			},
		})
		sup, err := agent.Start(context.Background(), testAgentConfig(t, h.url), testOptions())
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		waitChannel(t, sup.Done(), "supervisor Done after heartbeat error")
		err = sup.Err()
		if !errors.Is(err, agent.ErrHeartbeatFailed) {
			t.Fatalf("Err = %v, want ErrHeartbeatFailed", err)
		}
		var perr *proto.Error
		if !errors.As(err, &perr) || perr.Code != proto.ErrorCodeNodeUnavailable {
			t.Fatalf("Err = %v, want *proto.Error node_unavailable", err)
		}
		if err := sup.Close(); !errors.Is(err, agent.ErrHeartbeatFailed) {
			t.Fatalf("Close after failure = %v, want ErrHeartbeatFailed", err)
		}
	})
}

func TestStartFailuresCleanUp(t *testing.T) {
	t.Run("invalid config", func(t *testing.T) {
		cfg := config.DefaultAgentConfig()
		if _, err := agent.Start(context.Background(), cfg, agent.Options{}); !errors.Is(err, config.ErrMissingField) {
			t.Fatalf("Start error = %v, want config.ErrMissingField", err)
		}
	})

	t.Run("invalid options", func(t *testing.T) {
		cfg := testAgentConfig(t, config.DefaultDaemonURL)
		cases := []struct {
			name   string
			mutate func(*agent.Options)
		}{
			{name: "heartbeat interval", mutate: func(o *agent.Options) { o.HeartbeatInterval = -time.Second }},
			{name: "heartbeat timeout", mutate: func(o *agent.Options) { o.HeartbeatTimeout = -time.Second }},
			{name: "request timeout", mutate: func(o *agent.Options) { o.RequestTimeout = -time.Second }},
			{name: "connect timeout", mutate: func(o *agent.Options) { o.ConnectTimeout = -time.Second }},
			{name: "event buffer", mutate: func(o *agent.Options) { o.EventBuffer = -1 }},
			{name: "max message bytes", mutate: func(o *agent.Options) { o.MaxMessageBytes = -1 }},
			{name: "write timeout", mutate: func(o *agent.Options) { o.WriteTimeout = -time.Second }},
			{name: "pluginHost start timeout", mutate: func(o *agent.Options) { o.PluginHostStartTimeout = -time.Second }},
			{name: "pluginHost request timeout", mutate: func(o *agent.Options) { o.PluginHostRequestTimeout = -time.Second }},
			{name: "instance create timeout", mutate: func(o *agent.Options) { o.InstanceCreateTimeout = -time.Second }},
			{name: "pluginHost shutdown timeout", mutate: func(o *agent.Options) { o.PluginHostShutdownTimeout = -time.Second }},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				opts := testOptions()
				tc.mutate(&opts)
				if _, err := agent.Start(context.Background(), cfg, opts); !errors.Is(err, agent.ErrInvalidOptions) {
					t.Fatalf("Start error = %v, want agent.ErrInvalidOptions", err)
				}
			})
		}
	})

	t.Run("hello rejected", func(t *testing.T) {
		connClosed := make(chan struct{})
		var closed sync.Once
		h := startDaemon(t, transport.ServerOptions{
			Handler: func(_ context.Context, req *proto.Message) (any, *proto.Error) {
				return nil, &proto.Error{Code: proto.ErrorCodePermissionDenied, Message: "not allowed"}
			},
			OnConn: func(conn *transport.Conn) {
				go func() {
					<-conn.Done()
					closed.Do(func() { close(connClosed) })
				}()
			},
		})
		_, err := agent.Start(context.Background(), testAgentConfig(t, h.url), testOptions())
		if !errors.Is(err, agent.ErrRegistration) {
			t.Fatalf("Start error = %v, want agent.ErrRegistration", err)
		}
		var perr *proto.Error
		if !errors.As(err, &perr) || perr.Code != proto.ErrorCodePermissionDenied {
			t.Fatalf("Start error = %v, want permission_denied", err)
		}
		waitChannel(t, connClosed, "daemon connection close after hello failure")
	})

	t.Run("dial failure", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		url := "ws://" + ln.Addr().String() + transport.DefaultPath
		_ = ln.Close()
		cfg := testAgentConfig(t, url)
		start := time.Now()
		if _, err := agent.Start(context.Background(), cfg, testOptions()); err == nil {
			t.Fatal("Start to closed port succeeded")
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("dial failure took %v", elapsed)
		}
	})
}

func TestSupervisorHandlesDaemonRequestsAndEvents(t *testing.T) {
	receivedEvents := make(chan *proto.Message, 2)
	h := startDaemon(t, transport.ServerOptions{
		Handler: func(_ context.Context, req *proto.Message) (any, *proto.Error) {
			switch req.Type {
			case proto.TypeHello:
				return &proto.Welcome{NodeID: "node-agent-events"}, nil
			case proto.TypeHeartbeat:
				return &proto.HeartbeatAck{}, nil
			default:
				return nil, &proto.Error{Code: proto.ErrorCodeUnsupportedMessage, Message: "unsupported"}
			}
		},
	})
	opts := testOptions()
	opts.Handler = func(_ context.Context, req *proto.Message) (any, *proto.Error) {
		switch req.Type {
		case proto.TypeHeartbeat:
			return &proto.HeartbeatAck{ActiveStreams: 3}, nil
		default:
			return nil, &proto.Error{Code: proto.ErrorCodeUnsupportedMessage, Message: "unsupported"}
		}
	}
	opts.Events = func(msg *proto.Message) {
		receivedEvents <- msg
	}
	sup, err := agent.Start(context.Background(), testAgentConfig(t, h.url), opts)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer sup.Close()
	conn := h.connection(t)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	msg, err := conn.Request(ctx, proto.TypeHeartbeat, "", &proto.Heartbeat{NodeID: "daemon"})
	if err != nil {
		t.Fatalf("daemon request to supervisor: %v", err)
	}
	ack, ok := msg.Result.(*proto.HeartbeatAck)
	if !ok || ack == nil || ack.ActiveStreams != 3 {
		t.Fatalf("daemon heartbeat result = %#v", msg.Result)
	}

	for sequence := uint64(1); sequence <= 2; sequence++ {
		event := &proto.EventStreamState{
			StreamID:        99,
			State:           proto.StreamStarted,
			PacketsReceived: sequence,
		}
		if err := conn.SendEvent(ctx, proto.TypeEventStreamState, "s-1", event); err != nil {
			t.Fatalf("SendEvent %d: %v", sequence, err)
		}
	}
	for sequence := uint64(1); sequence <= 2; sequence++ {
		select {
		case msg := <-receivedEvents:
			event, ok := msg.Payload.(*proto.EventStreamState)
			if !ok || event == nil || event.StreamID != 99 || event.PacketsReceived != sequence {
				t.Fatalf("event %d = %#v", sequence, msg.Payload)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for event %d", sequence)
		}
	}
}
