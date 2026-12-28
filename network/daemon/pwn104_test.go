package daemon_test

import (
	"context"
	"strings"
	"testing"

	"github.com/nyarla/plugwith/network/daemon"
	"github.com/nyarla/plugwith/network/proto"
)

func pwn104Port(v uint16) *uint16 { return &v }

func pwn104Info(format proto.PluginFormat, pluginID string, ports proto.AudioPorts, endpoint *proto.UDPEndpoint) *proto.InstanceInfo {
	return &proto.InstanceInfo{
		InstanceID:      "node-inst-1",
		UDPEndpoint:     cloneTestEndpoint(endpoint),
		Ports:           ports,
		Format:          format,
		Name:            "Test",
		Vendor:          "Test Vendor",
		PluginID:        pluginID,
		SampleRate:      48000,
		FramesPerPacket: 128,
		State:           proto.InstanceCreated,
	}
}

func TestPWN104DaemonResolvesAndForwardsPluginSelection(t *testing.T) {
	t.Run("omitted format and catalog-empty id", func(t *testing.T) {
		tc := startTestDaemon(t, daemon.Options{})
		stub := newAgentStub(t, tc, "agent-1", []proto.CatalogEntry{{
			Format: proto.FormatVST3,
			Name:   "multi",
			Path:   "/plugins/multi.vst3",
		}}, agentHooks{
			create: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
				return pwn104Info(proto.FormatVST3, "class-id",
					proto.AudioPorts{AudioIn: 2, AudioOut: 2},
					&proto.UDPEndpoint{Host: "127.0.0.1", Port: 25000}), nil, true
			},
		})
		client, _ := registerClient(t, tc, "ctl-1")
		session := createSession(t, client, "selection")
		info := createInstance(t, client, session.SessionID, &proto.InstanceCreate{
			Plugin: proto.PluginSelection{Path: "/plugins/multi.vst3", ID: "class-id"},
		})
		if info.Format != proto.FormatVST3 || info.PluginID != "class-id" {
			t.Fatalf("instance info = %+v", info)
		}
		creates := stub.createRecords()
		if len(creates) != 1 {
			t.Fatalf("create records = %#v", creates)
		}
		got := creates[0].Plugin
		if got.Format != proto.FormatVST3 || got.Path != "/plugins/multi.vst3" || got.ID != "class-id" {
			t.Fatalf("forwarded selection = %+v", got)
		}
		sess, _ := tc.srv.Session(session.SessionID)
		if len(sess.Instances) != 1 || sess.Instances[0].Plugin.Format != proto.FormatVST3 ||
			sess.Instances[0].Plugin.Path != "/plugins/multi.vst3" || sess.Instances[0].Plugin.ID != "class-id" {
			t.Fatalf("stored instance selection = %+v", sess.Instances)
		}
	})

	t.Run("id-only with catalog id resolves", func(t *testing.T) {
		tc := startTestDaemon(t, daemon.Options{})
		stub := newAgentStub(t, tc, "agent-1", []proto.CatalogEntry{{
			Format: proto.FormatCLAP,
			ID:     "com.example.effect",
			Name:   "effect",
			Path:   "/plugins/effect.clap",
		}}, agentHooks{
			create: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
				return pwn104Info(proto.FormatCLAP, "com.example.effect",
					proto.AudioPorts{AudioIn: 2, AudioOut: 2},
					&proto.UDPEndpoint{Host: "127.0.0.1", Port: 25000}), nil, true
			},
		})
		client, _ := registerClient(t, tc, "ctl-1")
		session := createSession(t, client, "id-only")
		createInstance(t, client, session.SessionID, &proto.InstanceCreate{
			Plugin: proto.PluginSelection{ID: "com.example.effect"},
		})
		creates := stub.createRecords()
		if len(creates) != 1 {
			t.Fatalf("create records = %#v", creates)
		}
		got := creates[0].Plugin
		if got.Format != proto.FormatCLAP || got.Path != "/plugins/effect.clap" || got.ID != "com.example.effect" {
			t.Fatalf("forwarded selection = %+v", got)
		}
	})

	t.Run("id-only without catalog id rejected with path guidance", func(t *testing.T) {
		tc := startTestDaemon(t, daemon.Options{})
		stub := newAgentStub(t, tc, "agent-1", []proto.CatalogEntry{{
			Format: proto.FormatVST3,
			Path:   "/plugins/multi.vst3",
		}}, agentHooks{})
		client, _ := registerClient(t, tc, "ctl-1")
		session := createSession(t, client, "id-only-reject")
		ctx, cancel := context.WithTimeout(context.Background(), 3e9)
		defer cancel()
		_, err := client.Request(ctx, proto.TypeInstanceCreate, session.SessionID, &proto.InstanceCreate{
			Plugin: proto.PluginSelection{Format: proto.FormatVST3, ID: "class-id"},
		})
		perr, ok := proto.AsError(err)
		if !ok || perr == nil || perr.Code != proto.ErrorCodePluginNotFound || !strings.Contains(perr.Message, "path") {
			t.Fatalf("id-only error = %v, want plugin_not_found with path guidance", err)
		}
		if len(stub.createRecords()) != 0 {
			t.Fatalf("agent received create despite selection failure: %#v", stub.createRecords())
		}
	})

	t.Run("ambiguous selection rejected", func(t *testing.T) {
		tc := startTestDaemon(t, daemon.Options{})
		stub := newAgentStub(t, tc, "agent-1", []proto.CatalogEntry{
			{Format: proto.FormatCLAP, Path: "/plugins/shared.bin"},
			{Format: proto.FormatVST3, Path: "/plugins/shared.bin"},
		}, agentHooks{})
		client, _ := registerClient(t, tc, "ctl-1")
		session := createSession(t, client, "ambiguous")
		expectRequestError(t, client, proto.TypeInstanceCreate, session.SessionID, &proto.InstanceCreate{
			Plugin: proto.PluginSelection{Path: "/plugins/shared.bin"},
		}, proto.ErrorCodeInvalidMessage)
		if len(stub.createRecords()) != 0 {
			t.Fatalf("agent received ambiguous create: %#v", stub.createRecords())
		}
	})

	t.Run("vst2 id rejected with omitted format", func(t *testing.T) {
		tc := startTestDaemon(t, daemon.Options{})
		stub := newAgentStub(t, tc, "agent-1", []proto.CatalogEntry{{
			Format: proto.FormatVST2,
			Path:   "/plugins/effect.so",
		}}, agentHooks{})
		client, _ := registerClient(t, tc, "ctl-1")
		session := createSession(t, client, "vst2-id")
		expectRequestError(t, client, proto.TypeInstanceCreate, session.SessionID, &proto.InstanceCreate{
			Plugin: proto.PluginSelection{Path: "/plugins/effect.so", ID: "forbidden"},
		}, proto.ErrorCodeInvalidMessage)
		if len(stub.createRecords()) != 0 {
			t.Fatalf("agent received forbidden vst2 id: %#v", stub.createRecords())
		}
	})

	t.Run("target node catalog resolution", func(t *testing.T) {
		tc := startTestDaemon(t, daemon.Options{})
		_ = newAgentStub(t, tc, "agent-a", []proto.CatalogEntry{{
			Format: proto.FormatCLAP,
			Path:   "/plugins/a.clap",
		}}, agentHooks{})
		stubB := newAgentStub(t, tc, "agent-b", []proto.CatalogEntry{{
			Format: proto.FormatVST3,
			Path:   "/plugins/b.vst3",
		}}, agentHooks{
			create: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
				return pwn104Info(proto.FormatVST3, "b-id",
					proto.AudioPorts{AudioIn: 2, AudioOut: 2},
					&proto.UDPEndpoint{Host: "127.0.0.1", Port: 25000}), nil, true
			},
		})
		client, _ := registerClient(t, tc, "ctl-1")
		session := createSession(t, client, "target")
		info := createInstance(t, client, session.SessionID, &proto.InstanceCreate{
			Plugin: proto.PluginSelection{Path: "/plugins/b.vst3"},
			Target: &proto.InstanceTarget{NodeID: "agent-b"},
		})
		agentBID, _ := stubB.nodeID.Load().(string)
		if info.NodeID != agentBID {
			t.Fatalf("instance node = %q, want %q", info.NodeID, agentBID)
		}
		creates := stubB.createRecords()
		if len(creates) != 1 || creates[0].Plugin.Format != proto.FormatVST3 || creates[0].Plugin.Path != "/plugins/b.vst3" {
			t.Fatalf("target create records = %#v", creates)
		}
	})
}

