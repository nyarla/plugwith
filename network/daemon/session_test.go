package daemon_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/daemon"
	"github.com/nyarla/plugwith/network/proto"
	"github.com/nyarla/plugwith/network/transport"
)

type agentHooks struct {
	create       func(ctx context.Context, req *proto.Message) (any, *proto.Error, bool)
	destroy      func(ctx context.Context, req *proto.Message) (any, *proto.Error, bool)
	sessionClose func(ctx context.Context, req *proto.Message) (any, *proto.Error, bool)
	paramList    func(ctx context.Context, req *proto.Message) (any, *proto.Error, bool)
	paramGet     func(ctx context.Context, req *proto.Message) (any, *proto.Error, bool)
	paramSet     func(ctx context.Context, req *proto.Message) (any, *proto.Error, bool)
}

type agentStub struct {
	conn   *transport.Conn
	nodeID atomic.Value
	name   string

	mu         sync.Mutex
	creates    []proto.InstanceCreate
	destroys   []proto.InstanceDestroy
	closes     []proto.SessionClose
	paramLists []proto.ParamList
	paramGets  []proto.ParamGet
	paramSets  []proto.ParamSet

	hooks agentHooks
}

func newAgentStub(t *testing.T, tc *testDaemon, name string, catalog []proto.CatalogEntry, hooks agentHooks) *agentStub {
	t.Helper()
	stub := &agentStub{name: name, hooks: hooks}
	conn := dialTestConn(t, tc.url, transport.ClientOptions{Handler: stub.handle})
	welcome := registerNode(t, conn, &proto.Hello{
		Role:         proto.RoleAgent,
		Name:         name,
		Capabilities: []string{"clap"},
		Catalog:      catalog,
	})
	stub.conn = conn
	stub.nodeID.Store(welcome.NodeID)
	return stub
}

func (e *agentStub) handle(ctx context.Context, req *proto.Message) (any, *proto.Error) {
	switch req.Type {
	case proto.TypeInstanceCreate:
		payload := req.Payload.(*proto.InstanceCreate)
		e.mu.Lock()
		e.creates = append(e.creates, cloneInstanceCreate(payload))
		e.mu.Unlock()
		if e.hooks.create != nil {
			if result, perr, handled := e.hooks.create(ctx, req); handled {
				return result, perr
			}
		}
		nodeID, _ := e.nodeID.Load().(string)
		return &proto.InstanceInfo{
			InstanceID:      "node-inst-1",
			NodeID:          nodeID,
			UDPEndpoint:     &proto.UDPEndpoint{Host: "127.0.0.1", Port: 25000},
			Ports:           proto.AudioPorts{AudioIn: 2, AudioOut: 2},
			Format:          proto.FormatCLAP,
			Name:            "Gain",
			Vendor:          "nyarla",
			PluginID:        "jp.nyarla.plugwith.gain",
			SampleRate:      48000,
			FramesPerPacket: 128,
			State:           proto.InstanceCreated,
		}, nil
	case proto.TypeInstanceDestroy:
		payload := req.Payload.(*proto.InstanceDestroy)
		e.mu.Lock()
		e.destroys = append(e.destroys, *payload)
		e.mu.Unlock()
		if e.hooks.destroy != nil {
			if result, perr, handled := e.hooks.destroy(ctx, req); handled {
				return result, perr
			}
		}
		return &proto.InstanceDestroyed{InstanceID: payload.InstanceID, State: proto.InstanceStopped}, nil
	case proto.TypeSessionClose:
		payload := req.Payload.(*proto.SessionClose)
		e.mu.Lock()
		e.closes = append(e.closes, *payload)
		e.mu.Unlock()
		if e.hooks.sessionClose != nil {
			if result, perr, handled := e.hooks.sessionClose(ctx, req); handled {
				return result, perr
			}
		}
		return &proto.SessionClosed{SessionID: req.SessionID, State: proto.SessionStopped}, nil
	case proto.TypeParamList:
		payload := req.Payload.(*proto.ParamList)
		e.mu.Lock()
		e.paramLists = append(e.paramLists, *payload)
		e.mu.Unlock()
		if e.hooks.paramList != nil {
			if result, perr, handled := e.hooks.paramList(ctx, req); handled {
				return result, perr
			}
		}
		return &proto.ParamListResult{
			InstanceID: payload.InstanceID,
			Parameters: []proto.ParamInfo{{
				Index: 0, ParameterID: "id:1", Name: "Gain",
				Value: 0.5, DefaultValue: 0.5, Display: "0.00 dB",
				Automatable: true,
			}},
		}, nil
	case proto.TypeParamGet:
		payload := req.Payload.(*proto.ParamGet)
		e.mu.Lock()
		e.paramGets = append(e.paramGets, cloneParamGet(payload))
		e.mu.Unlock()
		if e.hooks.paramGet != nil {
			if result, perr, handled := e.hooks.paramGet(ctx, req); handled {
				return result, perr
			}
		}
		return &proto.ParamValue{
			InstanceID: payload.InstanceID, Index: 0, ParameterID: "id:1",
			Value: 0.5, Display: "0.00 dB",
		}, nil
	case proto.TypeParamSet:
		payload := req.Payload.(*proto.ParamSet)
		e.mu.Lock()
		e.paramSets = append(e.paramSets, cloneParamSet(payload))
		e.mu.Unlock()
		if e.hooks.paramSet != nil {
			if result, perr, handled := e.hooks.paramSet(ctx, req); handled {
				return result, perr
			}
		}
		index := 0
		if payload.Index != nil {
			index = *payload.Index
		}
		parameterID := payload.ParameterID
		if parameterID == "" {
			parameterID = "id:1"
		}
		return &proto.ParamValue{
			InstanceID: payload.InstanceID, Index: index, ParameterID: parameterID,
			Value: payload.Value, Display: "set",
		}, nil
	default:
		return nil, &proto.Error{Code: proto.ErrorCodeUnsupportedMessage, Message: "unsupported"}
	}
}

func (e *agentStub) closeRecords() []proto.SessionClose {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]proto.SessionClose, len(e.closes))
	copy(out, e.closes)
	return out
}

func (e *agentStub) createRecords() []proto.InstanceCreate {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]proto.InstanceCreate, len(e.creates))
	copy(out, e.creates)
	return out
}

func (e *agentStub) paramListRecords() []proto.ParamList {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]proto.ParamList, len(e.paramLists))
	copy(out, e.paramLists)
	return out
}

