package daemon_test

import (
	"context"
	"testing"
	"time"

	"github.com/nyarla/plugwith/network/daemon"
	"github.com/nyarla/plugwith/network/proto"
)

func TestPWN202DaemonParamRequestsForwardAndMapInstanceID(t *testing.T) {
	tc := startTestDaemon(t, daemon.Options{})
	// The instance lives on agent-b. Parameter requests must be routed to
	// that node with its node-local instance ID and mapped back to the
	// daemon-assigned instance ID.
	agentA := newAgentStub(t, tc, "agent-a", []proto.CatalogEntry{{
		Format: proto.FormatVST2,
		Name:   "a",
		Path:   "/plugins/a.so",
	}}, agentHooks{})
	agentB := newAgentStub(t, tc, "agent-b", []proto.CatalogEntry{{
		Format: proto.FormatVST3,
		Name:   "b",
		Path:   "/plugins/b.vst3",
	}}, agentHooks{
		create: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
			return pwn104Info(proto.FormatVST3, "class-b",
				proto.AudioPorts{AudioIn: 2, AudioOut: 2},
				&proto.UDPEndpoint{Host: "127.0.0.1", Port: 25000}), nil, true
		},
		paramList: func(_ context.Context, req *proto.Message) (any, *proto.Error, bool) {
			payload := req.Payload.(*proto.ParamList)
			return &proto.ParamListResult{
				InstanceID: payload.InstanceID,
				Parameters: []proto.ParamInfo{
					{Index: 0, ParameterID: "id:10", Name: "Gain", Value: 0.5, DefaultValue: 0.5, Display: "0 dB", Automatable: true},
					{Index: 1, ParameterID: "id:20", Name: "Mode", Value: 0.25, DefaultValue: 0, Display: "A", StepCount: 3, Automatable: true},
				},
			}, nil, true
		},
		paramGet: func(_ context.Context, req *proto.Message) (any, *proto.Error, bool) {
			payload := req.Payload.(*proto.ParamGet)
			return &proto.ParamValue{
				InstanceID:  payload.InstanceID,
				Index:       0,
				ParameterID: "id:10",
				Value:       0.5,
				Display:     "0 dB",
			}, nil, true
		},
		paramSet: func(_ context.Context, req *proto.Message) (any, *proto.Error, bool) {
			payload := req.Payload.(*proto.ParamSet)
			return &proto.ParamValue{
				InstanceID:  payload.InstanceID,
				Index:       0,
				ParameterID: "id:10",
				Value:       payload.Value,
				Display:     "-6 dB",
			}, nil, true
		},
	})

	client, _ := registerClient(t, tc, "ctl-1")
	session := createSession(t, client, "params")
	info := createInstance(t, client, session.SessionID, &proto.InstanceCreate{
		Plugin: proto.PluginSelection{Path: "/plugins/b.vst3"},
	})
	if info.InstanceID == "" {
		t.Fatal("instance id is empty")
	}

	listMsg := request(t, client, proto.TypeParamList, session.SessionID, &proto.ParamList{InstanceID: info.InstanceID})
	list, ok := listMsg.Result.(*proto.ParamListResult)
	if !ok || list == nil {
		t.Fatalf("param.list result = %#v", listMsg.Result)
	}
	if list.InstanceID != info.InstanceID || len(list.Parameters) != 2 ||
		list.Parameters[0].ParameterID != "id:10" || list.Parameters[1].ParameterID != "id:20" {
		t.Fatalf("param.list result = %+v", list)
	}
	listsA := agentA.paramListRecords()
	listsB := agentB.paramListRecords()
	if len(listsA) != 0 {
		t.Fatalf("agent-a received param.list: %+v", listsA)
	}
	if len(listsB) != 1 || listsB[0].InstanceID != "node-inst-1" {
		t.Fatalf("agent-b param.list payloads = %+v", listsB)
	}

	index := 0
	payloadID := "id:10"
	getMsg := request(t, client, proto.TypeParamGet, session.SessionID, &proto.ParamGet{
		InstanceID: info.InstanceID, Index: &index, ParameterID: payloadID,
	})
	got, ok := getMsg.Result.(*proto.ParamValue)
	if !ok || got == nil {
		t.Fatalf("param.get result = %#v", getMsg.Result)
	}
	if got.InstanceID != info.InstanceID || got.Index != 0 || got.ParameterID != "id:10" ||
		got.Value != 0.5 || got.Display != "0 dB" {
		t.Fatalf("param.get result = %+v", got)
	}
	getsB := agentB.paramGetRecords()
	if len(getsB) != 1 || getsB[0].InstanceID != "node-inst-1" ||
		getsB[0].Index == nil || *getsB[0].Index != 0 || getsB[0].ParameterID != "id:10" {
		t.Fatalf("agent-b param.get payloads = %+v", getsB)
	}
	if len(agentA.paramGetRecords()) != 0 {
		t.Fatal("agent-a received param.get")
	}

	setMsg := request(t, client, proto.TypeParamSet, session.SessionID, &proto.ParamSet{
		InstanceID: info.InstanceID, ParameterID: "id:10", Value: 0.25,
	})
	set, ok := setMsg.Result.(*proto.ParamValue)
	if !ok || set == nil {
		t.Fatalf("param.set result = %#v", setMsg.Result)
	}
	if set.InstanceID != info.InstanceID || set.ParameterID != "id:10" ||
		set.Value != 0.25 || set.Display != "-6 dB" {
		t.Fatalf("param.set result = %+v", set)
	}
	setsB := agentB.paramSetRecords()
	if len(setsB) != 1 || setsB[0].InstanceID != "node-inst-1" ||
		setsB[0].ParameterID != "id:10" || setsB[0].Value != 0.25 {
		t.Fatalf("agent-b param.set payloads = %+v", setsB)
	}
	if len(agentA.paramSetRecords()) != 0 {
		t.Fatal("agent-a received param.set")
	}
}

