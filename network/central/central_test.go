package central_test

import (
	"context"
	"errors"
	"net"
	"reflect"
	"testing"
	"time"

	"github.com/nyarla/plugwith/network/central"
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/proto"
	"github.com/nyarla/plugwith/network/transport"
)

type testCentral struct {
	srv      *central.Server
	url      string
	serveErr chan error
}

func startTestCentral(t *testing.T, opts central.Options) *testCentral {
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
	tc := &testCentral{
		srv:      srv,
		url:      "ws://" + ln.Addr().String() + transport.DefaultPath,
		serveErr: serveErr,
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
	return tc
}

func dialTestConn(t *testing.T, url string, opts transport.ClientOptions) *transport.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := transport.Dial(ctx, url, opts)
	if err != nil {
		t.Fatalf("Dial(%s): %v", url, err)
	}
	t.Cleanup(func() {
		if err := conn.Close(); err != nil {
			t.Errorf("Conn.Close: %v", err)
		}
	})
	return conn
}

func request(t *testing.T, conn *transport.Conn, typ proto.MessageType, sessionID string, payload any) *proto.Message {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	msg, err := conn.Request(ctx, typ, sessionID, payload)
	if err != nil {
		t.Fatalf("Request(%s): %v", typ, err)
	}
	return msg
}

func registerNode(t *testing.T, conn *transport.Conn, hello *proto.Hello) *proto.Welcome {
	t.Helper()
	msg := request(t, conn, proto.TypeHello, "", hello)
	welcome, ok := msg.Result.(*proto.Welcome)
	if !ok || welcome == nil {
		t.Fatalf("hello result = %#v", msg.Result)
	}
	return welcome
}

func requireProtoError(t *testing.T, err error, code proto.ErrorCode) {
	t.Helper()
	if err == nil {
		t.Fatalf("error = nil, want protocol error %s", code)
	}
	var perr *proto.Error
	if !errors.As(err, &perr) {
		t.Fatalf("error = %v (%T), want *proto.Error", err, err)
	}
	if perr.Code != code {
		t.Fatalf("error code = %s (%v), want %s", perr.Code, err, code)
	}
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

func waitClosed(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func freeTCPAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}
	return addr
}

