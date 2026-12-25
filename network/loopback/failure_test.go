package loopback_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	osexec "os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/nyarla/plugwith/internal/clapfixture"
	"github.com/nyarla/plugwith/network/config"
	netctl "github.com/nyarla/plugwith/network/ctl"
	"github.com/nyarla/plugwith/network/loopback"
	"github.com/nyarla/plugwith/network/proto"
	"github.com/nyarla/plugwith/network/transport"
)

func requireLoopbackEnvironment(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping loopback integration test in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("loopback integration test is Linux-only, not %s", runtime.GOOS)
	}
	if _, err := clapfixture.Compiler(); err != nil {
		t.Skipf("C compiler not available: %v", err)
	}
}

func startLoopbackDaemon(t *testing.T, bins loopback.Binaries, runDir string) (*loopback.Process, string, string) {
	t.Helper()
	addr, err := loopback.ReserveTCPAddress()
	if err != nil {
		t.Fatalf("reserve daemon address: %v", err)
	}
	proc, err := loopback.Start("daemon", bins.Daemon, []string{"-listen", addr}, runDir)
	if err != nil {
		t.Fatalf("start daemon: %v", err)
	}
	t.Cleanup(proc.Cleanup)
	if err := loopback.WaitTCPReady(addr, 3*time.Second); err != nil {
		t.Fatalf("daemon ready: %v (stderr: %s)", err, proc.Stderr())
	}
	return proc, addr, "ws://" + addr + transport.DefaultPath
}

func startLoopbackAgent(t *testing.T, bins loopback.Binaries, runDir, daemonURL, nodeID, wrapper string, pluginPaths []string, pluginHostPort uint16) *loopback.Process {
	t.Helper()
	args := []string{
		"-daemon-url", daemonURL,
		"-node-id", nodeID,
		"-plugin-host", wrapper,
		"-udp-host", "127.0.0.1",
		"-udp-port-min", strconv.Itoa(int(pluginHostPort)),
		"-udp-port-max", strconv.Itoa(int(pluginHostPort)),
	}
	for _, pluginPath := range pluginPaths {
		args = append(args, "-plugin", pluginPath)
	}
	proc, err := loopback.Start("agent", bins.Agent, args, runDir)
	if err != nil {
		t.Fatalf("start agent: %v", err)
	}
	t.Cleanup(proc.Cleanup)
	return proc
}

func waitAgentControlConnected(t *testing.T, daemon, agentProc *loopback.Process) {
	t.Helper()
	if err := loopback.WaitForSocketFDS(daemon.PID(), 2, 3*time.Second); err != nil {
		t.Fatalf("agent did not connect to daemon: %v (agent stderr: %s, daemon stderr: %s)",
			err, agentProc.Stderr(), daemon.Stderr())
	}
	if err := loopback.WaitForSocketFDS(agentProc.PID(), 1, 3*time.Second); err != nil {
		t.Fatalf("agent control socket not open: %v (agent stderr: %s)", err, agentProc.Stderr())
	}
}

