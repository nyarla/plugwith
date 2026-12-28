package daemon_test

import (
	"context"
	"testing"
	"time"

	"github.com/nyarla/plugwith/network/daemon"
	"github.com/nyarla/plugwith/network/proto"
)

func pwn307Info(ports proto.AudioPorts, endpoint *proto.UDPEndpoint) *proto.InstanceInfo {
	return pwn104Info(proto.FormatCLAP, "pwn307-clap-id", ports, endpoint)
}

func TestPWN307DaemonAudioAndMIDIConnectionsCoexist(t *testing.T) {
	tc := startTestDaemon(t, daemon.Options{})
	clientEndpoint := &proto.UDPEndpoint{Host: "127.0.0.1", Port: 26307}
	pluginHostEndpoint := &proto.UDPEndpoint{Host: "127.0.0.1", Port: 25307}
	ports := proto.AudioPorts{AudioIn: 2, AudioOut: 2, MidiIn: 1, MidiOut: 1}
	rec := &nodeCallRecorder{}
	newTestNodeWithRecorder(t, tc, rec, "agent", proto.RoleAgent, "agent-1", nil,
		gainCatalog("/plugins/gain.clap"), pluginHostEndpoint, testNodeHooks{
			instanceCreate: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
				return pwn307Info(ports, pluginHostEndpoint), nil, true
			},
		})
	client := newTestNodeWithRecorder(t, tc, rec, "client", proto.RoleCtl, "ctl-1", clientEndpoint, nil, nil, testNodeHooks{})
	session := createSession(t, client.conn, "pwn307")
	info := createInstance(t, client.conn, session.SessionID, &proto.InstanceCreate{
		Plugin: proto.PluginSelection{Format: proto.FormatCLAP, Path: "/plugins/gain.clap"},
	})

	audioPayload := &proto.ConnectionCreate{
		Source:          proto.EndpointRef{NodeID: client.id()},
		Destination:     proto.EndpointRef{InstanceID: info.InstanceID},
		Media:           proto.MediaAudio,
		SampleRate:      48000,
		FramesPerPacket: 128,
	}
	msg := request(t, client.conn, proto.TypeConnectionCreate, session.SessionID, audioPayload)
	audioCreated, ok := msg.Result.(*proto.ConnectionInfo)
	if !ok || audioCreated == nil || audioCreated.State != proto.StreamStarted {
		t.Fatalf("audio connection.create result = %#v", msg.Result)
	}

	midiPayload := &proto.ConnectionCreate{
		Source:          proto.EndpointRef{NodeID: client.id()},
		Destination:     proto.EndpointRef{InstanceID: info.InstanceID, Port: "midi_in"},
		Media:           proto.MediaMIDI,
		SampleRate:      48000,
		FramesPerPacket: 128,
	}
	msg = request(t, client.conn, proto.TypeConnectionCreate, session.SessionID, midiPayload)
	midiCreated, ok := msg.Result.(*proto.ConnectionInfo)
	if !ok || midiCreated == nil || midiCreated.State != proto.StreamStarted {
		t.Fatalf("MIDI connection.create result = %#v", msg.Result)
	}
	if midiCreated.ConnectionID == audioCreated.ConnectionID || midiCreated.StreamID == audioCreated.StreamID {
		t.Fatalf("audio and MIDI connection IDs conflict: audio=%+v midi=%+v", audioCreated, midiCreated)
	}

	opens := rec.ofType(proto.TypeStreamOpen)
	if len(opens) != 2 || opens[0].open == nil || opens[1].open == nil {
		t.Fatalf("stream.open calls = %#v", opens)
	}
	if opens[0].open.Media != proto.MediaAudio || opens[0].open.StreamID != audioCreated.StreamID ||
		opens[1].open.Media != proto.MediaMIDI || opens[1].open.StreamID != midiCreated.StreamID {
		t.Fatalf("stream.open payloads = %+v / %+v", opens[0].open, opens[1].open)
	}
	if got, want := rec.labelsForTypes(proto.TypeStreamStart),
		[]string{"agent:stream.start", "client:stream.start", "agent:stream.start", "client:stream.start"}; !connectionRefsEqual(got, want...) {
		t.Fatalf("stream.start order = %#v, want %#v", got, want)
	}

	conns := tc.srv.Connections()
	if len(conns) != 2 {
		t.Fatalf("connections = %#v, want audio and MIDI", conns)
	}
	var sawAudio, sawMIDI bool
	for _, conn := range conns {
		if conn.State != proto.StreamStarted {
			t.Fatalf("connection state = %+v", conn)
		}
		switch conn.Media {
		case proto.MediaAudio:
			sawAudio = true
			if conn.AudioIn != 2 || conn.AudioOut != 2 || conn.Channels != 2 {
				t.Fatalf("audio connection = %+v", conn)
			}
		case proto.MediaMIDI:
			sawMIDI = true
			if conn.AudioIn != 0 || conn.AudioOut != 0 || conn.Channels != 0 {
				t.Fatalf("MIDI connection = %+v", conn)
			}
		default:
			t.Fatalf("unexpected connection media %q", conn.Media)
		}
	}
	if !sawAudio || !sawMIDI {
		t.Fatalf("connections missing media: %#v", conns)
	}

	// Duplicate streams of the same media for the same instance are conflicts.
	expectRequestError(t, client.conn, proto.TypeConnectionCreate, session.SessionID, audioPayload, proto.ErrorCodeConnectionConflict)
	expectRequestError(t, client.conn, proto.TypeConnectionCreate, session.SessionID, midiPayload, proto.ErrorCodeConnectionConflict)
	if got := rec.ofType(proto.TypeStreamOpen); len(got) != 2 {
		t.Fatalf("stream.open calls after conflicts = %#v", got)
	}
	if conns := tc.srv.Connections(); len(conns) != 2 {
		t.Fatalf("connections after conflicts = %#v", conns)
	}

	// Removing one media connection closes only its stream and leaves the other.
	request(t, client.conn, proto.TypeConnectionRemove, session.SessionID, &proto.ConnectionRemove{ConnectionID: audioCreated.ConnectionID})
	closes := rec.ofType(proto.TypeStreamClose)
	if len(closes) != 2 || closes[0].close == nil || closes[1].close == nil ||
		closes[0].close.StreamID != audioCreated.StreamID || closes[1].close.StreamID != audioCreated.StreamID {
		t.Fatalf("stream.close calls after audio remove = %#v", closes)
	}
	conns = tc.srv.Connections()
	if len(conns) != 1 || conns[0].Media != proto.MediaMIDI || conns[0].ID != midiCreated.ConnectionID ||
		conns[0].State != proto.StreamStarted {
		t.Fatalf("connections after audio remove = %#v", conns)
	}
	request(t, client.conn, proto.TypeConnectionRemove, session.SessionID, &proto.ConnectionRemove{ConnectionID: midiCreated.ConnectionID})
	if conns := tc.srv.Connections(); len(conns) != 0 {
		t.Fatalf("connections after MIDI remove = %#v", conns)
	}
}

