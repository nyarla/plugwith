package client_test

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/nyarla/plugwith/network/central"
	"github.com/nyarla/plugwith/network/client"
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/proto"
	"github.com/nyarla/plugwith/network/transport"
)

const testPluginPath = "/plugins/gain.clap"

func startTestCentral(t *testing.T, opts central.Options) (*central.Server, string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv, err := central.NewServer(opts)
	if err != nil {
		_ = ln.Close()
		t.Fatalf("NewServer: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ctx, ln) }()
	deadline := time.Now().Add(2 * time.Second)
	for srv.Addr() == "" {
		if time.Now().After(deadline) {
			cancel()
			t.Fatal("timed out waiting for central address")
		}
		time.Sleep(time.Millisecond)
	}
	t.Cleanup(func() {
		cancel()
		if err := srv.Close(); err != nil {
			t.Errorf("central Close: %v", err)
		}
		select {
		case err := <-serveErr:
			if err != nil {
				t.Errorf("central Serve: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("central Serve did not stop")
		}
	})
	return srv, "ws://" + ln.Addr().String() + transport.DefaultPath
}

func freeUDPConfig(t *testing.T) config.UDPConfig {
	t.Helper()
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("listen UDP: %v", err)
	}
	port := uint16(conn.LocalAddr().(*net.UDPAddr).Port)
	if err := conn.Close(); err != nil {
		t.Fatalf("close UDP: %v", err)
	}
	return config.UDPConfig{BindHost: "127.0.0.1", PortMin: port, PortMax: port}
}

func testClientConfig(t *testing.T, url string) config.ClientConfig {
	t.Helper()
	cfg := config.DefaultClientConfig()
	cfg.CentralURL = url
	cfg.NodeID = "client-test"
	cfg.UDP = freeUDPConfig(t)
	cfg.PluginPath = testPluginPath
	return cfg
}

type fakeExec struct {
	mu          sync.Mutex
	conn        *transport.Conn
	nodeID      string
	instanceID  string
	endpoint    *proto.UDPEndpoint
	calls       []proto.MessageType
	openPayload *proto.StreamOpen
	instanceErr *proto.Error
	openErr     *proto.Error
	sessionSeen chan struct{}
	sessionOnce sync.Once
}

func startFakeExec(t *testing.T, url string) *fakeExec {
	t.Helper()
	f := &fakeExec{
		instanceID:  "exec-inst-1",
		endpoint:    &proto.UDPEndpoint{Host: "127.0.0.1", Port: 25000},
		sessionSeen: make(chan struct{}),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := transport.Dial(ctx, url, transport.ClientOptions{Handler: f.handle})
	if err != nil {
		t.Fatalf("dial exec: %v", err)
	}
	f.conn = conn
	msg, err := conn.Request(ctx, proto.TypeHello, "", &proto.Hello{
		Role:         proto.RoleExec,
		Name:         "exec-1",
		Capabilities: []string{"clap"},
		Catalog: []proto.CatalogEntry{{
			Format: proto.FormatCLAP,
			Name:   "gain",
			Path:   testPluginPath,
		}},
	})
	if err != nil {
		t.Fatalf("exec hello: %v", err)
	}
	welcome, ok := msg.Result.(*proto.Welcome)
	if !ok || welcome == nil {
		t.Fatalf("exec welcome = %#v", msg.Result)
	}
	f.nodeID = welcome.NodeID
	t.Cleanup(func() { _ = conn.Close() })
	return f
}

func (f *fakeExec) handle(_ context.Context, req *proto.Message) (any, *proto.Error) {
	f.mu.Lock()
	f.calls = append(f.calls, req.Type)
	instanceErr := f.instanceErr
	openErr := f.openErr
	nodeID := f.nodeID
	endpoint := cloneEndpoint(f.endpoint)
	f.mu.Unlock()
	switch req.Type {
	case proto.TypeInstanceCreate:
		if instanceErr != nil {
			return nil, instanceErr
		}
		return &proto.InstanceInfo{
			InstanceID:  f.instanceID,
			NodeID:      nodeID,
			UDPEndpoint: endpoint,
			Ports:       proto.AudioPorts{AudioIn: 2, AudioOut: 2},
			State:       proto.InstanceCreated,
		}, nil
	case proto.TypeInstanceDestroy:
		payload, _ := req.Payload.(*proto.InstanceDestroy)
		id := ""
		if payload != nil {
			id = payload.InstanceID
		}
		return &proto.InstanceDestroyed{InstanceID: id, State: proto.InstanceStopped}, nil
	case proto.TypeStreamOpen:
		if openErr != nil {
			return nil, openErr
		}
		payload, _ := req.Payload.(*proto.StreamOpen)
		copied := *payload
		copied.SendEndpoint = cloneEndpoint(payload.SendEndpoint)
		copied.ReceiveEndpoint = cloneEndpoint(payload.ReceiveEndpoint)
		f.mu.Lock()
		f.openPayload = &copied
		f.mu.Unlock()
		return &proto.StreamOpenResult{StreamID: payload.StreamID, State: proto.StreamCreated}, nil
	case proto.TypeStreamStart:
		payload, _ := req.Payload.(*proto.StreamStart)
		return &proto.StreamStartResult{StreamID: payload.StreamID, State: proto.StreamStarted}, nil
	case proto.TypeStreamClose:
		payload, _ := req.Payload.(*proto.StreamClose)
		return &proto.StreamCloseResult{StreamID: payload.StreamID, State: proto.StreamStopped}, nil
	case proto.TypeSessionClose:
		f.sessionOnce.Do(func() { close(f.sessionSeen) })
		return &proto.SessionClosed{SessionID: req.SessionID, State: proto.SessionStopped}, nil
	default:
		return nil, &proto.Error{Code: proto.ErrorCodeUnsupportedMessage, Message: "unsupported"}
	}
}

func (f *fakeExec) callTypes() []proto.MessageType {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]proto.MessageType(nil), f.calls...)
}

func (f *fakeExec) setErrors(instanceErr, openErr *proto.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.instanceErr = instanceErr
	f.openErr = openErr
}

func (f *fakeExec) setEndpoint(endpoint *proto.UDPEndpoint) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.endpoint = cloneEndpoint(endpoint)
}

func cloneEndpoint(endpoint *proto.UDPEndpoint) *proto.UDPEndpoint {
	if endpoint == nil {
		return nil
	}
	copied := *endpoint
	return &copied
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestClientControlSequenceLifecycle(t *testing.T) {
	srv, url := startTestCentral(t, central.Options{})
	exec := startFakeExec(t, url)
	cfg := testClientConfig(t, url)

	c, err := client.Start(context.Background(), cfg, client.Options{})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = c.Close()
		}
	}()
	if c.NodeID() == "" || c.CentralID() != central.DefaultCentralID {
		t.Fatalf("nodeID=%q centralID=%q", c.NodeID(), c.CentralID())
	}
	endpoint := c.LocalEndpoint()
	if endpoint == nil || endpoint.Host != cfg.UDP.BindHost || int(endpoint.Port) != int(cfg.UDP.PortMin) {
		t.Fatalf("LocalEndpoint() = %#v, want %s:%d", endpoint, cfg.UDP.BindHost, cfg.UDP.PortMin)
	}
	node, ok := srv.Node(c.NodeID())
	if !ok || node.Role != proto.RoleClient || node.Name != cfg.NodeID || node.UDPEndpoint == nil {
		t.Fatalf("registered client node = %#v, %v", node, ok)
	}
	if node.UDPEndpoint.Host != endpoint.Host || node.UDPEndpoint.Port != endpoint.Port {
		t.Fatalf("registered endpoint = %#v, want %#v", node.UDPEndpoint, endpoint)
	}

	created, err := c.CreateSession(context.Background(), "main")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if created.SessionID == "" || created.State != proto.SessionConfiguring || c.SessionID() != created.SessionID {
		t.Fatalf("session created = %#v, client session = %q", created, c.SessionID())
	}
	session, ok := srv.Session(created.SessionID)
	if !ok || session.State != proto.SessionConfiguring || session.SampleRate != cfg.Audio.SampleRate {
		t.Fatalf("central session = %#v, %v", session, ok)
	}

	info, err := c.CreateInstance(context.Background(), proto.PluginSelection{
		Format: proto.FormatCLAP,
		Path:   testPluginPath,
	}, nil)
	if err != nil {
		t.Fatalf("CreateInstance: %v", err)
	}
	if info.InstanceID == "" || info.State != proto.InstanceCreated || c.Instance() == nil || c.Instance().InstanceID != info.InstanceID {
		t.Fatalf("instance = %#v, client instance = %#v", info, c.Instance())
	}
	session, _ = srv.Session(created.SessionID)
	if len(session.Instances) != 1 || session.Instances[0].ID != info.InstanceID {
		t.Fatalf("central session instances = %#v", session.Instances)
	}

	connInfo, err := c.CreateConnection(context.Background())
	if err != nil {
		t.Fatalf("CreateConnection: %v", err)
	}
	if connInfo.ConnectionID == "" || connInfo.StreamID == 0 || connInfo.State != proto.StreamStarted {
		t.Fatalf("connection = %#v", connInfo)
	}
	if c.ActiveStreamID() != connInfo.StreamID {
		t.Fatalf("ActiveStreamID() = %d, want %d", c.ActiveStreamID(), connInfo.StreamID)
	}
	if c.Connection() == nil || c.Connection().ConnectionID != connInfo.ConnectionID {
		t.Fatalf("client Connection() = %#v", c.Connection())
	}
	centralConn, ok := srv.Connection(connInfo.ConnectionID)
	if !ok || centralConn.State != proto.StreamStarted || centralConn.SourceNodeID != c.NodeID() ||
		centralConn.SourceEndpoint == nil || centralConn.SourceEndpoint.Port != endpoint.Port ||
		centralConn.DestinationInstance != info.InstanceID {
		t.Fatalf("central connection = %#v, %v", centralConn, ok)
	}
	session, _ = srv.Session(created.SessionID)
	if session.State != proto.SessionRunning || session.Instances[0].State != proto.InstanceStarted {
		t.Fatalf("central session after connection = %#v", session)
	}
	exec.mu.Lock()
	openPayload := exec.openPayload
	exec.mu.Unlock()
	if openPayload == nil || openPayload.StreamID != connInfo.StreamID || openPayload.SendEndpoint == nil ||
		openPayload.SendEndpoint.Port != endpoint.Port || openPayload.ReceiveEndpoint == nil ||
		openPayload.ReceiveEndpoint.Port != exec.endpoint.Port || openPayload.Channels != cfg.Audio.Channels ||
		openPayload.SampleRate != cfg.Audio.SampleRate || openPayload.FramesPerPacket != cfg.Audio.FramesPerPacket {
		t.Fatalf("stream.open payload = %#v", openPayload)
	}

	removed, err := c.RemoveConnection(context.Background())
	if err != nil {
		t.Fatalf("RemoveConnection: %v", err)
	}
	if removed.ConnectionID != connInfo.ConnectionID {
		t.Fatalf("connection.remove result = %#v", removed)
	}
	if c.Connection() != nil || c.ActiveStreamID() != 0 {
		t.Fatalf("client state after remove: conn=%#v stream=%d", c.Connection(), c.ActiveStreamID())
	}
	if _, ok := srv.Connection(connInfo.ConnectionID); ok {
		t.Fatal("central connection still present after remove")
	}

	closedResp, err := c.CloseSession(context.Background(), "done")
	if err != nil {
		t.Fatalf("CloseSession: %v", err)
	}
	if closedResp.SessionID != created.SessionID || closedResp.State != proto.SessionStopped {
		t.Fatalf("session.close result = %#v", closedResp)
	}
	if c.SessionID() != "" || c.Instance() != nil || c.Connection() != nil || c.ActiveStreamID() != 0 {
		t.Fatalf("client state after close: session=%q instance=%#v conn=%#v stream=%d",
			c.SessionID(), c.Instance(), c.Connection(), c.ActiveStreamID())
	}
	session, _ = srv.Session(created.SessionID)
	if session.State != proto.SessionStopped || len(session.Instances) != 1 || session.Instances[0].State != proto.InstanceStopped {
		t.Fatalf("central session after close = %#v", session)
	}
	if len(srv.Connections()) != 0 {
		t.Fatalf("central connections after close = %#v", srv.Connections())
	}
	select {
	case <-exec.sessionSeen:
	default:
		t.Fatal("exec did not receive session.close")
	}
	calls := exec.callTypes()
	want := []proto.MessageType{
		proto.TypeInstanceCreate,
		proto.TypeStreamOpen,
		proto.TypeStreamStart,
		proto.TypeStreamClose,
		proto.TypeSessionClose,
	}
	if len(calls) != len(want) {
		t.Fatalf("exec calls = %v, want %v", calls, want)
	}
	for i := range want {
		if calls[i] != want[i] {
			t.Fatalf("exec calls = %v, want %v", calls, want)
		}
	}
	if err := c.Cleanup(); err != nil {
		t.Fatalf("Cleanup after close: %v", err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	closed = true

	// The client must close its UDP socket when terminating.
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP(cfg.UDP.BindHost), Port: int(cfg.UDP.PortMin)})
	if err != nil {
		t.Fatalf("UDP port still bound after Close: %v", err)
	}
	_ = conn.Close()
}

