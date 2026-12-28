package daemon_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nyarla/plugwith/network/daemon"
	"github.com/nyarla/plugwith/network/proto"
	"github.com/nyarla/plugwith/network/transport"
)

type recordedNodeCall struct {
	label     string
	typ       proto.MessageType
	sessionID string
	open      *proto.StreamOpen
	start     *proto.StreamStart
	close     *proto.StreamClose
	destroy   *proto.InstanceDestroy
}

type nodeCallRecorder struct {
	mu    sync.Mutex
	calls []recordedNodeCall
}

func (r *nodeCallRecorder) add(call recordedNodeCall) {
	r.mu.Lock()
	r.calls = append(r.calls, call)
	r.mu.Unlock()
}

func (r *nodeCallRecorder) snapshot() []recordedNodeCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]recordedNodeCall, len(r.calls))
	copy(out, r.calls)
	return out
}

func (r *nodeCallRecorder) ofType(typ proto.MessageType) []recordedNodeCall {
	var out []recordedNodeCall
	for _, call := range r.snapshot() {
		if call.typ == typ {
			out = append(out, call)
		}
	}
	return out
}

func (r *nodeCallRecorder) labelsForTypes(types ...proto.MessageType) []string {
	want := make(map[proto.MessageType]bool, len(types))
	for _, typ := range types {
		want[typ] = true
	}
	var out []string
	for _, call := range r.snapshot() {
		if want[call.typ] {
			out = append(out, call.label+":"+string(call.typ))
		}
	}
	return out
}

type nodeCallHook func(ctx context.Context, req *proto.Message) (any, *proto.Error, bool)

type testNodeHooks struct {
	open            nodeCallHook
	start           nodeCallHook
	close           nodeCallHook
	instanceCreate  nodeCallHook
	instanceDestroy nodeCallHook
	sessionClose    nodeCallHook
}

type testNode struct {
	label      string
	role       proto.NodeRole
	conn       *transport.Conn
	recorder   *nodeCallRecorder
	mu         sync.Mutex
	nodeID     string
	instanceID string
	endpoint   *proto.UDPEndpoint
	hooks      testNodeHooks
}

func newTestNode(t *testing.T, tc *testDaemon, label string, role proto.NodeRole, name string, helloEndpoint *proto.UDPEndpoint, catalog []proto.CatalogEntry, instanceEndpoint *proto.UDPEndpoint, hooks testNodeHooks) *testNode {
	t.Helper()
	return newTestNodeWithRecorder(t, tc, &nodeCallRecorder{}, label, role, name, helloEndpoint, catalog, instanceEndpoint, hooks)
}

func newTestNodeWithRecorder(t *testing.T, tc *testDaemon, recorder *nodeCallRecorder, label string, role proto.NodeRole, name string, helloEndpoint *proto.UDPEndpoint, catalog []proto.CatalogEntry, instanceEndpoint *proto.UDPEndpoint, hooks testNodeHooks) *testNode {
	t.Helper()
	n := &testNode{
		label:      label,
		role:       role,
		recorder:   recorder,
		instanceID: "node-inst-1",
		endpoint:   cloneTestEndpoint(instanceEndpoint),
		hooks:      hooks,
	}
	n.conn = dialTestConn(t, tc.url, transport.ClientOptions{Handler: n.handle})
	welcome := registerNode(t, n.conn, &proto.Hello{
		Role:         role,
		Name:         name,
		Capabilities: []string{"clap"},
		UDPEndpoint:  cloneTestEndpoint(helloEndpoint),
		Catalog:      catalog,
	})
	n.mu.Lock()
	n.nodeID = welcome.NodeID
	n.mu.Unlock()
	return n
}

func (n *testNode) id() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.nodeID
}

func (n *testNode) handle(ctx context.Context, req *proto.Message) (any, *proto.Error) {
	record := recordedNodeCall{label: n.label, typ: req.Type, sessionID: req.SessionID}
	switch req.Type {
	case proto.TypeInstanceCreate:
		call, _ := req.Payload.(*proto.InstanceCreate)
		if n.hooks.instanceCreate != nil {
			if result, perr, ok := n.hooks.instanceCreate(ctx, req); ok {
				n.recorder.add(record)
				return result, perr
			}
		}
		n.recorder.add(record)
		ports := proto.AudioPorts{AudioIn: 2, AudioOut: 2}
		format := proto.FormatCLAP
		if call != nil {
			if call.Channels.AudioIn != 0 {
				ports = call.Channels
			}
			if call.Plugin.Format != "" {
				format = call.Plugin.Format
			}
		}
		return &proto.InstanceInfo{
			InstanceID:      n.instanceID,
			NodeID:          n.id(),
			UDPEndpoint:     cloneTestEndpoint(n.endpoint),
			Ports:           ports,
			Format:          format,
			Name:            "Gain",
			Vendor:          "nyarla",
			SampleRate:      48000,
			FramesPerPacket: 128,
			State:           proto.InstanceCreated,
		}, nil
	case proto.TypeInstanceDestroy:
		destroy, _ := req.Payload.(*proto.InstanceDestroy)
		if destroy != nil {
			copied := *destroy
			record.destroy = &copied
		}
		if n.hooks.instanceDestroy != nil {
			if result, perr, ok := n.hooks.instanceDestroy(ctx, req); ok {
				n.recorder.add(record)
				return result, perr
			}
		}
		n.recorder.add(record)
		instanceID := ""
		if destroy != nil {
			instanceID = destroy.InstanceID
		}
		return &proto.InstanceDestroyed{InstanceID: instanceID, State: proto.InstanceStopped}, nil
	case proto.TypeSessionClose:
		if n.hooks.sessionClose != nil {
			if result, perr, ok := n.hooks.sessionClose(ctx, req); ok {
				n.recorder.add(record)
				return result, perr
			}
		}
		n.recorder.add(record)
		return &proto.SessionClosed{SessionID: req.SessionID, State: proto.SessionStopped}, nil
	case proto.TypeStreamOpen:
		payload, _ := req.Payload.(*proto.StreamOpen)
		if payload != nil {
			copied := *payload
			copied.SendEndpoint = cloneTestEndpoint(payload.SendEndpoint)
			copied.ReceiveEndpoint = cloneTestEndpoint(payload.ReceiveEndpoint)
			record.open = &copied
		}
		if n.hooks.open != nil {
			if result, perr, ok := n.hooks.open(ctx, req); ok {
				n.recorder.add(record)
				return result, perr
			}
		}
		n.recorder.add(record)
		return &proto.StreamOpenResult{StreamID: payload.StreamID, State: proto.StreamCreated}, nil
	case proto.TypeStreamStart:
		payload, _ := req.Payload.(*proto.StreamStart)
		if payload != nil {
			copied := *payload
			record.start = &copied
		}
		if n.hooks.start != nil {
			if result, perr, ok := n.hooks.start(ctx, req); ok {
				n.recorder.add(record)
				return result, perr
			}
		}
		n.recorder.add(record)
		return &proto.StreamStartResult{StreamID: payload.StreamID, State: proto.StreamStarted}, nil
	case proto.TypeStreamClose:
		payload, _ := req.Payload.(*proto.StreamClose)
		if payload != nil {
			copied := *payload
			record.close = &copied
		}
		if n.hooks.close != nil {
			if result, perr, ok := n.hooks.close(ctx, req); ok {
				n.recorder.add(record)
				return result, perr
			}
		}
		n.recorder.add(record)
		return &proto.StreamCloseResult{StreamID: payload.StreamID, State: proto.StreamStopped}, nil
	default:
		n.recorder.add(record)
		return nil, &proto.Error{Code: proto.ErrorCodeUnsupportedMessage, Message: "unsupported"}
	}
}

func cloneTestEndpoint(endpoint *proto.UDPEndpoint) *proto.UDPEndpoint {
	if endpoint == nil {
		return nil
	}
	copied := *endpoint
	return &copied
}

func createTestInstance(t *testing.T, client *transport.Conn, sessionID string) *proto.InstanceInfo {
	t.Helper()
	return createInstance(t, client, sessionID, gainCreate("/plugins/gain.clap"))
}

