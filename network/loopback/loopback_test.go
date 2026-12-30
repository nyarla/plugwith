package loopback_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nyarla/plugwith/internal/clapfixture"
	netctl "github.com/nyarla/plugwith/network/ctl"
	"github.com/nyarla/plugwith/network/fixture"
	"github.com/nyarla/plugwith/network/loopback"
	"github.com/nyarla/plugwith/network/transport"
)

const loopbackTestDuration = 100 * time.Millisecond

var (
	harnessOnce sync.Once
	harnessBins loopback.Binaries
	harnessErr  error
	harnessDir  string

	nativeGainOnce sync.Once
	nativeGainPath string
	nativeGainErr  error
)

func TestMain(m *testing.M) {
	code := m.Run()
	if harnessDir != "" {
		_ = os.RemoveAll(harnessDir)
	}
	os.Exit(code)
}

func requireHarness(t *testing.T) loopback.Binaries {
	t.Helper()
	harnessOnce.Do(func() {
		dir, err := os.MkdirTemp("", "plugwith-loopback-bins-")
		if err != nil {
			harnessErr = err
			return
		}
		harnessDir = dir
		harnessBins, harnessErr = loopback.BuildBinaries(dir)
	})
	if harnessErr != nil {
		t.Fatalf("build PoC process binaries: %v", harnessErr)
	}
	return harnessBins
}

func nativeGainFixture(t *testing.T) string {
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
	nativeGainOnce.Do(func() {
		nativeGainPath, nativeGainErr = fixture.BuildGainCLAP()
	})
	if nativeGainErr != nil {
		t.Fatalf("BuildGainCLAP: %v", nativeGainErr)
	}
	return nativeGainPath
}

func writePluginHostWrapper(t *testing.T, pluginHost, pidFile string) string {
	t.Helper()
	scriptPath := filepath.Join(t.TempDir(), "plugin-host-wrapper.sh")
	content := fmt.Sprintf("#!/bin/sh\necho $$ > %q\nexec %q \"$@\"\n", pidFile, pluginHost)
	if err := os.WriteFile(scriptPath, []byte(content), 0o755); err != nil {
		t.Fatalf("write plugin host wrapper: %v", err)
	}
	return scriptPath
}

func readPositivePID(path string) int {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		return 0
	}
	return pid
}

func ctlArgs(url, pluginPath string, ctlPort uint16, outputPath string, duration time.Duration) []string {
	port := strconv.Itoa(int(ctlPort))
	return []string{
		"-daemon-url", url,
		"-node-id", "ctl-poc",
		"-udp-host", "127.0.0.1",
		"-udp-port-min", port,
		"-udp-port-max", port,
		"-plugin", pluginPath,
		"-param", "id:1=0.35",
		"-target-node-id", "agent-poc",
		"-duration", duration.String(),
		"-output", outputPath,
	}
}

func startCtlAndPluginHost(t *testing.T, bins loopback.Binaries, args []string, runDir, pidFile, outputPath string) (*loopback.Process, int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var lastStderr string
attemptLoop:
	for attempt := 1; ; attempt++ {
		_ = os.Remove(pidFile)
		_ = os.Remove(outputPath)
		proc, err := loopback.Start("ctl", bins.Ctl, args, runDir)
		if err != nil {
			t.Fatalf("start control client attempt %d: %v", attempt, err)
		}
		for {
			if pid := readPositivePID(pidFile); pid > 0 {
				t.Cleanup(proc.Cleanup)
				return proc, pid
			}
			select {
			case <-proc.Done():
				waitErr := proc.Wait(time.Second)
				lastStderr = proc.Stderr()
				if strings.Contains(lastStderr, "node_unavailable") && time.Now().Before(deadline) {
					time.Sleep(5 * time.Millisecond)
					continue attemptLoop
				}
				t.Fatalf("control client attempt %d exited before starting plugin host: %v (stderr: %s)",
					attempt, waitErr, lastStderr)
			default:
			}
			if time.Now().After(deadline) {
				proc.Cleanup()
				t.Fatalf("timed out waiting for plugin host PID file; last control client stderr: %s", lastStderr)
			}
			time.Sleep(2 * time.Millisecond)
		}
	}
}

