package agent_test

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/nyarla/plugwith/internal/clapfixture"
	"github.com/nyarla/plugwith/internal/vst2fixture"
	"github.com/nyarla/plugwith/internal/vst3fixture"
	"github.com/nyarla/plugwith/network/agent"
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/daemon"
	"github.com/nyarla/plugwith/network/proto"
	"github.com/nyarla/plugwith/network/transport"
)

func TestPWN104DaemonAgentIntegrationAllFormats(t *testing.T) {
	requirePWN103Fixtures(t)
	clapPath, err := clapfixture.Build(clapfixture.Spec{Name: "gain", Source: "gain"})
	if err != nil {
		t.Fatalf("build CLAP fixture: %v", err)
	}
	vst2Path, err := vst2fixture.Gain()
	if err != nil {
		t.Fatalf("build VST2 fixture: %v", err)
	}
	vst3Path, err := vst3fixture.BuildVariant("gain")
	if err != nil {
		t.Fatalf("build VST3 fixture: %v", err)
	}
	asymmetricPath, err := vst3fixture.BuildVariant("gain-multibus")
	if err != nil {
		t.Fatalf("build asymmetric VST3 fixture: %v", err)
	}
	pluginHost := builtTestPluginHost(t)

	cases := []struct {
		name     string
		path     string
		format   proto.PluginFormat
		ports    proto.AudioPorts
		frames   uint16
		audioIn  uint16
		audioOut uint16
	}{
		{name: "clap", path: clapPath, format: proto.FormatCLAP, ports: proto.AudioPorts{AudioIn: 2, AudioOut: 2, MidiIn: 1, MidiOut: 1}, frames: 128, audioIn: 2, audioOut: 2},
		{name: "vst2", path: vst2Path, format: proto.FormatVST2, ports: proto.AudioPorts{AudioIn: 2, AudioOut: 2}, frames: 128, audioIn: 2, audioOut: 2},
		{name: "vst3", path: vst3Path, format: proto.FormatVST3, ports: proto.AudioPorts{AudioIn: 2, AudioOut: 2, MidiIn: 1, MidiOut: 1}, frames: 128, audioIn: 2, audioOut: 2},
		{name: "vst3-asymmetric", path: asymmetricPath, format: proto.FormatVST3, ports: proto.AudioPorts{AudioIn: 3, AudioOut: 2, MidiIn: 1, MidiOut: 1}, frames: 64, audioIn: 3, audioOut: 2},
	}

	for _, tcCase := range cases {
		t.Run(tcCase.name, func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatalf("listen: %v", err)
			}
			srv, err := daemon.NewServer(daemon.Options{})
			if err != nil {
				_ = ln.Close()
				t.Fatalf("NewServer: %v", err)
			}
			serveCtx, serveCancel := context.WithCancel(context.Background())
			serveErr := make(chan error, 1)
			go func() { serveErr <- srv.Serve(serveCtx, ln) }()
			t.Cleanup(func() {
				serveCancel()
				_ = srv.Close()
				select {
				case <-serveErr:
				case <-time.After(3 * time.Second):
					t.Errorf("daemon Serve did not stop")
				}
			})
			for srv.Addr() == "" {
				time.Sleep(time.Millisecond)
			}

			cfg := config.DefaultAgentConfig()
			cfg.DaemonURL = srv.URL()
			cfg.NodeID = "agent-pwn104-" + tcCase.name
			cfg.PluginHostPath = pluginHost
			cfg.PluginPaths = []string{tcCase.path}
			cfg.UDP = freeUDPConfig(t)
			opts := testOptions()
			opts.PluginHostStartTimeout = 2 * time.Second
			opts.PluginHostRequestTimeout = time.Second
			opts.InstanceCreateTimeout = 5 * time.Second
			opts.PluginHostShutdownTimeout = 2 * time.Second
			sup, err := agent.Start(context.Background(), cfg, opts)
			if err != nil {
				t.Fatalf("agent.Start: %v", err)
			}
			t.Cleanup(func() {
				if err := sup.Close(); err != nil {
					t.Errorf("agent Close: %v", err)
				}
			})

			ctlCtx, ctlCancel := context.WithTimeout(context.Background(), 5*time.Second)
			ctlConn, err := transport.Dial(ctlCtx, srv.URL(), transport.ClientOptions{
				Handler: func(_ context.Context, req *proto.Message) (any, *proto.Error) {
					switch req.Type {
					case proto.TypeStreamStart:
						payload, _ := req.Payload.(*proto.StreamStart)
						return &proto.StreamStartResult{StreamID: payload.StreamID, State: proto.StreamStarted}, nil
					case proto.TypeStreamClose:
						payload, _ := req.Payload.(*proto.StreamClose)
						return &proto.StreamCloseResult{StreamID: payload.StreamID, State: proto.StreamStopped}, nil
					default:
						return nil, &proto.Error{Code: proto.ErrorCodeUnsupportedMessage, Message: "unsupported"}
					}
				},
			})
			ctlCancel()
			if err != nil {
				t.Fatalf("dial ctl: %v", err)
			}
			t.Cleanup(func() { _ = ctlConn.Close() })
			ctlUDP := freeUDPConfig(t)
			welcomeMsg := requestOK(t, ctlConn, proto.TypeHello, "", &proto.Hello{
				Role:        proto.RoleCtl,
				Name:        "ctl-pwn104",
				UDPEndpoint: &proto.UDPEndpoint{Host: ctlUDP.BindHost, Port: ctlUDP.PortMin},
			})
			welcome, ok := welcomeMsg.Result.(*proto.Welcome)
			if !ok || welcome == nil || welcome.NodeID == "" {
				t.Fatalf("ctl hello result = %#v", welcomeMsg.Result)
			}
			sessionMsg := requestOK(t, ctlConn, proto.TypeSessionCreate, "", &proto.SessionCreate{SampleRate: 48000, Name: "pwn104"})
			session, ok := sessionMsg.Result.(*proto.SessionCreated)
			if !ok || session == nil {
				t.Fatalf("session.create result = %#v", sessionMsg.Result)
			}

			instancePayload := &proto.InstanceCreate{
				Plugin: proto.PluginSelection{Path: tcCase.path},
			}
			if tcCase.frames != 128 {
				instancePayload.FramesPerPacket = tcCase.frames
			}
			instMsg := requestOK(t, ctlConn, proto.TypeInstanceCreate, session.SessionID, instancePayload)
			info, ok := instMsg.Result.(*proto.InstanceInfo)
			if !ok || info == nil {
				t.Fatalf("instance.create result = %#v", instMsg.Result)
			}
			if info.Format != tcCase.format || info.Ports != tcCase.ports || info.FramesPerPacket != tcCase.frames {
				t.Fatalf("InstanceInfo = %+v, want format=%s ports=%+v frames=%d", info, tcCase.format, tcCase.ports, tcCase.frames)
			}

			audioIn, audioOut := tcCase.audioIn, tcCase.audioOut
			connMsg := requestOK(t, ctlConn, proto.TypeConnectionCreate, session.SessionID, &proto.ConnectionCreate{
				Source:          proto.EndpointRef{NodeID: welcome.NodeID},
				Destination:     proto.EndpointRef{InstanceID: info.InstanceID},
				Media:           proto.MediaAudio,
				AudioIn:         &audioIn,
				AudioOut:        &audioOut,
				SampleRate:      48000,
				FramesPerPacket: tcCase.frames,
			})
			created, ok := connMsg.Result.(*proto.ConnectionInfo)
			if !ok || created == nil || created.State != proto.StreamStarted {
				t.Fatalf("connection.create result = %#v", connMsg.Result)
			}
			requestOK(t, ctlConn, proto.TypeConnectionRemove, session.SessionID, &proto.ConnectionRemove{ConnectionID: created.ConnectionID})
			requestOK(t, ctlConn, proto.TypeInstanceDestroy, session.SessionID, &proto.InstanceDestroy{InstanceID: info.InstanceID})
			requestOK(t, ctlConn, proto.TypeSessionClose, session.SessionID, &proto.SessionClose{Reason: "done"})
		})
	}
}