func TestPWN202DaemonParamErrorsValidationAndTimeout(t *testing.T) {
	t.Run("ownership and instance errors", func(t *testing.T) {
		tc := startTestDaemon(t, daemon.Options{})
		agent := newAgentStub(t, tc, "agent-1", gainCatalog("/plugins/gain.clap"), agentHooks{})
		owner, _ := registerClient(t, tc, "ctl-owner")
		other, _ := registerClient(t, tc, "ctl-other")
		session := createSession(t, owner, "owned")
		info := createInstance(t, owner, session.SessionID, gainCreate("/plugins/gain.clap"))

		expectRequestError(t, other, proto.TypeParamList, session.SessionID,
			&proto.ParamList{InstanceID: info.InstanceID}, proto.ErrorCodePermissionDenied)
		expectRequestError(t, other, proto.TypeParamGet, session.SessionID,
			&proto.ParamGet{InstanceID: info.InstanceID, ParameterID: "id:1"}, proto.ErrorCodePermissionDenied)
		expectRequestError(t, other, proto.TypeParamSet, session.SessionID,
			&proto.ParamSet{InstanceID: info.InstanceID, ParameterID: "id:1", Value: 0.5}, proto.ErrorCodePermissionDenied)
		expectRequestError(t, owner, proto.TypeParamList, "missing-session",
			&proto.ParamList{InstanceID: info.InstanceID}, proto.ErrorCodeUnknownSession)
		expectRequestError(t, owner, proto.TypeParamList, session.SessionID,
			&proto.ParamList{InstanceID: "missing-instance"}, proto.ErrorCodeUnknownInstance)
		expectRequestError(t, owner, proto.TypeParamGet, session.SessionID,
			&proto.ParamGet{InstanceID: "missing-instance", ParameterID: "id:1"}, proto.ErrorCodeUnknownInstance)
		expectRequestError(t, owner, proto.TypeParamSet, session.SessionID,
			&proto.ParamSet{InstanceID: "missing-instance", ParameterID: "id:1", Value: 0.5}, proto.ErrorCodeUnknownInstance)

		// An instance from another session is unknown even when referenced
		// through the caller's own session.
		otherSession := createSession(t, other, "other-owned")
		expectRequestError(t, other, proto.TypeParamList, otherSession.SessionID,
			&proto.ParamList{InstanceID: info.InstanceID}, proto.ErrorCodeUnknownInstance)
		expectRequestError(t, other, proto.TypeParamGet, otherSession.SessionID,
			&proto.ParamGet{InstanceID: info.InstanceID, ParameterID: "id:1"}, proto.ErrorCodeUnknownInstance)
		expectRequestError(t, other, proto.TypeParamSet, otherSession.SessionID,
			&proto.ParamSet{InstanceID: info.InstanceID, ParameterID: "id:1", Value: 0.5}, proto.ErrorCodeUnknownInstance)

		request(t, owner, proto.TypeInstanceDestroy, session.SessionID, &proto.InstanceDestroy{InstanceID: info.InstanceID})
		expectRequestError(t, owner, proto.TypeParamList, session.SessionID,
			&proto.ParamList{InstanceID: info.InstanceID}, proto.ErrorCodeUnknownInstance)
		if len(agent.paramListRecords()) != 0 || len(agent.paramGetRecords()) != 0 || len(agent.paramSetRecords()) != 0 {
			t.Fatal("rejected requests were forwarded to the agent")
		}
	})

	t.Run("result validation", func(t *testing.T) {
		cases := []struct {
			name  string
			hooks agentHooks
			typ   proto.MessageType
			input any
		}{
			{
				name: "list instance mismatch",
				hooks: agentHooks{paramList: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
					return &proto.ParamListResult{InstanceID: "other-instance", Parameters: []proto.ParamInfo{}}, nil, true
				}},
				typ:   proto.TypeParamList,
				input: &proto.ParamList{InstanceID: "inst-1"},
			},
			{
				name: "get instance mismatch",
				hooks: agentHooks{paramGet: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
					return &proto.ParamValue{InstanceID: "other-instance", ParameterID: "id:1", Value: 0.5}, nil, true
				}},
				typ:   proto.TypeParamGet,
				input: &proto.ParamGet{InstanceID: "inst-1", ParameterID: "id:1"},
			},
			{
				name: "get parameter mismatch",
				hooks: agentHooks{paramGet: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
					return &proto.ParamValue{InstanceID: "node-inst-1", ParameterID: "id:2", Value: 0.5}, nil, true
				}},
				typ:   proto.TypeParamGet,
				input: &proto.ParamGet{InstanceID: "inst-1", ParameterID: "id:1"},
			},
			{
				name: "set index mismatch",
				hooks: agentHooks{paramSet: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
					return &proto.ParamValue{InstanceID: "node-inst-1", Index: 1, ParameterID: "id:1", Value: 0.5}, nil, true
				}},
				typ:   proto.TypeParamSet,
				input: &proto.ParamSet{InstanceID: "inst-1", Index: intPtr(0), ParameterID: "id:1", Value: 0.5},
			},
			{
				name: "plugin error passthrough",
				hooks: agentHooks{paramSet: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
					return nil, &proto.Error{Code: proto.ErrorCodeParameterReadOnly, Message: "read only"}, true
				}},
				typ:   proto.TypeParamSet,
				input: &proto.ParamSet{InstanceID: "inst-1", ParameterID: "id:1", Value: 0.5},
			},
		}
		for _, tcCase := range cases {
			t.Run(tcCase.name, func(t *testing.T) {
				tc := startTestDaemon(t, daemon.Options{})
				newAgentStub(t, tc, "agent-1", gainCatalog("/plugins/gain.clap"), tcCase.hooks)
				client, _ := registerClient(t, tc, "ctl-1")
				session := createSession(t, client, "params")
				info := createInstance(t, client, session.SessionID, gainCreate("/plugins/gain.clap"))
				payload := tcCase.input
				switch p := payload.(type) {
				case *proto.ParamList:
					p.InstanceID = info.InstanceID
				case *proto.ParamGet:
					p.InstanceID = info.InstanceID
				case *proto.ParamSet:
					p.InstanceID = info.InstanceID
				}
				want := proto.ErrorCodeInvalidMessage
				if tcCase.name == "plugin error passthrough" {
					want = proto.ErrorCodeParameterReadOnly
				}
				expectRequestError(t, client, tcCase.typ, session.SessionID, payload, want)
			})
		}
	})

	t.Run("timeout", func(t *testing.T) {
		release := make(chan struct{})
		tc := startTestDaemon(t, daemon.Options{RequestTimeout: 80 * time.Millisecond})
		newAgentStub(t, tc, "agent-1", gainCatalog("/plugins/gain.clap"), agentHooks{
			paramGet: func(ctx context.Context, _ *proto.Message) (any, *proto.Error, bool) {
				select {
				case <-release:
					return nil, &proto.Error{Code: proto.ErrorCodeTimeout, Message: "released"}, true
				case <-ctx.Done():
					return nil, &proto.Error{Code: proto.ErrorCodeTimeout, Message: "slow"}, true
				}
			},
		})
		client, _ := registerClient(t, tc, "ctl-1")
		session := createSession(t, client, "timeout")
		info := createInstance(t, client, session.SessionID, gainCreate("/plugins/gain.clap"))
		expectRequestError(t, client, proto.TypeParamGet, session.SessionID,
			&proto.ParamGet{InstanceID: info.InstanceID, ParameterID: "id:1"}, proto.ErrorCodeTimeout)
		close(release)
	})
}

func intPtr(v int) *int { return &v }