func (e *agentStub) paramGetRecords() []proto.ParamGet {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]proto.ParamGet, len(e.paramGets))
	for i := range e.paramGets {
		out[i] = cloneParamGet(&e.paramGets[i])
	}
	return out
}

func (e *agentStub) paramSetRecords() []proto.ParamSet {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]proto.ParamSet, len(e.paramSets))
	for i := range e.paramSets {
		out[i] = cloneParamSet(&e.paramSets[i])
	}
	return out
}

func cloneParamGet(payload *proto.ParamGet) proto.ParamGet {
	if payload == nil {
		return proto.ParamGet{}
	}
	copied := *payload
	if payload.Index != nil {
		index := *payload.Index
		copied.Index = &index
	}
	return copied
}

func cloneParamSet(payload *proto.ParamSet) proto.ParamSet {
	if payload == nil {
		return proto.ParamSet{}
	}
	copied := *payload
	if payload.Index != nil {
		index := *payload.Index
		copied.Index = &index
	}
	return copied
}

func (e *agentStub) destroyRecords() []proto.InstanceDestroy {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]proto.InstanceDestroy, len(e.destroys))
	copy(out, e.destroys)
	return out
}

func cloneInstanceCreate(payload *proto.InstanceCreate) proto.InstanceCreate {
	copied := *payload
	if payload.Target != nil {
		target := *payload.Target
		if payload.Target.Environment != nil {
			env := *payload.Target.Environment
			target.Environment = &env
		}
		copied.Target = &target
	}
	return copied
}

func registerClient(t *testing.T, tc *testDaemon, name string) (*transport.Conn, *proto.Welcome) {
	t.Helper()
	conn := dialTestConn(t, tc.url, transport.ClientOptions{})
	welcome := registerNode(t, conn, &proto.Hello{Role: proto.RoleCtl, Name: name})
	return conn, welcome
}

func createSession(t *testing.T, conn *transport.Conn, name string) *proto.SessionCreated {
	t.Helper()
	msg := request(t, conn, proto.TypeSessionCreate, "", &proto.SessionCreate{SampleRate: 48000, Name: name})
	created, ok := msg.Result.(*proto.SessionCreated)
	if !ok || created == nil {
		t.Fatalf("session.create result = %#v", msg.Result)
	}
	return created
}

func createInstance(t *testing.T, conn *transport.Conn, sessionID string, payload *proto.InstanceCreate) *proto.InstanceInfo {
	t.Helper()
	msg := request(t, conn, proto.TypeInstanceCreate, sessionID, payload)
	info, ok := msg.Result.(*proto.InstanceInfo)
	if !ok || info == nil {
		t.Fatalf("instance.create result = %#v", msg.Result)
	}
	return info
}

func expectRequestError(t *testing.T, conn *transport.Conn, typ proto.MessageType, sessionID string, payload any, code proto.ErrorCode) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err := conn.Request(ctx, typ, sessionID, payload)
	requireProtoError(t, err, code)
}

func gainCatalog(path string) []proto.CatalogEntry {
	return []proto.CatalogEntry{{Format: proto.FormatCLAP, Name: "gain", Path: path}}
}

func gainCreate(path string) *proto.InstanceCreate {
	return &proto.InstanceCreate{
		Plugin: proto.PluginSelection{Format: proto.FormatCLAP, Path: path},
	}
}

func TestSessionLifecycleAndValidation(t *testing.T) {
	tc := startTestDaemon(t, daemon.Options{
		SessionIDPrefix:  "sess-",
		InstanceIDPrefix: "obj-",
	})
	agent := newAgentStub(t, tc, "agent-1", gainCatalog("/plugins/gain.clap"), agentHooks{})
	client, clientWelcome := registerClient(t, tc, "ctl-1")

	// Only clients may create sessions.
	expectRequestError(t, agent.conn, proto.TypeSessionCreate, "", &proto.SessionCreate{SampleRate: 48000}, proto.ErrorCodePermissionDenied)
	expectRequestError(t, agent.conn, proto.TypeSessionClose, "missing", &proto.SessionClose{}, proto.ErrorCodePermissionDenied)

	// The session sample rate must match the daemon audio configuration.
	expectRequestError(t, client, proto.TypeSessionCreate, "", &proto.SessionCreate{SampleRate: 44100}, proto.ErrorCodeSampleRateMismatch)

	created := createSession(t, client, "vocals")
	if created.SessionID != "sess-1" || created.State != proto.SessionConfiguring {
		t.Fatalf("session.create result = %#v", created)
	}
	sessions := tc.srv.Sessions()
	if len(sessions) != 1 {
		t.Fatalf("Sessions() = %#v, want 1", sessions)
	}
	sess := sessions[0]
	if sess.ID != "sess-1" || sess.OwnerNodeID != clientWelcome.NodeID || sess.Name != "vocals" ||
		sess.SampleRate != 48000 || sess.State != proto.SessionConfiguring {
		t.Fatalf("session snapshot = %#v", sess)
	}
	if len(sess.Instances) != 0 || sess.CreatedAt.IsZero() || sess.UpdatedAt.IsZero() {
		t.Fatalf("session snapshot details = %#v", sess)
	}
	if got, ok := tc.srv.Session("sess-1"); !ok || got.ID != sess.ID {
		t.Fatalf("Session(sess-1) = %#v, %v", got, ok)
	}
	if _, ok := tc.srv.Session("missing"); ok {
		t.Fatal("Session(missing) found")
	}

	// Another client cannot operate the session.
	other, _ := registerClient(t, tc, "client-2")
	expectRequestError(t, other, proto.TypeSessionClose, "sess-1", &proto.SessionClose{}, proto.ErrorCodePermissionDenied)
	expectRequestError(t, other, proto.TypeInstanceCreate, "sess-1", gainCreate("/plugins/gain.clap"), proto.ErrorCodePermissionDenied)
	expectRequestError(t, other, proto.TypeInstanceDestroy, "sess-1", &proto.InstanceDestroy{InstanceID: "obj-1"}, proto.ErrorCodePermissionDenied)

	// Unknown session IDs return unknown_session.
	expectRequestError(t, client, proto.TypeSessionClose, "missing", &proto.SessionClose{}, proto.ErrorCodeUnknownSession)
	expectRequestError(t, client, proto.TypeInstanceCreate, "missing", gainCreate("/plugins/gain.clap"), proto.ErrorCodeUnknownSession)
	expectRequestError(t, client, proto.TypeInstanceDestroy, "missing", &proto.InstanceDestroy{InstanceID: "obj-1"}, proto.ErrorCodeUnknownSession)

	msg := request(t, client, proto.TypeSessionClose, "sess-1", &proto.SessionClose{Reason: "done"})
	closed, ok := msg.Result.(*proto.SessionClosed)
	if !ok || closed == nil || closed.SessionID != "sess-1" || closed.State != proto.SessionStopped {
		t.Fatalf("session.close result = %#v", msg.Result)
	}
	sess, ok = tc.srv.Session("sess-1")
	if !ok || sess.State != proto.SessionStopped {
		t.Fatalf("session after close = %#v, %v", sess, ok)
	}
	if got := agent.closeRecords(); len(got) != 0 {
		t.Fatalf("agent session.close records = %#v, want none for a session without instances", got)
	}

	// Closing a stopped session is idempotent; other operations are rejected.
	msg = request(t, client, proto.TypeSessionClose, "sess-1", &proto.SessionClose{})
	if closed, ok := msg.Result.(*proto.SessionClosed); !ok || closed.State != proto.SessionStopped {
		t.Fatalf("second session.close result = %#v", msg.Result)
	}
	expectRequestError(t, client, proto.TypeInstanceCreate, "sess-1", gainCreate("/plugins/gain.clap"), proto.ErrorCodeUnknownSession)
	expectRequestError(t, client, proto.TypeInstanceDestroy, "sess-1", &proto.InstanceDestroy{InstanceID: "obj-1"}, proto.ErrorCodeUnknownSession)
}

