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

func TestPWN202ControlPlaneParamsAllFormats(t *testing.T) {
	requirePWN103Fixtures(t)
	clapPath, err := clapfixture.BuildVariant("gain")
	if err != nil {
		t.Fatalf("build CLAP fixture: %v", err)
	}
	vst2Path, err := vst2fixture.BuildVariant("plugin")
	if err != nil {
		t.Fatalf("build VST2 fixture: %v", err)
	}
	vst3Path, err := vst3fixture.BuildVariant("gain")
	if err != nil {
		t.Fatalf("build VST3 fixture: %v", err)
	}
	pluginHost := builtTestPluginHost(t)

	cases := []struct {
		name          string
		path          string
		count         int
		targetID      string
		firstDisplay  string
		targetDisplay string
		readOnlyID    string
	}{
		{
			name:          "clap",
			path:          clapPath,
			count:         10,
			targetID:      "id:1",
			firstDisplay:  "+0.00 dB",
			targetDisplay: "-10.00 dB",
			readOnlyID:    "id:3",
		},
		{
			name:          "vst2",
			path:          vst2Path,
			count:         2,
			targetID:      "index:0",
			firstDisplay:  "0.50",
			targetDisplay: "0.25",
		},
		{
			name:          "vst3",
			path:          vst3Path,
			count:         4,
			targetID:      "id:0",
			firstDisplay:  "+50.00",
			targetDisplay: "+25.00",
			readOnlyID:    "id:3",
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
			agentCfg.NodeID = "agent-pwn202-" + tcCase.name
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
			ctlCfg.NodeID = "ctl-pwn202-" + tcCase.name
			ctlCfg.UDP = freeUDPConfig(t)
			client, err := ctl.Start(context.Background(), ctlCfg, ctl.Options{})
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
			session, err := client.CreateSession(ctx, "pwn202")
			if err != nil {
				t.Fatalf("CreateSession: %v", err)
			}
			info, err := client.CreateInstance(ctx, proto.PluginSelection{Path: tcCase.path}, nil)
			if err != nil {
				t.Fatalf("CreateInstance: %v", err)
			}
			if info.Format == "" || info.FramesPerPacket == 0 || info.SampleRate == 0 {
				t.Fatalf("InstanceInfo = %+v", info)
			}

			list, err := client.ListParams(ctx)
			if err != nil {
				t.Fatalf("ListParams: %v", err)
			}
			if list.InstanceID != info.InstanceID || len(list.Parameters) != tcCase.count {
				t.Fatalf("ListParams = %+v, want %d parameters", list, tcCase.count)
			}
			if list.Parameters[0].ParameterID != tcCase.targetID ||
				list.Parameters[0].Value != 0.5 || list.Parameters[0].Display != tcCase.firstDisplay {
				t.Fatalf("ListParams[0] = %+v", list.Parameters[0])
			}

			got, err := client.GetParam(ctx, nil, tcCase.targetID)
			if err != nil {
				t.Fatalf("GetParam: %v", err)
			}
			if got.InstanceID != info.InstanceID || got.ParameterID != tcCase.targetID ||
				got.Value != 0.5 || got.Display != tcCase.firstDisplay {
				t.Fatalf("GetParam = %+v", got)
			}

			set, err := client.SetParam(ctx, nil, tcCase.targetID, 0.25)
			if err != nil {
				t.Fatalf("SetParam: %v", err)
			}
			if set.InstanceID != info.InstanceID || set.ParameterID != tcCase.targetID ||
				set.Value != 0.25 || set.Display != tcCase.targetDisplay {
				t.Fatalf("SetParam = %+v", set)
			}
			got, err = client.GetParam(ctx, nil, tcCase.targetID)
			if err != nil {
				t.Fatalf("GetParam after set: %v", err)
			}
			if got.Value != 0.25 || got.Display != tcCase.targetDisplay {
				t.Fatalf("GetParam after set = %+v", got)
			}
			list, err = client.ListParams(ctx)
			if err != nil {
				t.Fatalf("ListParams after set: %v", err)
			}
			if list.Parameters[0].Value != 0.25 || list.Parameters[0].Display != tcCase.targetDisplay {
				t.Fatalf("ListParams[0] after set = %+v", list.Parameters[0])
			}

			if tcCase.readOnlyID != "" {
				if _, err := client.SetParam(ctx, nil, tcCase.readOnlyID, 0.5); err == nil {
					t.Fatal("SetParam read-only succeeded")
				} else if perr, ok := proto.AsError(err); !ok || perr.Code != proto.ErrorCodeParameterReadOnly {
					t.Fatalf("SetParam read-only error = %v", err)
				}
			}
			if _, err := client.GetParam(ctx, nil, "id:999"); err == nil {
				t.Fatal("GetParam unknown id succeeded")
			} else if perr, ok := proto.AsError(err); !ok || perr.Code != proto.ErrorCodeParameterNotFound {
				t.Fatalf("GetParam unknown id error = %v", err)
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