func TestClientStartRegistrationFailureReleasesSocket(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	serveErr := make(chan error, 1)
	srv := transport.NewServer(transport.ServerOptions{
		Handler: func(_ context.Context, req *proto.Message) (any, *proto.Error) {
			if req.Type == proto.TypeHello {
				return nil, &proto.Error{Code: proto.ErrorCodeNodeUnavailable, Message: "no"}
			}
			return nil, &proto.Error{Code: proto.ErrorCodeUnsupportedMessage, Message: "no"}
		},
	})
	go func() { serveErr <- srv.Serve(ctx, ln) }()
	t.Cleanup(func() {
		cancel()
		<-serveErr
	})
	cfg := testClientConfig(t, "ws://"+ln.Addr().String()+transport.DefaultPath)
	c, err := client.Start(context.Background(), cfg, client.Options{})
	if !errors.Is(err, client.ErrRegistration) {
		t.Fatalf("Start error = %v, want ErrRegistration", err)
	}
	if c != nil {
		t.Fatalf("Start returned client %#v on error", c)
	}
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP(cfg.UDP.BindHost), Port: int(cfg.UDP.PortMin)})
	if err != nil {
		t.Fatalf("UDP port still bound after failed registration: %v", err)
	}
	_ = conn.Close()
}

func TestClientCreateSessionTimeout(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	serveErr := make(chan error, 1)
	release := make(chan struct{})
	srv := transport.NewServer(transport.ServerOptions{
		Handler: func(_ context.Context, req *proto.Message) (any, *proto.Error) {
			switch req.Type {
			case proto.TypeHello:
				return &proto.Welcome{NodeID: "node-client", CentralID: "central-test"}, nil
			case proto.TypeSessionCreate:
				select {
				case <-release:
				case <-time.After(500 * time.Millisecond):
				}
				return &proto.SessionCreated{SessionID: "s-late", State: proto.SessionConfiguring}, nil
			default:
				return nil, &proto.Error{Code: proto.ErrorCodeUnsupportedMessage, Message: "no"}
			}
		},
	})
	go func() { serveErr <- srv.Serve(ctx, ln) }()
	t.Cleanup(func() {
		close(release)
		cancel()
		<-serveErr
	})
	cfg := testClientConfig(t, "ws://"+ln.Addr().String()+transport.DefaultPath)
	c, err := client.Start(context.Background(), cfg, client.Options{RequestTimeout: 100 * time.Millisecond})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Close()
	start := time.Now()
	if _, err := c.CreateSession(context.Background(), "main"); err == nil {
		t.Fatal("CreateSession succeeded despite timeout")
	} else if !errors.Is(err, transport.ErrTimeout) && !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("CreateSession error = %v, want timeout", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("CreateSession timeout took %v", elapsed)
	}
	if c.SessionID() != "" {
		t.Fatalf("session ID set after timeout: %q", c.SessionID())
	}
}