func connectionRefsEqual(got []string, want ...string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range want {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestConnectionCreateRemoveFlow(t *testing.T) {
	tc := startTestDaemon(t, daemon.Options{})
	clientEndpoint := &proto.UDPEndpoint{Host: "127.0.0.1", Port: 26000}
	pluginHostEndpoint := &proto.UDPEndpoint{Host: "127.0.0.1", Port: 25000}
	rec := &nodeCallRecorder{}
	agent := newTestNodeWithRecorder(t, tc, rec, "agent", proto.RoleAgent, "agent-1", nil, gainCatalog("/plugins/gain.clap"), pluginHostEndpoint, testNodeHooks{})
	client := newTestNodeWithRecorder(t, tc, rec, "client", proto.RoleCtl, "ctl-1", clientEndpoint, nil, nil, testNodeHooks{})

	session := createSession(t, client.conn, "main")
	info := createTestInstance(t, client.conn, session.SessionID)

	connCreate := &proto.ConnectionCreate{
		Source:          proto.EndpointRef{NodeID: client.id(), Port: "audio_out"},
		Destination:     proto.EndpointRef{InstanceID: info.InstanceID, Port: "audio_in"},
		Channels:        2,
		SampleRate:      48000,
		FramesPerPacket: 128,
	}
	msg := request(t, client.conn, proto.TypeConnectionCreate, session.SessionID, connCreate)
	created, ok := msg.Result.(*proto.ConnectionInfo)
	if !ok || created == nil {
		t.Fatalf("connection.create result = %#v", msg.Result)
	}
	if created.ConnectionID != "conn-1" || created.StreamID != 1 || created.State != proto.StreamStarted {
		t.Fatalf("connection.create = %#v", created)
	}

	if got, want := rec.labelsForTypes(proto.TypeStreamOpen, proto.TypeStreamStart, proto.TypeStreamClose),
		[]string{"agent:stream.open", "agent:stream.start", "client:stream.start"}; !connectionRefsEqual(got, want...) {
		t.Fatalf("stream call order after create = %#v, want %#v", got, want)
	}
	opens := rec.ofType(proto.TypeStreamOpen)
	if len(opens) != 1 || opens[0].open == nil {
		t.Fatalf("stream.open calls = %#v", opens)
	}
	opened := opens[0].open
	if opened.StreamID != 1 || opened.Media != proto.MediaAudio || opened.Channels != 2 ||
		opened.SampleRate != 48000 || opened.FramesPerPacket != 128 {
		t.Fatalf("stream.open payload = %#v", opened)
	}
	if opened.SendEndpoint == nil || *opened.SendEndpoint != *clientEndpoint ||
		opened.ReceiveEndpoint == nil || *opened.ReceiveEndpoint != *pluginHostEndpoint {
		t.Fatalf("stream.open endpoints = send %#v receive %#v", opened.SendEndpoint, opened.ReceiveEndpoint)
	}
	starts := rec.ofType(proto.TypeStreamStart)
	if len(starts) != 2 || starts[0].label != "agent" || starts[1].label != "client" ||
		starts[0].start == nil || starts[1].start == nil ||
		starts[0].start.StreamID != 1 || starts[1].start.StreamID != 1 {
		t.Fatalf("stream.start calls = %#v", starts)
	}

	sess, ok := tc.srv.Session(session.SessionID)
	if !ok || sess.State != proto.SessionRunning || len(sess.Connections) != 1 {
		t.Fatalf("session after connection.create = %#v, %v", sess, ok)
	}
	if len(sess.Instances) != 1 || sess.Instances[0].State != proto.InstanceStarted {
		t.Fatalf("instance after connection.create = %#v", sess.Instances)
	}
	connSnap := sess.Connections[0]
	if connSnap.ID != "conn-1" || connSnap.StreamID != 1 || connSnap.State != proto.StreamStarted ||
		connSnap.SourceNodeID != client.id() || connSnap.DestinationNodeID != agent.id() ||
		connSnap.SourceInstanceID != "" || connSnap.DestinationInstance != info.InstanceID ||
		connSnap.Channels != 2 || connSnap.SampleRate != 48000 || connSnap.FramesPerPacket != 128 {
		t.Fatalf("connection snapshot = %#v", connSnap)
	}
	if connSnap.SourceEndpoint == nil || *connSnap.SourceEndpoint != *clientEndpoint ||
		connSnap.DestinationEndpoint == nil || *connSnap.DestinationEndpoint != *pluginHostEndpoint {
		t.Fatalf("connection snapshot endpoints = %#v", connSnap)
	}
	if conns := tc.srv.Connections(); len(conns) != 1 || conns[0].ID != "conn-1" {
		t.Fatalf("Connections() = %#v", conns)
	}
	if got, ok := tc.srv.Connection("conn-1"); !ok || got.ID != "conn-1" {
		t.Fatalf("Connection(conn-1) = %#v, %v", got, ok)
	}
	if _, ok := tc.srv.Connection("missing"); ok {
		t.Fatal("Connection(missing) found")
	}

	// Returned snapshots must not share mutable endpoint state.
	connSnap.SourceEndpoint.Port = 1
	gotConn, _ := tc.srv.Connection("conn-1")
	if gotConn.SourceEndpoint.Port != 26000 {
		t.Fatalf("snapshot mutation leaked: %#v", gotConn.SourceEndpoint)
	}

	msg = request(t, client.conn, proto.TypeConnectionRemove, session.SessionID, &proto.ConnectionRemove{ConnectionID: "conn-1"})
	removed, ok := msg.Result.(*proto.ConnectionRemoved)
	if !ok || removed == nil || removed.ConnectionID != "conn-1" {
		t.Fatalf("connection.remove result = %#v", msg.Result)
	}
	if got, want := rec.labelsForTypes(proto.TypeStreamOpen, proto.TypeStreamStart, proto.TypeStreamClose),
		[]string{"agent:stream.open", "agent:stream.start", "client:stream.start", "client:stream.close", "agent:stream.close"}; !connectionRefsEqual(got, want...) {
		t.Fatalf("stream call order after remove = %#v, want %#v", got, want)
	}
	closes := rec.ofType(proto.TypeStreamClose)
	if len(closes) != 2 || closes[0].close == nil || closes[1].close == nil ||
		closes[0].close.StreamID != 1 || closes[1].close.StreamID != 1 {
		t.Fatalf("stream.close calls = %#v", closes)
	}
	if _, ok := tc.srv.Connection("conn-1"); ok {
		t.Fatal("connection still present after remove")
	}
	if len(tc.srv.Connections()) != 0 {
		t.Fatalf("Connections() after remove = %#v", tc.srv.Connections())
	}
	sess, _ = tc.srv.Session(session.SessionID)
	if len(sess.Connections) != 0 {
		t.Fatalf("session connections after remove = %#v", sess.Connections)
	}
	// The session remains available until explicitly closed.
	if sess.State != proto.SessionRunning {
		t.Fatalf("session state after connection.remove = %s", sess.State)
	}
}

func TestConnectionDefaultsAndNodeIDDestination(t *testing.T) {
	tc := startTestDaemon(t, daemon.Options{ConnectionIDPrefix: "link-"})
	clientEndpoint := &proto.UDPEndpoint{Host: "127.0.0.1", Port: 26001}
	pluginHostEndpoint := &proto.UDPEndpoint{Host: "127.0.0.1", Port: 25001}
	rec := &nodeCallRecorder{}
	agent := newTestNodeWithRecorder(t, tc, rec, "agent", proto.RoleAgent, "agent-1", nil, gainCatalog("/plugins/gain.clap"), pluginHostEndpoint, testNodeHooks{})
	client := newTestNodeWithRecorder(t, tc, rec, "client", proto.RoleCtl, "ctl-1", clientEndpoint, nil, nil, testNodeHooks{})

	session := createSession(t, client.conn, "defaults")
	info := createTestInstance(t, client.conn, session.SessionID)

	msg := request(t, client.conn, proto.TypeConnectionCreate, session.SessionID, &proto.ConnectionCreate{
		Source:      proto.EndpointRef{NodeID: client.id()},
		Destination: proto.EndpointRef{NodeID: agent.id()},
	})
	created, ok := msg.Result.(*proto.ConnectionInfo)
	if !ok || created == nil || created.ConnectionID != "link-1" || created.StreamID != 1 ||
		created.State != proto.StreamStarted {
		t.Fatalf("connection.create defaults = %#v", msg.Result)
	}
	if got, want := rec.labelsForTypes(proto.TypeStreamOpen, proto.TypeStreamStart),
		[]string{"agent:stream.open", "agent:stream.start", "client:stream.start"}; !connectionRefsEqual(got, want...) {
		t.Fatalf("defaults call order = %#v, want %#v", got, want)
	}
	opens := rec.ofType(proto.TypeStreamOpen)
	if len(opens) != 1 || opens[0].open == nil {
		t.Fatalf("defaults stream.open calls = %#v", opens)
	}
	opened := opens[0].open
	if opened.Channels != 2 || opened.SampleRate != 48000 || opened.FramesPerPacket != 128 {
		t.Fatalf("default stream parameters = %#v", opened)
	}
	if opened.SendEndpoint == nil || *opened.SendEndpoint != *clientEndpoint ||
		opened.ReceiveEndpoint == nil || *opened.ReceiveEndpoint != *pluginHostEndpoint {
		t.Fatalf("defaults endpoints = send %#v receive %#v", opened.SendEndpoint, opened.ReceiveEndpoint)
	}
	conns := tc.srv.Connections()
	if len(conns) != 1 || conns[0].DestinationNodeID != agent.id() ||
		conns[0].DestinationInstance != info.InstanceID {
		t.Fatalf("defaults connection snapshot = %#v", conns)
	}
	request(t, client.conn, proto.TypeConnectionRemove, session.SessionID, &proto.ConnectionRemove{ConnectionID: "link-1"})
	if got, want := rec.labelsForTypes(proto.TypeStreamClose),
		[]string{"client:stream.close", "agent:stream.close"}; !connectionRefsEqual(got, want...) {
		t.Fatalf("defaults close order = %#v, want %#v", got, want)
	}
}

func TestConnectionValidationAndConflicts(t *testing.T) {
	tc := startTestDaemon(t, daemon.Options{})
	clientEndpoint := &proto.UDPEndpoint{Host: "127.0.0.1", Port: 26002}
	pluginHostEndpoint := &proto.UDPEndpoint{Host: "127.0.0.1", Port: 25002}
	agent := newTestNode(t, tc, "agent", proto.RoleAgent, "agent-1", nil, gainCatalog("/plugins/gain.clap"), pluginHostEndpoint, testNodeHooks{})
	client := newTestNode(t, tc, "client", proto.RoleCtl, "ctl-1", clientEndpoint, nil, nil, testNodeHooks{})
	other := newTestNode(t, tc, "other", proto.RoleCtl, "client-2", &proto.UDPEndpoint{Host: "127.0.0.1", Port: 26003}, nil, nil, testNodeHooks{})
	session := createSession(t, client.conn, "validation")
	info := createTestInstance(t, client.conn, session.SessionID)

	base := func() *proto.ConnectionCreate {
		return &proto.ConnectionCreate{
			Source:          proto.EndpointRef{NodeID: client.id()},
			Destination:     proto.EndpointRef{InstanceID: info.InstanceID},
			Channels:        2,
			SampleRate:      48000,
			FramesPerPacket: 128,
		}
	}

	expectRequestError(t, agent.conn, proto.TypeConnectionCreate, session.SessionID, base(), proto.ErrorCodePermissionDenied)
	expectRequestError(t, other.conn, proto.TypeConnectionCreate, session.SessionID, base(), proto.ErrorCodePermissionDenied)
	expectRequestError(t, other.conn, proto.TypeConnectionRemove, session.SessionID, &proto.ConnectionRemove{ConnectionID: "conn-1"}, proto.ErrorCodePermissionDenied)
	expectRequestError(t, client.conn, proto.TypeConnectionCreate, "missing", base(), proto.ErrorCodeUnknownSession)
	expectRequestError(t, client.conn, proto.TypeConnectionRemove, session.SessionID, &proto.ConnectionRemove{ConnectionID: "missing"}, proto.ErrorCodeUnknownInstance)

	for name, mutate := range map[string]struct {
		mutate func(*proto.ConnectionCreate)
		code   proto.ErrorCode
	}{
		"sample rate":          {func(p *proto.ConnectionCreate) { p.SampleRate = 44100 }, proto.ErrorCodeSampleRateMismatch},
		"channels":             {func(p *proto.ConnectionCreate) { p.Channels = 1 }, proto.ErrorCodeInvalidMessage},
		"frames":               {func(p *proto.ConnectionCreate) { p.FramesPerPacket = 64 }, proto.ErrorCodeInvalidMessage},
		"source node":          {func(p *proto.ConnectionCreate) { p.Source = proto.EndpointRef{NodeID: "missing"} }, proto.ErrorCodeNodeUnavailable},
		"source other client":  {func(p *proto.ConnectionCreate) { p.Source = proto.EndpointRef{NodeID: other.id()} }, proto.ErrorCodePermissionDenied},
		"destination instance": {func(p *proto.ConnectionCreate) { p.Destination = proto.EndpointRef{InstanceID: "missing"} }, proto.ErrorCodeUnknownInstance},
		"instance node mismatch": {func(p *proto.ConnectionCreate) {
			p.Destination = proto.EndpointRef{InstanceID: info.InstanceID, NodeID: "wrong-node"}
		}, proto.ErrorCodeInvalidMessage},
		"same endpoint": {func(p *proto.ConnectionCreate) {
			p.Destination = proto.EndpointRef{NodeID: client.id()}
		}, proto.ErrorCodeInvalidMessage},
	} {
		t.Run(name, func(t *testing.T) {
			payload := base()
			mutate.mutate(payload)
			expectRequestError(t, client.conn, proto.TypeConnectionCreate, session.SessionID, payload, mutate.code)
		})
	}

	// A client without a UDP endpoint cannot participate in a connection.
	t.Run("missing client endpoint", func(t *testing.T) {
		tc2 := startTestDaemon(t, daemon.Options{})
		newTestNode(t, tc2, "agent", proto.RoleAgent, "agent-1", nil, gainCatalog("/plugins/gain.clap"), pluginHostEndpoint, testNodeHooks{})
		noUDP := newTestNode(t, tc2, "client", proto.RoleCtl, "client-no-udp", nil, nil, nil, testNodeHooks{})
		sess2 := createSession(t, noUDP.conn, "no-udp")
		inst2 := createTestInstance(t, noUDP.conn, sess2.SessionID)
		expectRequestError(t, noUDP.conn, proto.TypeConnectionCreate, sess2.SessionID, &proto.ConnectionCreate{
			Source:      proto.EndpointRef{NodeID: noUDP.id()},
			Destination: proto.EndpointRef{InstanceID: inst2.InstanceID},
		}, proto.ErrorCodeUDPUnreachable)
	})

	t.Run("missing instance endpoint", func(t *testing.T) {
		// An agent node endpoint must not mask a missing instance endpoint.
		tc2 := startTestDaemon(t, daemon.Options{})
		newTestNode(t, tc2, "agent", proto.RoleAgent, "agent-1", pluginHostEndpoint, gainCatalog("/plugins/gain.clap"), nil, testNodeHooks{})
		node := newTestNode(t, tc2, "client", proto.RoleCtl, "ctl-1", clientEndpoint, nil, nil, testNodeHooks{})
		sess2 := createSession(t, node.conn, "no-instance-udp")
		inst2 := createTestInstance(t, node.conn, sess2.SessionID)
		expectRequestError(t, node.conn, proto.TypeConnectionCreate, sess2.SessionID, &proto.ConnectionCreate{
			Source:      proto.EndpointRef{NodeID: node.id()},
			Destination: proto.EndpointRef{InstanceID: inst2.InstanceID},
		}, proto.ErrorCodeUDPUnreachable)
	})

	// Create one connection, then reject a second one in the same session.
	msg := request(t, client.conn, proto.TypeConnectionCreate, session.SessionID, base())
	if _, ok := msg.Result.(*proto.ConnectionInfo); !ok {
		t.Fatalf("initial connection.create result = %#v", msg.Result)
	}
	expectRequestError(t, client.conn, proto.TypeConnectionCreate, session.SessionID, base(), proto.ErrorCodeConnectionConflict)

	// Removing with another session owned by the same client is rejected.
	otherSession := createSession(t, client.conn, "other")
	expectRequestError(t, client.conn, proto.TypeConnectionRemove, otherSession.SessionID, &proto.ConnectionRemove{ConnectionID: "conn-1"}, proto.ErrorCodeUnknownInstance)

	// Stopped sessions reject removals.
	request(t, client.conn, proto.TypeConnectionRemove, session.SessionID, &proto.ConnectionRemove{ConnectionID: "conn-1"})
	request(t, client.conn, proto.TypeSessionClose, session.SessionID, &proto.SessionClose{})
	expectRequestError(t, client.conn, proto.TypeConnectionRemove, session.SessionID, &proto.ConnectionRemove{ConnectionID: "conn-1"}, proto.ErrorCodeUnknownSession)
	expectRequestError(t, client.conn, proto.TypeConnectionCreate, session.SessionID, base(), proto.ErrorCodeUnknownSession)
}

func TestConnectionCreateFailureAndRollback(t *testing.T) {
	clientEndpoint := &proto.UDPEndpoint{Host: "127.0.0.1", Port: 26100}
	pluginHostEndpoint := &proto.UDPEndpoint{Host: "127.0.0.1", Port: 25100}

	t.Run("open structured error", func(t *testing.T) {
		var calls atomic.Int32
		tc := startTestDaemon(t, daemon.Options{RequestTimeout: 500 * time.Millisecond, CleanupTimeout: time.Second})
		rec := &nodeCallRecorder{}
		agent := &testNode{
			label: "agent", role: proto.RoleAgent, recorder: rec,
			instanceID: "node-inst-1", endpoint: cloneTestEndpoint(pluginHostEndpoint),
			hooks: testNodeHooks{open: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
				if calls.Add(1) == 1 {
					return nil, &proto.Error{Code: proto.ErrorCodeConnectionConflict, Message: "busy"}, true
				}
				return nil, nil, false
			}},
		}
		agent.conn = dialTestConn(t, tc.url, transport.ClientOptions{Handler: agent.handle})
		agent.nodeID = registerNode(t, agent.conn, &proto.Hello{
			Role: proto.RoleAgent, Name: "agent-1", Capabilities: []string{"clap"}, Catalog: gainCatalog("/plugins/gain.clap"),
		}).NodeID
		client := &testNode{label: "client", role: proto.RoleCtl, recorder: rec}
		client.conn = dialTestConn(t, tc.url, transport.ClientOptions{Handler: client.handle})
		client.nodeID = registerNode(t, client.conn, &proto.Hello{Role: proto.RoleCtl, Name: "ctl-1", UDPEndpoint: clientEndpoint}).NodeID
		session := createSession(t, client.conn, "open-error")
		info := createTestInstance(t, client.conn, session.SessionID)
		payload := &proto.ConnectionCreate{
			Source:      proto.EndpointRef{NodeID: client.id()},
			Destination: proto.EndpointRef{InstanceID: info.InstanceID},
		}
		expectRequestError(t, client.conn, proto.TypeConnectionCreate, session.SessionID, payload, proto.ErrorCodeConnectionConflict)
		if got := rec.ofType(proto.TypeStreamClose); len(got) != 0 {
			t.Fatalf("stream.close after structured open error = %#v", got)
		}
		if len(tc.srv.Connections()) != 0 {
			t.Fatalf("connections after open error = %#v", tc.srv.Connections())
		}
		// A failed open does not consume the stream ID or leave state behind.
		msg := request(t, client.conn, proto.TypeConnectionCreate, session.SessionID, payload)
		created, ok := msg.Result.(*proto.ConnectionInfo)
		if !ok || created == nil || created.StreamID != 1 || created.ConnectionID != "conn-1" {
			t.Fatalf("retry connection.create = %#v", msg.Result)
		}
	})

	t.Run("open timeout rolls back", func(t *testing.T) {
		release := make(chan struct{})
		var calls atomic.Int32
		tc := startTestDaemon(t, daemon.Options{RequestTimeout: 80 * time.Millisecond, CleanupTimeout: time.Second})
		rec := &nodeCallRecorder{}
		agent := &testNode{
			label: "agent", role: proto.RoleAgent, recorder: rec,
			instanceID: "node-inst-1", endpoint: cloneTestEndpoint(pluginHostEndpoint),
			hooks: testNodeHooks{open: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
				if calls.Add(1) == 1 {
					<-release
					return nil, &proto.Error{Code: proto.ErrorCodeTimeout, Message: "late"}, true
				}
				return nil, nil, false
			}},
		}
		agent.conn = dialTestConn(t, tc.url, transport.ClientOptions{Handler: agent.handle})
		agent.nodeID = registerNode(t, agent.conn, &proto.Hello{
			Role: proto.RoleAgent, Name: "agent-1", Capabilities: []string{"clap"}, Catalog: gainCatalog("/plugins/gain.clap"),
		}).NodeID
		client := &testNode{label: "client", role: proto.RoleCtl, recorder: rec}
		client.conn = dialTestConn(t, tc.url, transport.ClientOptions{Handler: client.handle})
		client.nodeID = registerNode(t, client.conn, &proto.Hello{Role: proto.RoleCtl, Name: "ctl-1", UDPEndpoint: clientEndpoint}).NodeID
		session := createSession(t, client.conn, "open-timeout")
		info := createTestInstance(t, client.conn, session.SessionID)
		payload := &proto.ConnectionCreate{
			Source:      proto.EndpointRef{NodeID: client.id()},
			Destination: proto.EndpointRef{InstanceID: info.InstanceID},
		}
		start := time.Now()
		expectRequestError(t, client.conn, proto.TypeConnectionCreate, session.SessionID, payload, proto.ErrorCodeTimeout)
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("open timeout took %v", elapsed)
		}
		closes := rec.ofType(proto.TypeStreamClose)
		if len(closes) != 1 || closes[0].label != "agent" || closes[0].close == nil ||
			closes[0].close.StreamID != 1 || closes[0].close.Reason == "" {
			t.Fatalf("rollback stream.close = %#v", closes)
		}
		if got := rec.ofType(proto.TypeStreamStart); len(got) != 0 {
			t.Fatalf("stream.start after open timeout = %#v", got)
		}
		if len(tc.srv.Connections()) != 0 {
			t.Fatalf("connections after open timeout = %#v", tc.srv.Connections())
		}
		sess, _ := tc.srv.Session(session.SessionID)
		if len(sess.Connections) != 0 {
			t.Fatalf("session connections after open timeout = %#v", sess.Connections)
		}
		close(release)
		msg := request(t, client.conn, proto.TypeConnectionCreate, session.SessionID, payload)
		created, ok := msg.Result.(*proto.ConnectionInfo)
		if !ok || created == nil || created.StreamID != 1 || created.ConnectionID != "conn-1" {
			t.Fatalf("retry after timeout = %#v", msg.Result)
		}
	})

	t.Run("open invalid result rolls back", func(t *testing.T) {
		tc := startTestDaemon(t, daemon.Options{RequestTimeout: 500 * time.Millisecond, CleanupTimeout: time.Second})
		rec := &nodeCallRecorder{}
		agent := &testNode{
			label: "agent", role: proto.RoleAgent, recorder: rec,
			instanceID: "node-inst-1", endpoint: cloneTestEndpoint(pluginHostEndpoint),
			hooks: testNodeHooks{open: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
				return &proto.StreamOpenResult{StreamID: 99, State: proto.StreamCreated}, nil, true
			}},
		}
		agent.conn = dialTestConn(t, tc.url, transport.ClientOptions{Handler: agent.handle})
		agent.nodeID = registerNode(t, agent.conn, &proto.Hello{
			Role: proto.RoleAgent, Name: "agent-1", Capabilities: []string{"clap"}, Catalog: gainCatalog("/plugins/gain.clap"),
		}).NodeID
		client := &testNode{label: "client", role: proto.RoleCtl, recorder: rec}
		client.conn = dialTestConn(t, tc.url, transport.ClientOptions{Handler: client.handle})
		client.nodeID = registerNode(t, client.conn, &proto.Hello{Role: proto.RoleCtl, Name: "ctl-1", UDPEndpoint: clientEndpoint}).NodeID
		session := createSession(t, client.conn, "open-invalid")
		info := createTestInstance(t, client.conn, session.SessionID)
		expectRequestError(t, client.conn, proto.TypeConnectionCreate, session.SessionID, &proto.ConnectionCreate{
			Source:      proto.EndpointRef{NodeID: client.id()},
			Destination: proto.EndpointRef{InstanceID: info.InstanceID},
		}, proto.ErrorCodeInvalidMessage)
		closes := rec.ofType(proto.TypeStreamClose)
		if len(closes) != 1 || closes[0].close == nil || closes[0].close.StreamID != 1 {
			t.Fatalf("rollback after invalid open = %#v", closes)
		}
		if len(tc.srv.Connections()) != 0 {
			t.Fatalf("connections after invalid open = %#v", tc.srv.Connections())
		}
	})

	t.Run("start structured error rolls back open", func(t *testing.T) {
		tc := startTestDaemon(t, daemon.Options{RequestTimeout: 500 * time.Millisecond, CleanupTimeout: time.Second})
		rec := &nodeCallRecorder{}
		agent := &testNode{
			label: "agent", role: proto.RoleAgent, recorder: rec,
			instanceID: "node-inst-1", endpoint: cloneTestEndpoint(pluginHostEndpoint),
		}
		agent.conn = dialTestConn(t, tc.url, transport.ClientOptions{Handler: agent.handle})
		agent.nodeID = registerNode(t, agent.conn, &proto.Hello{
			Role: proto.RoleAgent, Name: "agent-1", Capabilities: []string{"clap"}, Catalog: gainCatalog("/plugins/gain.clap"),
		}).NodeID
		client := &testNode{
			label: "client", role: proto.RoleCtl, recorder: rec,
			hooks: testNodeHooks{start: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
				return nil, &proto.Error{Code: proto.ErrorCodeInvalidMessage, Message: "cannot start"}, true
			}},
		}
		client.conn = dialTestConn(t, tc.url, transport.ClientOptions{Handler: client.handle})
		client.nodeID = registerNode(t, client.conn, &proto.Hello{Role: proto.RoleCtl, Name: "ctl-1", UDPEndpoint: clientEndpoint}).NodeID
		session := createSession(t, client.conn, "start-error")
		info := createTestInstance(t, client.conn, session.SessionID)
		expectRequestError(t, client.conn, proto.TypeConnectionCreate, session.SessionID, &proto.ConnectionCreate{
			Source:      proto.EndpointRef{NodeID: client.id()},
			Destination: proto.EndpointRef{InstanceID: info.InstanceID},
		}, proto.ErrorCodeInvalidMessage)
		if got, want := rec.labelsForTypes(proto.TypeStreamOpen, proto.TypeStreamStart, proto.TypeStreamClose),
			[]string{"agent:stream.open", "agent:stream.start", "client:stream.start", "agent:stream.close"}; !connectionRefsEqual(got, want...) {
			t.Fatalf("start error call order = %#v, want %#v", got, want)
		}
		if len(tc.srv.Connections()) != 0 {
			t.Fatalf("connections after start error = %#v", tc.srv.Connections())
		}
		sess, _ := tc.srv.Session(session.SessionID)
		if sess.State != proto.SessionConfiguring || len(sess.Connections) != 0 {
			t.Fatalf("session after start error = %#v", sess)
		}
	})

	t.Run("receiver start structured error rolls back receiver", func(t *testing.T) {
		tc := startTestDaemon(t, daemon.Options{RequestTimeout: 500 * time.Millisecond, CleanupTimeout: time.Second})
		rec := &nodeCallRecorder{}
		newTestNodeWithRecorder(t, tc, rec, "agent", proto.RoleAgent, "agent-1", nil, gainCatalog("/plugins/gain.clap"), pluginHostEndpoint, testNodeHooks{
			start: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
				return nil, &proto.Error{Code: proto.ErrorCodeInvalidMessage, Message: "cannot start receiver"}, true
			},
		})
		client := newTestNodeWithRecorder(t, tc, rec, "client", proto.RoleCtl, "ctl-1", clientEndpoint, nil, nil, testNodeHooks{})
		session := createSession(t, client.conn, "receiver-start-error")
		info := createTestInstance(t, client.conn, session.SessionID)
		expectRequestError(t, client.conn, proto.TypeConnectionCreate, session.SessionID, &proto.ConnectionCreate{
			Source:      proto.EndpointRef{NodeID: client.id()},
			Destination: proto.EndpointRef{InstanceID: info.InstanceID},
		}, proto.ErrorCodeInvalidMessage)
		if got, want := rec.labelsForTypes(proto.TypeStreamOpen, proto.TypeStreamStart, proto.TypeStreamClose),
			[]string{"agent:stream.open", "agent:stream.start", "agent:stream.close"}; !connectionRefsEqual(got, want...) {
			t.Fatalf("receiver start error calls = %#v, want %#v", got, want)
		}
		if len(tc.srv.Connections()) != 0 {
			t.Fatalf("connections after receiver start error = %#v", tc.srv.Connections())
		}
		sess, _ := tc.srv.Session(session.SessionID)
		if sess.State != proto.SessionConfiguring || len(sess.Connections) != 0 {
			t.Fatalf("session after receiver start error = %#v", sess)
		}
	})

	t.Run("receiver start invalid result rolls back receiver", func(t *testing.T) {
		tc := startTestDaemon(t, daemon.Options{RequestTimeout: 500 * time.Millisecond, CleanupTimeout: time.Second})
		rec := &nodeCallRecorder{}
		newTestNodeWithRecorder(t, tc, rec, "agent", proto.RoleAgent, "agent-1", nil, gainCatalog("/plugins/gain.clap"), pluginHostEndpoint, testNodeHooks{
			start: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
				return &proto.StreamStartResult{StreamID: 1, State: proto.StreamStopped}, nil, true
			},
		})
		client := newTestNodeWithRecorder(t, tc, rec, "client", proto.RoleCtl, "ctl-1", clientEndpoint, nil, nil, testNodeHooks{})
		session := createSession(t, client.conn, "receiver-start-invalid")
		info := createTestInstance(t, client.conn, session.SessionID)
		expectRequestError(t, client.conn, proto.TypeConnectionCreate, session.SessionID, &proto.ConnectionCreate{
			Source:      proto.EndpointRef{NodeID: client.id()},
			Destination: proto.EndpointRef{InstanceID: info.InstanceID},
		}, proto.ErrorCodeInvalidMessage)
		if got, want := rec.labelsForTypes(proto.TypeStreamOpen, proto.TypeStreamStart, proto.TypeStreamClose),
			[]string{"agent:stream.open", "agent:stream.start", "agent:stream.close"}; !connectionRefsEqual(got, want...) {
			t.Fatalf("receiver start invalid calls = %#v, want %#v", got, want)
		}
		if len(tc.srv.Connections()) != 0 {
			t.Fatalf("connections after receiver start invalid = %#v", tc.srv.Connections())
		}
	})

	t.Run("start timeout rolls back both sides", func(t *testing.T) {
		release := make(chan struct{})
		var startCalls atomic.Int32
		tc := startTestDaemon(t, daemon.Options{RequestTimeout: 80 * time.Millisecond, CleanupTimeout: time.Second})
		rec := &nodeCallRecorder{}
		agent := &testNode{
			label: "agent", role: proto.RoleAgent, recorder: rec,
			instanceID: "node-inst-1", endpoint: cloneTestEndpoint(pluginHostEndpoint),
		}
		agent.conn = dialTestConn(t, tc.url, transport.ClientOptions{Handler: agent.handle})
		agent.nodeID = registerNode(t, agent.conn, &proto.Hello{
			Role: proto.RoleAgent, Name: "agent-1", Capabilities: []string{"clap"}, Catalog: gainCatalog("/plugins/gain.clap"),
		}).NodeID
		client := &testNode{
			label: "client", role: proto.RoleCtl, recorder: rec,
			hooks: testNodeHooks{start: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
				if startCalls.Add(1) == 1 {
					<-release
					return nil, &proto.Error{Code: proto.ErrorCodeTimeout, Message: "late"}, true
				}
				return nil, nil, false
			}},
		}
		client.conn = dialTestConn(t, tc.url, transport.ClientOptions{Handler: client.handle})
		client.nodeID = registerNode(t, client.conn, &proto.Hello{Role: proto.RoleCtl, Name: "ctl-1", UDPEndpoint: clientEndpoint}).NodeID
		session := createSession(t, client.conn, "start-timeout")
		info := createTestInstance(t, client.conn, session.SessionID)
		payload := &proto.ConnectionCreate{
			Source:      proto.EndpointRef{NodeID: client.id()},
			Destination: proto.EndpointRef{InstanceID: info.InstanceID},
		}
		expectRequestError(t, client.conn, proto.TypeConnectionCreate, session.SessionID, payload, proto.ErrorCodeTimeout)
		closes := rec.ofType(proto.TypeStreamClose)
		if len(closes) != 2 || closes[0].label != "agent" || closes[1].label != "client" ||
			closes[0].close.StreamID != 1 || closes[1].close.StreamID != 1 {
			t.Fatalf("start timeout rollback closes = %#v", closes)
		}
		if len(tc.srv.Connections()) != 0 {
			t.Fatalf("connections after start timeout = %#v", tc.srv.Connections())
		}
		close(release)
	})

	t.Run("start invalid result rolls back both sides", func(t *testing.T) {
		tc := startTestDaemon(t, daemon.Options{RequestTimeout: 500 * time.Millisecond, CleanupTimeout: time.Second})
		rec := &nodeCallRecorder{}
		agent := &testNode{
			label: "agent", role: proto.RoleAgent, recorder: rec,
			instanceID: "node-inst-1", endpoint: cloneTestEndpoint(pluginHostEndpoint),
		}
		agent.conn = dialTestConn(t, tc.url, transport.ClientOptions{Handler: agent.handle})
		agent.nodeID = registerNode(t, agent.conn, &proto.Hello{
			Role: proto.RoleAgent, Name: "agent-1", Capabilities: []string{"clap"}, Catalog: gainCatalog("/plugins/gain.clap"),
		}).NodeID
		client := &testNode{
			label: "client", role: proto.RoleCtl, recorder: rec,
			hooks: testNodeHooks{start: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
				return &proto.StreamStartResult{StreamID: 77, State: proto.StreamStarted}, nil, true
			}},
		}
		client.conn = dialTestConn(t, tc.url, transport.ClientOptions{Handler: client.handle})
		client.nodeID = registerNode(t, client.conn, &proto.Hello{Role: proto.RoleCtl, Name: "ctl-1", UDPEndpoint: clientEndpoint}).NodeID
		session := createSession(t, client.conn, "start-invalid")
		info := createTestInstance(t, client.conn, session.SessionID)
		expectRequestError(t, client.conn, proto.TypeConnectionCreate, session.SessionID, &proto.ConnectionCreate{
			Source:      proto.EndpointRef{NodeID: client.id()},
			Destination: proto.EndpointRef{InstanceID: info.InstanceID},
		}, proto.ErrorCodeInvalidMessage)
		closes := rec.ofType(proto.TypeStreamClose)
		if len(closes) != 2 || closes[0].label != "agent" || closes[1].label != "client" {
			t.Fatalf("start invalid rollback closes = %#v", closes)
		}
		if len(tc.srv.Connections()) != 0 {
			t.Fatalf("connections after start invalid result = %#v", tc.srv.Connections())
		}
	})
}