func TestClientAndExecRegistrationHeartbeatAndDisconnectReconnect(t *testing.T) {
	tc := startTestCentral(t, central.Options{CentralID: "central-test"})

	execConn := dialTestConn(t, tc.url, transport.ClientOptions{})
	execHello := &proto.Hello{
		Role:         proto.RoleExec,
		Name:         "exec-1",
		Capabilities: []string{"clap"},
		UDPEndpoint:  &proto.UDPEndpoint{Host: "127.0.0.1", Port: 25000},
		Catalog: []proto.CatalogEntry{{
			Format: proto.FormatCLAP,
			Name:   "gain",
			Path:   "/tmp/gain.clap",
		}},
	}
	execWelcome := registerNode(t, execConn, execHello)
	if execWelcome.NodeID != "node-1" || execWelcome.CentralID != "central-test" {
		t.Fatalf("exec welcome = %#v", execWelcome)
	}

	clientConn := dialTestConn(t, tc.url, transport.ClientOptions{})
	clientWelcome := registerNode(t, clientConn, &proto.Hello{
		Role:         proto.RoleClient,
		Name:         "client-1",
		Capabilities: []string{"audio"},
		UDPEndpoint:  &proto.UDPEndpoint{Host: "127.0.0.1", Port: 25001},
	})
	if clientWelcome.NodeID != "node-2" || clientWelcome.CentralID != "central-test" {
		t.Fatalf("client welcome = %#v", clientWelcome)
	}

	nodes := tc.srv.Nodes()
	if len(nodes) != 2 {
		t.Fatalf("Nodes() = %#v, want 2", nodes)
	}
	if nodes[0].ID != "node-1" || nodes[0].Role != proto.RoleExec || nodes[0].Name != "exec-1" {
		t.Fatalf("nodes[0] = %#v", nodes[0])
	}
	if !reflect.DeepEqual(nodes[0].Capabilities, []string{"clap"}) ||
		!reflect.DeepEqual(nodes[0].Catalog, []proto.CatalogEntry{{
			Format: proto.FormatCLAP,
			Name:   "gain",
			Path:   "/tmp/gain.clap",
		}}) {
		t.Fatalf("nodes[0] metadata = %#v", nodes[0])
	}
	if nodes[0].UDPEndpoint == nil || *nodes[0].UDPEndpoint != (proto.UDPEndpoint{Host: "127.0.0.1", Port: 25000}) {
		t.Fatalf("nodes[0].UDPEndpoint = %#v", nodes[0].UDPEndpoint)
	}
	if nodes[1].ID != "node-2" || nodes[1].Role != proto.RoleClient || nodes[1].Name != "client-1" {
		t.Fatalf("nodes[1] = %#v", nodes[1])
	}
	if nodes[0].ConnectedAt.IsZero() || nodes[0].LastSeen.IsZero() {
		t.Fatalf("timestamps = %#v", nodes[0])
	}

	// Returned snapshots must not share mutable metadata with the server.
	nodes[0].Capabilities[0] = "mutated"
	nodes[0].Catalog[0].Path = "mutated"
	nodes[0].UDPEndpoint.Port = 1
	node, ok := tc.srv.Node("node-1")
	if !ok {
		t.Fatal("Node(node-1) not found")
	}
	if node.Capabilities[0] != "clap" || node.Catalog[0].Path != "/tmp/gain.clap" || node.UDPEndpoint.Port != 25000 {
		t.Fatalf("server metadata mutated through snapshot: %#v", node)
	}
	if _, ok := tc.srv.Node("missing"); ok {
		t.Fatal("Node(missing) found")
	}

	// Heartbeats with the assigned node ID and with an omitted node ID.
	msg := request(t, execConn, proto.TypeHeartbeat, "", &proto.Heartbeat{NodeID: execWelcome.NodeID})
	if _, ok := msg.Result.(*proto.HeartbeatAck); !ok {
		t.Fatalf("heartbeat result = %#v", msg.Result)
	}
	msg = request(t, clientConn, proto.TypeHeartbeat, "", &proto.Heartbeat{})
	if _, ok := msg.Result.(*proto.HeartbeatAck); !ok {
		t.Fatalf("empty nodeId heartbeat result = %#v", msg.Result)
	}

	// Disconnect removes the node; reconnecting with the same name gets a new ID.
	if err := execConn.Close(); err != nil {
		t.Fatalf("close exec connection: %v", err)
	}
	waitUntil(t, "exec node removal", func() bool {
		_, ok := tc.srv.Node("node-1")
		return !ok
	})
	if got := tc.srv.Nodes(); len(got) != 1 || got[0].ID != "node-2" {
		t.Fatalf("Nodes after disconnect = %#v", got)
	}

	reconnectConn := dialTestConn(t, tc.url, transport.ClientOptions{})
	reconnectWelcome := registerNode(t, reconnectConn, &proto.Hello{
		Role: proto.RoleExec,
		Name: "exec-1",
	})
	if reconnectWelcome.NodeID != "node-3" {
		t.Fatalf("reconnect welcome = %#v, want node-3", reconnectWelcome)
	}
	if _, ok := tc.srv.Node("node-1"); ok {
		t.Fatal("old node ID still registered after reconnect")
	}
	msg = request(t, reconnectConn, proto.TypeHeartbeat, "", &proto.Heartbeat{NodeID: "node-3"})
	if _, ok := msg.Result.(*proto.HeartbeatAck); !ok {
		t.Fatalf("reconnected heartbeat result = %#v", msg.Result)
	}

	if err := clientConn.Close(); err != nil {
		t.Fatalf("close client connection: %v", err)
	}
	waitUntil(t, "client node removal", func() bool {
		_, ok := tc.srv.Node("node-2")
		return !ok
	})
}