func TestClientInstanceFailureAndCleanup(t *testing.T) {
	srv, url := startTestCentral(t, central.Options{})
	exec := startFakeExec(t, url)
	exec.setErrors(&proto.Error{Code: proto.ErrorCodePluginLoadFailed, Message: "load failed"}, nil)
	cfg := testClientConfig(t, url)
	c, err := client.Start(context.Background(), cfg, client.Options{})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Close()
	created, err := c.CreateSession(context.Background(), "main")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	_, err = c.CreateInstance(context.Background(), proto.PluginSelection{Format: proto.FormatCLAP, Path: testPluginPath}, nil)
	if err == nil {
		t.Fatal("CreateInstance succeeded with load failure")
	}
	perr, ok := proto.AsError(err)
	if !ok || perr.Code != proto.ErrorCodePluginLoadFailed {
		t.Fatalf("CreateInstance error = %v, want plugin_load_failed", err)
	}
	if c.Instance() != nil {
		t.Fatalf("instance stored after failure: %#v", c.Instance())
	}
	if err := c.Cleanup(); err != nil {
		t.Fatalf("Cleanup: %v", err)
	}
	session, _ := srv.Session(created.SessionID)
	if session.State != proto.SessionStopped {
		t.Fatalf("central session state = %s, want stopped", session.State)
	}
	select {
	case <-exec.sessionSeen:
		t.Fatal("exec received session.close with no created instance")
	default:
	}
}