func TestPoCLoopbackAudioRoundTripAndCleanup(t *testing.T) {
	pluginPath := nativeGainFixture(t)
	bins := requireHarness(t)
	golden, err := fixture.LoadGolden()
	if err != nil {
		t.Fatalf("LoadGolden: %v", err)
	}

	runDir := t.TempDir()
	pluginHostPIDFile := filepath.Join(runDir, "plugin-host.pid")
	outputPath := filepath.Join(runDir, "pseudo-output.json")
	wrapper := writePluginHostWrapper(t, bins.PluginHost, pluginHostPIDFile)

	daemonAddr, err := loopback.ReserveTCPAddress()
	if err != nil {
		t.Fatalf("reserve daemon address: %v", err)
	}
	udpPorts, err := loopback.ReserveUDPPorts(2)
	if err != nil {
		t.Fatalf("reserve UDP ports: %v", err)
	}
	pluginHostPort, ctlPort := udpPorts[0], udpPorts[1]

	daemon, err := loopback.Start("daemon", bins.Daemon, []string{
		"-listen", daemonAddr,
	}, runDir)
	if err != nil {
		t.Fatalf("start daemon: %v", err)
	}
	t.Cleanup(daemon.Cleanup)
	if err := loopback.WaitTCPReady(daemonAddr, 3*time.Second); err != nil {
		t.Fatalf("daemon ready: %v (stderr: %s)", err, daemon.Stderr())
	}

	daemonURL := "ws://" + daemonAddr + transport.DefaultPath
	agentProc, err := loopback.Start("agent", bins.Agent, []string{
		"-daemon-url", daemonURL,
		"-node-id", "agent-poc",
		"-plugin-host", wrapper,
		"-plugin", pluginPath,
		"-udp-host", "127.0.0.1",
		"-udp-port-min", strconv.Itoa(int(pluginHostPort)),
		"-udp-port-max", strconv.Itoa(int(pluginHostPort)),
	}, runDir)
	if err != nil {
		t.Fatalf("start agent: %v", err)
	}
	t.Cleanup(agentProc.Cleanup)
	if err := loopback.WaitForSocketFDS(daemon.PID(), 2, 3*time.Second); err != nil {
		t.Fatalf("agent did not register with daemon: %v (agent stderr: %s, daemon stderr: %s)",
			err, agentProc.Stderr(), daemon.Stderr())
	}
	if err := loopback.WaitForSocketFDS(agentProc.PID(), 1, 3*time.Second); err != nil {
		t.Fatalf("agent control socket not open: %v (agent stderr: %s)", err, agentProc.Stderr())
	}

	args := ctlArgs(daemonURL, pluginPath, ctlPort, outputPath, loopbackTestDuration)
	ctlProc, pluginHostPID := startCtlAndPluginHost(t, bins, args, runDir, pluginHostPIDFile, outputPath)
	if err := loopback.WaitProcessChild(agentProc.PID(), pluginHostPID, 1, 3*time.Second); err != nil {
		t.Fatalf("plugin host is not the sole child of agent: %v", err)
	}
	parentPID, err := loopback.ProcessParent(pluginHostPID)
	if err != nil {
		t.Fatalf("plugin host parent: %v", err)
	}
	if parentPID != agentProc.PID() {
		t.Fatalf("plugin host parent PID = %d, want agent PID %d", parentPID, agentProc.PID())
	}
	if err := loopback.WaitUDPPortBound(pluginHostPort, 3*time.Second); err != nil {
		t.Fatalf("plugin host UDP port not bound while active: %v", err)
	}
	if err := loopback.WaitUDPPortBound(ctlPort, 3*time.Second); err != nil {
		t.Fatalf("control client UDP port not bound while active: %v", err)
	}

	processes := map[string]int{
		"harness":     os.Getpid(),
		"daemon":      daemon.PID(),
		"agent":       agentProc.PID(),
		"plugin-host": pluginHostPID,
		"ctl":         ctlProc.PID(),
	}
	seen := make(map[int]string, len(processes))
	for name, pid := range processes {
		if pid <= 0 {
			t.Fatalf("%s PID = %d", name, pid)
		}
		if other, exists := seen[pid]; exists {
			t.Fatalf("%s and %s share PID %d", name, other, pid)
		}
		seen[pid] = name
	}
	if !daemon.Alive() || !agentProc.Alive() || !ctlProc.Alive() {
		t.Fatalf("process exited during active stream: daemon=%v agent=%v control client=%v",
			daemon.Alive(), agentProc.Alive(), ctlProc.Alive())
	}
	if !loopback.ProcessAlive(pluginHostPID) {
		t.Fatalf("plugin host PID %d is not alive during active stream", pluginHostPID)
	}

	if err := ctlProc.Wait(10 * time.Second); err != nil {
		if errors.Is(err, loopback.ErrTimeout) {
			ctlProc.Cleanup()
			t.Fatalf("control client did not finish: stderr=%s", ctlProc.Stderr())
		}
		t.Fatalf("control client exit: %v (stderr: %s)", err, ctlProc.Stderr())
	}
	if stderrText := ctlProc.Stderr(); strings.TrimSpace(stderrText) != "" {
		t.Fatalf("control client wrote stderr on success: %q", stderrText)
	}

	data, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("read control client pseudo output: %v", err)
	}
	var got netctl.PseudoOutput
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("decode control client pseudo output: %v", err)
	}
	if got.StreamID == 0 ||
		got.SampleRate != fixture.SampleRate ||
		got.Channels != fixture.Channels ||
		got.FramesPerPacket != fixture.FramesPerPacket ||
		got.Packets < fixture.Blocks ||
		got.Frames < fixture.Frames ||
		got.Frames != int(got.Packets)*fixture.FramesPerPacket ||
		len(got.Samples) != fixture.Channels*got.Frames ||
		got.Sent != fixture.Blocks ||
		got.SendErrors != 0 ||
		got.Dropped != 0 {
		t.Fatalf("pseudo output metadata = {%+v}", got)
	}
	// The continuous pump keeps sending blocks after the four pseudo input
	// blocks. The first fixture.Frames frames of each channel must still match
	// the existing gain golden output.
	first := make([]float32, fixture.Channels*fixture.Frames)
	for ch := 0; ch < fixture.Channels; ch++ {
		src := ch * got.Frames
		dst := ch * fixture.Frames
		copy(first[dst:dst+fixture.Frames], got.Samples[src:src+fixture.Frames])
	}
	if err := fixture.CompareSamples(first, golden.Samples); err != nil {
		t.Fatalf("pseudo output does not match golden fixture: %v", err)
	}

	if err := loopback.WaitProcessGone(pluginHostPID, 3*time.Second); err != nil {
		t.Fatalf("plugin host not cleaned up after control client exit: %v", err)
	}
	if err := loopback.WaitProcessChild(agentProc.PID(), 0, 0, 3*time.Second); err != nil {
		t.Fatalf("agent child not cleaned up after control client exit: %v", err)
	}
	if err := loopback.WaitUDPPortFree(pluginHostPort, 3*time.Second); err != nil {
		t.Fatalf("plugin host UDP port after control client exit: %v", err)
	}
	if err := loopback.WaitUDPPortFree(ctlPort, 3*time.Second); err != nil {
		t.Fatalf("control client UDP port after control client exit: %v", err)
	}
	if !daemon.Alive() || !agentProc.Alive() {
		t.Fatalf("daemon/agent exited prematurely: daemon=%v agent=%v", daemon.Alive(), agentProc.Alive())
	}

	if err := agentProc.Terminate(3 * time.Second); err != nil {
		t.Fatalf("terminate agent: %v (stderr: %s)", err, agentProc.Stderr())
	}
	if err := daemon.Terminate(3 * time.Second); err != nil {
		t.Fatalf("terminate daemon: %v (stderr: %s)", err, daemon.Stderr())
	}
	for name, pid := range map[string]int{
		"daemon":      daemon.PID(),
		"agent":       agentProc.PID(),
		"plugin-host": pluginHostPID,
		"ctl":         ctlProc.PID(),
	} {
		if err := loopback.WaitProcessGone(pid, 3*time.Second); err != nil {
			t.Fatalf("%s process remained after shutdown: %v", name, err)
		}
	}
	if err := loopback.WaitUDPPortFree(pluginHostPort, 3*time.Second); err != nil {
		t.Fatalf("plugin host UDP port after shutdown: %v", err)
	}
	if err := loopback.WaitUDPPortFree(ctlPort, 3*time.Second); err != nil {
		t.Fatalf("control client UDP port after shutdown: %v", err)
	}
	if !loopback.TCPAddressFree(daemonAddr) {
		t.Fatalf("daemon TCP address %s is still bound after shutdown", daemonAddr)
	}
}