func TestInstanceCreateDestroyAndStateTransitions(t *testing.T) {
	tc := startTestDaemon(t, daemon.Options{})
	agent := newAgentStub(t, tc, "agent-1", gainCatalog("/plugins/gain.clap"), agentHooks{})
	client, _ := registerClient(t, tc, "ctl-1")
	session := createSession(t, client, "main")

	agentID, _ := agent.nodeID.Load().(string)
	info := createInstance(t, client, session.SessionID, &proto.InstanceCreate{
		Plugin:   proto.PluginSelection{Format: proto.FormatCLAP, Path: "/plugins/gain.clap"},
		Channels: proto.AudioPorts{AudioIn: 2, AudioOut: 2},
		Target:   &proto.InstanceTarget{NodeID: agentID},
	})
	if info.InstanceID != "inst-1" || info.NodeID != agentID || info.State != proto.InstanceCreated {
		t.Fatalf("instance.create result = %#v", info)
	}
	if info.UDPEndpoint == nil || *info.UDPEndpoint != (proto.UDPEndpoint{Host: "127.0.0.1", Port: 25000}) {
		t.Fatalf("instance endpoint = %#v", info.UDPEndpoint)
	}
	if info.Ports.AudioIn != 2 || info.Ports.AudioOut != 2 {
		t.Fatalf("instance ports = %#v", info.Ports)
	}

	creates := agent.createRecords()
	if len(creates) != 1 || creates[0].SampleRate != 48000 || creates[0].Plugin.Path != "/plugins/gain.clap" {
		t.Fatalf("agent instance.create records = %#v", creates)
	}

	sess, ok := tc.srv.Session(session.SessionID)
	if !ok || sess.State != proto.SessionConfiguring || len(sess.Instances) != 1 {
		t.Fatalf("session after instance.create = %#v, %v", sess, ok)
	}
	inst := sess.Instances[0]
	if inst.ID != "inst-1" || inst.SessionID != session.SessionID || inst.NodeID != agentID ||
		inst.State != proto.InstanceCreated || inst.UDPEndpoint == nil || inst.UDPEndpoint.Port != 25000 {
		t.Fatalf("instance snapshot = %#v", inst)
	}
	// Snapshots must not expose mutable endpoint state.
	inst.UDPEndpoint.Port = 1
	sess, _ = tc.srv.Session(session.SessionID)
	if sess.Instances[0].UDPEndpoint.Port != 25000 {
		t.Fatalf("snapshot mutation leaked into session: %#v", sess.Instances[0])
	}

	// A stream-started event moves the instance and session to started/running
	// and is forwarded to the session owner.
	if err := agent.conn.SendEvent(context.Background(), proto.TypeEventStreamState, session.SessionID, &proto.EventStreamState{
		StreamID: 9,
		State:    proto.StreamStarted,
	}); err != nil {
		t.Fatalf("send stream event: %v", err)
	}
	select {
	case msg, ok := <-client.Events():
		if !ok {
			t.Fatal("client events channel closed")
		}
		event, ok := msg.Payload.(*proto.EventStreamState)
		if !ok || event == nil || event.StreamID != 9 || event.State != proto.StreamStarted {
			t.Fatalf("forwarded stream event = %#v", msg.Payload)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for forwarded stream event")
	}
	sess, _ = tc.srv.Session(session.SessionID)
	if sess.State != proto.SessionRunning || sess.Instances[0].State != proto.InstanceStarted {
		t.Fatalf("session/instance after stream started = %#v", sess)
	}

	msg := request(t, client, proto.TypeInstanceDestroy, session.SessionID, &proto.InstanceDestroy{InstanceID: "inst-1"})
	destroyed, ok := msg.Result.(*proto.InstanceDestroyed)
	if !ok || destroyed == nil || destroyed.InstanceID != "inst-1" || destroyed.State != proto.InstanceStopped {
		t.Fatalf("instance.destroy result = %#v", msg.Result)
	}
	destroys := agent.destroyRecords()
	if len(destroys) != 1 || destroys[0].InstanceID != "node-inst-1" {
		t.Fatalf("agent instance.destroy records = %#v", destroys)
	}
	sess, _ = tc.srv.Session(session.SessionID)
	if sess.Instances[0].State != proto.InstanceStopped {
		t.Fatalf("instance after destroy = %#v", sess.Instances[0])
	}
	expectRequestError(t, client, proto.TypeInstanceDestroy, session.SessionID, &proto.InstanceDestroy{InstanceID: "inst-1"}, proto.ErrorCodeUnknownInstance)
	expectRequestError(t, client, proto.TypeInstanceDestroy, session.SessionID, &proto.InstanceDestroy{InstanceID: "missing"}, proto.ErrorCodeUnknownInstance)

	// A second instance gets a new daemon ID while the agent-local ID may repeat.
	info2 := createInstance(t, client, session.SessionID, gainCreate("/plugins/gain.clap"))
	if info2.InstanceID != "inst-2" {
		t.Fatalf("second instance ID = %q, want inst-2", info2.InstanceID)
	}
	msg = request(t, client, proto.TypeSessionClose, session.SessionID, &proto.SessionClose{Reason: "finish"})
	if closed, ok := msg.Result.(*proto.SessionClosed); !ok || closed.State != proto.SessionStopped {
		t.Fatalf("session.close result = %#v", msg.Result)
	}
	closes := agent.closeRecords()
	if len(closes) != 1 || closes[0].Reason != "finish" {
		t.Fatalf("agent session.close records = %#v", closes)
	}
	sess, _ = tc.srv.Session(session.SessionID)
	if sess.State != proto.SessionStopped {
		t.Fatalf("session after close = %#v", sess)
	}
	for _, got := range sess.Instances {
		if got.State != proto.InstanceStopped {
			t.Fatalf("instance %s after session close = %s", got.ID, got.State)
		}
	}
}

func TestInstanceTargetResolutionAndValidation(t *testing.T) {
	tc := startTestDaemon(t, daemon.Options{})
	agentA := newAgentStub(t, tc, "agent-a", gainCatalog("/plugins/gain.clap"), agentHooks{})
	var agentBCreates atomic.Int32
	agentB := newAgentStub(t, tc, "agent-b", gainCatalog("/plugins/other.clap"), agentHooks{
		create: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
			if agentBCreates.Add(1) == 1 {
				return nil, nil, false
			}
			return nil, &proto.Error{Code: proto.ErrorCodePluginLoadFailed, Message: "load failed"}, true
		},
	})
	client, clientWelcome := registerClient(t, tc, "ctl-1")
	session := createSession(t, client, "resolution")
	agentAID, _ := agentA.nodeID.Load().(string)
	agentBID, _ := agentB.nodeID.Load().(string)

	expectRequestError(t, client, proto.TypeInstanceCreate, session.SessionID, &proto.InstanceCreate{
		Plugin:     proto.PluginSelection{Format: proto.FormatCLAP, Path: "/plugins/gain.clap"},
		SampleRate: 44100,
	}, proto.ErrorCodeSampleRateMismatch)
	expectRequestError(t, client, proto.TypeInstanceCreate, session.SessionID, &proto.InstanceCreate{
		Plugin:   proto.PluginSelection{Format: proto.FormatCLAP, Path: "/plugins/gain.clap"},
		Channels: proto.AudioPorts{AudioIn: 1, AudioOut: 2},
	}, proto.ErrorCodeInvalidMessage)
	expectRequestError(t, client, proto.TypeInstanceCreate, session.SessionID, &proto.InstanceCreate{
		Plugin:   proto.PluginSelection{Format: proto.FormatCLAP, Path: "/plugins/gain.clap"},
		Channels: proto.AudioPorts{MidiIn: 1},
	}, proto.ErrorCodeInvalidMessage)
	expectRequestError(t, client, proto.TypeInstanceCreate, session.SessionID, &proto.InstanceCreate{
		Plugin: proto.PluginSelection{Format: proto.FormatCLAP, Path: "/plugins/gain.clap"},
		Target: &proto.InstanceTarget{Environment: &proto.Environment{OS: "linux"}},
	}, proto.ErrorCodeEnvironmentUnavailable)
	expectRequestError(t, client, proto.TypeInstanceCreate, session.SessionID, &proto.InstanceCreate{
		Plugin: proto.PluginSelection{Format: proto.FormatCLAP, Path: "/plugins/gain.clap"},
		Target: &proto.InstanceTarget{NodeID: "missing"},
	}, proto.ErrorCodeNodeUnavailable)
	expectRequestError(t, client, proto.TypeInstanceCreate, session.SessionID, &proto.InstanceCreate{
		Plugin: proto.PluginSelection{Format: proto.FormatCLAP, Path: "/plugins/gain.clap"},
		Target: &proto.InstanceTarget{NodeID: clientWelcome.NodeID},
	}, proto.ErrorCodeNodeUnavailable)
	expectRequestError(t, client, proto.TypeInstanceCreate, session.SessionID, &proto.InstanceCreate{
		Plugin: proto.PluginSelection{Format: proto.FormatCLAP, Path: "/plugins/other.clap"},
		Target: &proto.InstanceTarget{NodeID: agentAID},
	}, proto.ErrorCodePluginNotFound)
	expectRequestError(t, client, proto.TypeInstanceCreate, session.SessionID, gainCreate("/plugins/missing.clap"), proto.ErrorCodePluginNotFound)

	// Omitting the target selects the first registered agent whose catalog matches.
	info := createInstance(t, client, session.SessionID, gainCreate("/plugins/other.clap"))
	if info.NodeID != agentBID {
		t.Fatalf("selected node = %q, want %q", info.NodeID, agentBID)
	}

	// Target resolution also accepts the registered hello name.
	info = createInstance(t, client, session.SessionID, &proto.InstanceCreate{
		Plugin: proto.PluginSelection{Format: proto.FormatCLAP, Path: "/plugins/gain.clap"},
		Target: &proto.InstanceTarget{NodeID: "agent-a"},
	})
	if info.NodeID != agentAID {
		t.Fatalf("name-selected node = %q, want %q", info.NodeID, agentAID)
	}

	// Structured errors from the agent pass through unchanged and do
	// not create a local instance.
	expectRequestError(t, client, proto.TypeInstanceCreate, session.SessionID, &proto.InstanceCreate{
		Plugin: proto.PluginSelection{Format: proto.FormatCLAP, Path: "/plugins/other.clap"},
		Target: &proto.InstanceTarget{NodeID: agentBID},
	}, proto.ErrorCodePluginLoadFailed)
	sess, _ := tc.srv.Session(session.SessionID)
	if len(sess.Instances) != 2 {
		t.Fatalf("instances after failed create = %#v", sess.Instances)
	}

	// With no agent registered, instance creation reports node_unavailable.
	t.Run("no agent node", func(t *testing.T) {
		tc2 := startTestDaemon(t, daemon.Options{})
		client2, _ := registerClient(t, tc2, "client-only")
		sess2 := createSession(t, client2, "alone")
		expectRequestError(t, client2, proto.TypeInstanceCreate, sess2.SessionID, gainCreate("/plugins/gain.clap"), proto.ErrorCodeNodeUnavailable)
	})
}