func TestPWN307DaemonMIDIFailureRollbackKeepsAudio(t *testing.T) {
	clientEndpoint := &proto.UDPEndpoint{Host: "127.0.0.1", Port: 26308}
	pluginHostEndpoint := &proto.UDPEndpoint{Host: "127.0.0.1", Port: 25308}
	ports := proto.AudioPorts{AudioIn: 2, AudioOut: 2, MidiIn: 1, MidiOut: 1}

	setup := func(t *testing.T, opts daemon.Options, hooks testNodeHooks) (*testDaemon, *nodeCallRecorder, *testNode, *proto.SessionCreated, *proto.InstanceInfo) {
		t.Helper()
		tc := startTestDaemon(t, opts)
		rec := &nodeCallRecorder{}
		hooks.instanceCreate = func(context.Context, *proto.Message) (any, *proto.Error, bool) {
			return pwn307Info(ports, pluginHostEndpoint), nil, true
		}
		newTestNodeWithRecorder(t, tc, rec, "agent", proto.RoleAgent, "agent-1", nil,
			gainCatalog("/plugins/gain.clap"), pluginHostEndpoint, hooks)
		client := newTestNodeWithRecorder(t, tc, rec, "client", proto.RoleCtl, "ctl-1", clientEndpoint, nil, nil, testNodeHooks{})
		session := createSession(t, client.conn, "pwn307-rollback")
		info := createInstance(t, client.conn, session.SessionID, &proto.InstanceCreate{
			Plugin: proto.PluginSelection{Format: proto.FormatCLAP, Path: "/plugins/gain.clap"},
		})
		audioPayload := &proto.ConnectionCreate{
			Source:          proto.EndpointRef{NodeID: client.id()},
			Destination:     proto.EndpointRef{InstanceID: info.InstanceID},
			Media:           proto.MediaAudio,
			SampleRate:      48000,
			FramesPerPacket: 128,
		}
		msg := request(t, client.conn, proto.TypeConnectionCreate, session.SessionID, audioPayload)
		if created, ok := msg.Result.(*proto.ConnectionInfo); !ok || created == nil || created.State != proto.StreamStarted {
			t.Fatalf("audio connection.create result = %#v", msg.Result)
		}
		return tc, rec, client, session, info
	}

	t.Run("structured open error", func(t *testing.T) {
		tc, rec, client, session, info := setup(t, daemon.Options{}, testNodeHooks{
			open: func(_ context.Context, req *proto.Message) (any, *proto.Error, bool) {
				payload, _ := req.Payload.(*proto.StreamOpen)
				if payload != nil && payload.Media == proto.MediaMIDI {
					return nil, &proto.Error{Code: proto.ErrorCodePortNotFound, Message: "MIDI busy"}, true
				}
				return nil, nil, false
			},
		})
		expectRequestError(t, client.conn, proto.TypeConnectionCreate, session.SessionID, &proto.ConnectionCreate{
			Source:          proto.EndpointRef{NodeID: client.id()},
			Destination:     proto.EndpointRef{InstanceID: info.InstanceID, Port: "midi_in"},
			Media:           proto.MediaMIDI,
			SampleRate:      48000,
			FramesPerPacket: 128,
		}, proto.ErrorCodePortNotFound)
		if conns := tc.srv.Connections(); len(conns) != 1 || conns[0].Media != proto.MediaAudio {
			t.Fatalf("connections after MIDI open error = %#v", conns)
		}
		if got := rec.ofType(proto.TypeStreamClose); len(got) != 0 {
			t.Fatalf("structured open error should not rollback-close: %#v", got)
		}
	})

	t.Run("start timeout rolls back only MIDI", func(t *testing.T) {
		var midiStreamID uint64
		tc, rec, client, session, info := setup(t, daemon.Options{
			RequestTimeout: 120 * time.Millisecond,
			CleanupTimeout: time.Second,
		}, testNodeHooks{
			open: func(_ context.Context, req *proto.Message) (any, *proto.Error, bool) {
				payload, _ := req.Payload.(*proto.StreamOpen)
				if payload != nil && payload.Media == proto.MediaMIDI {
					midiStreamID = payload.StreamID
				}
				return nil, nil, false
			},
			start: func(ctx context.Context, req *proto.Message) (any, *proto.Error, bool) {
				payload, _ := req.Payload.(*proto.StreamStart)
				if payload != nil && midiStreamID != 0 && payload.StreamID == midiStreamID {
					<-ctx.Done()
					return nil, &proto.Error{Code: proto.ErrorCodeTimeout, Message: "late start"}, true
				}
				return nil, nil, false
			},
		})
		expectRequestError(t, client.conn, proto.TypeConnectionCreate, session.SessionID, &proto.ConnectionCreate{
			Source:          proto.EndpointRef{NodeID: client.id()},
			Destination:     proto.EndpointRef{InstanceID: info.InstanceID, Port: "midi_in"},
			Media:           proto.MediaMIDI,
			SampleRate:      48000,
			FramesPerPacket: 128,
		}, proto.ErrorCodeTimeout)
		conns := tc.srv.Connections()
		if len(conns) != 1 || conns[0].Media != proto.MediaAudio || conns[0].State != proto.StreamStarted {
			t.Fatalf("connections after MIDI start timeout = %#v", conns)
		}
		closes := rec.ofType(proto.TypeStreamClose)
		if len(closes) != 1 || closes[0].close == nil || closes[0].close.StreamID != midiStreamID ||
			closes[0].label != "agent" {
			t.Fatalf("rollback stream.close after MIDI timeout = %#v", closes)
		}
	})
}