func TestConnectionInvalidStateResultsAndCloseSemantics(t *testing.T) {
	clientEndpoint := &proto.UDPEndpoint{Host: "127.0.0.1", Port: 26300}
	pluginHostEndpoint := &proto.UDPEndpoint{Host: "127.0.0.1", Port: 25300}

	newNodes := func(t *testing.T, opts daemon.Options, agentHooks, clientHooks testNodeHooks) (*testDaemon, *testNode, *testNode, *nodeCallRecorder, *proto.SessionCreated, *proto.InstanceInfo) {
		t.Helper()
		tc := startTestDaemon(t, opts)
		rec := &nodeCallRecorder{}
		agent := newTestNodeWithRecorder(t, tc, rec, "agent", proto.RoleAgent, "agent-1", nil, gainCatalog("/plugins/gain.clap"), pluginHostEndpoint, agentHooks)
		client := newTestNodeWithRecorder(t, tc, rec, "client", proto.RoleCtl, "ctl-1", clientEndpoint, nil, nil, clientHooks)
		session := createSession(t, client.conn, "stream")
		info := createTestInstance(t, client.conn, session.SessionID)
		return tc, agent, client, rec, session, info
	}
	connect := func(t *testing.T, client *testNode, sessionID string, info *proto.InstanceInfo) {
		t.Helper()
		request(t, client.conn, proto.TypeConnectionCreate, sessionID, &proto.ConnectionCreate{
			Source:      proto.EndpointRef{NodeID: client.id()},
			Destination: proto.EndpointRef{InstanceID: info.InstanceID},
		})
	}

	t.Run("open invalid state", func(t *testing.T) {
		tc, _, client, rec, session, info := newNodes(t, daemon.Options{RequestTimeout: 500 * time.Millisecond, CleanupTimeout: time.Second}, testNodeHooks{
			open: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
				return &proto.StreamOpenResult{StreamID: 1, State: proto.StreamStarted}, nil, true
			},
		}, testNodeHooks{})
		expectRequestError(t, client.conn, proto.TypeConnectionCreate, session.SessionID, &proto.ConnectionCreate{
			Source:      proto.EndpointRef{NodeID: client.id()},
			Destination: proto.EndpointRef{InstanceID: info.InstanceID},
		}, proto.ErrorCodeInvalidMessage)
		if got, want := rec.labelsForTypes(proto.TypeStreamOpen, proto.TypeStreamClose),
			[]string{"agent:stream.open", "agent:stream.close"}; !connectionRefsEqual(got, want...) {
			t.Fatalf("open invalid state calls = %#v, want %#v", got, want)
		}
		if len(tc.srv.Connections()) != 0 {
			t.Fatalf("connections after invalid open state = %#v", tc.srv.Connections())
		}
	})

	t.Run("start invalid state", func(t *testing.T) {
		tc, _, client, rec, session, info := newNodes(t, daemon.Options{RequestTimeout: 500 * time.Millisecond, CleanupTimeout: time.Second}, testNodeHooks{}, testNodeHooks{
			start: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
				return &proto.StreamStartResult{StreamID: 1, State: proto.StreamStopped}, nil, true
			},
		})
		expectRequestError(t, client.conn, proto.TypeConnectionCreate, session.SessionID, &proto.ConnectionCreate{
			Source:      proto.EndpointRef{NodeID: client.id()},
			Destination: proto.EndpointRef{InstanceID: info.InstanceID},
		}, proto.ErrorCodeInvalidMessage)
		if got, want := rec.labelsForTypes(proto.TypeStreamOpen, proto.TypeStreamStart, proto.TypeStreamClose),
			[]string{"agent:stream.open", "agent:stream.start", "client:stream.start", "agent:stream.close", "client:stream.close"}; !connectionRefsEqual(got, want...) {
			t.Fatalf("start invalid state calls = %#v, want %#v", got, want)
		}
		if len(tc.srv.Connections()) != 0 {
			t.Fatalf("connections after invalid start state = %#v", tc.srv.Connections())
		}
	})

	t.Run("close failure retries remaining side only", func(t *testing.T) {
		var closeCalls atomic.Int32
		tc, _, client, rec, session, info := newNodes(t, daemon.Options{RequestTimeout: 500 * time.Millisecond, CleanupTimeout: time.Second}, testNodeHooks{
			close: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
				if closeCalls.Add(1) == 1 {
					return nil, &proto.Error{Code: proto.ErrorCodeTimeout, Message: "close timeout"}, true
				}
				return nil, nil, false
			},
		}, testNodeHooks{})
		connect(t, client, session.SessionID, info)
		expectRequestError(t, client.conn, proto.TypeConnectionRemove, session.SessionID, &proto.ConnectionRemove{ConnectionID: "conn-1"}, proto.ErrorCodeTimeout)
		conn, ok := tc.srv.Connection("conn-1")
		if !ok || conn.State != proto.StreamFailed || conn.Error == nil || conn.Error.Code != proto.ErrorCodeTimeout {
			t.Fatalf("connection after partial close failure = %#v, %v", conn, ok)
		}
		// Source (client) closed before destination (agent) failed.
		closes := rec.ofType(proto.TypeStreamClose)
		if len(closes) != 2 || closes[0].label != "client" || closes[1].label != "agent" {
			t.Fatalf("first close attempt = %#v", closes)
		}
		msg := request(t, client.conn, proto.TypeConnectionRemove, session.SessionID, &proto.ConnectionRemove{ConnectionID: "conn-1"})
		if removed, ok := msg.Result.(*proto.ConnectionRemoved); !ok || removed.ConnectionID != "conn-1" {
			t.Fatalf("connection.remove retry = %#v", msg.Result)
		}
		closes = rec.ofType(proto.TypeStreamClose)
		if len(closes) != 3 || closes[2].label != "agent" {
			t.Fatalf("close calls after retry = %#v", closes)
		}
		if len(tc.srv.Connections()) != 0 {
			t.Fatalf("connections after retry = %#v", tc.srv.Connections())
		}
	})

	t.Run("close unknown instance treated as closed", func(t *testing.T) {
		tc, _, client, rec, session, info := newNodes(t, daemon.Options{RequestTimeout: 500 * time.Millisecond, CleanupTimeout: time.Second}, testNodeHooks{
			close: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
				return nil, &proto.Error{Code: proto.ErrorCodeUnknownInstance, Message: "already gone"}, true
			},
		}, testNodeHooks{})
		connect(t, client, session.SessionID, info)
		msg := request(t, client.conn, proto.TypeConnectionRemove, session.SessionID, &proto.ConnectionRemove{ConnectionID: "conn-1"})
		if removed, ok := msg.Result.(*proto.ConnectionRemoved); !ok || removed.ConnectionID != "conn-1" {
			t.Fatalf("connection.remove unknown_instance close = %#v", msg.Result)
		}
		if got, want := rec.labelsForTypes(proto.TypeStreamClose),
			[]string{"client:stream.close", "agent:stream.close"}; !connectionRefsEqual(got, want...) {
			t.Fatalf("unknown_instance close calls = %#v, want %#v", got, want)
		}
		if len(tc.srv.Connections()) != 0 {
			t.Fatalf("connections after unknown_instance close = %#v", tc.srv.Connections())
		}
	})

	t.Run("close invalid result fails and retries", func(t *testing.T) {
		var closeCalls atomic.Int32
		tc, _, client, rec, session, info := newNodes(t, daemon.Options{RequestTimeout: 500 * time.Millisecond, CleanupTimeout: time.Second}, testNodeHooks{
			close: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
				if closeCalls.Add(1) == 1 {
					return &proto.StreamCloseResult{StreamID: 99, State: proto.StreamStopped}, nil, true
				}
				return nil, nil, false
			},
		}, testNodeHooks{})
		connect(t, client, session.SessionID, info)
		expectRequestError(t, client.conn, proto.TypeConnectionRemove, session.SessionID, &proto.ConnectionRemove{ConnectionID: "conn-1"}, proto.ErrorCodeInvalidMessage)
		conn, ok := tc.srv.Connection("conn-1")
		if !ok || conn.State != proto.StreamFailed || conn.Error == nil || conn.Error.Code != proto.ErrorCodeInvalidMessage {
			t.Fatalf("connection after invalid close result = %#v, %v", conn, ok)
		}
		msg := request(t, client.conn, proto.TypeConnectionRemove, session.SessionID, &proto.ConnectionRemove{ConnectionID: "conn-1"})
		if removed, ok := msg.Result.(*proto.ConnectionRemoved); !ok || removed.ConnectionID != "conn-1" {
			t.Fatalf("connection.remove retry after invalid close = %#v", msg.Result)
		}
		closes := rec.ofType(proto.TypeStreamClose)
		if len(closes) != 3 || closes[0].label != "client" || closes[1].label != "agent" || closes[2].label != "agent" {
			t.Fatalf("close calls after invalid result retry = %#v", closes)
		}
		if len(tc.srv.Connections()) != 0 {
			t.Fatalf("connections after invalid close retry = %#v", tc.srv.Connections())
		}
	})
}

