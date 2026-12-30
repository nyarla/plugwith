package agent_test

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/nyarla/plugwith/internal/clapfixture"
	"github.com/nyarla/plugwith/network/agent"
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/daemon"
	"github.com/nyarla/plugwith/network/proto"
	"github.com/nyarla/plugwith/network/transport"
)

func TestPWN301DaemonAgentPluginHostDirectionalIntegration(t *testing.T) {
	requirePWN103Fixtures(t)
	cases := []struct {
		name  string
		path  string
		ports proto.AudioPorts
	}{
		{name: "2in-2out", path: mustBuildPWN301CLAP(t, "gain"), ports: proto.AudioPorts{AudioIn: 2, AudioOut: 2, MidiIn: 1, MidiOut: 1}},
		{name: "1in-2out", path: mustBuildPWN301CLAP(t, "gain-asym-1in-2out"), ports: proto.AudioPorts{AudioIn: 1, AudioOut: 2, MidiIn: 1, MidiOut: 1}},
		{name: "2in-1out", path: mustBuildPWN301CLAP(t, "gain-asym-2in-1out"), ports: proto.AudioPorts{AudioIn: 2, AudioOut: 1, MidiIn: 1, MidiOut: 1}},
		{name: "0in-2out", path: mustBuildPWN301CLAP(t, "gain-asym-0in-2out"), ports: proto.AudioPorts{AudioIn: 0, AudioOut: 2, MidiIn: 1, MidiOut: 1}},
		{name: "2in-0out", path: mustBuildPWN301CLAP(t, "gain-asym-2in-0out"), ports: proto.AudioPorts{AudioIn: 2, AudioOut: 0, MidiIn: 1, MidiOut: 1}},
	}
	pluginHost := builtTestPluginHost(t)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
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

			agentCfg := config.DefaultAgentConfig()
			agentCfg.DaemonURL = srv.URL()
			agentCfg.NodeID = "agent-pwn301-" + tc.name
			agentCfg.PluginHostPath = pluginHost
			agentCfg.PluginPaths = []string{tc.path}
			agentCfg.UDP = freeUDPConfig(t)
			opts := testOptions()
			opts.PluginHostStartTimeout = 2 * time.Second
			opts.PluginHostRequestTimeout = time.Second
			opts.InstanceCreateTimeout = 5 * time.Second
			opts.PluginHostShutdownTimeout = 2 * time.Second
			sup, err := agent.Start(context.Background(), agentCfg, opts)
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
				Name:        "ctl-pwn301",
				UDPEndpoint: &proto.UDPEndpoint{Host: ctlUDP.BindHost, Port: ctlUDP.PortMin},
			})
			welcome, ok := welcomeMsg.Result.(*proto.Welcome)
			if !ok || welcome == nil || welcome.NodeID == "" {
				t.Fatalf("ctl hello result = %#v", welcomeMsg.Result)
			}
			sessionMsg := requestOK(t, ctlConn, proto.TypeSessionCreate, "", &proto.SessionCreate{SampleRate: 48000, Name: "pwn301"})
			session, ok := sessionMsg.Result.(*proto.SessionCreated)
			if !ok || session == nil {
				t.Fatalf("session.create result = %#v", sessionMsg.Result)
			}
			instMsg := requestOK(t, ctlConn, proto.TypeInstanceCreate, session.SessionID, &proto.InstanceCreate{
				Plugin: proto.PluginSelection{Path: tc.path},
			})
			info, ok := instMsg.Result.(*proto.InstanceInfo)
			if !ok || info == nil {
				t.Fatalf("instance.create result = %#v", instMsg.Result)
			}
			if info.Ports != tc.ports {
				t.Fatalf("instance ports = %+v, want %+v", info.Ports, tc.ports)
			}
			// Omit audio channel fields so the daemon resolves them from the
			// instance's real ports, including asymmetric and one-way layouts.
			connMsg := requestOK(t, ctlConn, proto.TypeConnectionCreate, session.SessionID, &proto.ConnectionCreate{
				Source:          proto.EndpointRef{NodeID: welcome.NodeID},
				Destination:     proto.EndpointRef{InstanceID: info.InstanceID},
				Media:           proto.MediaAudio,
				SampleRate:      48000,
				FramesPerPacket: 128,
			})
			created, ok := connMsg.Result.(*proto.ConnectionInfo)
			if !ok || created == nil || created.State != proto.StreamStarted {
				t.Fatalf("connection.create result = %#v", connMsg.Result)
			}
			connSnap, ok := srv.Connection(created.ConnectionID)
			if !ok {
				t.Fatalf("connection %q not found", created.ConnectionID)
			}
			if connSnap.AudioIn != uint16(tc.ports.AudioIn) || connSnap.AudioOut != uint16(tc.ports.AudioOut) {
				t.Fatalf("connection snapshot = %+v, want audio %d/%d", connSnap, tc.ports.AudioIn, tc.ports.AudioOut)
			}
			requestOK(t, ctlConn, proto.TypeConnectionRemove, session.SessionID, &proto.ConnectionRemove{ConnectionID: created.ConnectionID})
			requestOK(t, ctlConn, proto.TypeInstanceDestroy, session.SessionID, &proto.InstanceDestroy{InstanceID: info.InstanceID})
			requestOK(t, ctlConn, proto.TypeSessionClose, session.SessionID, &proto.SessionClose{Reason: "done"})
		})
	}
}

func mustBuildPWN301CLAP(t *testing.T, variant string) string {
	t.Helper()
	path, err := clapfixture.BuildVariant(variant)
	if err != nil {
		t.Fatalf("build CLAP fixture %q: %v", variant, err)
	}
	return path
}