func TestPWN104DaemonInstancePortsValidation(t *testing.T) {
	ports := proto.AudioPorts{AudioIn: 1, AudioOut: 2, MidiIn: 1, MidiOut: 0}
	for _, tcCase := range []struct {
		name           string
		channels       proto.AudioPorts
		requestFrames  uint16
		returnedFrames uint16
		wantErr        bool
	}{
		{name: "matching asymmetric ports and MIDI", channels: proto.AudioPorts{AudioIn: 1, AudioOut: 2, MidiIn: 1}},
		{name: "wrong audio channels", channels: proto.AudioPorts{AudioIn: 2, AudioOut: 2}, wantErr: true},
		{name: "wrong MIDI ports", channels: proto.AudioPorts{MidiOut: 1}, wantErr: true},
		{name: "matching requested frames", requestFrames: 64, returnedFrames: 64},
		{name: "wrong requested frames", requestFrames: 64, returnedFrames: 128, wantErr: true},
	} {
		t.Run(tcCase.name, func(t *testing.T) {
			tc := startTestDaemon(t, daemon.Options{})
			stub := newAgentStub(t, tc, "agent-1", []proto.CatalogEntry{{
				Format: proto.FormatVST3,
				Path:   "/plugins/test.vst3",
			}}, agentHooks{
				create: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
					info := pwn104Info(proto.FormatVST3, "id", ports, &proto.UDPEndpoint{Host: "127.0.0.1", Port: 25000})
					if tcCase.returnedFrames != 0 {
						info.FramesPerPacket = tcCase.returnedFrames
					}
					return info, nil, true
				},
			})
			client, _ := registerClient(t, tc, "ctl-1")
			session := createSession(t, client, "ports")
			req := &proto.InstanceCreate{
				Plugin:          proto.PluginSelection{Path: "/plugins/test.vst3"},
				Channels:        tcCase.channels,
				FramesPerPacket: tcCase.requestFrames,
			}
			if tcCase.wantErr {
				expectRequestError(t, client, proto.TypeInstanceCreate, session.SessionID, req, proto.ErrorCodeInvalidMessage)
				if got := stub.closeRecords(); len(got) != 1 {
					t.Fatalf("cleanup session.close records = %#v, want 1", got)
				}
				sess, _ := tc.srv.Session(session.SessionID)
				if len(sess.Instances) != 0 {
					t.Fatalf("instances after rejected create = %#v", sess.Instances)
				}
				return
			}
			info := createInstance(t, client, session.SessionID, req)
			if info.Ports != ports {
				t.Fatalf("info ports = %+v, want %+v", info.Ports, ports)
			}
			if tcCase.requestFrames != 0 && info.FramesPerPacket != tcCase.requestFrames {
				t.Fatalf("info frames = %d, want %d", info.FramesPerPacket, tcCase.requestFrames)
			}
			sess, _ := tc.srv.Session(session.SessionID)
			if len(sess.Instances) != 1 || sess.Instances[0].Ports != ports {
				t.Fatalf("stored ports = %+v, want %+v", sess.Instances, ports)
			}
		})
	}
}