func TestConnectionCleanupOnSessionCloseAndDisconnect(t *testing.T) {
	clientEndpoint := &proto.UDPEndpoint{Host: "127.0.0.1", Port: 26200}
	pluginHostEndpoint := &proto.UDPEndpoint{Host: "127.0.0.1", Port: 25200}

	newPair := func(t *testing.T, opts daemon.Options) (*testDaemon, *testNode, *testNode, *proto.SessionCreated, *proto.InstanceInfo, *nodeCallRecorder) {
		t.Helper()
		tc := startTestDaemon(t, opts)
		rec := &nodeCallRecorder{}
		agent := &testNode{
			label: "agent", role: proto.RoleAgent, recorder: rec,
			instanceID: "node-inst-1", endpoint: cloneTestEndpoint(pluginHostEndpoint),
		}
		agent.conn = dialTestConn(t, tc.url, transport.ClientOptions{Handler: agent.handle})
		agent.nodeID = registerNode(t, agent.conn, &proto.Hello{
			Role: proto.RoleAgent, Name: "agent-1", Capabilities: []string{"clap"}, Catalog: gainCatalog("/plugins/gain.clap"),
		}).NodeID
		client := &testNode{label: "client", role: proto.RoleCtl, recorder: rec}
		client.conn = dialTestConn(t, tc.url, transport.ClientOptions{Handler: client.handle})
		client.nodeID = registerNode(t, client.conn, &proto.Hello{Role: proto.RoleCtl, Name: "ctl-1", UDPEndpoint: clientEndpoint}).NodeID
		session := createSession(t, client.conn, "cleanup")
		info := createTestInstance(t, client.conn, session.SessionID)
		msg := request(t, client.conn, proto.TypeConnectionCreate, session.SessionID, &proto.ConnectionCreate{
			Source:      proto.EndpointRef{NodeID: client.id()},
			Destination: proto.EndpointRef{InstanceID: info.InstanceID},
		})
		if _, ok := msg.Result.(*proto.ConnectionInfo); !ok {
			t.Fatalf("connection.create result = %#v", msg.Result)
		}
		return tc, client, agent, session, info, rec
	}

	t.Run("session close", func(t *testing.T) {
		tc, client, _, session, _, rec := newPair(t, daemon.Options{})
		msg := request(t, client.conn, proto.TypeSessionClose, session.SessionID, &proto.SessionClose{Reason: "done"})
		if closed, ok := msg.Result.(*proto.SessionClosed); !ok || closed.State != proto.SessionStopped {
			t.Fatalf("session.close result = %#v", msg.Result)
		}
		if got, want := rec.labelsForTypes(proto.TypeStreamClose, proto.TypeSessionClose),
			[]string{"client:stream.close", "agent:stream.close", "agent:session.close"}; !connectionRefsEqual(got, want...) {
			t.Fatalf("session cleanup order = %#v, want %#v", got, want)
		}
		if len(tc.srv.Connections()) != 0 {
			t.Fatalf("connections after session close = %#v", tc.srv.Connections())
		}
		sess, _ := tc.srv.Session(session.SessionID)
		if sess.State != proto.SessionStopped || len(sess.Instances) != 1 ||
			sess.Instances[0].State != proto.InstanceStopped || len(sess.Connections) != 0 {
			t.Fatalf("session after close = %#v", sess)
		}
	})

	t.Run("client disconnect", func(t *testing.T) {
		tc, client, _, session, _, rec := newPair(t, daemon.Options{RequestTimeout: time.Second, CleanupTimeout: time.Second})
		if err := client.conn.Close(); err != nil {
			t.Fatalf("close client connection: %v", err)
		}
		waitUntil(t, "session cleanup after client disconnect", func() bool {
			sess, ok := tc.srv.Session(session.SessionID)
			return ok && sess.State == proto.SessionStopped && len(sess.Connections) == 0
		})
		waitUntil(t, "agent cleanup calls after client disconnect", func() bool {
			return len(rec.ofType(proto.TypeStreamClose)) == 1 && len(rec.ofType(proto.TypeSessionClose)) == 1
		})
		closes := rec.ofType(proto.TypeStreamClose)
		if closes[0].label != "agent" || closes[0].close.StreamID != 1 {
			t.Fatalf("agent stream.close on client disconnect = %#v", closes)
		}
		if len(tc.srv.Connections()) != 0 {
			t.Fatalf("connections after client disconnect = %#v", tc.srv.Connections())
		}
	})

	t.Run("agent disconnect", func(t *testing.T) {
		tc, client, agent, session, _, rec := newPair(t, daemon.Options{RequestTimeout: time.Second, CleanupTimeout: time.Second})
		if err := agent.conn.Close(); err != nil {
			t.Fatalf("close agent connection: %v", err)
		}
		// The client receives a failed stream event and an instance-lost event.
		var gotTypes []proto.MessageType
		deadline := time.After(3 * time.Second)
		for len(gotTypes) < 2 {
			select {
			case msg, ok := <-client.conn.Events():
				if !ok {
					t.Fatal("client events channel closed")
				}
				gotTypes = append(gotTypes, msg.Type)
			case <-deadline:
				t.Fatalf("timed out waiting for agent disconnect events, got %v", gotTypes)
			}
		}
		if len(gotTypes) != 2 || gotTypes[0] != proto.TypeEventStreamState || gotTypes[1] != proto.TypeEventInstanceLost {
			t.Fatalf("agent disconnect events = %v", gotTypes)
		}
		waitUntil(t, "connection failed after agent disconnect", func() bool {
			conn, ok := tc.srv.Connection("conn-1")
			return ok && conn.State == proto.StreamFailed && conn.Error != nil &&
				conn.Error.Code == proto.ErrorCodeNodeUnavailable
		})
		sess, _ := tc.srv.Session(session.SessionID)
		if sess.State != proto.SessionFailed || sess.Instances[0].State != proto.InstanceFailed {
			t.Fatalf("session after agent disconnect = %#v", sess)
		}
		waitUntil(t, "client stream.close after agent disconnect", func() bool {
			for _, call := range rec.ofType(proto.TypeStreamClose) {
				if call.label == "client" {
					return true
				}
			}
			return false
		})
		msg := request(t, client.conn, proto.TypeSessionClose, session.SessionID, &proto.SessionClose{})
		if closed, ok := msg.Result.(*proto.SessionClosed); !ok || closed.State != proto.SessionStopped {
			t.Fatalf("session.close after agent disconnect = %#v", msg.Result)
		}
		if len(tc.srv.Connections()) != 0 {
			t.Fatalf("connections after cleanup = %#v", tc.srv.Connections())
		}
		sess, _ = tc.srv.Session(session.SessionID)
		if sess.State != proto.SessionStopped || sess.Instances[0].State != proto.InstanceStopped {
			t.Fatalf("session after cleanup = %#v", sess)
		}
	})

	t.Run("instance destroy closes connection first", func(t *testing.T) {
		tc, client, _, session, info, rec := newPair(t, daemon.Options{})
		msg := request(t, client.conn, proto.TypeInstanceDestroy, session.SessionID, &proto.InstanceDestroy{InstanceID: info.InstanceID})
		if destroyed, ok := msg.Result.(*proto.InstanceDestroyed); !ok || destroyed.State != proto.InstanceStopped {
			t.Fatalf("instance.destroy result = %#v", msg.Result)
		}
		if got, want := rec.labelsForTypes(proto.TypeStreamClose, proto.TypeInstanceDestroy),
			[]string{"client:stream.close", "agent:stream.close", "agent:instance.destroy"}; !connectionRefsEqual(got, want...) {
			t.Fatalf("instance destroy cleanup order = %#v, want %#v", got, want)
		}
		if len(tc.srv.Connections()) != 0 {
			t.Fatalf("connections after instance destroy = %#v", tc.srv.Connections())
		}
	})

	t.Run("event stream failed", func(t *testing.T) {
		tc, client, agent, session, _, rec := newPair(t, daemon.Options{RequestTimeout: time.Second})
		if err := agent.conn.SendEvent(context.Background(), proto.TypeEventStreamState, session.SessionID, &proto.EventStreamState{
			StreamID: 1,
			State:    proto.StreamFailed,
			Error:    &proto.Error{Code: proto.ErrorCodeNodeUnavailable, Message: "stream broke"},
		}); err != nil {
			t.Fatalf("send stream failed event: %v", err)
		}
		select {
		case msg, ok := <-client.conn.Events():
			if !ok {
				t.Fatal("client events channel closed")
			}
			event, ok := msg.Payload.(*proto.EventStreamState)
			if !ok || event == nil || event.StreamID != 1 || event.State != proto.StreamFailed {
				t.Fatalf("forwarded failed stream event = %#v", msg.Payload)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for failed stream event")
		}
		waitUntil(t, "connection failed event state", func() bool {
			conn, ok := tc.srv.Connection("conn-1")
			return ok && conn.State == proto.StreamFailed && conn.Error != nil && conn.Error.Message == "stream broke"
		})
		sess, _ := tc.srv.Session(session.SessionID)
		if sess.State != proto.SessionFailed {
			t.Fatalf("session after stream failed event = %#v", sess)
		}
		msg := request(t, client.conn, proto.TypeConnectionRemove, session.SessionID, &proto.ConnectionRemove{ConnectionID: "conn-1"})
		if removed, ok := msg.Result.(*proto.ConnectionRemoved); !ok || removed.ConnectionID != "conn-1" {
			t.Fatalf("connection.remove after failed event = %#v", msg.Result)
		}
		if len(tc.srv.Connections()) != 0 {
			t.Fatalf("connections after failed remove = %#v", tc.srv.Connections())
		}
		if got, want := rec.labelsForTypes(proto.TypeStreamClose),
			[]string{"client:stream.close", "agent:stream.close"}; !connectionRefsEqual(got, want...) {
			t.Fatalf("stream.close calls after failed remove = %#v, want %#v", got, want)
		}
	})

	t.Run("event stream stopped", func(t *testing.T) {
		tc, client, agent, session, _, _ := newPair(t, daemon.Options{RequestTimeout: time.Second})
		if err := agent.conn.SendEvent(context.Background(), proto.TypeEventStreamState, session.SessionID, &proto.EventStreamState{
			StreamID: 1,
			State:    proto.StreamStopped,
		}); err != nil {
			t.Fatalf("send stream stopped event: %v", err)
		}
		select {
		case <-client.conn.Events():
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for stopped stream event")
		}
		waitUntil(t, "connection stopped event state", func() bool {
			conn, ok := tc.srv.Connection("conn-1")
			return ok && conn.State == proto.StreamStopped
		})
		msg := request(t, client.conn, proto.TypeConnectionRemove, session.SessionID, &proto.ConnectionRemove{ConnectionID: "conn-1"})
		if removed, ok := msg.Result.(*proto.ConnectionRemoved); !ok || removed.ConnectionID != "conn-1" {
			t.Fatalf("connection.remove after stopped event = %#v", msg.Result)
		}
		if len(tc.srv.Connections()) != 0 {
			t.Fatalf("connections after stopped remove = %#v", tc.srv.Connections())
		}
	})
}

func TestConnectionCleanupFailuresRetry(t *testing.T) {
	clientEndpoint := &proto.UDPEndpoint{Host: "127.0.0.1", Port: 26400}
	pluginHostEndpoint := &proto.UDPEndpoint{Host: "127.0.0.1", Port: 25400}

	newPair := func(t *testing.T, clientHooks testNodeHooks) (*testDaemon, *testNode, *testNode, *nodeCallRecorder, *proto.SessionCreated, *proto.InstanceInfo) {
		t.Helper()
		tc := startTestDaemon(t, daemon.Options{RequestTimeout: 300 * time.Millisecond, CleanupTimeout: time.Second})
		rec := &nodeCallRecorder{}
		agent := newTestNodeWithRecorder(t, tc, rec, "agent", proto.RoleAgent, "agent-1", nil, gainCatalog("/plugins/gain.clap"), pluginHostEndpoint, testNodeHooks{})
		client := newTestNodeWithRecorder(t, tc, rec, "client", proto.RoleCtl, "ctl-1", clientEndpoint, nil, nil, clientHooks)
		session := createSession(t, client.conn, "cleanup-retry")
		info := createTestInstance(t, client.conn, session.SessionID)
		msg := request(t, client.conn, proto.TypeConnectionCreate, session.SessionID, &proto.ConnectionCreate{
			Source:      proto.EndpointRef{NodeID: client.id()},
			Destination: proto.EndpointRef{InstanceID: info.InstanceID},
		})
		if _, ok := msg.Result.(*proto.ConnectionInfo); !ok {
			t.Fatalf("connection.create result = %#v", msg.Result)
		}
		return tc, agent, client, rec, session, info
	}

	t.Run("session close fails before forwarding session.close", func(t *testing.T) {
		var closeCalls atomic.Int32
		tc, _, client, rec, session, _ := newPair(t, testNodeHooks{
			close: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
				if closeCalls.Add(1) == 1 {
					return nil, &proto.Error{Code: proto.ErrorCodeTimeout, Message: "client close timeout"}, true
				}
				return nil, nil, false
			},
		})
		expectRequestError(t, client.conn, proto.TypeSessionClose, session.SessionID, &proto.SessionClose{}, proto.ErrorCodeTimeout)
		conn, ok := tc.srv.Connection("conn-1")
		if !ok || conn.State != proto.StreamFailed {
			t.Fatalf("connection after failed session cleanup = %#v, %v", conn, ok)
		}
		sess, _ := tc.srv.Session(session.SessionID)
		if sess.State != proto.SessionFailed || len(sess.Instances) != 1 || sess.Instances[0].State != proto.InstanceFailed {
			t.Fatalf("session after failed cleanup = %#v", sess)
		}
		if got := rec.labelsForTypes(proto.TypeStreamClose, proto.TypeSessionClose); !connectionRefsEqual(got, "client:stream.close", "agent:stream.close") {
			t.Fatalf("calls after failed session cleanup = %#v", got)
		}
		msg := request(t, client.conn, proto.TypeSessionClose, session.SessionID, &proto.SessionClose{Reason: "retry"})
		if closed, ok := msg.Result.(*proto.SessionClosed); !ok || closed.State != proto.SessionStopped {
			t.Fatalf("session.close retry = %#v", msg.Result)
		}
		if got := rec.labelsForTypes(proto.TypeStreamClose, proto.TypeSessionClose); !connectionRefsEqual(got,
			"client:stream.close", "agent:stream.close", "client:stream.close", "agent:session.close") {
			t.Fatalf("calls after session close retry = %#v", got)
		}
		if len(tc.srv.Connections()) != 0 {
			t.Fatalf("connections after retry = %#v", tc.srv.Connections())
		}
		sess, _ = tc.srv.Session(session.SessionID)
		if sess.State != proto.SessionStopped || sess.Instances[0].State != proto.InstanceStopped {
			t.Fatalf("session after retry = %#v", sess)
		}
	})

	t.Run("instance destroy fails before forwarding destroy", func(t *testing.T) {
		var closeCalls atomic.Int32
		tc, _, client, rec, session, info := newPair(t, testNodeHooks{
			close: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
				if closeCalls.Add(1) == 1 {
					return nil, &proto.Error{Code: proto.ErrorCodeTimeout, Message: "client close timeout"}, true
				}
				return nil, nil, false
			},
		})
		expectRequestError(t, client.conn, proto.TypeInstanceDestroy, session.SessionID, &proto.InstanceDestroy{InstanceID: info.InstanceID}, proto.ErrorCodeTimeout)
		if got := rec.labelsForTypes(proto.TypeStreamClose, proto.TypeInstanceDestroy); !connectionRefsEqual(got, "client:stream.close", "agent:stream.close") {
			t.Fatalf("calls after failed instance destroy = %#v", got)
		}
		sess, _ := tc.srv.Session(session.SessionID)
		if sess.Instances[0].State != proto.InstanceStarted {
			t.Fatalf("instance after failed destroy cleanup = %#v", sess.Instances[0])
		}
		msg := request(t, client.conn, proto.TypeInstanceDestroy, session.SessionID, &proto.InstanceDestroy{InstanceID: info.InstanceID})
		if destroyed, ok := msg.Result.(*proto.InstanceDestroyed); !ok || destroyed.State != proto.InstanceStopped {
			t.Fatalf("instance.destroy retry = %#v", msg.Result)
		}
		if got := rec.labelsForTypes(proto.TypeStreamClose, proto.TypeInstanceDestroy); !connectionRefsEqual(got,
			"client:stream.close", "agent:stream.close", "client:stream.close", "agent:instance.destroy") {
			t.Fatalf("calls after instance destroy retry = %#v", got)
		}
		if len(tc.srv.Connections()) != 0 {
			t.Fatalf("connections after destroy retry = %#v", tc.srv.Connections())
		}
	})
}

