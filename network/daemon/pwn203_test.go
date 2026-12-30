package daemon_test

import (
	"context"
	"testing"
	"time"

	"github.com/nyarla/plugwith/network/daemon"
	"github.com/nyarla/plugwith/network/proto"
)

func requireNoParamChangedEvent(t *testing.T, connEvents <-chan *proto.Message, wait time.Duration) {
	t.Helper()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		select {
		case msg, ok := <-connEvents:
			if !ok {
				return
			}
			if msg != nil && msg.Type == proto.TypeEventParamChanged {
				t.Fatalf("unexpected event.param_changed: %#v", msg)
			}
		case <-timer.C:
			return
		}
	}
}

func TestPWN203DaemonMapsAndValidatesParamChangedEvents(t *testing.T) {
	tc := startTestDaemon(t, daemon.Options{})
	agent := newAgentStub(t, tc, "agent-1", gainCatalog("/plugins/gain.clap"), agentHooks{})
	otherAgent := newAgentStub(t, tc, "agent-2", gainCatalog("/plugins/gain.clap"), agentHooks{})
	owner, _ := registerClient(t, tc, "ctl-owner")
	other, _ := registerClient(t, tc, "ctl-other")

	session := createSession(t, owner, "events")
	info := createInstance(t, owner, session.SessionID, gainCreate("/plugins/gain.clap"))
	if info.InstanceID == "" {
		t.Fatal("instance id is empty")
	}

	index := 1
	if err := agent.conn.SendEvent(context.Background(), proto.TypeEventParamChanged, session.SessionID,
		&proto.EventParamChanged{
			InstanceID:  "node-inst-1",
			ParameterID: "id:1",
			Value:       0.25,
			Index:       &index,
			Display:     "-12.00 dB",
		}); err != nil {
		t.Fatalf("SendEvent valid: %v", err)
	}
	select {
	case msg := <-owner.Events():
		if msg == nil || msg.Type != proto.TypeEventParamChanged || msg.SessionID != session.SessionID {
			t.Fatalf("forwarded event message = %#v", msg)
		}
		event, ok := msg.Payload.(*proto.EventParamChanged)
		if !ok || event == nil || event.InstanceID != info.InstanceID ||
			event.ParameterID != "id:1" || event.Value != 0.25 ||
			event.Index == nil || *event.Index != 1 || event.Display != "-12.00 dB" {
			t.Fatalf("forwarded event payload = %#v, want daemon instance %q", msg.Payload, info.InstanceID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for forwarded event.param_changed")
	}

	// Unknown node-local instance IDs must be discarded.
	if err := agent.conn.SendEvent(context.Background(), proto.TypeEventParamChanged, session.SessionID,
		&proto.EventParamChanged{
			InstanceID:  "unknown-node-instance",
			ParameterID: "id:1",
			Value:       0.5,
		}); err != nil {
		t.Fatalf("SendEvent unknown instance: %v", err)
	}
	requireNoParamChangedEvent(t, owner.Events(), 80*time.Millisecond)

	// An instance from a different agent node must not match even when the
	// node-local instance ID string is identical.
	if err := otherAgent.conn.SendEvent(context.Background(), proto.TypeEventParamChanged, session.SessionID,
		&proto.EventParamChanged{
			InstanceID:  "node-inst-1",
			ParameterID: "id:1",
			Value:       0.5,
		}); err != nil {
		t.Fatalf("SendEvent wrong node: %v", err)
	}
	requireNoParamChangedEvent(t, owner.Events(), 80*time.Millisecond)

	// Non-owner control clients must not receive the event.
	requireNoParamChangedEvent(t, other.Events(), 50*time.Millisecond)

	// Events for a stopped instance are discarded.
	request(t, owner, proto.TypeInstanceDestroy, session.SessionID, &proto.InstanceDestroy{InstanceID: info.InstanceID})
	if err := agent.conn.SendEvent(context.Background(), proto.TypeEventParamChanged, session.SessionID,
		&proto.EventParamChanged{
			InstanceID:  "node-inst-1",
			ParameterID: "id:1",
			Value:       0.5,
		}); err != nil {
		t.Fatalf("SendEvent stopped instance: %v", err)
	}
	requireNoParamChangedEvent(t, owner.Events(), 80*time.Millisecond)

	// Events for a stopped session are discarded.
	info2 := createInstance(t, owner, session.SessionID, gainCreate("/plugins/gain.clap"))
	if err := agent.conn.SendEvent(context.Background(), proto.TypeEventParamChanged, session.SessionID,
		&proto.EventParamChanged{
			InstanceID:  "node-inst-1",
			ParameterID: "id:1",
			Value:       0.75,
		}); err != nil {
		t.Fatalf("SendEvent second instance: %v", err)
	}
	select {
	case msg := <-owner.Events():
		if msg == nil || msg.Type != proto.TypeEventParamChanged {
			t.Fatalf("second forwarded event message = %#v", msg)
		}
		event, ok := msg.Payload.(*proto.EventParamChanged)
		if !ok || event == nil || event.InstanceID != info2.InstanceID || event.Value != 0.75 {
			t.Fatalf("second forwarded event payload = %#v", msg.Payload)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for second forwarded event")
	}
	request(t, owner, proto.TypeSessionClose, session.SessionID, &proto.SessionClose{Reason: "done"})
	if err := agent.conn.SendEvent(context.Background(), proto.TypeEventParamChanged, session.SessionID,
		&proto.EventParamChanged{
			InstanceID:  "node-inst-1",
			ParameterID: "id:1",
			Value:       0.5,
		}); err != nil {
		t.Fatalf("SendEvent stopped session: %v", err)
	}
	requireNoParamChangedEvent(t, owner.Events(), 80*time.Millisecond)
}