// waitAgentCatalogReady waits until the agent has registered and its
// catalog is visible at the daemon node. It probes with a plugin path that
// is deliberately not in the catalog: before registration the daemon node
// reports node_unavailable, and after registration plugin_not_found.
func waitAgentCatalogReady(t *testing.T, daemonURL string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	var lastReason string
	for {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		conn, err := transport.Dial(ctx, daemonURL, transport.ClientOptions{})
		if err != nil {
			lastReason = fmt.Sprintf("dial: %v", err)
			cancel()
		} else {
			_, helloErr := conn.Request(ctx, proto.TypeHello, "", &proto.Hello{
				Role: proto.RoleCtl,
				Name: "probe",
			})
			if helloErr != nil {
				lastReason = fmt.Sprintf("hello: %v", helloErr)
			} else {
				msg, sessionErr := conn.Request(ctx, proto.TypeSessionCreate, "", &proto.SessionCreate{
					SampleRate: config.DefaultSampleRate,
					Name:       "probe",
				})
				if sessionErr != nil {
					lastReason = fmt.Sprintf("session.create: %v", sessionErr)
				} else if created, ok := msg.Result.(*proto.SessionCreated); !ok || created == nil || created.SessionID == "" {
					lastReason = "session.create returned invalid result"
				} else {
					_, createErr := conn.Request(ctx, proto.TypeInstanceCreate, created.SessionID, &proto.InstanceCreate{
						Plugin: proto.PluginSelection{
							Format: proto.FormatCLAP,
							Path:   "/not-in-catalog.clap",
						},
						SampleRate: config.DefaultSampleRate,
						Channels:   proto.AudioPorts{AudioIn: 2, AudioOut: 2},
					})
					var perr *proto.Error
					if errors.As(createErr, &perr) && perr != nil {
						switch perr.Code {
						case proto.ErrorCodePluginNotFound:
							cancel()
							_ = conn.Close()
							return
						case proto.ErrorCodeNodeUnavailable:
							lastReason = "agent node not registered yet"
						default:
							lastReason = fmt.Sprintf("instance.create: %v", createErr)
						}
					} else if createErr != nil {
						lastReason = fmt.Sprintf("instance.create: %v", createErr)
					} else {
						lastReason = "unexpected instance.create success"
					}
				}
			}
			cancel()
			_ = conn.Close()
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for agent catalog registration: %s", lastReason)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

type loopbackCtlResult struct {
	pluginHostPID int
	exitCode      int
	stderr        string
}

func runLoopbackCtl(t *testing.T, bins loopback.Binaries, args []string, runDir, pidFile string) loopbackCtlResult {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for attempt := 1; ; attempt++ {
		_ = os.Remove(pidFile)
		proc, err := loopback.Start("ctl", bins.Ctl, args, runDir)
		if err != nil {
			t.Fatalf("start control client attempt %d: %v", attempt, err)
		}
		if err := proc.Wait(10 * time.Second); err != nil {
			if errors.Is(err, loopback.ErrTimeout) {
				proc.Cleanup()
				t.Fatalf("control client attempt %d did not exit: stderr=%s", attempt, proc.Stderr())
			}
			var exitErr *osexec.ExitError
			if !errors.As(err, &exitErr) {
				proc.Cleanup()
				t.Fatalf("control client attempt %d wait: %v", attempt, err)
			}
			stderr := proc.Stderr()
			pluginHostPID := readPositivePID(pidFile)
			if pluginHostPID == 0 && strings.Contains(stderr, "node_unavailable") && time.Now().Before(deadline) {
				time.Sleep(2 * time.Millisecond)
				continue
			}
			return loopbackCtlResult{pluginHostPID: pluginHostPID, exitCode: exitErr.ExitCode(), stderr: stderr}
		}
		return loopbackCtlResult{pluginHostPID: readPositivePID(pidFile), exitCode: 0, stderr: proc.Stderr()}
	}
}

func assertRunDirEntries(t *testing.T, dir string, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read run directory: %v", err)
	}
	allowed := make(map[string]struct{}, len(want))
	for _, name := range want {
		allowed[name] = struct{}{}
	}
	for _, entry := range entries {
		if _, ok := allowed[entry.Name()]; !ok {
			t.Fatalf("unexpected file left in run directory: %s", entry.Name())
		}
	}
}

func terminateLoopbackProcesses(t *testing.T, procs ...*loopback.Process) {
	t.Helper()
	for _, proc := range procs {
		if err := proc.Terminate(3 * time.Second); err != nil {
			t.Fatalf("terminate %s: %v (stderr: %s)", proc.Name(), err, proc.Stderr())
		}
	}
}

func TestPoCLoopbackPluginLoadFailureAndCleanup(t *testing.T) {
	requireLoopbackEnvironment(t)
	bins := requireHarness(t)
	cases := []struct {
		name    string
		prepare func(t *testing.T, inputDir string) string
	}{
		{
			name: "missing plugin path",
			prepare: func(t *testing.T, inputDir string) string {
				return filepath.Join(inputDir, "missing.clap")
			},
		},
		{
			name: "invalid plugin file",
			prepare: func(t *testing.T, inputDir string) string {
				path := filepath.Join(inputDir, "invalid.clap")
				if err := os.WriteFile(path, []byte("not a real plugin"), 0o644); err != nil {
					t.Fatalf("write invalid plugin: %v", err)
				}
				return path
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pluginPath := tc.prepare(t, t.TempDir())
			runDir := t.TempDir()
			pidFile := filepath.Join(runDir, "plugin-host.pid")
			wrapper := writePluginHostWrapper(t, bins.PluginHost, pidFile)
			ports, err := loopback.ReserveUDPPorts(2)
			if err != nil {
				t.Fatalf("reserve UDP ports: %v", err)
			}
			pluginHostPort, ctlPort := ports[0], ports[1]

			daemon, daemonAddr, daemonURL := startLoopbackDaemon(t, bins, runDir)
			agentProc := startLoopbackAgent(t, bins, runDir, daemonURL, "agent-poc", wrapper, []string{pluginPath}, pluginHostPort)
			waitAgentControlConnected(t, daemon, agentProc)
			waitAgentCatalogReady(t, daemonURL)

			args := ctlArgs(daemonURL, pluginPath, ctlPort, "", loopbackTestDuration)
			res := runLoopbackCtl(t, bins, args, runDir, pidFile)
			if res.exitCode != 1 {
				t.Fatalf("control client exit code = %d, want 1 (stderr: %s)", res.exitCode, res.stderr)
			}
			if !strings.Contains(res.stderr, "instance.create") || !strings.Contains(res.stderr, "plugin_load_failed") {
				t.Fatalf("control client stderr = %q, want instance.create and plugin_load_failed", res.stderr)
			}
			if res.pluginHostPID <= 0 {
				t.Fatal("plugin host process was not started before plugin load failure")
			}
			if err := loopback.WaitProcessGone(res.pluginHostPID, 3*time.Second); err != nil {
				t.Fatalf("plugin host process remained after load failure: %v", err)
			}
			// A second request must also be accepted and fail cleanly: the
			// supervisor and plugin host lifecycle stay usable after load failure.
			res2 := runLoopbackCtl(t, bins, args, runDir, pidFile)
			if res2.exitCode != 1 {
				t.Fatalf("second control client exit code = %d, want 1 (stderr: %s)", res2.exitCode, res2.stderr)
			}
			if !strings.Contains(res2.stderr, "instance.create") || !strings.Contains(res2.stderr, "plugin_load_failed") {
				t.Fatalf("second control client stderr = %q, want instance.create and plugin_load_failed", res2.stderr)
			}
			if res2.pluginHostPID <= 0 {
				t.Fatal("second plugin host process was not started before plugin load failure")
			}
			if err := loopback.WaitProcessGone(res2.pluginHostPID, 3*time.Second); err != nil {
				t.Fatalf("second plugin host process remained after load failure: %v", err)
			}
			if err := loopback.WaitProcessChild(agentProc.PID(), 0, 0, 3*time.Second); err != nil {
				t.Fatalf("agent child remained after load failure: %v", err)
			}
			if err := loopback.WaitUDPPortFree(pluginHostPort, 3*time.Second); err != nil {
				t.Fatalf("plugin host UDP port remained after load failure: %v", err)
			}
			if err := loopback.WaitUDPPortFree(ctlPort, 3*time.Second); err != nil {
				t.Fatalf("control client UDP port remained after load failure: %v", err)
			}
			if !daemon.Alive() || !agentProc.Alive() {
				t.Fatalf("daemon/agent exited after load failure: daemon=%v agent=%v", daemon.Alive(), agentProc.Alive())
			}
			assertRunDirEntries(t, runDir, "plugin-host.pid")

			terminateLoopbackProcesses(t, agentProc, daemon)
			for name, pid := range map[string]int{"daemon": daemon.PID(), "agent": agentProc.PID()} {
				if err := loopback.WaitProcessGone(pid, 3*time.Second); err != nil {
					t.Fatalf("%s process remained after shutdown: %v", name, err)
				}
			}
			if !loopback.TCPAddressFree(daemonAddr) {
				t.Fatalf("daemon TCP address %s remained bound after shutdown", daemonAddr)
			}
			assertRunDirEntries(t, runDir, "plugin-host.pid")
		})
	}
}

func TestPoCLoopbackInvalidControlMessagesAndSurvival(t *testing.T) {
	requireLoopbackEnvironment(t)
	bins := requireHarness(t)
	runDir := t.TempDir()
	pluginPath := filepath.Join(t.TempDir(), "catalog-only.clap")
	if err := os.WriteFile(pluginPath, []byte("catalog entry only"), 0o644); err != nil {
		t.Fatalf("write placeholder plugin: %v", err)
	}
	pluginHostPorts, err := loopback.ReserveUDPPorts(1)
	if err != nil {
		t.Fatalf("reserve plugin host UDP port: %v", err)
	}
	daemon, daemonAddr, daemonURL := startLoopbackDaemon(t, bins, runDir)
	agentProc := startLoopbackAgent(t, bins, runDir, daemonURL, "agent-poc",
		filepath.Join(runDir, "unused-plugin host"), []string{pluginPath}, pluginHostPorts[0])
	waitAgentControlConnected(t, daemon, agentProc)
	waitAgentCatalogReady(t, daemonURL)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := transport.Dial(ctx, daemonURL, transport.ClientOptions{})
	if err != nil {
		t.Fatalf("dial daemon: %v", err)
	}
	_, err = conn.Request(ctx, proto.TypeHeartbeat, "", &proto.Heartbeat{})
	var perr *proto.Error
	if !errors.As(err, &perr) || perr == nil || perr.Code != proto.ErrorCodeInvalidMessage {
		_ = conn.Close()
		t.Fatalf("heartbeat before hello error = %v, want invalid_message", err)
	}
	msg, err := conn.Request(ctx, proto.TypeHello, "", &proto.Hello{Role: proto.RoleCtl, Name: "invalid-probe"})
	if err != nil {
		_ = conn.Close()
		t.Fatalf("hello after invalid request: %v", err)
	}
	if welcome, ok := msg.Result.(*proto.Welcome); !ok || welcome == nil || welcome.NodeID == "" {
		_ = conn.Close()
		t.Fatalf("welcome after invalid request = %#v", msg.Result)
	}
	_, err = conn.Request(ctx, proto.TypeSessionCreate, "", &proto.SessionCreate{SampleRate: 44100, Name: "bad-rate"})
	perr = nil
	if !errors.As(err, &perr) || perr == nil || perr.Code != proto.ErrorCodeSampleRateMismatch {
		_ = conn.Close()
		t.Fatalf("bad session.create error = %v, want sample_rate_mismatch", err)
	}
	msg, err = conn.Request(ctx, proto.TypeSessionCreate, "", &proto.SessionCreate{SampleRate: 48000, Name: "valid"})
	if err != nil {
		_ = conn.Close()
		t.Fatalf("valid session.create after invalid request: %v", err)
	}
	if created, ok := msg.Result.(*proto.SessionCreated); !ok || created == nil || created.SessionID == "" {
		_ = conn.Close()
		t.Fatalf("valid session.create result = %#v", msg.Result)
	}
	if err := conn.Close(); err != nil {
		t.Fatalf("close valid raw connection: %v", err)
	}

	rawMessages := []struct {
		name string
		typ  websocket.MessageType
		data []byte
	}{
		{name: "invalid JSON", typ: websocket.MessageText, data: []byte("{")},
		{name: "unknown message type", typ: websocket.MessageText, data: []byte(`{"v":1,"type":"future","id":"x","payload":{}}`)},
		{name: "unsupported version", typ: websocket.MessageText, data: []byte(`{"v":2,"type":"heartbeat","id":"x","payload":{}}`)},
		{name: "non-text frame", typ: websocket.MessageBinary, data: []byte(`{"v":1}`)},
	}
	for _, rawCase := range rawMessages {
		t.Run(rawCase.name, func(t *testing.T) {
			rawCtx, rawCancel := context.WithTimeout(context.Background(), 3*time.Second)
			raw, _, err := websocket.Dial(rawCtx, daemonURL, nil)
			rawCancel()
			if err != nil {
				t.Fatalf("raw websocket dial: %v", err)
			}
			writeCtx, writeCancel := context.WithTimeout(context.Background(), 2*time.Second)
			err = raw.Write(writeCtx, rawCase.typ, rawCase.data)
			writeCancel()
			if err != nil {
				_ = raw.CloseNow()
				t.Fatalf("write raw message: %v", err)
			}
			readCtx, readCancel := context.WithTimeout(context.Background(), 2*time.Second)
			_, _, readErr := raw.Read(readCtx)
			readCancel()
			_ = raw.CloseNow()
			if readErr == nil {
				t.Fatal("malformed control message did not terminate the connection")
			}
			if status := websocket.CloseStatus(readErr); status != websocket.StatusPolicyViolation {
				t.Fatalf("close status = %v (%v), want policy violation", status, readErr)
			}
			if !daemon.Alive() || !agentProc.Alive() {
				t.Fatalf("processes exited after malformed message: daemon=%v agent=%v", daemon.Alive(), agentProc.Alive())
			}
		})
	}

	if !daemon.Alive() || !agentProc.Alive() {
		t.Fatalf("processes exited after invalid messages: daemon=%v agent=%v", daemon.Alive(), agentProc.Alive())
	}
	postCtx, postCancel := context.WithTimeout(context.Background(), 3*time.Second)
	postConn, err := transport.Dial(postCtx, daemonURL, transport.ClientOptions{})
	if err != nil {
		postCancel()
		t.Fatalf("dial daemon after malformed message: %v", err)
	}
	msg, err = postConn.Request(postCtx, proto.TypeHello, "", &proto.Hello{Role: proto.RoleCtl, Name: "post-invalid"})
	postCancel()
	if err != nil {
		_ = postConn.Close()
		t.Fatalf("hello after malformed message: %v", err)
	}
	if welcome, ok := msg.Result.(*proto.Welcome); !ok || welcome == nil || welcome.NodeID == "" {
		_ = postConn.Close()
		t.Fatalf("welcome after malformed message = %#v", msg.Result)
	}
	_ = postConn.Close()
	assertRunDirEntries(t, runDir)

	terminateLoopbackProcesses(t, agentProc, daemon)
	if !loopback.TCPAddressFree(daemonAddr) {
		t.Fatalf("daemon TCP address %s remained bound after shutdown", daemonAddr)
	}
}

func createInstanceWithRetry(t *testing.T, c *netctl.Client, selection proto.PluginSelection, target *proto.InstanceTarget) *proto.InstanceInfo {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var lastErr error
	for {
		info, err := c.CreateInstance(context.Background(), selection, target)
		if err == nil {
			return info
		}
		lastErr = err
		var perr *proto.Error
		if errors.As(err, &perr) && perr != nil && perr.Code == proto.ErrorCodeNodeUnavailable && time.Now().Before(deadline) {
			time.Sleep(2 * time.Millisecond)
			continue
		}
		t.Fatalf("create instance: %v", lastErr)
	}
}

func TestPoCLoopbackPluginHostCrashNotifiesCtlAndCleansUp(t *testing.T) {
	requireLoopbackEnvironment(t)
	pluginPath := nativeGainFixture(t)
	bins := requireHarness(t)
	runDir := t.TempDir()
	pidFile := filepath.Join(runDir, "plugin-host.pid")
	wrapper := writePluginHostWrapper(t, bins.PluginHost, pidFile)
	ports, err := loopback.ReserveUDPPorts(2)
	if err != nil {
		t.Fatalf("reserve UDP ports: %v", err)
	}
	pluginHostPort, ctlPort := ports[0], ports[1]

	daemon, daemonAddr, daemonURL := startLoopbackDaemon(t, bins, runDir)
	agentProc := startLoopbackAgent(t, bins, runDir, daemonURL, "agent-poc", wrapper, []string{pluginPath}, pluginHostPort)
	waitAgentControlConnected(t, daemon, agentProc)

	cfg := config.DefaultCtlConfig()
	cfg.DaemonURL = daemonURL
	cfg.NodeID = "ctl-crash"
	cfg.PluginPath = pluginPath
	cfg.UDP = config.UDPConfig{BindHost: "127.0.0.1", PortMin: ctlPort, PortMax: ctlPort}
	events := make(chan *proto.Message, 32)
	c, err := netctl.Start(context.Background(), cfg, netctl.Options{
		RequestTimeout: 3 * time.Second,
		ConnectTimeout: 3 * time.Second,
		CleanupTimeout: 3 * time.Second,
		Events: func(msg *proto.Message) {
			select {
			case events <- msg:
			default:
			}
		},
	})
	if err != nil {
		t.Fatalf("start control client: %v", err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = c.Close()
		}
	}()
	if _, err := c.CreateSession(context.Background(), "crash"); err != nil {
		t.Fatalf("create session: %v", err)
	}
	selection := proto.PluginSelection{Format: proto.FormatCLAP, Path: pluginPath}
	info := createInstanceWithRetry(t, c, selection, &proto.InstanceTarget{NodeID: "agent-poc"})
	connInfo, err := c.CreateConnection(context.Background())
	if err != nil {
		t.Fatalf("create connection: %v", err)
	}
	pidDeadline := time.Now().Add(3 * time.Second)
	pluginHostPID := 0
	for pluginHostPID == 0 {
		pluginHostPID = readPositivePID(pidFile)
		if pluginHostPID > 0 {
			break
		}
		if time.Now().After(pidDeadline) {
			t.Fatal("timed out waiting for plugin host PID file")
		}
		time.Sleep(2 * time.Millisecond)
	}
	if err := loopback.WaitUDPPortBound(pluginHostPort, 3*time.Second); err != nil {
		t.Fatalf("plugin host UDP port not bound before crash: %v", err)
	}
	if err := syscall.Kill(pluginHostPID, syscall.SIGKILL); err != nil {
		t.Fatalf("kill plugin host %d: %v", pluginHostPID, err)
	}

	var streamFailed *proto.EventStreamState
	var instanceLost *proto.EventInstanceLost
	var failure error
	eventDeadline := time.After(5 * time.Second)
	for streamFailed == nil || instanceLost == nil || failure == nil {
		select {
		case msg := <-events:
			if msg == nil {
				continue
			}
			switch msg.Type {
			case proto.TypeEventStreamState:
				if payload, ok := msg.Payload.(*proto.EventStreamState); ok && payload != nil {
					if payload.StreamID == connInfo.StreamID && payload.State == proto.StreamFailed {
						streamFailed = payload
					}
				}
			case proto.TypeEventInstanceLost:
				if payload, ok := msg.Payload.(*proto.EventInstanceLost); ok && payload != nil {
					if payload.InstanceID == info.InstanceID {
						instanceLost = payload
					}
				}
			}
		case err := <-c.Failures():
			failure = err
		case <-eventDeadline:
			t.Fatalf("timed out waiting for crash events: stream=%v instance=%v failure=%v stderr events pending=%d",
				streamFailed, instanceLost, failure, len(events))
		}
	}
	if streamFailed.Error == nil || streamFailed.Error.Code != proto.ErrorCodeNodeUnavailable {
		t.Fatalf("event.stream_state error = %#v, want node_unavailable", streamFailed.Error)
	}
	if instanceLost.Code != proto.ErrorCodeNodeUnavailable || strings.TrimSpace(instanceLost.Message) == "" {
		t.Fatalf("event.instance_lost = %#v, want node_unavailable with message", instanceLost)
	}
	var failureErr *proto.Error
	if !errors.As(failure, &failureErr) || failureErr == nil || failureErr.Code != proto.ErrorCodeNodeUnavailable {
		t.Fatalf("control client failure = %v, want node_unavailable", failure)
	}
	if err := loopback.WaitFor("control client stream cleared after crash", 3*time.Second, func() bool {
		return c.ActiveStreamID() == 0
	}); err != nil {
		t.Fatalf("control client stream after crash: %v", err)
	}
	if err := loopback.WaitProcessGone(pluginHostPID, 3*time.Second); err != nil {
		t.Fatalf("plugin host process remained after crash: %v", err)
	}
	if err := loopback.WaitProcessChild(agentProc.PID(), 0, 0, 3*time.Second); err != nil {
		t.Fatalf("agent child remained after crash: %v", err)
	}
	if err := loopback.WaitUDPPortFree(pluginHostPort, 3*time.Second); err != nil {
		t.Fatalf("plugin host UDP port remained after crash: %v", err)
	}
	if !daemon.Alive() || !agentProc.Alive() {
		t.Fatalf("daemon/agent exited after plugin host crash: daemon=%v agent=%v", daemon.Alive(), agentProc.Alive())
	}
	if err := c.Cleanup(); err != nil {
		t.Fatalf("control client cleanup after crash: %v", err)
	}
	if c.SessionID() != "" || c.Instance() != nil || c.Connection() != nil || c.ActiveStreamID() != 0 {
		t.Fatalf("control client state remained after cleanup: session=%q instance=%v connection=%v stream=%d",
			c.SessionID(), c.Instance(), c.Connection(), c.ActiveStreamID())
	}
	if err := c.Close(); err != nil {
		t.Fatalf("control client close after crash: %v", err)
	}
	closed = true
	if err := loopback.WaitUDPPortFree(ctlPort, 3*time.Second); err != nil {
		t.Fatalf("control client UDP port remained after crash cleanup: %v", err)
	}
	assertRunDirEntries(t, runDir, "plugin-host.pid")

	terminateLoopbackProcesses(t, agentProc, daemon)
	if !loopback.TCPAddressFree(daemonAddr) {
		t.Fatalf("daemon TCP address %s remained bound after shutdown", daemonAddr)
	}
	if err := loopback.WaitUDPPortFree(pluginHostPort, 3*time.Second); err != nil {
		t.Fatalf("plugin host UDP port remained after shutdown: %v", err)
	}
	if err := loopback.WaitUDPPortFree(ctlPort, 3*time.Second); err != nil {
		t.Fatalf("control client UDP port remained after shutdown: %v", err)
	}
	assertRunDirEntries(t, runDir, "plugin-host.pid")
}

func stopLoopbackProcess(t *testing.T, pid int) {
	t.Helper()
	if err := syscall.Kill(pid, syscall.SIGSTOP); err != nil {
		t.Fatalf("stop process %d: %v", pid, err)
	}
	deadline := time.Now().Add(3 * time.Second)
	statusPath := fmt.Sprintf("/proc/%d/status", pid)
	for {
		data, err := os.ReadFile(statusPath)
		if err == nil {
			for _, line := range strings.Split(string(data), "\n") {
				if !strings.HasPrefix(line, "State:") {
					continue
				}
				fields := strings.Fields(line)
				if len(fields) >= 2 && (fields[1] == "T" || fields[1] == "t") {
					return
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for process %d to stop (last error: %v)", pid, err)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestPoCLoopbackControlTimeoutAndCleanup(t *testing.T) {
	requireLoopbackEnvironment(t)
	pluginPath := nativeGainFixture(t)
	bins := requireHarness(t)
	runDir := t.TempDir()
	pidFile := filepath.Join(runDir, "plugin-host.pid")
	wrapper := writePluginHostWrapper(t, bins.PluginHost, pidFile)
	ports, err := loopback.ReserveUDPPorts(2)
	if err != nil {
		t.Fatalf("reserve UDP ports: %v", err)
	}
	pluginHostPort, ctlPort := ports[0], ports[1]

	daemon, daemonAddr, daemonURL := startLoopbackDaemon(t, bins, runDir)
	agentProc := startLoopbackAgent(t, bins, runDir, daemonURL, "agent-poc", wrapper, []string{pluginPath}, pluginHostPort)
	waitAgentControlConnected(t, daemon, agentProc)
	waitAgentCatalogReady(t, daemonURL)

	cfg := config.DefaultCtlConfig()
	cfg.DaemonURL = daemonURL
	cfg.NodeID = "ctl-timeout"
	cfg.PluginPath = pluginPath
	cfg.UDP = config.UDPConfig{BindHost: "127.0.0.1", PortMin: ctlPort, PortMax: ctlPort}
	controlTimeout := 100 * time.Millisecond
	c, err := netctl.Start(context.Background(), cfg, netctl.Options{
		RequestTimeout: controlTimeout,
		ConnectTimeout: 3 * time.Second,
		CleanupTimeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatalf("start control client: %v", err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = c.Close()
		}
	}()
	if _, err := c.CreateSession(context.Background(), "timeout"); err != nil {
		t.Fatalf("create session: %v", err)
	}
	stopLoopbackProcess(t, agentProc.PID())
	resumed := false
	resume := func() {
		if !resumed {
			_ = syscall.Kill(agentProc.PID(), syscall.SIGCONT)
			resumed = true
		}
	}
	defer resume()

	start := time.Now()
	_, err = c.CreateInstance(context.Background(), proto.PluginSelection{Format: proto.FormatCLAP, Path: pluginPath},
		&proto.InstanceTarget{NodeID: "agent-poc"})
	if err == nil {
		t.Fatalf("instance.create succeeded while agent was stopped")
	}
	if !errors.Is(err, transport.ErrTimeout) && !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("instance.create timeout error = %v, want timeout", err)
	}
	if elapsed := time.Since(start); elapsed < controlTimeout/2 || elapsed > 2*time.Second {
		t.Fatalf("instance.create control client timeout elapsed = %v", elapsed)
	}
	if c.Instance() != nil {
		t.Fatalf("control client stored instance after timeout: %#v", c.Instance())
	}
	if !daemon.Alive() || !agentProc.Alive() {
		t.Fatalf("process exited during control timeout: daemon=%v agent=%v", daemon.Alive(), agentProc.Alive())
	}

	resume()
	if err := c.Cleanup(); err != nil {
		t.Fatalf("control client cleanup after timeout: %v", err)
	}
	pluginHostPID := readPositivePID(pidFile)
	if pluginHostPID <= 0 {
		t.Fatal("plugin host process was not started after agent resumed")
	}
	if err := loopback.WaitProcessGone(pluginHostPID, 3*time.Second); err != nil {
		t.Fatalf("plugin host process remained after timeout cleanup: %v", err)
	}
	if err := loopback.WaitProcessChild(agentProc.PID(), 0, 0, 3*time.Second); err != nil {
		t.Fatalf("agent child remained after timeout cleanup: %v", err)
	}
	if err := loopback.WaitUDPPortFree(pluginHostPort, 3*time.Second); err != nil {
		t.Fatalf("plugin host UDP port remained after timeout cleanup: %v", err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("control client close after timeout: %v", err)
	}
	closed = true
	if err := loopback.WaitUDPPortFree(ctlPort, 3*time.Second); err != nil {
		t.Fatalf("control client UDP port remained after timeout cleanup: %v", err)
	}
	if !daemon.Alive() || !agentProc.Alive() {
		t.Fatalf("daemon/agent exited after timeout cleanup: daemon=%v agent=%v", daemon.Alive(), agentProc.Alive())
	}
	assertRunDirEntries(t, runDir, "plugin-host.pid")

	terminateLoopbackProcesses(t, agentProc, daemon)
	if !loopback.TCPAddressFree(daemonAddr) {
		t.Fatalf("daemon TCP address %s remained bound after shutdown", daemonAddr)
	}
}
