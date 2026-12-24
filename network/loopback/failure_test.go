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
	netclient "github.com/nyarla/plugwith/network/client"
	"github.com/nyarla/plugwith/network/config"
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

func startLoopbackCentral(t *testing.T, bins loopback.Binaries, runDir string) (*loopback.Process, string, string) {
	t.Helper()
	addr, err := loopback.ReserveTCPAddress()
	if err != nil {
		t.Fatalf("reserve central address: %v", err)
	}
	proc, err := loopback.Start("central", bins.Central, []string{"-listen", addr}, runDir)
	if err != nil {
		t.Fatalf("start central: %v", err)
	}
	t.Cleanup(proc.Cleanup)
	if err := loopback.WaitTCPReady(addr, 3*time.Second); err != nil {
		t.Fatalf("central ready: %v (stderr: %s)", err, proc.Stderr())
	}
	return proc, addr, "ws://" + addr + transport.DefaultPath
}

func startLoopbackExec(t *testing.T, bins loopback.Binaries, runDir, centralURL, nodeID, wrapper string, pluginPaths []string, workerPort uint16) *loopback.Process {
	t.Helper()
	args := []string{
		"-central-url", centralURL,
		"-node-id", nodeID,
		"-worker", wrapper,
		"-udp-host", "127.0.0.1",
		"-udp-port-min", strconv.Itoa(int(workerPort)),
		"-udp-port-max", strconv.Itoa(int(workerPort)),
	}
	for _, pluginPath := range pluginPaths {
		args = append(args, "-plugin", pluginPath)
	}
	proc, err := loopback.Start("exec", bins.Exec, args, runDir)
	if err != nil {
		t.Fatalf("start exec: %v", err)
	}
	t.Cleanup(proc.Cleanup)
	return proc
}

func waitExecControlConnected(t *testing.T, central, execProc *loopback.Process) {
	t.Helper()
	if err := loopback.WaitForSocketFDS(central.PID(), 2, 3*time.Second); err != nil {
		t.Fatalf("exec did not connect to central: %v (exec stderr: %s, central stderr: %s)",
			err, execProc.Stderr(), central.Stderr())
	}
	if err := loopback.WaitForSocketFDS(execProc.PID(), 1, 3*time.Second); err != nil {
		t.Fatalf("exec control socket not open: %v (exec stderr: %s)", err, execProc.Stderr())
	}
}