func TestInstanceCreateFailureAndTimeoutCleanup(t *testing.T) {
	t.Run("timeout", func(t *testing.T) {
		entered := make(chan struct{})
		release := make(chan struct{})
		var once sync.Once
		var stub *agentStub
		tc := startTestDaemon(t, daemon.Options{
			RequestTimeout: 80 * time.Millisecond,
			CleanupTimeout: time.Second,
		})
		stub = newAgentStub(t, tc, "agent-1", gainCatalog("/plugins/gain.clap"), agentHooks{
			create: func(ctx context.Context, req *proto.Message) (any, *proto.Error, bool) {
				once.Do(func() { close(entered) })
				select {
				case <-release:
					return &proto.InstanceInfo{
						InstanceID:      "node-late",
						UDPEndpoint:     &proto.UDPEndpoint{Host: "127.0.0.1", Port: 25000},
						Ports:           proto.AudioPorts{AudioIn: 2, AudioOut: 2},
						Format:          proto.FormatCLAP,
						Name:            "Gain",
						SampleRate:      48000,
						FramesPerPacket: 128,
						State:           proto.InstanceCreated,
					}, nil, true
				case <-ctx.Done():
					return nil, &proto.Error{Code: proto.ErrorCodeNodeUnavailable, Message: "connection closed"}, true
				}
			},
		})
		client, _ := registerClient(t, tc, "ctl-1")
		session := createSession(t, client, "timeout")

		start := time.Now()
		expectRequestError(t, client, proto.TypeInstanceCreate, session.SessionID, gainCreate("/plugins/gain.clap"), proto.ErrorCodeTimeout)
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("timeout request took %v", elapsed)
		}
		select {
		case <-entered:
		default:
			t.Fatal("agent did not receive instance.create")
		}
		closes := stub.closeRecords()
		if len(closes) != 1 || closes[0].Reason == "" {
			t.Fatalf("cleanup session.close records = %#v", closes)
		}
		sess, _ := tc.srv.Session(session.SessionID)
		if len(sess.Instances) != 0 {
			t.Fatalf("instances after timeout = %#v", sess.Instances)
		}
		close(release)
		// Late success responses are discarded and must not create an instance.
		time.Sleep(50 * time.Millisecond)
		sess, _ = tc.srv.Session(session.SessionID)
		if len(sess.Instances) != 0 {
			t.Fatalf("instances after late response = %#v", sess.Instances)
		}
	})

	t.Run("invalid node id result", func(t *testing.T) {
		tc := startTestDaemon(t, daemon.Options{RequestTimeout: time.Second, CleanupTimeout: time.Second})
		stub := newAgentStub(t, tc, "agent-1", gainCatalog("/plugins/gain.clap"), agentHooks{
			create: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
				return &proto.InstanceInfo{
					InstanceID:      "node-inst-1",
					NodeID:          "wrong-node",
					UDPEndpoint:     &proto.UDPEndpoint{Host: "127.0.0.1", Port: 25000},
					Ports:           proto.AudioPorts{AudioIn: 2, AudioOut: 2},
					Format:          proto.FormatCLAP,
					Name:            "Gain",
					SampleRate:      48000,
					FramesPerPacket: 128,
					State:           proto.InstanceCreated,
				}, nil, true
			},
		})
		client, _ := registerClient(t, tc, "ctl-1")
		session := createSession(t, client, "bad-result")
		expectRequestError(t, client, proto.TypeInstanceCreate, session.SessionID, gainCreate("/plugins/gain.clap"), proto.ErrorCodeInvalidMessage)
		if got := stub.closeRecords(); len(got) != 1 {
			t.Fatalf("cleanup session.close records = %#v", got)
		}
		sess, _ := tc.srv.Session(session.SessionID)
		if len(sess.Instances) != 0 {
			t.Fatalf("instances after invalid result = %#v", sess.Instances)
		}
	})

	t.Run("structured error", func(t *testing.T) {
		tc := startTestDaemon(t, daemon.Options{RequestTimeout: time.Second, CleanupTimeout: time.Second})
		stub := newAgentStub(t, tc, "agent-1", gainCatalog("/plugins/gain.clap"), agentHooks{
			create: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
				return nil, &proto.Error{Code: proto.ErrorCodePluginLoadFailed, Message: "load failed"}, true
			},
		})
		client, _ := registerClient(t, tc, "ctl-1")
		session := createSession(t, client, "load-failure")
		expectRequestError(t, client, proto.TypeInstanceCreate, session.SessionID, gainCreate("/plugins/gain.clap"), proto.ErrorCodePluginLoadFailed)
		if got := stub.closeRecords(); len(got) != 0 {
			t.Fatalf("unexpected cleanup session.close records = %#v", got)
		}
		sess, _ := tc.srv.Session(session.SessionID)
		if len(sess.Instances) != 0 {
			t.Fatalf("instances after load failure = %#v", sess.Instances)
		}
		msg := request(t, client, proto.TypeSessionClose, session.SessionID, &proto.SessionClose{})
		if closed, ok := msg.Result.(*proto.SessionClosed); !ok || closed.State != proto.SessionStopped {
			t.Fatalf("session.close result = %#v", msg.Result)
		}
		if got := stub.closeRecords(); len(got) != 0 {
			t.Fatalf("session.close sent to agent with no instance: %#v", got)
		}
	})
}