func TestRegistrationValidationAndHandler(t *testing.T) {
	tc := startTestCentral(t, central.Options{})

	conn := dialTestConn(t, tc.url, transport.ClientOptions{})

	// Requests before hello are rejected and the connection stays usable.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	_, err := conn.Request(ctx, proto.TypeHeartbeat, "", &proto.Heartbeat{})
	cancel()
	requireProtoError(t, err, proto.ErrorCodeInvalidMessage)

	welcome := registerNode(t, conn, &proto.Hello{Role: proto.RoleClient, Name: "client"})

	// Duplicate hello on an already registered connection fails.
	ctx, cancel = context.WithTimeout(context.Background(), 2*time.Second)
	_, err = conn.Request(ctx, proto.TypeHello, "", &proto.Hello{Role: proto.RoleClient})
	cancel()
	requireProtoError(t, err, proto.ErrorCodeInvalidMessage)

	// A heartbeat naming another node is rejected.
	ctx, cancel = context.WithTimeout(context.Background(), 2*time.Second)
	_, err = conn.Request(ctx, proto.TypeHeartbeat, "", &proto.Heartbeat{NodeID: "node-999"})
	cancel()
	requireProtoError(t, err, proto.ErrorCodeInvalidMessage)

	// The correct heartbeat still works after the errors above.
	msg := request(t, conn, proto.TypeHeartbeat, "", &proto.Heartbeat{NodeID: welcome.NodeID})
	if _, ok := msg.Result.(*proto.HeartbeatAck); !ok {
		t.Fatalf("heartbeat result = %#v", msg.Result)
	}

	// With no custom handler, requests not handled by the central node return
	// unsupported_message.
	ctx, cancel = context.WithTimeout(context.Background(), 2*time.Second)
	_, err = conn.Request(ctx, proto.TypeConnectionCreate, "s-1", &proto.ConnectionCreate{
		Source:      proto.EndpointRef{NodeID: "node-1"},
		Destination: proto.EndpointRef{NodeID: "node-2"},
	})
	cancel()
	requireProtoError(t, err, proto.ErrorCodeUnsupportedMessage)
}

func TestHeartbeatTimeoutAndKeepAlive(t *testing.T) {
	tc := startTestCentral(t, central.Options{HeartbeatTimeout: 250 * time.Millisecond})

	conn := dialTestConn(t, tc.url, transport.ClientOptions{})
	welcome := registerNode(t, conn, &proto.Hello{Role: proto.RoleExec, Name: "exec-timeout"})

	// Regular heartbeats keep the node registered past the timeout.
	stopHeartbeat := make(chan struct{})
	heartbeatDone := make(chan struct{})
	go func() {
		defer close(heartbeatDone)
		ticker := time.NewTicker(40 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stopHeartbeat:
				return
			case <-ticker.C:
				ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
				_, _ = conn.Request(ctx, proto.TypeHeartbeat, "", &proto.Heartbeat{NodeID: welcome.NodeID})
				cancel()
			}
		}
	}()
	time.Sleep(600 * time.Millisecond)
	if _, ok := tc.srv.Node(welcome.NodeID); !ok {
		close(stopHeartbeat)
		<-heartbeatDone
		t.Fatal("node with regular heartbeats was removed")
	}
	close(stopHeartbeat)
	<-heartbeatDone

	// Without further heartbeats, the node is removed and its connection closed.
	waitUntil(t, "heartbeat timeout removal", func() bool {
		_, ok := tc.srv.Node(welcome.NodeID)
		return !ok
	})
	waitClosed(t, conn.Done(), "timed-out connection close")
	err := tc.srv.SendEvent(context.Background(), welcome.NodeID, proto.TypeEventStreamState, "s-1", &proto.EventStreamState{
		StreamID: 1,
		State:    proto.StreamStarted,
	})
	if !errors.Is(err, central.ErrUnknownNode) {
		t.Fatalf("SendEvent after timeout = %v, want ErrUnknownNode", err)
	}
}