func TestConnectionInstanceLostAndUnregisteredEvent(t *testing.T) {
	clientEndpoint := &proto.UDPEndpoint{Host: "127.0.0.1", Port: 26500}
	pluginHostEndpoint := &proto.UDPEndpoint{Host: "127.0.0.1", Port: 25500}

	newPair := func(t *testing.T) (*testDaemon, *testNode, *testNode, *nodeCallRecorder, *proto.SessionCreated, *proto.InstanceInfo) {
		t.Helper()
		tc := startTestDaemon(t, daemon.Options{RequestTimeout: time.Second, CleanupTimeout: time.Second})
		rec := &nodeCallRecorder{}
		agent := newTestNodeWithRecorder(t, tc, rec, "agent", proto.RoleAgent, "agent-1", nil, gainCatalog("/plugins/gain.clap"), pluginHostEndpoint, testNodeHooks{})
		client := newTestNodeWithRecorder(t, tc, rec, "client", proto.RoleCtl, "ctl-1", clientEndpoint, nil, nil, testNodeHooks{})
		session := createSession(t, client.conn, "events")
		info := createTestInstance(t, client.conn, session.SessionID)
		msg := request(t, client.conn, proto.TypeConnectionCreate, session.SessionID, &proto.ConnectionCreate{
			Source:      proto.EndpointRef{NodeID: client.id()},
			Destination: proto.EndpointRef{InstanceID: info.InstanceID},
		})
		if _, ok := msg.Result.(*proto.ConnectionInfo); !ok {
			t.Fatalf("connection.create result = %#v", msg.Result)
		}
		return tc, agent, client, rec, session, info
	}

	t.Run("instance_lost marks connection failed and closes streams", func(t *testing.T) {
		tc, agent, client, rec, session, info := newPair(t)
		if err := agent.conn.SendEvent(context.Background(), proto.TypeEventInstanceLost, session.SessionID, &proto.EventInstanceLost{
			InstanceID: "node-inst-1",
			Code:       proto.ErrorCodeNodeUnavailable,
			Message:    "plugin host crashed",
		}); err != nil {
			t.Fatalf("send instance_lost: %v", err)
		}
		select {
		case msg, ok := <-client.conn.Events():
			if !ok {
				t.Fatal("client events channel closed")
			}
			event, ok := msg.Payload.(*proto.EventInstanceLost)
			if !ok || event == nil || event.InstanceID != info.InstanceID || event.Message != "plugin host crashed" {
				t.Fatalf("forwarded instance_lost = %#v", msg.Payload)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for instance_lost")
		}
		waitUntil(t, "connection failed after instance_lost", func() bool {
			conn, ok := tc.srv.Connection("conn-1")
			return ok && conn.State == proto.StreamFailed && conn.Error != nil && conn.Error.Message == "plugin host crashed"
		})
		sess, _ := tc.srv.Session(session.SessionID)
		if sess.State != proto.SessionFailed || sess.Instances[0].State != proto.InstanceFailed {
			t.Fatalf("session after instance_lost = %#v", sess)
		}
		waitUntil(t, "best effort closes after instance_lost", func() bool {
			got := rec.labelsForTypes(proto.TypeStreamClose)
			return len(got) >= 2 && got[len(got)-2] == "client:stream.close" && got[len(got)-1] == "agent:stream.close"
		})
		msg := request(t, client.conn, proto.TypeSessionClose, session.SessionID, &proto.SessionClose{})
		if closed, ok := msg.Result.(*proto.SessionClosed); !ok || closed.State != proto.SessionStopped {
			t.Fatalf("session.close after instance_lost = %#v", msg.Result)
		}
		if len(tc.srv.Connections()) != 0 {
			t.Fatalf("connections after instance_lost cleanup = %#v", tc.srv.Connections())
		}
	})

	t.Run("unregistered node event cannot update connection", func(t *testing.T) {
		tc, _, client, _, session, _ := newPair(t)
		raw := dialTestConn(t, tc.url, transport.ClientOptions{})
		if err := raw.SendEvent(context.Background(), proto.TypeEventStreamState, session.SessionID, &proto.EventStreamState{
			StreamID: 1,
			State:    proto.StreamFailed,
			Error:    &proto.Error{Code: proto.ErrorCodeNodeUnavailable, Message: "unregistered"},
		}); err != nil {
			t.Fatalf("send event from unregistered connection: %v", err)
		}
		select {
		case <-client.conn.Events():
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for forwarded unregistered event")
		}
		conn, ok := tc.srv.Connection("conn-1")
		if !ok || conn.State != proto.StreamStarted {
			t.Fatalf("connection changed by unregistered event = %#v, %v", conn, ok)
		}
		sess, _ := tc.srv.Session(session.SessionID)
		if sess.State != proto.SessionRunning {
			t.Fatalf("session changed by unregistered event = %#v", sess)
		}
	})

	t.Run("agent heartbeat timeout fails connection", func(t *testing.T) {
		tc := startTestDaemon(t, daemon.Options{
			HeartbeatTimeout: 100 * time.Millisecond,
			RequestTimeout:   time.Second,
			CleanupTimeout:   time.Second,
		})
		rec := &nodeCallRecorder{}
		newTestNodeWithRecorder(t, tc, rec, "agent", proto.RoleAgent, "agent-1", nil, gainCatalog("/plugins/gain.clap"), pluginHostEndpoint, testNodeHooks{})
		client := newTestNodeWithRecorder(t, tc, rec, "client", proto.RoleCtl, "ctl-1", clientEndpoint, nil, nil, testNodeHooks{})
		session := createSession(t, client.conn, "heartbeat")
		info := createTestInstance(t, client.conn, session.SessionID)
		request(t, client.conn, proto.TypeConnectionCreate, session.SessionID, &proto.ConnectionCreate{
			Source:      proto.EndpointRef{NodeID: client.id()},
			Destination: proto.EndpointRef{InstanceID: info.InstanceID},
		})

		stop := make(chan struct{})
		heartbeatDone := make(chan struct{})
		go func() {
			defer close(heartbeatDone)
			ticker := time.NewTicker(20 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-stop:
					return
				case <-ticker.C:
					ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
					_, _ = client.conn.Request(ctx, proto.TypeHeartbeat, "", &proto.Heartbeat{NodeID: client.id()})
					cancel()
				}
			}
		}()
		defer func() {
			close(stop)
			<-heartbeatDone
		}()

		waitUntil(t, "connection failure after agent heartbeat timeout", func() bool {
			conn, ok := tc.srv.Connection("conn-1")
			return ok && conn.State == proto.StreamFailed && conn.Error != nil &&
				conn.Error.Code == proto.ErrorCodeNodeUnavailable
		})
		var events []proto.MessageType
		deadline := time.After(3 * time.Second)
		for len(events) < 2 {
			select {
			case msg, ok := <-client.conn.Events():
				if !ok {
					t.Fatal("client events channel closed")
				}
				events = append(events, msg.Type)
			case <-deadline:
				t.Fatalf("timed out waiting for heartbeat timeout events, got %v", events)
			}
		}
		if events[0] != proto.TypeEventStreamState || events[1] != proto.TypeEventInstanceLost {
			t.Fatalf("heartbeat timeout events = %v", events)
		}
		sess, _ := tc.srv.Session(session.SessionID)
		if sess.State != proto.SessionFailed || sess.Instances[0].State != proto.InstanceFailed {
			t.Fatalf("session after heartbeat timeout = %#v", sess)
		}
	})
}
