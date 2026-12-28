package daemon_test

import (
	"context"
	"testing"

	"github.com/nyarla/plugwith/network/daemon"
	"github.com/nyarla/plugwith/network/proto"
)

func TestPWN301DaemonResolvesAudioChannelsFromRealPorts(t *testing.T) {
	pluginHostEndpoint := &proto.UDPEndpoint{Host: "127.0.0.1", Port: 25001}
	clientEndpoint := &proto.UDPEndpoint{Host: "127.0.0.1", Port: 26001}
	cases := []struct {
		name               string
		ports              proto.AudioPorts
		payload            *proto.ConnectionCreate
		wantIn, wantOut    uint16
		wantSymmetric      uint16
		wantOpenAudioInNil bool
	}{
		{
			name:          "omitted channels resolve 2/2 from instance",
			ports:         proto.AudioPorts{AudioIn: 2, AudioOut: 2},
			payload:       &proto.ConnectionCreate{Media: proto.MediaAudio, SampleRate: 48000, FramesPerPacket: 128},
			wantIn:        2,
			wantOut:       2,
			wantSymmetric: 2,
		},
		{
			name:          "omitted channels resolve 1/2 from instance",
			ports:         proto.AudioPorts{AudioIn: 1, AudioOut: 2},
			payload:       &proto.ConnectionCreate{Media: proto.MediaAudio, SampleRate: 48000, FramesPerPacket: 128},
			wantIn:        1,
			wantOut:       2,
			wantSymmetric: 0,
		},
		{
			name:          "omitted channels resolve 2/1 from instance",
			ports:         proto.AudioPorts{AudioIn: 2, AudioOut: 1},
			payload:       &proto.ConnectionCreate{Media: proto.MediaAudio, SampleRate: 48000, FramesPerPacket: 128},
			wantIn:        2,
			wantOut:       1,
			wantSymmetric: 0,
		},
		{
			name:          "omitted channels resolve 0/2 generator from instance",
			ports:         proto.AudioPorts{AudioIn: 0, AudioOut: 2},
			payload:       &proto.ConnectionCreate{Media: proto.MediaAudio, SampleRate: 48000, FramesPerPacket: 128},
			wantIn:        0,
			wantOut:       2,
			wantSymmetric: 0,
		},
		{
			name:          "omitted channels resolve 2/0 sink from instance",
			ports:         proto.AudioPorts{AudioIn: 2, AudioOut: 0},
			payload:       &proto.ConnectionCreate{Media: proto.MediaAudio, SampleRate: 48000, FramesPerPacket: 128},
			wantIn:        2,
			wantOut:       0,
			wantSymmetric: 0,
		},
		{
			name:          "omitted channels resolve 0/1 with single-channel MTU boundary",
			ports:         proto.AudioPorts{AudioIn: 0, AudioOut: 1},
			payload:       &proto.ConnectionCreate{Media: proto.MediaAudio, SampleRate: 48000, FramesPerPacket: 292},
			wantIn:        0,
			wantOut:       1,
			wantSymmetric: 0,
		},
		{
			name:          "explicit legacy symmetric channels preserved",
			ports:         proto.AudioPorts{AudioIn: 2, AudioOut: 2},
			payload:       &proto.ConnectionCreate{Media: proto.MediaAudio, Channels: 2, SampleRate: 48000, FramesPerPacket: 64},
			wantIn:        2,
			wantOut:       2,
			wantSymmetric: 2,
		},
		{
			name:  "explicit asymmetric channels with custom frames",
			ports: proto.AudioPorts{AudioIn: 1, AudioOut: 2},
			payload: &proto.ConnectionCreate{
				Media: proto.MediaAudio, AudioIn: pwn104Port(1), AudioOut: pwn104Port(2),
				SampleRate: 48000, FramesPerPacket: 64,
			},
			wantIn:        1,
			wantOut:       2,
			wantSymmetric: 0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tcDaemon := startTestDaemon(t, daemon.Options{})
			rec := &nodeCallRecorder{}
			agent := newTestNodeWithRecorder(t, tcDaemon, rec, "agent", proto.RoleAgent, "agent-1", nil,
				[]proto.CatalogEntry{{Format: proto.FormatCLAP, Name: "Test", Path: "/plugins/test.clap"}},
				pluginHostEndpoint, testNodeHooks{
					instanceCreate: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
						return pwn104Info(proto.FormatCLAP, "test-id", tc.ports, pluginHostEndpoint), nil, true
					},
				})
			client := newTestNodeWithRecorder(t, tcDaemon, rec, "client", proto.RoleCtl, "ctl-1", clientEndpoint, nil, nil, testNodeHooks{})
			_ = agent
			session := createSession(t, client.conn, "pwn301")
			info := createInstance(t, client.conn, session.SessionID, &proto.InstanceCreate{
				Plugin: proto.PluginSelection{Path: "/plugins/test.clap"},
			})
			payload := *tc.payload
			payload.Source = proto.EndpointRef{NodeID: client.id()}
			payload.Destination = proto.EndpointRef{InstanceID: info.InstanceID}
			msg := request(t, client.conn, proto.TypeConnectionCreate, session.SessionID, &payload)
			created, ok := msg.Result.(*proto.ConnectionInfo)
			if !ok || created == nil || created.State != proto.StreamStarted {
				t.Fatalf("connection.create result = %#v", msg.Result)
			}
			opens := rec.ofType(proto.TypeStreamOpen)
			if len(opens) != 1 || opens[0].open == nil {
				t.Fatalf("stream.open calls = %#v", opens)
			}
			open := opens[0].open
			if open.Media != proto.MediaAudio || open.Channels != tc.wantSymmetric ||
				open.AudioIn == nil || *open.AudioIn != tc.wantIn ||
				open.AudioOut == nil || *open.AudioOut != tc.wantOut ||
				open.SampleRate != 48000 || open.FramesPerPacket != payload.FramesPerPacket {
				t.Fatalf("stream.open = %+v, want audio %d/%d symmetric=%d", open, tc.wantIn, tc.wantOut, tc.wantSymmetric)
			}
			snap, ok := tcDaemon.srv.Connection(created.ConnectionID)
			if !ok {
				t.Fatalf("connection %q not found", created.ConnectionID)
			}
			if snap.AudioIn != tc.wantIn || snap.AudioOut != tc.wantOut || snap.Channels != tc.wantSymmetric {
				t.Fatalf("connection snapshot = %+v", snap)
			}
			request(t, client.conn, proto.TypeConnectionRemove, session.SessionID, &proto.ConnectionRemove{ConnectionID: created.ConnectionID})
		})
	}
}

