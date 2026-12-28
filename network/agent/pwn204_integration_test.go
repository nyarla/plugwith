package agent_test

import (
	"context"
	"math"
	"net"
	"sync"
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

func startPWN204Harness(t *testing.T, pluginPaths ...string) string {
	t.Helper()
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
	agentCfg.NodeID = "agent-" + t.Name()
	agentCfg.PluginHostPath = builtTestPluginHost(t)
	agentCfg.PluginPaths = append([]string(nil), pluginPaths...)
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
	return srv.URL()
}

func startPWN204Ctl(t *testing.T, daemonURL, nodeID string) *ctl.Client {
	t.Helper()
	ctlCfg := config.DefaultCtlConfig()
	ctlCfg.DaemonURL = daemonURL
	ctlCfg.NodeID = nodeID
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
	return client
}

func pwn204Error(t *testing.T, label string, err error, want proto.ErrorCode) *proto.Error {
	t.Helper()
	if err == nil {
		t.Fatalf("%s error = nil, want %s", label, want)
	}
	perr, ok := proto.AsError(err)
	if !ok || perr == nil {
		t.Fatalf("%s error = %v, want *proto.Error", label, err)
	}
	if perr.Code != want {
		t.Fatalf("%s error code = %s, want %s (%v)", label, perr.Code, want, perr)
	}
	if perr.Message == "" {
		t.Fatalf("%s error has an empty message", label)
	}
	return perr
}

func TestPWN204ControlPlaneParameterErrorsAndReconnectAllFormats(t *testing.T) {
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

	cases := []struct {
		name           string
		path           string
		count          int
		targetIndex    int
		targetID       string
		otherID        string
		unknownID      string
		wrongNSID      string
		readOnlyID     string
		initialDisplay string
		targetDisplay  string
	}{
		{
			name:           "clap",
			path:           clapPath,
			count:          10,
			targetIndex:    0,
			targetID:       "id:1",
			otherID:        "id:2",
			unknownID:      "id:999",
			wrongNSID:      "index:0",
			readOnlyID:     "id:3",
			initialDisplay: "+0.00 dB",
			targetDisplay:  "-10.00 dB",
		},
		{
			name:           "vst2",
			path:           vst2Path,
			count:          2,
			targetIndex:    0,
			targetID:       "index:0",
			otherID:        "index:1",
			unknownID:      "index:9",
			wrongNSID:      "id:0",
			initialDisplay: "0.50",
			targetDisplay:  "0.25",
		},
		{
			name:           "vst3",
			path:           vst3Path,
			count:          4,
			targetIndex:    0,
			targetID:       "id:0",
			otherID:        "id:1",
			unknownID:      "id:999",
			wrongNSID:      "index:0",
			readOnlyID:     "id:3",
			initialDisplay: "+50.00",
			targetDisplay:  "+25.00",
		},
	}

	for _, tcCase := range cases {
		t.Run(tcCase.name, func(t *testing.T) {
			daemonURL := startPWN204Harness(t, tcCase.path)
			client := startPWN204Ctl(t, daemonURL, "ctl-pwn204-"+tcCase.name)

			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			session, err := client.CreateSession(ctx, "pwn204")
			if err != nil || session.SessionID == "" {
				t.Fatalf("CreateSession = %+v, %v", session, err)
			}
			info, err := client.CreateInstance(ctx, proto.PluginSelection{Path: tcCase.path}, nil)
			if err != nil {
				t.Fatalf("CreateInstance: %v", err)
			}

			list, err := client.ListParams(ctx)
			if err != nil {
				t.Fatalf("ListParams: %v", err)
			}
			if list.InstanceID != info.InstanceID || len(list.Parameters) != tcCase.count {
				t.Fatalf("ListParams = %+v, want %d parameters", list, tcCase.count)
			}
			first := list.Parameters[tcCase.targetIndex]
			if first.Index != tcCase.targetIndex || first.ParameterID != tcCase.targetID ||
				first.Name != "Gain" || math.Abs(first.Value-0.5) > 1e-6 ||
				math.Abs(first.DefaultValue-0.5) > 1e-6 || first.Display != tcCase.initialDisplay {
				t.Fatalf("ListParams target = %+v", first)
			}

			index := tcCase.targetIndex
			got, err := client.GetParam(ctx, &index, tcCase.targetID)
			if err != nil {
				t.Fatalf("GetParam: %v", err)
			}
			if got.InstanceID != info.InstanceID || got.Index != tcCase.targetIndex ||
				got.ParameterID != tcCase.targetID || math.Abs(got.Value-0.5) > 1e-6 ||
				got.Display != tcCase.initialDisplay {
				t.Fatalf("GetParam = %+v", got)
			}

			// Finite/range, read-only, unknown, and malformed selector errors
			// stay distinguishable at the control-plane API.
			messages := map[proto.ErrorCode]string{}
			record := func(perr *proto.Error) {
				t.Helper()
				messages[perr.Code] = perr.Message
			}
			for _, value := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), -0.001, 1.001} {
				_, err := client.SetParam(ctx, nil, tcCase.targetID, value)
				record(pwn204Error(t, "SetParam value", err, proto.ErrorCodeInvalidParameterValue))
			}
			_, err = client.SetParam(ctx, nil, tcCase.unknownID, 0.5)
			record(pwn204Error(t, "SetParam unknown", err, proto.ErrorCodeParameterNotFound))
			_, err = client.GetParam(ctx, nil, tcCase.wrongNSID)
			record(pwn204Error(t, "GetParam wrong namespace", err, proto.ErrorCodeParameterNotFound))
			_, err = client.GetParam(ctx, nil, "")
			record(pwn204Error(t, "GetParam missing selector", err, proto.ErrorCodeInvalidMessage))
			_, err = client.GetParam(ctx, nil, "bad")
			record(pwn204Error(t, "GetParam malformed selector", err, proto.ErrorCodeInvalidMessage))
			_, err = client.GetParam(ctx, &index, tcCase.otherID)
			record(pwn204Error(t, "GetParam mismatched selectors", err, proto.ErrorCodeInvalidMessage))
			if tcCase.readOnlyID != "" {
				_, err = client.SetParam(ctx, nil, tcCase.readOnlyID, 0.5)
				record(pwn204Error(t, "SetParam read-only", err, proto.ErrorCodeParameterReadOnly))
				if messages[proto.ErrorCodeParameterReadOnly] == messages[proto.ErrorCodeParameterNotFound] ||
					messages[proto.ErrorCodeParameterReadOnly] == messages[proto.ErrorCodeInvalidParameterValue] {
					t.Fatalf("error messages are not distinguishable: %+v", messages)
				}
			}
			if messages[proto.ErrorCodeParameterNotFound] == messages[proto.ErrorCodeInvalidParameterValue] {
				t.Fatalf("not-found and value error messages are identical: %+v", messages)
			}

			// Same-value set succeeds; different value updates current/display
			// while defaultValue remains unchanged.
			same, err := client.SetParam(ctx, nil, tcCase.targetID, 0.5)
			if err != nil || math.Abs(same.Value-0.5) > 1e-6 || same.Display != tcCase.initialDisplay {
				t.Fatalf("SetParam(same) = %+v, %v", same, err)
			}
			set, err := client.SetParam(ctx, nil, tcCase.targetID, 0.25)
			if err != nil {
				t.Fatalf("SetParam: %v", err)
			}
			if set.InstanceID != info.InstanceID || set.Index != tcCase.targetIndex ||
				set.ParameterID != tcCase.targetID || math.Abs(set.Value-0.25) > 1e-6 ||
				set.Display != tcCase.targetDisplay {
				t.Fatalf("SetParam = %+v", set)
			}
			got, err = client.GetParam(ctx, nil, tcCase.targetID)
			if err != nil || math.Abs(got.Value-0.25) > 1e-6 || got.Display != tcCase.targetDisplay {
				t.Fatalf("GetParam after set = %+v, %v", got, err)
			}
			list, err = client.ListParams(ctx)
			if err != nil {
				t.Fatalf("ListParams after set: %v", err)
			}
			updated := list.Parameters[tcCase.targetIndex]
			if math.Abs(updated.Value-0.25) > 1e-6 || math.Abs(updated.DefaultValue-0.5) > 1e-6 ||
				updated.Display != tcCase.targetDisplay {
				t.Fatalf("ListParams after set = %+v", updated)
			}

			// Concurrent set/get/list requests keep the control connection and
			// plugin state consistent.
			var wg sync.WaitGroup
			errCh := make(chan error, 8)
			for worker := 0; worker < 4; worker++ {
				wg.Add(1)
				go func(worker int) {
					defer wg.Done()
					for iteration := 0; iteration < 5; iteration++ {
						value := 0.25
						if (worker+iteration)%2 == 1 {
							value = 0.5
						}
						set, err := client.SetParam(ctx, nil, tcCase.targetID, value)
						if err != nil {
							errCh <- err
							return
						}
						if set.Index != tcCase.targetIndex || set.ParameterID != tcCase.targetID ||
							set.Value < 0 || set.Value > 1 || math.IsNaN(set.Value) {
							errCh <- &proto.Error{Code: proto.ErrorCodeInvalidMessage,
								Message: "concurrent param.set returned inconsistent value"}
							return
						}
						indexCopy := tcCase.targetIndex
						got, err := client.GetParam(ctx, &indexCopy, tcCase.targetID)
						if err != nil {
							errCh <- err
							return
						}
						if got.Value < 0 || got.Value > 1 || math.IsNaN(got.Value) {
							errCh <- &proto.Error{Code: proto.ErrorCodeInvalidMessage,
								Message: "concurrent param.get returned inconsistent value"}
							return
						}
						list, err := client.ListParams(ctx)
						if err != nil {
							errCh <- err
							return
						}
						if len(list.Parameters) != tcCase.count {
							errCh <- &proto.Error{Code: proto.ErrorCodeInvalidMessage,
								Message: "concurrent param.list returned wrong count"}
							return
						}
					}
				}(worker)
			}
			wg.Wait()
			close(errCh)
			for err := range errCh {
				if err != nil {
					t.Fatalf("concurrent parameter request: %v", err)
				}
			}
			got, err = client.GetParam(ctx, nil, tcCase.targetID)
			if err != nil || (math.Abs(got.Value-0.25) > 1e-6 && math.Abs(got.Value-0.5) > 1e-6) {
				t.Fatalf("GetParam after concurrent requests = %+v, %v", got, err)
			}
			list, err = client.ListParams(ctx)
			if err != nil || math.Abs(list.Parameters[tcCase.targetIndex].DefaultValue-0.5) > 1e-6 {
				t.Fatalf("ListParams after concurrent requests = %+v, %v", list, err)
			}

			if _, err := client.CloseSession(ctx, "done"); err != nil {
				t.Fatalf("CloseSession: %v", err)
			}
			if err := client.Close(); err != nil {
				t.Fatalf("ctl Close: %v", err)
			}

			// Reconnect as a new control client. v1 does not resume the old
			// session; a fresh session/instance must re-fetch fresh defaults.
			reconnected := startPWN204Ctl(t, daemonURL, "ctl-pwn204-reconnect-"+tcCase.name)
			newSession, err := reconnected.CreateSession(ctx, "pwn204-reconnect")
			if err != nil {
				t.Fatalf("reconnected CreateSession: %v", err)
			}
			newInfo, err := reconnected.CreateInstance(ctx, proto.PluginSelection{Path: tcCase.path}, nil)
			if err != nil {
				t.Fatalf("reconnected CreateInstance: %v", err)
			}
			newList, err := reconnected.ListParams(ctx)
			if err != nil {
				t.Fatalf("reconnected ListParams: %v", err)
			}
			newFirst := newList.Parameters[tcCase.targetIndex]
			if newList.InstanceID != newInfo.InstanceID ||
				math.Abs(newFirst.Value-0.5) > 1e-6 ||
				math.Abs(newFirst.DefaultValue-0.5) > 1e-6 ||
				newFirst.Display != tcCase.initialDisplay {
				t.Fatalf("reconnected ListParams = %+v, want fresh default 0.5", newFirst)
			}
			newGot, err := reconnected.GetParam(ctx, nil, tcCase.targetID)
			if err != nil || math.Abs(newGot.Value-0.5) > 1e-6 ||
				newGot.Display != tcCase.initialDisplay {
				t.Fatalf("reconnected GetParam = %+v, %v", newGot, err)
			}
			if _, err := reconnected.CloseSession(ctx, "done"); err != nil {
				t.Fatalf("reconnected CloseSession(%s): %v", newSession.SessionID, err)
			}
			if err := reconnected.Close(); err != nil {
				t.Fatalf("reconnected ctl Close: %v", err)
			}
		})
	}
}