func TestPWN307DaemonSessionCloseClosesBothMediaConnections(t *testing.T) {
	tc := startTestDaemon(t, daemon.Options{})
	clientEndpoint := &proto.UDPEndpoint{Host: "127.0.0.1", Port: 26309}
	pluginHostEndpoint := &proto.UDPEndpoint{Host: "127.0.0.1", Port: 25309}
	ports := proto.AudioPorts{AudioIn: 2, AudioOut: 2, MidiIn: 1, MidiOut: 1}
	rec := &nodeCallRecorder{}
	newTestNodeWithRecorder(t, tc, rec, "agent", proto.RoleAgent, "agent-1", nil,
		gainCatalog("/plugins/gain.clap"), pluginHostEndpoint, testNodeHooks{
			instanceCreate: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
				return pwn307Info(ports, pluginHostEndpoint), nil, true
			},
		})
	client := newTestNodeWithRecorder(t, tc, rec, "client", proto.RoleCtl, "ctl-1", clientEndpoint, nil, nil, testNodeHooks{})
	session := createSession(t, client.conn, "pwn307-session-close")
	info := createInstance(t, client.conn, session.SessionID, &proto.InstanceCreate{
		Plugin: proto.PluginSelection{Format: proto.FormatCLAP, Path: "/plugins/gain.clap"},
	})
	for _, media := range []proto.MediaType{proto.MediaAudio, proto.MediaMIDI} {
		payload := &proto.ConnectionCreate{
			Source:          proto.EndpointRef{NodeID: client.id()},
			Destination:     proto.EndpointRef{InstanceID: info.InstanceID},
			Media:           media,
			SampleRate:      48000,
			FramesPerPacket: 128,
		}
		msg := request(t, client.conn, proto.TypeConnectionCreate, session.SessionID, payload)
		if created, ok := msg.Result.(*proto.ConnectionInfo); !ok || created == nil {
			t.Fatalf("%s connection.create result = %#v", media, msg.Result)
		}
	}
	request(t, client.conn, proto.TypeSessionClose, session.SessionID, &proto.SessionClose{Reason: "done"})
	if conns := tc.srv.Connections(); len(conns) != 0 {
		t.Fatalf("connections after session.close = %#v", conns)
	}
	closes := rec.ofType(proto.TypeStreamClose)
	if len(closes) != 4 {
		t.Fatalf("stream.close calls after session.close = %#v, want both streams on both nodes", closes)
	}
	seen := map[uint64]int{}
	for _, call := range closes {
		if call.close != nil {
			seen[call.close.StreamID]++
		}
	}
	if seen[1] != 2 || seen[2] != 2 {
		t.Fatalf("stream.close IDs after session.close = %#v, want stream 1 and 2 closed on both nodes", seen)
	}
}