func TestAgentEventStateUpdatesForwardingAndSessionCleanup(t *testing.T) {
	tc := startTestDaemon(t, daemon.Options{})
	agent := newAgentStub(t, tc, "agent-1", gainCatalog("/plugins/gain.clap"), agentHooks{})
	client, _ := registerClient(t, tc, "ctl-1")
	session := createSession(t, client, "events")
	info := createInstance(t, client, session.SessionID, gainCreate("/plugins/gain.clap"))

	if err := agent.conn.SendEvent(context.Background(), proto.TypeEventInstanceLost, session.SessionID, &proto.EventInstanceLost{
		InstanceID: "node-inst-1",
		Code:       proto.ErrorCodeNodeUnavailable,
		Message:    "plugin host crashed",
	}); err != nil {
		t.Fatalf("send instance_lost: %v", err)
	}
	select {
	case msg, ok := <-client.Events():
		if !ok {
			t.Fatal("client events channel closed")
		}
		if msg.SessionID != session.SessionID {
			t.Fatalf("event sessionId = %q", msg.SessionID)
		}
		event, ok := msg.Payload.(*proto.EventInstanceLost)
		if !ok || event == nil || event.InstanceID != info.InstanceID ||
			event.Code != proto.ErrorCodeNodeUnavailable || event.Message != "plugin host crashed" {
			t.Fatalf("forwarded instance_lost = %#v", msg.Payload)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for forwarded instance_lost")
	}
	sess, _ := tc.srv.Session(session.SessionID)
	if sess.State != proto.SessionFailed || sess.Instances[0].State != proto.InstanceFailed {
		t.Fatalf("session after instance_lost = %#v", sess)
	}

	// Stream-started events cannot move a failed session or instance back to
	// running/started.
	if err := agent.conn.SendEvent(context.Background(), proto.TypeEventStreamState, session.SessionID, &proto.EventStreamState{
		StreamID: 9,
		State:    proto.StreamStarted,
	}); err != nil {
		t.Fatalf("send stream event after failure: %v", err)
	}
	select {
	case _, ok := <-client.Events():
		if !ok {
			t.Fatal("client events channel closed")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for forwarded stream event after failure")
	}
	sess, _ = tc.srv.Session(session.SessionID)
	if sess.State != proto.SessionFailed || sess.Instances[0].State != proto.InstanceFailed {
		t.Fatalf("session changed after stream-started event: %#v", sess)
	}

	msg := request(t, client, proto.TypeSessionClose, session.SessionID, &proto.SessionClose{Reason: "cleanup"})
	if closed, ok := msg.Result.(*proto.SessionClosed); !ok || closed.State != proto.SessionStopped {
		t.Fatalf("session.close result = %#v", msg.Result)
	}
	sess, _ = tc.srv.Session(session.SessionID)
	if sess.State != proto.SessionStopped || sess.Instances[0].State != proto.InstanceStopped {
		t.Fatalf("session after cleanup = %#v", sess)
	}
	if got := agent.closeRecords(); len(got) != 1 || got[0].Reason != "cleanup" {
		t.Fatalf("agent session.close records = %#v", got)
	}
}

func TestCtlAndAgentDisconnectCleanup(t *testing.T) {
	t.Run("client disconnect", func(t *testing.T) {
		tc := startTestDaemon(t, daemon.Options{RequestTimeout: time.Second, CleanupTimeout: time.Second})
		agent := newAgentStub(t, tc, "agent-1", gainCatalog("/plugins/gain.clap"), agentHooks{})
		client, _ := registerClient(t, tc, "ctl-1")
		session := createSession(t, client, "disconnect")
		createInstance(t, client, session.SessionID, gainCreate("/plugins/gain.clap"))

		if err := client.Close(); err != nil {
			t.Fatalf("close client: %v", err)
		}
		waitUntil(t, "session cleanup on client disconnect", func() bool {
			sess, ok := tc.srv.Session(session.SessionID)
			return ok && sess.State == proto.SessionStopped
		})
		sess, _ := tc.srv.Session(session.SessionID)
		if len(sess.Instances) != 1 || sess.Instances[0].State != proto.InstanceStopped {
			t.Fatalf("session after client disconnect = %#v", sess)
		}
		waitUntil(t, "agent session.close after client disconnect", func() bool {
			return len(agent.closeRecords()) == 1
		})
		got := agent.closeRecords()[0]
		if got.Reason == "" {
			t.Fatalf("session.close reason is empty: %#v", got)
		}
	})

	t.Run("agent disconnect", func(t *testing.T) {
		tc := startTestDaemon(t, daemon.Options{RequestTimeout: time.Second, CleanupTimeout: time.Second})
		agent := newAgentStub(t, tc, "agent-1", gainCatalog("/plugins/gain.clap"), agentHooks{})
		client, _ := registerClient(t, tc, "ctl-1")
		session := createSession(t, client, "agent-loss")
		info := createInstance(t, client, session.SessionID, gainCreate("/plugins/gain.clap"))

		if err := agent.conn.Close(); err != nil {
			t.Fatalf("close agent: %v", err)
		}
		select {
		case msg, ok := <-client.Events():
			if !ok {
				t.Fatal("client events channel closed")
			}
			event, ok := msg.Payload.(*proto.EventInstanceLost)
			if !ok || event == nil || event.InstanceID != info.InstanceID ||
				event.Code != proto.ErrorCodeNodeUnavailable {
				t.Fatalf("forwarded agent-loss event = %#v", msg.Payload)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for agent-loss event")
		}
		waitUntil(t, "session failure on agent disconnect", func() bool {
			sess, ok := tc.srv.Session(session.SessionID)
			return ok && sess.State == proto.SessionFailed && sess.Instances[0].State == proto.InstanceFailed
		})
		msg := request(t, client, proto.TypeSessionClose, session.SessionID, &proto.SessionClose{})
		if closed, ok := msg.Result.(*proto.SessionClosed); !ok || closed.State != proto.SessionStopped {
			t.Fatalf("session.close result = %#v", msg.Result)
		}
		sess, _ := tc.srv.Session(session.SessionID)
		if sess.State != proto.SessionStopped || sess.Instances[0].State != proto.InstanceStopped {
			t.Fatalf("session after close = %#v", sess)
		}

		// The server remains usable after an agent node disappears.
		newAgentStub(t, tc, "agent-2", gainCatalog("/plugins/gain.clap"), agentHooks{})
		client2, _ := registerClient(t, tc, "client-2")
		sess2 := createSession(t, client2, "after-loss")
		info2 := createInstance(t, client2, sess2.SessionID, gainCreate("/plugins/gain.clap"))
		if info2.NodeID == "" || info2.State != proto.InstanceCreated {
			t.Fatalf("instance on replacement agent = %#v", info2)
		}
	})
}

func TestSessionOptionsAndConfigAudio(t *testing.T) {
	for _, tcOpts := range []struct {
		name   string
		mutate func(*daemon.Options)
	}{
		{name: "request timeout", mutate: func(o *daemon.Options) { o.RequestTimeout = -time.Second }},
		{name: "cleanup timeout", mutate: func(o *daemon.Options) { o.CleanupTimeout = -time.Second }},
		{name: "audio config", mutate: func(o *daemon.Options) { o.Audio = config.AudioConfig{SampleRate: 48000} }},
	} {
		t.Run(tcOpts.name, func(t *testing.T) {
			opts := daemon.Options{}
			tcOpts.mutate(&opts)
			if _, err := daemon.NewServer(opts); !errors.Is(err, daemon.ErrInvalidOptions) {
				t.Fatalf("NewServer error = %v, want ErrInvalidOptions", err)
			}
		})
	}

	cfg := config.DefaultDaemonConfig()
	cfg.ListenAddr = freeTCPAddr(t)
	cfg.Audio = config.DefaultAudioConfig()
	cfg.Audio.SampleRate = 44100
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv, err := daemon.Start(ctx, cfg, daemon.Options{})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	conn := dialTestConn(t, srv.URL(), transport.ClientOptions{})
	registerNode(t, conn, &proto.Hello{Role: proto.RoleCtl, Name: "ctl-1"})
	expectRequestError(t, conn, proto.TypeSessionCreate, "", &proto.SessionCreate{SampleRate: 48000}, proto.ErrorCodeSampleRateMismatch)
	msg := request(t, conn, proto.TypeSessionCreate, "", &proto.SessionCreate{SampleRate: 44100, Name: "cfg"})
	created, ok := msg.Result.(*proto.SessionCreated)
	if !ok || created == nil || created.State != proto.SessionConfiguring {
		t.Fatalf("session.create with cfg audio = %#v", msg.Result)
	}
}

func TestHeartbeatTimeoutSessionCleanup(t *testing.T) {
	heartbeatTimeout := 100 * time.Millisecond
	startHeartbeats := func(t *testing.T, conn *transport.Conn, nodeID string) func() {
		t.Helper()
		stop := make(chan struct{})
		done := make(chan struct{})
		go func() {
			defer close(done)
			ticker := time.NewTicker(20 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-stop:
					return
				case <-ticker.C:
					ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
					_, _ = conn.Request(ctx, proto.TypeHeartbeat, "", &proto.Heartbeat{NodeID: nodeID})
					cancel()
				}
			}
		}()
		return func() {
			close(stop)
			<-done
		}
	}

	t.Run("client heartbeat timeout", func(t *testing.T) {
		tc := startTestDaemon(t, daemon.Options{
			HeartbeatTimeout: heartbeatTimeout,
			RequestTimeout:   time.Second,
			CleanupTimeout:   time.Second,
		})
		agent := newAgentStub(t, tc, "agent-1", gainCatalog("/plugins/gain.clap"), agentHooks{})
		client, clientWelcome := registerClient(t, tc, "ctl-1")
		session := createSession(t, client, "client-timeout")
		createInstance(t, client, session.SessionID, gainCreate("/plugins/gain.clap"))

		agentID, _ := agent.nodeID.Load().(string)
		stopAgentHeartbeat := startHeartbeats(t, agent.conn, agentID)
		defer stopAgentHeartbeat()

		waitUntil(t, "control client node heartbeat removal", func() bool {
			_, ok := tc.srv.Node(clientWelcome.NodeID)
			return !ok
		})
		waitUntil(t, "session cleanup after client heartbeat timeout", func() bool {
			sess, ok := tc.srv.Session(session.SessionID)
			return ok && sess.State == proto.SessionStopped
		})
		sess, _ := tc.srv.Session(session.SessionID)
		if len(sess.Instances) != 1 || sess.Instances[0].State != proto.InstanceStopped {
			t.Fatalf("session after client timeout = %#v", sess)
		}
		waitUntil(t, "agent session.close after client heartbeat timeout", func() bool {
			return len(agent.closeRecords()) == 1
		})
		if reason := agent.closeRecords()[0].Reason; reason != "control client disconnected" {
			t.Fatalf("session.close reason = %q, want client disconnected", reason)
		}
	})

	t.Run("agent heartbeat timeout", func(t *testing.T) {
		tc := startTestDaemon(t, daemon.Options{
			HeartbeatTimeout: heartbeatTimeout,
			RequestTimeout:   time.Second,
			CleanupTimeout:   time.Second,
		})
		agent := newAgentStub(t, tc, "agent-1", gainCatalog("/plugins/gain.clap"), agentHooks{})
		client, clientWelcome := registerClient(t, tc, "ctl-1")
		session := createSession(t, client, "agent-timeout")
		info := createInstance(t, client, session.SessionID, gainCreate("/plugins/gain.clap"))

		stopClientHeartbeat := startHeartbeats(t, client, clientWelcome.NodeID)
		defer stopClientHeartbeat()

		agentID, _ := agent.nodeID.Load().(string)
		waitUntil(t, "agent node heartbeat removal", func() bool {
			_, ok := tc.srv.Node(agentID)
			return !ok
		})
		select {
		case msg, ok := <-client.Events():
			if !ok {
				t.Fatal("client events channel closed")
			}
			event, ok := msg.Payload.(*proto.EventInstanceLost)
			if !ok || event == nil || event.InstanceID != info.InstanceID ||
				event.Code != proto.ErrorCodeNodeUnavailable {
				t.Fatalf("event after agent heartbeat timeout = %#v", msg.Payload)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for agent heartbeat timeout event")
		}
		waitUntil(t, "session failure after agent heartbeat timeout", func() bool {
			sess, ok := tc.srv.Session(session.SessionID)
			return ok && sess.State == proto.SessionFailed && sess.Instances[0].State == proto.InstanceFailed
		})
	})
}

func TestInstanceDestroyFailureStatesAndSessionCloseRetry(t *testing.T) {
	t.Run("destroy timeout", func(t *testing.T) {
		entered := make(chan struct{})
		release := make(chan struct{})
		var once sync.Once
		tc := startTestDaemon(t, daemon.Options{
			RequestTimeout: 80 * time.Millisecond,
			CleanupTimeout: time.Second,
		})
		stub := newAgentStub(t, tc, "agent-1", gainCatalog("/plugins/gain.clap"), agentHooks{
			destroy: func(ctx context.Context, req *proto.Message) (any, *proto.Error, bool) {
				once.Do(func() { close(entered) })
				select {
				case <-release:
					payload := req.Payload.(*proto.InstanceDestroy)
					return &proto.InstanceDestroyed{InstanceID: payload.InstanceID, State: proto.InstanceStopped}, nil, true
				case <-ctx.Done():
					return nil, &proto.Error{Code: proto.ErrorCodeNodeUnavailable, Message: "closed"}, true
				}
			},
		})
		client, _ := registerClient(t, tc, "ctl-1")
		session := createSession(t, client, "destroy-timeout")
		info := createInstance(t, client, session.SessionID, gainCreate("/plugins/gain.clap"))
		expectRequestError(t, client, proto.TypeInstanceDestroy, session.SessionID, &proto.InstanceDestroy{InstanceID: info.InstanceID}, proto.ErrorCodeTimeout)
		select {
		case <-entered:
		default:
			t.Fatal("agent did not receive instance.destroy")
		}
		sess, _ := tc.srv.Session(session.SessionID)
		if sess.Instances[0].State != proto.InstanceFailed {
			t.Fatalf("instance after destroy timeout = %#v", sess.Instances[0])
		}
		close(release)
		msg := request(t, client, proto.TypeSessionClose, session.SessionID, &proto.SessionClose{Reason: "cleanup"})
		if closed, ok := msg.Result.(*proto.SessionClosed); !ok || closed.State != proto.SessionStopped {
			t.Fatalf("session.close result = %#v", msg.Result)
		}
		sess, _ = tc.srv.Session(session.SessionID)
		if sess.State != proto.SessionStopped || sess.Instances[0].State != proto.InstanceStopped {
			t.Fatalf("session after cleanup = %#v", sess)
		}
		if got := stub.closeRecords(); len(got) != 1 || got[0].Reason != "cleanup" {
			t.Fatalf("session.close records = %#v", got)
		}
	})

	t.Run("agent unknown instance", func(t *testing.T) {
		tc := startTestDaemon(t, daemon.Options{RequestTimeout: time.Second, CleanupTimeout: time.Second})
		stub := newAgentStub(t, tc, "agent-1", gainCatalog("/plugins/gain.clap"), agentHooks{
			destroy: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
				return nil, &proto.Error{Code: proto.ErrorCodeUnknownInstance, Message: "gone"}, true
			},
		})
		client, _ := registerClient(t, tc, "ctl-1")
		session := createSession(t, client, "destroy-unknown")
		info := createInstance(t, client, session.SessionID, gainCreate("/plugins/gain.clap"))
		expectRequestError(t, client, proto.TypeInstanceDestroy, session.SessionID, &proto.InstanceDestroy{InstanceID: info.InstanceID}, proto.ErrorCodeUnknownInstance)
		sess, _ := tc.srv.Session(session.SessionID)
		if sess.Instances[0].State != proto.InstanceStopped {
			t.Fatalf("instance after agent unknown_instance = %#v", sess.Instances[0])
		}
		request(t, client, proto.TypeSessionClose, session.SessionID, &proto.SessionClose{})
		if got := stub.closeRecords(); len(got) != 1 {
			// The instance was created successfully, so its agent is still
			// tracked and session.close coordinates cleanup once.
			t.Fatalf("session.close records = %#v", got)
		}
	})

	t.Run("session close retry", func(t *testing.T) {
		var calls atomic.Int32
		tc := startTestDaemon(t, daemon.Options{RequestTimeout: time.Second, CleanupTimeout: time.Second})
		stub := newAgentStub(t, tc, "agent-1", gainCatalog("/plugins/gain.clap"), agentHooks{
			sessionClose: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
				if calls.Add(1) == 1 {
					return nil, &proto.Error{Code: proto.ErrorCodeTimeout, Message: "cleanup busy"}, true
				}
				return nil, nil, false
			},
		})
		client, _ := registerClient(t, tc, "ctl-1")
		session := createSession(t, client, "close-retry")
		createInstance(t, client, session.SessionID, gainCreate("/plugins/gain.clap"))
		expectRequestError(t, client, proto.TypeSessionClose, session.SessionID, &proto.SessionClose{}, proto.ErrorCodeTimeout)
		sess, _ := tc.srv.Session(session.SessionID)
		if sess.State != proto.SessionFailed || sess.Instances[0].State != proto.InstanceFailed {
			t.Fatalf("session after failed cleanup = %#v", sess)
		}
		msg := request(t, client, proto.TypeSessionClose, session.SessionID, &proto.SessionClose{Reason: "retry"})
		if closed, ok := msg.Result.(*proto.SessionClosed); !ok || closed.State != proto.SessionStopped {
			t.Fatalf("session.close retry result = %#v", msg.Result)
		}
		sess, _ = tc.srv.Session(session.SessionID)
		if sess.State != proto.SessionStopped || sess.Instances[0].State != proto.InstanceStopped {
			t.Fatalf("session after retry = %#v", sess)
		}
		if got := stub.closeRecords(); len(got) != 2 {
			t.Fatalf("session.close records = %#v, want 2", got)
		}
	})
}

func TestUnknownInstanceLostDoesNotFailSession(t *testing.T) {
	tc := startTestDaemon(t, daemon.Options{RequestTimeout: time.Second, CleanupTimeout: time.Second})
	agent := newAgentStub(t, tc, "agent-1", gainCatalog("/plugins/gain.clap"), agentHooks{})
	client, _ := registerClient(t, tc, "ctl-1")
	session := createSession(t, client, "unknown-event")
	createInstance(t, client, session.SessionID, gainCreate("/plugins/gain.clap"))

	if err := agent.conn.SendEvent(context.Background(), proto.TypeEventInstanceLost, session.SessionID, &proto.EventInstanceLost{
		InstanceID: "missing-node-instance",
		Code:       proto.ErrorCodeNodeUnavailable,
		Message:    "unknown",
	}); err != nil {
		t.Fatalf("send unknown instance_lost: %v", err)
	}
	select {
	case msg, ok := <-client.Events():
		if ok {
			t.Fatalf("unexpected forwarded event: %#v", msg.Payload)
		}
		t.Fatal("client events channel closed")
	case <-time.After(100 * time.Millisecond):
	}
	sess, _ := tc.srv.Session(session.SessionID)
	if sess.State != proto.SessionConfiguring || sess.Instances[0].State != proto.InstanceCreated {
		t.Fatalf("session changed by unknown instance_lost = %#v", sess)
	}
	msg := request(t, client, proto.TypeSessionClose, session.SessionID, &proto.SessionClose{})
	if closed, ok := msg.Result.(*proto.SessionClosed); !ok || closed.State != proto.SessionStopped {
		t.Fatalf("session.close result = %#v", msg.Result)
	}
}