// waitExecCatalogReady waits until the execution node has registered and its
// catalog is visible at the central node. It probes with a plugin path that
// is deliberately not in the catalog: before registration the central node
// reports node_unavailable, and after registration plugin_not_found.
func waitExecCatalogReady(t *testing.T, centralURL string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	var lastReason string
	for {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		conn, err := transport.Dial(ctx, centralURL, transport.ClientOptions{})
		if err != nil {
			lastReason = fmt.Sprintf("dial: %v", err)
			cancel()
		} else {
			_, helloErr := conn.Request(ctx, proto.TypeHello, "", &proto.Hello{
				Role: proto.RoleClient,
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
							lastReason = "exec node not registered yet"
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
			t.Fatalf("timed out waiting for exec catalog registration: %s", lastReason)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

type loopbackClientResult struct {
	workerPID int
	exitCode  int
	stderr    string
}

func runLoopbackClient(t *testing.T, bins loopback.Binaries, args []string, runDir, pidFile string) loopbackClientResult {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for attempt := 1; ; attempt++ {
		_ = os.Remove(pidFile)
		proc, err := loopback.Start("client", bins.Client, args, runDir)
		if err != nil {
			t.Fatalf("start client attempt %d: %v", attempt, err)
		}
		if err := proc.Wait(10 * time.Second); err != nil {
			if errors.Is(err, loopback.ErrTimeout) {
				proc.Cleanup()
				t.Fatalf("client attempt %d did not exit: stderr=%s", attempt, proc.Stderr())
			}
			var exitErr *osexec.ExitError
			if !errors.As(err, &exitErr) {
				proc.Cleanup()
				t.Fatalf("client attempt %d wait: %v", attempt, err)
			}
			stderr := proc.Stderr()
			workerPID := readPositivePID(pidFile)
			if workerPID == 0 && strings.Contains(stderr, "node_unavailable") && time.Now().Before(deadline) {
				time.Sleep(20 * time.Millisecond)
				continue
			}
			return loopbackClientResult{workerPID: workerPID, exitCode: exitErr.ExitCode(), stderr: stderr}
		}
		return loopbackClientResult{workerPID: readPositivePID(pidFile), exitCode: 0, stderr: proc.Stderr()}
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
			pidFile := filepath.Join(runDir, "worker.pid")
			wrapper := writeWorkerWrapper(t, bins.Worker, pidFile)
			ports, err := loopback.ReserveUDPPorts(2)
			if err != nil {
				t.Fatalf("reserve UDP ports: %v", err)
			}
			workerPort, clientPort := ports[0], ports[1]

			central, centralAddr, centralURL := startLoopbackCentral(t, bins, runDir)
			execProc := startLoopbackExec(t, bins, runDir, centralURL, "exec-poc", wrapper, []string{pluginPath}, workerPort)
			waitExecControlConnected(t, central, execProc)
			waitExecCatalogReady(t, centralURL)

			args := clientArgs(centralURL, pluginPath, clientPort, "")
			res := runLoopbackClient(t, bins, args, runDir, pidFile)
			if res.exitCode != 1 {
				t.Fatalf("client exit code = %d, want 1 (stderr: %s)", res.exitCode, res.stderr)
			}
			if !strings.Contains(res.stderr, "instance.create") || !strings.Contains(res.stderr, "plugin_load_failed") {
				t.Fatalf("client stderr = %q, want instance.create and plugin_load_failed", res.stderr)
			}
			if res.workerPID <= 0 {
				t.Fatal("worker process was not started before plugin load failure")
			}
			if err := loopback.WaitProcessGone(res.workerPID, 3*time.Second); err != nil {
				t.Fatalf("worker process remained after load failure: %v", err)
			}
			// A second request must also be accepted and fail cleanly: the
			// supervisor and worker lifecycle stay usable after load failure.
			res2 := runLoopbackClient(t, bins, args, runDir, pidFile)
			if res2.exitCode != 1 {
				t.Fatalf("second client exit code = %d, want 1 (stderr: %s)", res2.exitCode, res2.stderr)
			}
			if !strings.Contains(res2.stderr, "instance.create") || !strings.Contains(res2.stderr, "plugin_load_failed") {
				t.Fatalf("second client stderr = %q, want instance.create and plugin_load_failed", res2.stderr)
			}
			if res2.workerPID <= 0 {
				t.Fatal("second worker process was not started before plugin load failure")
			}
			if err := loopback.WaitProcessGone(res2.workerPID, 3*time.Second); err != nil {
				t.Fatalf("second worker process remained after load failure: %v", err)
			}
			if err := loopback.WaitProcessChild(execProc.PID(), 0, 0, 3*time.Second); err != nil {
				t.Fatalf("exec child remained after load failure: %v", err)
			}
			if err := loopback.WaitUDPPortFree(workerPort, 3*time.Second); err != nil {
				t.Fatalf("worker UDP port remained after load failure: %v", err)
			}
			if err := loopback.WaitUDPPortFree(clientPort, 3*time.Second); err != nil {
				t.Fatalf("client UDP port remained after load failure: %v", err)
			}
			if !central.Alive() || !execProc.Alive() {
				t.Fatalf("central/exec exited after load failure: central=%v exec=%v", central.Alive(), execProc.Alive())
			}
			assertRunDirEntries(t, runDir, "worker.pid")

			terminateLoopbackProcesses(t, execProc, central)
			for name, pid := range map[string]int{"central": central.PID(), "exec": execProc.PID()} {
				if err := loopback.WaitProcessGone(pid, 3*time.Second); err != nil {
					t.Fatalf("%s process remained after shutdown: %v", name, err)
				}
			}
			if !loopback.TCPAddressFree(centralAddr) {
				t.Fatalf("central TCP address %s remained bound after shutdown", centralAddr)
			}
			assertRunDirEntries(t, runDir, "worker.pid")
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
	workerPorts, err := loopback.ReserveUDPPorts(1)
	if err != nil {
		t.Fatalf("reserve worker UDP port: %v", err)
	}
	central, centralAddr, centralURL := startLoopbackCentral(t, bins, runDir)
	execProc := startLoopbackExec(t, bins, runDir, centralURL, "exec-poc",
		filepath.Join(runDir, "unused-worker"), []string{pluginPath}, workerPorts[0])
	waitExecControlConnected(t, central, execProc)
	waitExecCatalogReady(t, centralURL)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := transport.Dial(ctx, centralURL, transport.ClientOptions{})
	if err != nil {
		t.Fatalf("dial central: %v", err)
	}
	_, err = conn.Request(ctx, proto.TypeHeartbeat, "", &proto.Heartbeat{})
	var perr *proto.Error
	if !errors.As(err, &perr) || perr == nil || perr.Code != proto.ErrorCodeInvalidMessage {
		_ = conn.Close()
		t.Fatalf("heartbeat before hello error = %v, want invalid_message", err)
	}
	msg, err := conn.Request(ctx, proto.TypeHello, "", &proto.Hello{Role: proto.RoleClient, Name: "invalid-probe"})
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
			raw, _, err := websocket.Dial(rawCtx, centralURL, nil)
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
			if !central.Alive() || !execProc.Alive() {
				t.Fatalf("processes exited after malformed message: central=%v exec=%v", central.Alive(), execProc.Alive())
			}
		})
	}

	if !central.Alive() || !execProc.Alive() {
		t.Fatalf("processes exited after invalid messages: central=%v exec=%v", central.Alive(), execProc.Alive())
	}
	postCtx, postCancel := context.WithTimeout(context.Background(), 3*time.Second)
	postConn, err := transport.Dial(postCtx, centralURL, transport.ClientOptions{})
	if err != nil {
		postCancel()
		t.Fatalf("dial central after malformed message: %v", err)
	}
	msg, err = postConn.Request(postCtx, proto.TypeHello, "", &proto.Hello{Role: proto.RoleClient, Name: "post-invalid"})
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

	terminateLoopbackProcesses(t, execProc, central)
	if !loopback.TCPAddressFree(centralAddr) {
		t.Fatalf("central TCP address %s remained bound after shutdown", centralAddr)
	}
}

func createInstanceWithRetry(t *testing.T, c *netclient.Client, selection proto.PluginSelection, target *proto.InstanceTarget) *proto.InstanceInfo {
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
			time.Sleep(20 * time.Millisecond)
			continue
		}
		t.Fatalf("create instance: %v", lastErr)
	}
}

func TestPoCLoopbackWorkerCrashNotifiesClientAndCleansUp(t *testing.T) {
	requireLoopbackEnvironment(t)
	pluginPath := nativeGainFixture(t)
	bins := requireHarness(t)
	runDir := t.TempDir()
	pidFile := filepath.Join(runDir, "worker.pid")
	wrapper := writeWorkerWrapper(t, bins.Worker, pidFile)
	ports, err := loopback.ReserveUDPPorts(2)
	if err != nil {
		t.Fatalf("reserve UDP ports: %v", err)
	}
	workerPort, clientPort := ports[0], ports[1]

	central, centralAddr, centralURL := startLoopbackCentral(t, bins, runDir)
	execProc := startLoopbackExec(t, bins, runDir, centralURL, "exec-poc", wrapper, []string{pluginPath}, workerPort)
	waitExecControlConnected(t, central, execProc)

	cfg := config.DefaultClientConfig()
	cfg.CentralURL = centralURL
	cfg.NodeID = "client-crash"
	cfg.PluginPath = pluginPath
	cfg.UDP = config.UDPConfig{BindHost: "127.0.0.1", PortMin: clientPort, PortMax: clientPort}
	events := make(chan *proto.Message, 32)
	c, err := netclient.Start(context.Background(), cfg, netclient.Options{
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
		t.Fatalf("start client: %v", err)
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
	info := createInstanceWithRetry(t, c, selection, &proto.InstanceTarget{NodeID: "exec-poc"})
	connInfo, err := c.CreateConnection(context.Background())
	if err != nil {
		t.Fatalf("create connection: %v", err)
	}
	pidDeadline := time.Now().Add(3 * time.Second)
	workerPID := 0
	for workerPID == 0 {
		workerPID = readPositivePID(pidFile)
		if workerPID > 0 {
			break
		}
		if time.Now().After(pidDeadline) {
			t.Fatal("timed out waiting for worker PID file")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := loopback.WaitUDPPortBound(workerPort, 3*time.Second); err != nil {
		t.Fatalf("worker UDP port not bound before crash: %v", err)
	}
	if err := syscall.Kill(workerPID, syscall.SIGKILL); err != nil {
		t.Fatalf("kill worker %d: %v", workerPID, err)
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
		t.Fatalf("client failure = %v, want node_unavailable", failure)
	}
	if err := loopback.WaitFor("client stream cleared after crash", 3*time.Second, func() bool {
		return c.ActiveStreamID() == 0
	}); err != nil {
		t.Fatalf("client stream after crash: %v", err)
	}
	if err := loopback.WaitProcessGone(workerPID, 3*time.Second); err != nil {
		t.Fatalf("worker process remained after crash: %v", err)
	}
	if err := loopback.WaitProcessChild(execProc.PID(), 0, 0, 3*time.Second); err != nil {
		t.Fatalf("exec child remained after crash: %v", err)
	}
	if err := loopback.WaitUDPPortFree(workerPort, 3*time.Second); err != nil {
		t.Fatalf("worker UDP port remained after crash: %v", err)
	}
	if !central.Alive() || !execProc.Alive() {
		t.Fatalf("central/exec exited after worker crash: central=%v exec=%v", central.Alive(), execProc.Alive())
	}
	if err := c.Cleanup(); err != nil {
		t.Fatalf("client cleanup after crash: %v", err)
	}
	if c.SessionID() != "" || c.Instance() != nil || c.Connection() != nil || c.ActiveStreamID() != 0 {
		t.Fatalf("client state remained after cleanup: session=%q instance=%v connection=%v stream=%d",
			c.SessionID(), c.Instance(), c.Connection(), c.ActiveStreamID())
	}
	if err := c.Close(); err != nil {
		t.Fatalf("client close after crash: %v", err)
	}
	closed = true
	if err := loopback.WaitUDPPortFree(clientPort, 3*time.Second); err != nil {
		t.Fatalf("client UDP port remained after crash cleanup: %v", err)
	}
	assertRunDirEntries(t, runDir, "worker.pid")

	terminateLoopbackProcesses(t, execProc, central)
	if !loopback.TCPAddressFree(centralAddr) {
		t.Fatalf("central TCP address %s remained bound after shutdown", centralAddr)
	}
	if err := loopback.WaitUDPPortFree(workerPort, 3*time.Second); err != nil {
		t.Fatalf("worker UDP port remained after shutdown: %v", err)
	}
	if err := loopback.WaitUDPPortFree(clientPort, 3*time.Second); err != nil {
		t.Fatalf("client UDP port remained after shutdown: %v", err)
	}
	assertRunDirEntries(t, runDir, "worker.pid")
}

func TestPoCLoopbackControlTimeoutAndCleanup(t *testing.T) {
	requireLoopbackEnvironment(t)
	pluginPath := nativeGainFixture(t)
	bins := requireHarness(t)
	runDir := t.TempDir()
	pidFile := filepath.Join(runDir, "worker.pid")
	wrapper := writeWorkerWrapper(t, bins.Worker, pidFile)
	ports, err := loopback.ReserveUDPPorts(2)
	if err != nil {
		t.Fatalf("reserve UDP ports: %v", err)
	}
	workerPort, clientPort := ports[0], ports[1]

	central, centralAddr, centralURL := startLoopbackCentral(t, bins, runDir)
	execProc := startLoopbackExec(t, bins, runDir, centralURL, "exec-poc", wrapper, []string{pluginPath}, workerPort)
	waitExecControlConnected(t, central, execProc)
	waitExecCatalogReady(t, centralURL)

	cfg := config.DefaultClientConfig()
	cfg.CentralURL = centralURL
	cfg.NodeID = "client-timeout"
	cfg.PluginPath = pluginPath
	cfg.UDP = config.UDPConfig{BindHost: "127.0.0.1", PortMin: clientPort, PortMax: clientPort}
	c, err := netclient.Start(context.Background(), cfg, netclient.Options{
		RequestTimeout: 200 * time.Millisecond,
		ConnectTimeout: 3 * time.Second,
		CleanupTimeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatalf("start client: %v", err)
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
	if err := syscall.Kill(execProc.PID(), syscall.SIGSTOP); err != nil {
		t.Fatalf("stop exec process: %v", err)
	}
	resumed := false
	resume := func() {
		if !resumed {
			_ = syscall.Kill(execProc.PID(), syscall.SIGCONT)
			resumed = true
		}
	}
	defer resume()

	start := time.Now()
	_, err = c.CreateInstance(context.Background(), proto.PluginSelection{Format: proto.FormatCLAP, Path: pluginPath},
		&proto.InstanceTarget{NodeID: "exec-poc"})
	if err == nil {
		t.Fatalf("instance.create succeeded while exec was stopped")
	}
	if !errors.Is(err, transport.ErrTimeout) && !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("instance.create timeout error = %v, want timeout", err)
	}
	if elapsed := time.Since(start); elapsed < 100*time.Millisecond || elapsed > 2*time.Second {
		t.Fatalf("instance.create client timeout elapsed = %v", elapsed)
	}
	if c.Instance() != nil {
		t.Fatalf("client stored instance after timeout: %#v", c.Instance())
	}
	if !central.Alive() || !execProc.Alive() {
		t.Fatalf("process exited during control timeout: central=%v exec=%v", central.Alive(), execProc.Alive())
	}

	resume()
	if err := c.Cleanup(); err != nil {
		t.Fatalf("client cleanup after timeout: %v", err)
	}
	workerPID := readPositivePID(pidFile)
	if workerPID <= 0 {
		t.Fatal("worker process was not started after exec resumed")
	}
	if err := loopback.WaitProcessGone(workerPID, 3*time.Second); err != nil {
		t.Fatalf("worker process remained after timeout cleanup: %v", err)
	}
	if err := loopback.WaitProcessChild(execProc.PID(), 0, 0, 3*time.Second); err != nil {
		t.Fatalf("exec child remained after timeout cleanup: %v", err)
	}
	if err := loopback.WaitUDPPortFree(workerPort, 3*time.Second); err != nil {
		t.Fatalf("worker UDP port remained after timeout cleanup: %v", err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("client close after timeout: %v", err)
	}
	closed = true
	if err := loopback.WaitUDPPortFree(clientPort, 3*time.Second); err != nil {
		t.Fatalf("client UDP port remained after timeout cleanup: %v", err)
	}
	if !central.Alive() || !execProc.Alive() {
		t.Fatalf("central/exec exited after timeout cleanup: central=%v exec=%v", central.Alive(), execProc.Alive())
	}
	assertRunDirEntries(t, runDir, "worker.pid")

	terminateLoopbackProcesses(t, execProc, central)
	if !loopback.TCPAddressFree(centralAddr) {
		t.Fatalf("central TCP address %s remained bound after shutdown", centralAddr)
	}
}