func TestPWN301DaemonRejectsInvalidAudioNegotiation(t *testing.T) {
	pluginHostEndpoint := &proto.UDPEndpoint{Host: "127.0.0.1", Port: 25002}
	clientEndpoint := &proto.UDPEndpoint{Host: "127.0.0.1", Port: 26002}
	cases := []struct {
		name     string
		ports    proto.AudioPorts
		build    func(*proto.InstanceInfo, *testNode) *proto.ConnectionCreate
		wantCode proto.ErrorCode
	}{
		{
			name:  "1/2 plugin rejects 2/2 channels",
			ports: proto.AudioPorts{AudioIn: 1, AudioOut: 2},
			build: func(info *proto.InstanceInfo, client *testNode) *proto.ConnectionCreate {
				return &proto.ConnectionCreate{
					Source: proto.EndpointRef{NodeID: client.id()}, Destination: proto.EndpointRef{InstanceID: info.InstanceID},
					Media: proto.MediaAudio, AudioIn: pwn104Port(2), AudioOut: pwn104Port(2),
					SampleRate: 48000, FramesPerPacket: 128,
				}
			},
			wantCode: proto.ErrorCodeInvalidMessage,
		},
		{
			name:  "zero in and zero out rejected",
			ports: proto.AudioPorts{AudioIn: 1, AudioOut: 2},
			build: func(info *proto.InstanceInfo, client *testNode) *proto.ConnectionCreate {
				return &proto.ConnectionCreate{
					Source: proto.EndpointRef{NodeID: client.id()}, Destination: proto.EndpointRef{InstanceID: info.InstanceID},
					Media: proto.MediaAudio, AudioIn: pwn104Port(0), AudioOut: pwn104Port(0),
					SampleRate: 48000, FramesPerPacket: 128,
				}
			},
			wantCode: proto.ErrorCodeInvalidMessage,
		},
		{
			name:  "sample rate mismatch",
			ports: proto.AudioPorts{AudioIn: 1, AudioOut: 2},
			build: func(info *proto.InstanceInfo, client *testNode) *proto.ConnectionCreate {
				return &proto.ConnectionCreate{
					Source: proto.EndpointRef{NodeID: client.id()}, Destination: proto.EndpointRef{InstanceID: info.InstanceID},
					Media: proto.MediaAudio, AudioIn: pwn104Port(1), AudioOut: pwn104Port(2),
					SampleRate: 44100, FramesPerPacket: 128,
				}
			},
			wantCode: proto.ErrorCodeSampleRateMismatch,
		},
		{
			name:  "frames per packet exceeds MTU for resolved channels",
			ports: proto.AudioPorts{AudioIn: 1, AudioOut: 2},
			build: func(info *proto.InstanceInfo, client *testNode) *proto.ConnectionCreate {
				return &proto.ConnectionCreate{
					Source: proto.EndpointRef{NodeID: client.id()}, Destination: proto.EndpointRef{InstanceID: info.InstanceID},
					Media: proto.MediaAudio, AudioIn: pwn104Port(1), AudioOut: pwn104Port(2),
					SampleRate: 48000, FramesPerPacket: 147,
				}
			},
			wantCode: proto.ErrorCodeInvalidMessage,
		},
		{
			name:  "frames per packet exceeds MTU after omitted channel resolution",
			ports: proto.AudioPorts{AudioIn: 8, AudioOut: 8},
			build: func(info *proto.InstanceInfo, client *testNode) *proto.ConnectionCreate {
				return &proto.ConnectionCreate{
					Source: proto.EndpointRef{NodeID: client.id()}, Destination: proto.EndpointRef{InstanceID: info.InstanceID},
					Media: proto.MediaAudio, SampleRate: 48000, FramesPerPacket: 128,
				}
			},
			wantCode: proto.ErrorCodeInvalidMessage,
		},
		{
			name:  "no audio ports rejected",
			ports: proto.AudioPorts{MidiIn: 1, MidiOut: 1},
			build: func(info *proto.InstanceInfo, client *testNode) *proto.ConnectionCreate {
				return &proto.ConnectionCreate{
					Source: proto.EndpointRef{NodeID: client.id()}, Destination: proto.EndpointRef{InstanceID: info.InstanceID},
					Media: proto.MediaAudio, SampleRate: 48000, FramesPerPacket: 128,
				}
			},
			wantCode: proto.ErrorCodePortNotFound,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tcDaemon := startTestDaemon(t, daemon.Options{})
			rec := &nodeCallRecorder{}
			_ = newTestNodeWithRecorder(t, tcDaemon, rec, "agent", proto.RoleAgent, "agent-1", nil,
				[]proto.CatalogEntry{{Format: proto.FormatCLAP, Name: "Test", Path: "/plugins/test.clap"}},
				pluginHostEndpoint, testNodeHooks{
					instanceCreate: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
						return pwn104Info(proto.FormatCLAP, "test-id", tc.ports, pluginHostEndpoint), nil, true
					},
				})
			client := newTestNodeWithRecorder(t, tcDaemon, rec, "client", proto.RoleCtl, "ctl-1", clientEndpoint, nil, nil, testNodeHooks{})
			session := createSession(t, client.conn, "pwn301-invalid")
			info := createInstance(t, client.conn, session.SessionID, &proto.InstanceCreate{
				Plugin: proto.PluginSelection{Path: "/plugins/test.clap"},
			})
			payload := tc.build(info, client)
			expectRequestError(t, client.conn, proto.TypeConnectionCreate, session.SessionID, payload, tc.wantCode)
			if got := rec.ofType(proto.TypeStreamOpen); len(got) != 0 {
				t.Fatalf("stream.open called on rejected connection: %#v", got)
			}
			if len(tcDaemon.srv.Connections()) != 0 {
				t.Fatalf("connections after rejection = %#v", tcDaemon.srv.Connections())
			}
		})
	}
}