func TestPWN104DaemonConnectionPropagation(t *testing.T) {
	pluginHostEndpoint := &proto.UDPEndpoint{Host: "127.0.0.1", Port: 25000}
	clientEndpoint := &proto.UDPEndpoint{Host: "127.0.0.1", Port: 26000}

	type testCase struct {
		name      string
		ports     proto.AudioPorts
		build     func(client *testNode, info *proto.InstanceInfo) *proto.ConnectionCreate
		wantErr   proto.ErrorCode
		checkOpen func(*testing.T, *proto.StreamOpen)
		checkConn func(*testing.T, daemon.Connection)
	}
	cases := []testCase{
		{
			name:  "asymmetric channels and custom frames",
			ports: proto.AudioPorts{AudioIn: 1, AudioOut: 2},
			build: func(client *testNode, info *proto.InstanceInfo) *proto.ConnectionCreate {
				return &proto.ConnectionCreate{
					Source:          proto.EndpointRef{NodeID: client.id()},
					Destination:     proto.EndpointRef{InstanceID: info.InstanceID},
					Media:           proto.MediaAudio,
					AudioIn:         pwn104Port(1),
					AudioOut:        pwn104Port(2),
					SampleRate:      48000,
					FramesPerPacket: 64,
				}
			},
			checkOpen: func(t *testing.T, open *proto.StreamOpen) {
				t.Helper()
				if open.Media != proto.MediaAudio || open.Channels != 0 ||
					open.AudioIn == nil || *open.AudioIn != 1 ||
					open.AudioOut == nil || *open.AudioOut != 2 ||
					open.SampleRate != 48000 || open.FramesPerPacket != 64 {
					t.Fatalf("stream.open = %+v", open)
				}
				if open.SendEndpoint == nil || *open.SendEndpoint != *clientEndpoint ||
					open.ReceiveEndpoint == nil || *open.ReceiveEndpoint != *pluginHostEndpoint {
					t.Fatalf("stream.open endpoints = send %+v receive %+v", open.SendEndpoint, open.ReceiveEndpoint)
				}
			},
			checkConn: func(t *testing.T, conn daemon.Connection) {
				t.Helper()
				if conn.Media != proto.MediaAudio || conn.AudioIn != 1 || conn.AudioOut != 2 ||
					conn.Channels != 0 || conn.FramesPerPacket != 64 {
					t.Fatalf("connection snapshot = %+v", conn)
				}
			},
		},
		{
			name:  "zero input two output",
			ports: proto.AudioPorts{AudioIn: 0, AudioOut: 2},
			build: func(client *testNode, info *proto.InstanceInfo) *proto.ConnectionCreate {
				return &proto.ConnectionCreate{
					Source:          proto.EndpointRef{NodeID: client.id()},
					Destination:     proto.EndpointRef{InstanceID: info.InstanceID},
					Media:           proto.MediaAudio,
					AudioIn:         pwn104Port(0),
					AudioOut:        pwn104Port(2),
					SampleRate:      48000,
					FramesPerPacket: 128,
				}
			},
			checkOpen: func(t *testing.T, open *proto.StreamOpen) {
				t.Helper()
				if open.Media != proto.MediaAudio || open.Channels != 0 ||
					open.AudioIn == nil || *open.AudioIn != 0 ||
					open.AudioOut == nil || *open.AudioOut != 2 {
					t.Fatalf("stream.open = %+v", open)
				}
			},
			checkConn: func(t *testing.T, conn daemon.Connection) {
				t.Helper()
				if conn.AudioIn != 0 || conn.AudioOut != 2 || conn.Channels != 0 {
					t.Fatalf("connection snapshot = %+v", conn)
				}
			},
		},
		{
			name:  "symmetric legacy channels with independent frames",
			ports: proto.AudioPorts{AudioIn: 2, AudioOut: 2},
			build: func(client *testNode, info *proto.InstanceInfo) *proto.ConnectionCreate {
				return &proto.ConnectionCreate{
					Source:          proto.EndpointRef{NodeID: client.id()},
					Destination:     proto.EndpointRef{InstanceID: info.InstanceID},
					Media:           proto.MediaAudio,
					Channels:        2,
					SampleRate:      48000,
					FramesPerPacket: 64,
				}
			},
			checkOpen: func(t *testing.T, open *proto.StreamOpen) {
				t.Helper()
				if open.Channels != 2 || open.AudioIn == nil || *open.AudioIn != 2 ||
					open.AudioOut == nil || *open.AudioOut != 2 || open.FramesPerPacket != 64 {
					t.Fatalf("stream.open = %+v", open)
				}
			},
			checkConn: func(t *testing.T, conn daemon.Connection) {
				t.Helper()
				if conn.AudioIn != 2 || conn.AudioOut != 2 || conn.Channels != 2 || conn.FramesPerPacket != 64 {
					t.Fatalf("connection snapshot = %+v", conn)
				}
			},
		},
		{
			name:  "midi media stream",
			ports: proto.AudioPorts{AudioIn: 0, AudioOut: 0, MidiIn: 1, MidiOut: 1},
			build: func(client *testNode, info *proto.InstanceInfo) *proto.ConnectionCreate {
				return &proto.ConnectionCreate{
					Source:          proto.EndpointRef{NodeID: client.id()},
					Destination:     proto.EndpointRef{InstanceID: info.InstanceID},
					Media:           proto.MediaMIDI,
					SampleRate:      48000,
					FramesPerPacket: 128,
				}
			},
			checkOpen: func(t *testing.T, open *proto.StreamOpen) {
				t.Helper()
				if open.Media != proto.MediaMIDI || open.Channels != 0 ||
					open.AudioIn != nil || open.AudioOut != nil ||
					open.SampleRate != 48000 || open.FramesPerPacket != 128 {
					t.Fatalf("stream.open = %+v", open)
				}
			},
			checkConn: func(t *testing.T, conn daemon.Connection) {
				t.Helper()
				if conn.Media != proto.MediaMIDI || conn.AudioIn != 0 || conn.AudioOut != 0 || conn.Channels != 0 {
					t.Fatalf("connection snapshot = %+v", conn)
				}
			},
		},
		{
			name:  "wrong audio channels rejected",
			ports: proto.AudioPorts{AudioIn: 1, AudioOut: 2},
			build: func(client *testNode, info *proto.InstanceInfo) *proto.ConnectionCreate {
				return &proto.ConnectionCreate{
					Source:          proto.EndpointRef{NodeID: client.id()},
					Destination:     proto.EndpointRef{InstanceID: info.InstanceID},
					Media:           proto.MediaAudio,
					AudioIn:         pwn104Port(2),
					AudioOut:        pwn104Port(2),
					SampleRate:      48000,
					FramesPerPacket: 128,
				}
			},
			wantErr: proto.ErrorCodeInvalidMessage,
		},
		{
			name:  "midi without plugin ports rejected",
			ports: proto.AudioPorts{AudioIn: 2, AudioOut: 2},
			build: func(client *testNode, info *proto.InstanceInfo) *proto.ConnectionCreate {
				return &proto.ConnectionCreate{
					Source:          proto.EndpointRef{NodeID: client.id()},
					Destination:     proto.EndpointRef{InstanceID: info.InstanceID},
					Media:           proto.MediaMIDI,
					SampleRate:      48000,
					FramesPerPacket: 128,
				}
			},
			wantErr: proto.ErrorCodePortNotFound,
		},
		{
			name:  "midi wrong direction rejected",
			ports: proto.AudioPorts{AudioIn: 0, AudioOut: 0, MidiIn: 1, MidiOut: 0},
			build: func(client *testNode, info *proto.InstanceInfo) *proto.ConnectionCreate {
				return &proto.ConnectionCreate{
					Source:          proto.EndpointRef{NodeID: client.id()},
					Destination:     proto.EndpointRef{InstanceID: info.InstanceID, Port: "midi_out"},
					Media:           proto.MediaMIDI,
					SampleRate:      48000,
					FramesPerPacket: 128,
				}
			},
			wantErr: proto.ErrorCodePortNotFound,
		},
		{
			name:  "unknown instance rejected",
			ports: proto.AudioPorts{AudioIn: 2, AudioOut: 2},
			build: func(client *testNode, info *proto.InstanceInfo) *proto.ConnectionCreate {
				return &proto.ConnectionCreate{
					Source:          proto.EndpointRef{NodeID: client.id()},
					Destination:     proto.EndpointRef{InstanceID: "missing"},
					Media:           proto.MediaAudio,
					AudioIn:         pwn104Port(2),
					AudioOut:        pwn104Port(2),
					SampleRate:      48000,
					FramesPerPacket: 128,
				}
			},
			wantErr: proto.ErrorCodeUnknownInstance,
		},
	}

	for _, tcCase := range cases {
		t.Run(tcCase.name, func(t *testing.T) {
			tc := startTestDaemon(t, daemon.Options{})
			rec := &nodeCallRecorder{}
			format := proto.FormatCLAP
			agent := newTestNodeWithRecorder(t, tc, rec, "agent", proto.RoleAgent, "agent-1", nil, []proto.CatalogEntry{{
				Format: format,
				Name:   "Test",
				Path:   "/plugins/test.clap",
			}}, pluginHostEndpoint, testNodeHooks{
				instanceCreate: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
					return pwn104Info(format, "test-id", tcCase.ports, pluginHostEndpoint), nil, true
				},
			})
			client := newTestNodeWithRecorder(t, tc, rec, "client", proto.RoleCtl, "ctl-1", clientEndpoint, nil, nil, testNodeHooks{})
			session := createSession(t, client.conn, "pwn104")
			info := createInstance(t, client.conn, session.SessionID, &proto.InstanceCreate{
				Plugin: proto.PluginSelection{Path: "/plugins/test.clap"},
			})
			_ = agent
			payload := tcCase.build(client, info)
			if tcCase.wantErr != "" {
				expectRequestError(t, client.conn, proto.TypeConnectionCreate, session.SessionID, payload, tcCase.wantErr)
				if got := rec.ofType(proto.TypeStreamOpen); len(got) != 0 {
					t.Fatalf("stream.open called on rejected connection: %#v", got)
				}
				if len(tc.srv.Connections()) != 0 {
					t.Fatalf("connections after rejection = %#v", tc.srv.Connections())
				}
				return
			}
			msg := request(t, client.conn, proto.TypeConnectionCreate, session.SessionID, payload)
			created, ok := msg.Result.(*proto.ConnectionInfo)
			if !ok || created == nil || created.State != proto.StreamStarted {
				t.Fatalf("connection.create result = %#v", msg.Result)
			}
			opens := rec.ofType(proto.TypeStreamOpen)
			if len(opens) != 1 || opens[0].open == nil {
				t.Fatalf("stream.open calls = %#v", opens)
			}
			if tcCase.checkOpen != nil {
				tcCase.checkOpen(t, opens[0].open)
			}
			snap, ok := tc.srv.Connection(created.ConnectionID)
			if !ok {
				t.Fatalf("connection %q not found", created.ConnectionID)
			}
			if tcCase.checkConn != nil {
				tcCase.checkConn(t, snap)
			}
			request(t, client.conn, proto.TypeConnectionRemove, session.SessionID, &proto.ConnectionRemove{ConnectionID: created.ConnectionID})
		})
	}
}