func TestClientConnectionFailureRollsBackAndCleansUp(t *testing.T) {
	srv, url := startTestCentral(t, central.Options{})
	exec := startFakeExec(t, url)
	exec.setErrors(nil, &proto.Error{Code: proto.ErrorCodeUDPUnreachable, Message: "no UDP"})
	cfg := testClientConfig(t, url)
	c, err := client.Start(context.Background(), cfg, client.Options{})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Close()
	created, err := c.CreateSession(context.Background(), "main")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if _, err := c.CreateInstance(context.Background(), proto.PluginSelection{Format: proto.FormatCLAP, Path: testPluginPath}, nil); err != nil {
		t.Fatalf("CreateInstance: %v", err)
	}
	if _, err := c.CreateConnection(context.Background()); err == nil {
		t.Fatal("CreateConnection succeeded despite stream.open failure")
	} else if perr, ok := proto.AsError(err); !ok || perr.Code != proto.ErrorCodeUDPUnreachable {
		t.Fatalf("CreateConnection error = %v, want udp_unreachable", err)
	}
	if c.Connection() != nil || c.ActiveStreamID() != 0 {
		t.Fatalf("connection state left after failure: conn=%#v stream=%d", c.Connection(), c.ActiveStreamID())
	}
	if len(srv.Connections()) != 0 {
		t.Fatalf("central connections after failure = %#v", srv.Connections())
	}
	if err := c.Cleanup(); err != nil {
		t.Fatalf("Cleanup: %v", err)
	}
	session, _ := srv.Session(created.SessionID)
	if session.State != proto.SessionStopped {
		t.Fatalf("central session state = %s, want stopped", session.State)
	}
	select {
	case <-exec.sessionSeen:
	default:
		t.Fatal("exec did not receive session.close during cleanup")
	}
}

