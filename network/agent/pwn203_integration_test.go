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
	"github.com/nyarla/plugwith/network/ctl"
	"github.com/nyarla/plugwith/network/daemon"
	"github.com/nyarla/plugwith/network/proto"
)

func TestPWN203PluginParamChangeEndToEndAllFormats(t *testing.T) {
	requirePWN103Fixtures(t)
	clapPath, err := clapfixture.BuildVariant("gain-param-step")
	if err != nil {
		t.Fatalf("build CLAP param-step fixture: %v", err)
	}
	vst2Path, err := vst2fixture.BuildVariant("plugin-param-step")
	if err != nil {
		t.Fatalf("build VST2 param-step fixture: %v", err)
	}
	vst3Path, err := vst3fixture.BuildVariant("gain-param-step")
	if err != nil {
		t.Fatalf("build VST3 param-step fixture: %v", err)
	}
	pluginHost := builtTestPluginHost(t)

	cases := []struct {
		name        string
		path        string
		parameterID string
		index       int
		values      []float64
	}{
		{
			name:        "clap",
			path:        clapPath,
			parameterID: "id:2",
			index:       1,
			values:      []float64{0, 0.5, 1},
		},
		{
			name:        "vst2",
			path:        vst2Path,
			parameterID: "index:1",
			index:       1,
			values:      []float64{0, 1},
		},
		{
			name:        "vst3",
			path:        vst3Path,
			parameterID: "id:0",
			index:       0,
			values:      []float64{0.25, 0.75},
		},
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

			agentCfg := config.DefaultAgentConfig()
			agentCfg.DaemonURL = srv.URL()
			agentCfg.NodeID = "agent-pwn203-" + tcCase.name
			agentCfg.PluginHostPath = pluginHost
			agentCfg.PluginPaths = []string{tcCase.path}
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

			ctlCfg := config.DefaultCtlConfig()
			ctlCfg.DaemonURL = srv.URL()
			ctlCfg.NodeID = "ctl-pwn203-" + tcCase.name
			ctlCfg.UDP = freeUDPConfig(t)
			changes := make(chan *proto.EventParamChanged, 16)
			client, err := ctl.Start(context.Background(), ctlCfg, ctl.Options{
				ParamChanged: func(event *proto.EventParamChanged) {
					changes <- event
				},
			})
			if err != nil {
				t.Fatalf("ctl.Start: %v", err)
			}
			t.Cleanup(func() {
				if err := client.Close(); err != nil {
					t.Errorf("ctl Close: %v", err)
				}
			})

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			session, err := client.CreateSession(ctx, "pwn203")
			if err != nil {
				t.Fatalf("CreateSession: %v", err)
			}
			info, err := client.CreateInstance(ctx, proto.PluginSelection{Path: tcCase.path}, nil)
			if err != nil {
				t.Fatalf("CreateInstance: %v", err)
			}
			if _, err := client.CreateConnection(ctx); err != nil {
				t.Fatalf("CreateConnection: %v", err)
			}

			var event *proto.EventParamChanged
			select {
			case event = <-changes:
			case <-time.After(5 * time.Second):
				t.Fatal("timed out waiting for event.param_changed")
			}
			if event == nil || event.InstanceID != info.InstanceID ||
				event.ParameterID != tcCase.parameterID ||
				event.Index == nil || *event.Index != tcCase.index {
				t.Fatalf("event.param_changed = %#v, want instance=%s parameter=%s index=%d",
					event, info.InstanceID, tcCase.parameterID, tcCase.index)
			}
			valueOK := false
			for _, value := range tcCase.values {
				if event.Value == value {
					valueOK = true
					break
				}
			}
			if !valueOK {
				t.Fatalf("event.param_changed value = %v, want one of %v", event.Value, tcCase.values)
			}

			if _, err := client.RemoveConnection(ctx); err != nil {
				t.Fatalf("RemoveConnection: %v", err)
			}
			if _, err := client.DestroyInstance(ctx); err != nil {
				t.Fatalf("DestroyInstance: %v", err)
			}
			if _, err := client.CloseSession(ctx, "done"); err != nil {
				t.Fatalf("CloseSession(%s): %v", session.SessionID, err)
			}
			if err := client.Close(); err != nil {
				t.Fatalf("ctl Close: %v", err)
			}
		})
	}
}