func TestPWN204ControlPlaneProgramChangeAndRescan(t *testing.T) {
	requirePWN103Fixtures(t)

	t.Run("vst3 program change", func(t *testing.T) {
		path, err := vst3fixture.BuildVariant("gain-programchange")
		if err != nil {
			t.Fatalf("build VST3 programchange fixture: %v", err)
		}
		daemonURL := startPWN204Harness(t, path)
		client := startPWN204Ctl(t, daemonURL, "ctl-pwn204-program")
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := client.CreateSession(ctx, "pwn204-program"); err != nil {
			t.Fatalf("CreateSession: %v", err)
		}
		if _, err := client.CreateInstance(ctx, proto.PluginSelection{Path: path}, nil); err != nil {
			t.Fatalf("CreateInstance: %v", err)
		}
		list, err := client.ListParams(ctx)
		if err != nil {
			t.Fatalf("ListParams: %v", err)
		}
		if len(list.Parameters) != 5 {
			t.Fatalf("ListParams len = %d, want 5", len(list.Parameters))
		}
		program := list.Parameters[4]
		if program.Index != 4 || program.ParameterID != "id:4" || program.Name != "Program" ||
			program.StepCount != 1 || !program.Automatable || program.ReadOnly ||
			program.Value != 0 || program.DefaultValue != 0 || program.Display != "Init" {
			t.Fatalf("program change parameter = %+v", program)
		}
		set, err := client.SetParam(ctx, nil, "id:4", 1)
		if err != nil || set.Value != 1 || set.Display != "Loud" {
			t.Fatalf("SetParam(program=1) = %+v, %v", set, err)
		}
		reset, err := client.SetParam(ctx, nil, "id:4", 0)
		if err != nil || reset.Value != 0 || reset.Display != "Init" {
			t.Fatalf("SetParam(program=0) = %+v, %v", reset, err)
		}
		if _, err := client.GetParam(ctx, nil, "id:5"); err == nil {
			t.Fatal("GetParam(id:5) succeeded")
		} else {
			pwn204Error(t, "GetParam(id:5)", err, proto.ErrorCodeParameterNotFound)
		}
		if _, err := client.CloseSession(ctx, "done"); err != nil {
			t.Fatalf("CloseSession: %v", err)
		}
	})

	t.Run("vst3 restart rejects stale id", func(t *testing.T) {
		path, err := vst3fixture.BuildVariant("gain")
		if err != nil {
			t.Fatalf("build VST3 fixture: %v", err)
		}
		t.Setenv("PW_VST3_FIXTURE_DROP_LAST_ON_TRIGGER", "1")
		daemonURL := startPWN204Harness(t, path)
		client := startPWN204Ctl(t, daemonURL, "ctl-pwn204-vst3-rescan")
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := client.CreateSession(ctx, "pwn204-vst3-rescan"); err != nil {
			t.Fatalf("CreateSession: %v", err)
		}
		if _, err := client.CreateInstance(ctx, proto.PluginSelection{Path: path}, nil); err != nil {
			t.Fatalf("CreateInstance: %v", err)
		}
		list, err := client.ListParams(ctx)
		if err != nil || len(list.Parameters) != 4 || list.Parameters[3].ParameterID != "id:3" {
			t.Fatalf("initial ListParams = %+v, %v", list, err)
		}
		if _, err := client.SetParam(ctx, nil, "id:2", 1); err != nil {
			t.Fatalf("SetParam(trigger): %v", err)
		}
		list, err = client.ListParams(ctx)
		if err != nil {
			t.Fatalf("ListParams after restart: %v", err)
		}
		if len(list.Parameters) != 3 || list.Parameters[2].ParameterID != "id:2" {
			t.Fatalf("ListParams after restart = %+v, want 3 parameters ending at id:2", list.Parameters)
		}
		if _, err := client.GetParam(ctx, nil, "id:3"); err == nil {
			t.Fatal("GetParam stale id:3 succeeded")
		} else {
			pwn204Error(t, "GetParam stale id:3", err, proto.ErrorCodeParameterNotFound)
		}
		if _, err := client.SetParam(ctx, nil, "id:3", 0.5); err == nil {
			t.Fatal("SetParam stale id:3 succeeded")
		} else {
			pwn204Error(t, "SetParam stale id:3", err, proto.ErrorCodeParameterNotFound)
		}
		if _, err := client.CloseSession(ctx, "done"); err != nil {
			t.Fatalf("CloseSession: %v", err)
		}
	})

	t.Run("clap activation rescan adds parameter", func(t *testing.T) {
		path, err := clapfixture.BuildVariant("gain")
		if err != nil {
			t.Fatalf("build CLAP fixture: %v", err)
		}
		t.Setenv("PWCLAP_PARAM_EXTRA", "1")
		daemonURL := startPWN204Harness(t, path)
		client := startPWN204Ctl(t, daemonURL, "ctl-pwn204-clap-rescan")
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := client.CreateSession(ctx, "pwn204-clap-rescan"); err != nil {
			t.Fatalf("CreateSession: %v", err)
		}
		if _, err := client.CreateInstance(ctx, proto.PluginSelection{Path: path}, nil); err != nil {
			t.Fatalf("CreateInstance: %v", err)
		}
		list, err := client.ListParams(ctx)
		if err != nil {
			t.Fatalf("ListParams: %v", err)
		}
		if len(list.Parameters) != 11 {
			t.Fatalf("ListParams len after activation rescan = %d, want 11", len(list.Parameters))
		}
		extra := list.Parameters[10]
		if extra.Index != 10 || extra.ParameterID != "id:11" || extra.Name != "Extra" {
			t.Fatalf("extra parameter = %+v", extra)
		}
		if got, err := client.GetParam(ctx, nil, "id:11"); err != nil || got.Index != 10 {
			t.Fatalf("GetParam(id:11) = %+v, %v", got, err)
		}
		if _, err := client.GetParam(ctx, nil, "id:12"); err == nil {
			t.Fatal("GetParam(id:12) succeeded")
		} else {
			pwn204Error(t, "GetParam(id:12)", err, proto.ErrorCodeParameterNotFound)
		}
		if _, err := client.CloseSession(ctx, "done"); err != nil {
			t.Fatalf("CloseSession: %v", err)
		}
	})
}