func TestClientRejectsInvalidOptions(t *testing.T) {
	cfg := config.DefaultClientConfig()
	cfg.UDP = config.UDPConfig{BindHost: "127.0.0.1", PortMin: 1, PortMax: 2}
	for name, opts := range map[string]client.Options{
		"heartbeat interval": {HeartbeatInterval: -1},
		"heartbeat timeout":  {HeartbeatTimeout: -1},
		"request timeout":    {RequestTimeout: -1},
		"connect timeout":    {ConnectTimeout: -1},
		"cleanup timeout":    {CleanupTimeout: -1},
		"event buffer":       {EventBuffer: -1},
		"max message":        {MaxMessageBytes: -1},
		"write timeout":      {WriteTimeout: -1},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := client.Start(context.Background(), cfg, opts); !errors.Is(err, client.ErrInvalidOptions) {
				t.Fatalf("Start error = %v, want ErrInvalidOptions", err)
			}
		})
	}
}

func TestClientHeartbeatLoop(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	serveErr := make(chan error, 1)
	heartbeats := make(chan *proto.Heartbeat, 4)
	srv := transport.NewServer(transport.ServerOptions{
		Handler: func(_ context.Context, req *proto.Message) (any, *proto.Error) {
			switch req.Type {
			case proto.TypeHello:
				return &proto.Welcome{NodeID: "node-client", CentralID: "central-test"}, nil
			case proto.TypeHeartbeat:
				if payload, ok := req.Payload.(*proto.Heartbeat); ok {
					select {
					case heartbeats <- payload:
					default:
					}
				}
				return &proto.HeartbeatAck{}, nil
			default:
				return nil, &proto.Error{Code: proto.ErrorCodeUnsupportedMessage, Message: "no"}
			}
		},
	})
	go func() { serveErr <- srv.Serve(ctx, ln) }()
	t.Cleanup(func() {
		cancel()
		<-serveErr
	})
	cfg := testClientConfig(t, "ws://"+ln.Addr().String()+transport.DefaultPath)
	c, err := client.Start(context.Background(), cfg, client.Options{
		HeartbeatInterval: 20 * time.Millisecond,
		HeartbeatTimeout:  200 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Close()
	select {
	case hb := <-heartbeats:
		if hb.NodeID != "node-client" {
			t.Fatalf("heartbeat nodeId = %q", hb.NodeID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for heartbeat")
	}
}

func TestClientHeartbeatTimeout(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	serveErr := make(chan error, 1)
	release := make(chan struct{})
	srv := transport.NewServer(transport.ServerOptions{
		Handler: func(_ context.Context, req *proto.Message) (any, *proto.Error) {
			switch req.Type {
			case proto.TypeHello:
				return &proto.Welcome{NodeID: "node-client"}, nil
			case proto.TypeHeartbeat:
				select {
				case <-release:
				case <-time.After(500 * time.Millisecond):
				}
				return &proto.HeartbeatAck{}, nil
			default:
				return nil, &proto.Error{Code: proto.ErrorCodeUnsupportedMessage, Message: "no"}
			}
		},
	})
	go func() { serveErr <- srv.Serve(ctx, ln) }()
	t.Cleanup(func() {
		close(release)
		cancel()
		<-serveErr
	})
	cfg := testClientConfig(t, "ws://"+ln.Addr().String()+transport.DefaultPath)
	c, err := client.Start(context.Background(), cfg, client.Options{
		HeartbeatInterval: 20 * time.Millisecond,
		HeartbeatTimeout:  80 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitCtx, waitCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer waitCancel()
	if err := c.Wait(waitCtx); !errors.Is(err, client.ErrHeartbeatTimeout) ||
		!errors.Is(err, transport.ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Wait error = %v, want heartbeat timeout", err)
	}
	if err := c.Close(); !errors.Is(err, client.ErrHeartbeatTimeout) {
		t.Fatalf("Close after heartbeat timeout = %v", err)
	}
}

func TestClientInstanceLostEvent(t *testing.T) {
	srv, url := startTestCentral(t, central.Options{})
	exec := startFakeExec(t, url)
	cfg := testClientConfig(t, url)
	c, err := client.Start(context.Background(), cfg, client.Options{})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Close()
	created, err := c.CreateSession(context.Background(), "main")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	info, err := c.CreateInstance(context.Background(), proto.PluginSelection{Format: proto.FormatCLAP, Path: testPluginPath}, nil)
	if err != nil {
		t.Fatalf("CreateInstance: %v", err)
	}
	if err := exec.conn.SendEvent(context.Background(), proto.TypeEventInstanceLost, created.SessionID, &proto.EventInstanceLost{
		InstanceID: exec.instanceID,
		Code:       proto.ErrorCodeNodeUnavailable,
		Message:    "worker crashed",
	}); err != nil {
		t.Fatalf("send event: %v", err)
	}
	select {
	case err := <-c.Failures():
		var perr *proto.Error
		if err == nil || !errors.As(err, &perr) || perr.Code != proto.ErrorCodeNodeUnavailable {
			t.Fatalf("failure = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for instance lost event")
	}
	waitUntil(t, "session failed", func() bool {
		sess, ok := srv.Session(created.SessionID)
		return ok && sess.State == proto.SessionFailed && len(sess.Instances) == 1 &&
			sess.Instances[0].ID == info.InstanceID && sess.Instances[0].State == proto.InstanceFailed
	})
	if err := c.Cleanup(); err != nil {
		t.Fatalf("Cleanup after instance lost: %v", err)
	}
	sess, _ := srv.Session(created.SessionID)
	if sess.State != proto.SessionStopped {
		t.Fatalf("central session state after cleanup = %s", sess.State)
	}
}

func TestClientDestroyInstance(t *testing.T) {
	srv, url := startTestCentral(t, central.Options{})
	startFakeExec(t, url)
	cfg := testClientConfig(t, url)
	c, err := client.Start(context.Background(), cfg, client.Options{})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Close()
	created, err := c.CreateSession(context.Background(), "main")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	info, err := c.CreateInstance(context.Background(), proto.PluginSelection{Format: proto.FormatCLAP, Path: testPluginPath}, nil)
	if err != nil {
		t.Fatalf("CreateInstance: %v", err)
	}
	destroyed, err := c.DestroyInstance(context.Background())
	if err != nil {
		t.Fatalf("DestroyInstance: %v", err)
	}
	if destroyed.InstanceID != info.InstanceID || destroyed.State != proto.InstanceStopped {
		t.Fatalf("destroy result = %#v", destroyed)
	}
	if c.Instance() != nil || c.Connection() != nil || c.ActiveStreamID() != 0 {
		t.Fatalf("client state after destroy: instance=%#v conn=%#v stream=%d",
			c.Instance(), c.Connection(), c.ActiveStreamID())
	}
	session, _ := srv.Session(created.SessionID)
	if len(session.Instances) != 1 || session.Instances[0].State != proto.InstanceStopped {
		t.Fatalf("central session after destroy = %#v", session)
	}
	if err := c.Cleanup(); err != nil {
		t.Fatalf("Cleanup: %v", err)
	}
}

func TestClientEventFailureDuringActiveStream(t *testing.T) {
	srv, url := startTestCentral(t, central.Options{})
	exec := startFakeExec(t, url)
	cfg := testClientConfig(t, url)
	c, err := client.Start(context.Background(), cfg, client.Options{})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Close()
	created, err := c.CreateSession(context.Background(), "main")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	info, err := c.CreateInstance(context.Background(), proto.PluginSelection{Format: proto.FormatCLAP, Path: testPluginPath}, nil)
	if err != nil {
		t.Fatalf("CreateInstance: %v", err)
	}
	connInfo, err := c.CreateConnection(context.Background())
	if err != nil {
		t.Fatalf("CreateConnection: %v", err)
	}
	if err := exec.conn.SendEvent(context.Background(), proto.TypeEventStreamState, created.SessionID, &proto.EventStreamState{
		StreamID: connInfo.StreamID,
		State:    proto.StreamFailed,
		Error:    &proto.Error{Code: proto.ErrorCodeNodeUnavailable, Message: "worker died"},
	}); err != nil {
		t.Fatalf("send event: %v", err)
	}
	select {
	case err := <-c.Failures():
		var perr *proto.Error
		if err == nil || !errors.As(err, &perr) || perr.Code != proto.ErrorCodeNodeUnavailable {
			t.Fatalf("failure = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for stream failure event")
	}
	waitUntil(t, "session failed", func() bool {
		sess, ok := srv.Session(created.SessionID)
		return ok && sess.State == proto.SessionFailed
	})
	if c.Instance() == nil || c.Instance().InstanceID != info.InstanceID {
		t.Fatalf("instance state changed unexpectedly: %#v", c.Instance())
	}
	if _, err := c.RemoveConnection(context.Background()); err != nil {
		t.Fatalf("RemoveConnection after failed stream: %v", err)
	}
	if c.Connection() != nil || c.ActiveStreamID() != 0 {
		t.Fatalf("client state after remove: conn=%#v stream=%d", c.Connection(), c.ActiveStreamID())
	}
	if _, ok := srv.Connection(connInfo.ConnectionID); ok {
		t.Fatal("central connection still present after remove")
	}
}