func TestNodeMessagingEventsAndUnknownNodes(t *testing.T) {
	type deliveredEvent struct {
		nodeID string
		msg    *proto.Message
	}
	events := make(chan deliveredEvent, 4)
	handlerNodes := make(chan central.Node, 4)
	tc := startTestCentral(t, central.Options{
		CentralID: "central-relay",
		Events: func(nodeID string, msg *proto.Message) {
			events <- deliveredEvent{nodeID: nodeID, msg: msg}
		},
		Handler: func(_ context.Context, node central.Node, req *proto.Message) (any, *proto.Error) {
			handlerNodes <- node
			switch req.Type {
			case proto.TypeConnectionCreate:
				return &proto.ConnectionInfo{ConnectionID: "conn-central-handled", StreamID: 7, State: proto.StreamCreated}, nil
			case proto.TypeConnectionRemove:
				return nil, &proto.Error{Code: proto.ErrorCodeUnknownInstance, Message: "missing instance"}
			case proto.TypeStreamClose:
				panic("central handler panic")
			default:
				return nil, &proto.Error{Code: proto.ErrorCodeUnsupportedMessage, Message: "unsupported"}
			}
		},
	})

	nodeHandler := func(_ context.Context, req *proto.Message) (any, *proto.Error) {
		switch req.Type {
		case proto.TypeConnectionCreate:
			return &proto.ConnectionInfo{ConnectionID: "conn-node-handled", StreamID: 7, State: proto.StreamCreated}, nil
		case proto.TypeConnectionRemove:
			return nil, &proto.Error{Code: proto.ErrorCodeUnknownInstance, Message: "missing node instance"}
		case proto.TypeStreamClose:
			panic("node handler panic")
		default:
			return nil, &proto.Error{Code: proto.ErrorCodeUnsupportedMessage, Message: "unsupported"}
		}
	}

	execConn := dialTestConn(t, tc.url, transport.ClientOptions{Handler: nodeHandler})
	execWelcome := registerNode(t, execConn, &proto.Hello{Role: proto.RoleExec, Name: "exec-relay"})
	clientConn := dialTestConn(t, tc.url, transport.ClientOptions{Handler: nodeHandler})
	clientWelcome := registerNode(t, clientConn, &proto.Hello{Role: proto.RoleClient, Name: "client-relay"})
	if execWelcome.CentralID != "central-relay" || clientWelcome.CentralID != "central-relay" {
		t.Fatalf("welcome central IDs = %q / %q", execWelcome.CentralID, clientWelcome.CentralID)
	}

	connectionCreate := &proto.ConnectionCreate{
		Source:      proto.EndpointRef{NodeID: "node-1"},
		Destination: proto.EndpointRef{NodeID: "node-2"},
	}

	// Central-to-node requests return the node handler's result and errors.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	msg, err := tc.srv.Request(ctx, execWelcome.NodeID, proto.TypeConnectionCreate, "s-1", connectionCreate)
	cancel()
	if err != nil {
		t.Fatalf("Request connection.create: %v", err)
	}
	created, ok := msg.Result.(*proto.ConnectionInfo)
	if !ok || created == nil || created.ConnectionID != "conn-node-handled" {
		t.Fatalf("connection.create result = %#v", msg.Result)
	}

	// Structured errors from the node remain protocol errors.
	ctx, cancel = context.WithTimeout(context.Background(), 2*time.Second)
	_, err = tc.srv.Request(ctx, clientWelcome.NodeID, proto.TypeConnectionRemove, "s-1", &proto.ConnectionRemove{ConnectionID: "conn-1"})
	cancel()
	requireProtoError(t, err, proto.ErrorCodeUnknownInstance)

	// A node handler panic is converted to an error response without crashing the server.
	ctx, cancel = context.WithTimeout(context.Background(), 2*time.Second)
	_, err = tc.srv.Request(ctx, clientWelcome.NodeID, proto.TypeStreamClose, "s-1", &proto.StreamClose{StreamID: 7})
	cancel()
	requireProtoError(t, err, proto.ErrorCodeInvalidMessage)

	// Node-to-central requests reach Options.Handler with the sender's snapshot.
	ctx, cancel = context.WithTimeout(context.Background(), 2*time.Second)
	msg, err = execConn.Request(ctx, proto.TypeConnectionCreate, "s-1", connectionCreate)
	cancel()
	if err != nil {
		t.Fatalf("node Request connection.create: %v", err)
	}
	created, ok = msg.Result.(*proto.ConnectionInfo)
	if !ok || created == nil || created.ConnectionID != "conn-central-handled" {
		t.Fatalf("central handler result = %#v", msg.Result)
	}
	select {
	case node := <-handlerNodes:
		if node.ID != execWelcome.NodeID || node.Role != proto.RoleExec || node.Name != "exec-relay" {
			t.Fatalf("central handler node = %#v", node)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for central handler node")
	}

	ctx, cancel = context.WithTimeout(context.Background(), 2*time.Second)
	_, err = clientConn.Request(ctx, proto.TypeConnectionRemove, "s-1", &proto.ConnectionRemove{ConnectionID: "conn-1"})
	cancel()
	requireProtoError(t, err, proto.ErrorCodeUnknownInstance)
	select {
	case node := <-handlerNodes:
		if node.ID != clientWelcome.NodeID || node.Role != proto.RoleClient || node.Name != "client-relay" {
			t.Fatalf("central handler node = %#v", node)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for central handler node")
	}

	ctx, cancel = context.WithTimeout(context.Background(), 2*time.Second)
	_, err = clientConn.Request(ctx, proto.TypeStreamClose, "s-1", &proto.StreamClose{StreamID: 7})
	cancel()
	requireProtoError(t, err, proto.ErrorCodeInvalidMessage)
	select {
	case node := <-handlerNodes:
		if node.ID != clientWelcome.NodeID {
			t.Fatalf("central handler node = %#v", node)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for central handler node")
	}

	// Events from nodes are delivered to the central callback with the source node ID.
	for seq := uint64(1); seq <= 2; seq++ {
		err := execConn.SendEvent(context.Background(), proto.TypeEventStreamState, "s-1", &proto.EventStreamState{
			StreamID:        7,
			State:           proto.StreamStarted,
			PacketsReceived: seq,
		})
		if err != nil {
			t.Fatalf("node SendEvent %d: %v", seq, err)
		}
	}
	for seq := uint64(1); seq <= 2; seq++ {
		select {
		case got := <-events:
			if got.nodeID != execWelcome.NodeID {
				t.Fatalf("event node ID = %q, want %q", got.nodeID, execWelcome.NodeID)
			}
			event, ok := got.msg.Payload.(*proto.EventStreamState)
			if !ok || event == nil || event.StreamID != 7 || event.PacketsReceived != seq {
				t.Fatalf("event %d payload = %#v", seq, got.msg.Payload)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for event %d", seq)
		}
	}

	// Events sent by the central node reach the target node.
	if err := tc.srv.SendEvent(context.Background(), execWelcome.NodeID, proto.TypeEventStreamState, "s-1", &proto.EventStreamState{
		StreamID: 7,
		State:    proto.StreamStopped,
	}); err != nil {
		t.Fatalf("central SendEvent: %v", err)
	}
	select {
	case msg, ok := <-execConn.Events():
		if !ok {
			t.Fatal("node events channel closed")
		}
		event, ok := msg.Payload.(*proto.EventStreamState)
		if !ok || event == nil || event.StreamID != 7 || event.State != proto.StreamStopped {
			t.Fatalf("central event payload = %#v", msg.Payload)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for central event")
	}

	// Unknown nodes produce errors and do not disturb the server.
	ctx, cancel = context.WithTimeout(context.Background(), 2*time.Second)
	_, err = tc.srv.Request(ctx, "missing-node", proto.TypeConnectionCreate, "s-1", connectionCreate)
	cancel()
	if !errors.Is(err, central.ErrUnknownNode) {
		t.Fatalf("Request unknown node = %v, want ErrUnknownNode", err)
	}
	err = tc.srv.SendEvent(context.Background(), "missing-node", proto.TypeEventStreamState, "s-1", &proto.EventStreamState{
		StreamID: 7,
		State:    proto.StreamStarted,
	})
	if !errors.Is(err, central.ErrUnknownNode) {
		t.Fatalf("SendEvent unknown node = %v, want ErrUnknownNode", err)
	}

	// After disconnect the node is removed; sends fail and the server keeps serving.
	if err := execConn.Close(); err != nil {
		t.Fatalf("close exec connection: %v", err)
	}
	err = tc.srv.SendEvent(context.Background(), execWelcome.NodeID, proto.TypeEventStreamState, "s-1", &proto.EventStreamState{
		StreamID: 7,
		State:    proto.StreamStarted,
	})
	if err == nil || (!errors.Is(err, central.ErrUnknownNode) && !errors.Is(err, central.ErrNodeDisconnected)) {
		t.Fatalf("SendEvent disconnected node = %v, want unknown/disconnected error", err)
	}
	waitUntil(t, "exec node removal", func() bool {
		_, ok := tc.srv.Node(execWelcome.NodeID)
		return !ok
	})
	err = tc.srv.SendEvent(context.Background(), execWelcome.NodeID, proto.TypeEventStreamState, "s-1", &proto.EventStreamState{
		StreamID: 7,
		State:    proto.StreamStarted,
	})
	if !errors.Is(err, central.ErrUnknownNode) {
		t.Fatalf("SendEvent removed node = %v, want ErrUnknownNode", err)
	}
	// The other node remains reachable.
	ctx, cancel = context.WithTimeout(context.Background(), 2*time.Second)
	msg, err = tc.srv.Request(ctx, clientWelcome.NodeID, proto.TypeConnectionCreate, "s-1", connectionCreate)
	cancel()
	if err != nil {
		t.Fatalf("Request after disconnect error: %v", err)
	}
	if _, ok := msg.Result.(*proto.ConnectionInfo); !ok {
		t.Fatalf("result after disconnect = %#v", msg.Result)
	}
}
func TestOptionsAndLifecycle(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*central.Options)
	}{
		{name: "heartbeat timeout", mutate: func(o *central.Options) { o.HeartbeatTimeout = -time.Second }},
		{name: "event buffer", mutate: func(o *central.Options) { o.EventBuffer = -1 }},
		{name: "max message bytes", mutate: func(o *central.Options) { o.MaxMessageBytes = -1 }},
		{name: "write timeout", mutate: func(o *central.Options) { o.WriteTimeout = -time.Second }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := central.Options{}
			tc.mutate(&opts)
			if _, err := central.NewServer(opts); !errors.Is(err, central.ErrInvalidOptions) {
				t.Fatalf("NewServer error = %v, want ErrInvalidOptions", err)
			}
			cfg := config.DefaultCentralConfig()
			cfg.ListenAddr = freeTCPAddr(t)
			if _, err := central.Start(context.Background(), cfg, opts); !errors.Is(err, central.ErrInvalidOptions) {
				t.Fatalf("Start error = %v, want ErrInvalidOptions", err)
			}
		})
	}

	t.Run("invalid config", func(t *testing.T) {
		cfg := config.DefaultCentralConfig()
		cfg.ListenAddr = "bad-address"
		if _, err := central.Start(context.Background(), cfg, central.Options{}); !errors.Is(err, config.ErrInvalidAddress) {
			t.Fatalf("Start error = %v, want config.ErrInvalidAddress", err)
		}
	})

	t.Run("listen failure", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		defer ln.Close()
		cfg := config.DefaultCentralConfig()
		cfg.ListenAddr = ln.Addr().String()
		before := time.Now()
		if _, err := central.Start(context.Background(), cfg, central.Options{}); err == nil {
			t.Fatal("Start on occupied address succeeded")
		}
		if elapsed := time.Since(before); elapsed > 2*time.Second {
			t.Fatalf("Start listen failure took %v", elapsed)
		}
	})

	t.Run("start close and idempotence", func(t *testing.T) {
		cfg := config.DefaultCentralConfig()
		cfg.ListenAddr = freeTCPAddr(t)
		srv, err := central.Start(context.Background(), cfg, central.Options{
			CentralID:    "central-lifecycle",
			NodeIDPrefix: "n-",
		})
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		if srv.Addr() != cfg.ListenAddr {
			t.Fatalf("Addr = %q, want %q", srv.Addr(), cfg.ListenAddr)
		}
		if want := "ws://" + cfg.ListenAddr + transport.DefaultPath; srv.URL() != want {
			t.Fatalf("URL = %q, want %q", srv.URL(), want)
		}

		// Serve on an already started server fails without affecting it.
		dummyLn, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen dummy: %v", err)
		}
		defer dummyLn.Close()
		if err := srv.Serve(context.Background(), dummyLn); !errors.Is(err, central.ErrAlreadyServing) {
			t.Fatalf("second Serve = %v, want ErrAlreadyServing", err)
		}

		conn := dialTestConn(t, srv.URL(), transport.ClientOptions{})
		welcome := registerNode(t, conn, &proto.Hello{Role: proto.RoleClient, Name: "c"})
		if welcome.NodeID != "n-1" || welcome.CentralID != "central-lifecycle" {
			t.Fatalf("welcome = %#v", welcome)
		}

		closeResult := make(chan error, 1)
		go func() { closeResult <- srv.Close() }()
		select {
		case err := <-closeResult:
			if err != nil {
				t.Fatalf("Close: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("Close hung")
		}
		waitClosed(t, srv.Done(), "server Done after Close")
		waitClosed(t, conn.Done(), "connection close after server Close")
		if err := srv.Err(); err != nil {
			t.Fatalf("Err after Close = %v", err)
		}
		if err := srv.Wait(context.Background()); err != nil {
			t.Fatalf("Wait after Close = %v", err)
		}
		if err := srv.Close(); err != nil {
			t.Fatalf("second Close = %v", err)
		}
		if got := srv.Nodes(); len(got) != 0 {
			t.Fatalf("Nodes after Close = %#v", got)
		}
	})

	t.Run("parent context cancellation", func(t *testing.T) {
		cfg := config.DefaultCentralConfig()
		cfg.ListenAddr = freeTCPAddr(t)
		ctx, cancel := context.WithCancel(context.Background())
		srv, err := central.Start(ctx, cfg, central.Options{})
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		conn := dialTestConn(t, srv.URL(), transport.ClientOptions{})
		registerNode(t, conn, &proto.Hello{Role: proto.RoleExec, Name: "e"})
		cancel()
		waitClosed(t, srv.Done(), "server Done after context cancel")
		if err := srv.Err(); err != nil {
			t.Fatalf("Err after context cancel = %v", err)
		}
		waitClosed(t, conn.Done(), "connection close after context cancel")
		if err := srv.Close(); err != nil {
			t.Fatalf("Close after cancel = %v", err)
		}
	})

	t.Run("run", func(t *testing.T) {
		cfg := config.DefaultCentralConfig()
		cfg.ListenAddr = freeTCPAddr(t)
		ctx, cancel := context.WithCancel(context.Background())
		errCh := make(chan error, 1)
		go func() { errCh <- central.Run(ctx, cfg, central.Options{CentralID: "central-run"}) }()
		url := "ws://" + cfg.ListenAddr + transport.DefaultPath
		var conn *transport.Conn
		deadline := time.Now().Add(3 * time.Second)
		for conn == nil {
			dctx, dcancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			c, err := transport.Dial(dctx, url, transport.ClientOptions{})
			dcancel()
			if err == nil {
				conn = c
				break
			}
			select {
			case err := <-errCh:
				t.Fatalf("Run exited before accepting connection: %v", err)
			default:
			}
			if time.Now().After(deadline) {
				cancel()
				t.Fatal("timed out connecting to Run server")
			}
			time.Sleep(10 * time.Millisecond)
		}
		msg := request(t, conn, proto.TypeHello, "", &proto.Hello{Role: proto.RoleClient, Name: "run-client"})
		welcome, ok := msg.Result.(*proto.Welcome)
		if !ok || welcome == nil || welcome.CentralID != "central-run" || welcome.NodeID != "node-1" {
			t.Fatalf("welcome = %#v", msg.Result)
		}
		cancel()
		select {
		case err := <-errCh:
			if err != nil {
				t.Fatalf("Run after cancel = %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("Run hung after cancel")
		}
		waitClosed(t, conn.Done(), "Run connection close")
		if err := conn.Close(); err != nil {
			t.Fatalf("conn.Close: %v", err)
		}
	})

	t.Run("serve requires listener", func(t *testing.T) {
		srv, err := central.NewServer(central.Options{})
		if err != nil {
			t.Fatalf("NewServer: %v", err)
		}
		if err := srv.Serve(context.Background(), nil); err == nil {
			t.Fatal("Serve(nil) succeeded")
		}
		if err := srv.Close(); err != nil {
			t.Fatalf("Close before Serve = %v", err)
		}
	})
}
