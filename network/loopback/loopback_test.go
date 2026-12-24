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
	netclient "github.com/nyarla/plugwith/network/client"
	"github.com/nyarla/plugwith/network/fixture"
	"github.com/nyarla/plugwith/network/loopback"
	"github.com/nyarla/plugwith/network/transport"
)

var (
	harnessOnce sync.Once
	harnessBins loopback.Binaries
	harnessErr  error
	harnessDir  string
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
	path, err := fixture.BuildGainCLAP(t.TempDir())
	if err != nil {
		t.Fatalf("BuildGainCLAP: %v", err)
	}
	return path
}

func writeWorkerWrapper(t *testing.T, worker, pidFile string) string {
	t.Helper()
	scriptPath := filepath.Join(t.TempDir(), "worker-wrapper.sh")
	content := fmt.Sprintf("#!/bin/sh\necho $$ > %q\nexec %q \"$@\"\n", pidFile, worker)
	if err := os.WriteFile(scriptPath, []byte(content), 0o755); err != nil {
		t.Fatalf("write worker wrapper: %v", err)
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

func clientArgs(url, pluginPath string, clientPort uint16, outputPath string) []string {
	port := strconv.Itoa(int(clientPort))
	return []string{
		"-central-url", url,
		"-node-id", "client-poc",
		"-udp-host", "127.0.0.1",
		"-udp-port-min", port,
		"-udp-port-max", port,
		"-plugin", pluginPath,
		"-target-node-id", "exec-poc",
		"-duration", "500ms",
		"-output", outputPath,
	}
}

func startClientAndWorker(t *testing.T, bins loopback.Binaries, args []string, runDir, pidFile, outputPath string) (*loopback.Process, int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var lastStderr string
attemptLoop:
	for attempt := 1; ; attempt++ {
		_ = os.Remove(pidFile)
		_ = os.Remove(outputPath)
		proc, err := loopback.Start("client", bins.Client, args, runDir)
		if err != nil {
			t.Fatalf("start client attempt %d: %v", attempt, err)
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
					time.Sleep(20 * time.Millisecond)
					continue attemptLoop
				}
				t.Fatalf("client attempt %d exited before starting worker: %v (stderr: %s)",
					attempt, waitErr, lastStderr)
			default:
			}
			if time.Now().After(deadline) {
				proc.Cleanup()
				t.Fatalf("timed out waiting for worker PID file; last client stderr: %s", lastStderr)
			}
			time.Sleep(5 * time.Millisecond)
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
	workerPIDFile := filepath.Join(runDir, "worker.pid")
	outputPath := filepath.Join(runDir, "pseudo-output.json")
	wrapper := writeWorkerWrapper(t, bins.Worker, workerPIDFile)

	centralAddr, err := loopback.ReserveTCPAddress()
	if err != nil {
		t.Fatalf("reserve central address: %v", err)
	}
	udpPorts, err := loopback.ReserveUDPPorts(2)
	if err != nil {
		t.Fatalf("reserve UDP ports: %v", err)
	}
	workerPort, clientPort := udpPorts[0], udpPorts[1]

	central, err := loopback.Start("central", bins.Central, []string{
		"-listen", centralAddr,
	}, runDir)
	if err != nil {
		t.Fatalf("start central: %v", err)
	}
	t.Cleanup(central.Cleanup)
	if err := loopback.WaitTCPReady(centralAddr, 3*time.Second); err != nil {
		t.Fatalf("central ready: %v (stderr: %s)", err, central.Stderr())
	}

	centralURL := "ws://" + centralAddr + transport.DefaultPath
	execProc, err := loopback.Start("exec", bins.Exec, []string{
		"-central-url", centralURL,
		"-node-id", "exec-poc",
		"-worker", wrapper,
		"-plugin", pluginPath,
		"-udp-host", "127.0.0.1",
		"-udp-port-min", strconv.Itoa(int(workerPort)),
		"-udp-port-max", strconv.Itoa(int(workerPort)),
	}, runDir)
	if err != nil {
		t.Fatalf("start exec: %v", err)
	}
	t.Cleanup(execProc.Cleanup)
	if err := loopback.WaitForSocketFDS(central.PID(), 2, 3*time.Second); err != nil {
		t.Fatalf("exec did not register with central: %v (exec stderr: %s, central stderr: %s)",
			err, execProc.Stderr(), central.Stderr())
	}
	if err := loopback.WaitForSocketFDS(execProc.PID(), 1, 3*time.Second); err != nil {
		t.Fatalf("exec control socket not open: %v (exec stderr: %s)", err, execProc.Stderr())
	}

	args := clientArgs(centralURL, pluginPath, clientPort, outputPath)
	clientProc, workerPID := startClientAndWorker(t, bins, args, runDir, workerPIDFile, outputPath)
	if err := loopback.WaitProcessChild(execProc.PID(), workerPID, 1, 3*time.Second); err != nil {
		t.Fatalf("worker is not the sole child of exec: %v", err)
	}
	parentPID, err := loopback.ProcessParent(workerPID)
	if err != nil {
		t.Fatalf("worker parent: %v", err)
	}
	if parentPID != execProc.PID() {
		t.Fatalf("worker parent PID = %d, want exec PID %d", parentPID, execProc.PID())
	}
	if err := loopback.WaitUDPPortBound(workerPort, 3*time.Second); err != nil {
		t.Fatalf("worker UDP port not bound while active: %v", err)
	}
	if err := loopback.WaitUDPPortBound(clientPort, 3*time.Second); err != nil {
		t.Fatalf("client UDP port not bound while active: %v", err)
	}

	processes := map[string]int{
		"harness": os.Getpid(),
		"central": central.PID(),
		"exec":    execProc.PID(),
		"worker":  workerPID,
		"client":  clientProc.PID(),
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
	if !central.Alive() || !execProc.Alive() || !clientProc.Alive() {
		t.Fatalf("process exited during active stream: central=%v exec=%v client=%v",
			central.Alive(), execProc.Alive(), clientProc.Alive())
	}
	if !loopback.ProcessAlive(workerPID) {
		t.Fatalf("worker PID %d is not alive during active stream", workerPID)
	}

	if err := clientProc.Wait(10 * time.Second); err != nil {
		if errors.Is(err, loopback.ErrTimeout) {
			clientProc.Cleanup()
			t.Fatalf("client did not finish: stderr=%s", clientProc.Stderr())
		}
		t.Fatalf("client exit: %v (stderr: %s)", err, clientProc.Stderr())
	}
	if stderrText := clientProc.Stderr(); strings.TrimSpace(stderrText) != "" {
		t.Fatalf("client wrote stderr on success: %q", stderrText)
	}

	data, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("read client pseudo output: %v", err)
	}
	var got netclient.PseudoOutput
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("decode client pseudo output: %v", err)
	}
	if got.StreamID == 0 ||
		got.SampleRate != fixture.SampleRate ||
		got.Channels != fixture.Channels ||
		got.FramesPerPacket != fixture.FramesPerPacket ||
		got.Packets != fixture.Blocks ||
		got.Frames != fixture.Frames ||
		got.Sent != fixture.Blocks ||
		got.SendErrors != 0 ||
		got.Dropped != 0 {
		t.Fatalf("pseudo output metadata = %+v", got)
	}
	if err := fixture.CompareSamples(got.Samples, golden.Samples); err != nil {
		t.Fatalf("pseudo output does not match golden fixture: %v", err)
	}

	if err := loopback.WaitProcessGone(workerPID, 3*time.Second); err != nil {
		t.Fatalf("worker not cleaned up after client exit: %v", err)
	}
	if err := loopback.WaitProcessChild(execProc.PID(), 0, 0, 3*time.Second); err != nil {
		t.Fatalf("exec child not cleaned up after client exit: %v", err)
	}
	if err := loopback.WaitUDPPortFree(workerPort, 3*time.Second); err != nil {
		t.Fatalf("worker UDP port after client exit: %v", err)
	}
	if err := loopback.WaitUDPPortFree(clientPort, 3*time.Second); err != nil {
		t.Fatalf("client UDP port after client exit: %v", err)
	}
	if !central.Alive() || !execProc.Alive() {
		t.Fatalf("central/exec exited prematurely: central=%v exec=%v", central.Alive(), execProc.Alive())
	}

	if err := execProc.Terminate(3 * time.Second); err != nil {
		t.Fatalf("terminate exec: %v (stderr: %s)", err, execProc.Stderr())
	}
	if err := central.Terminate(3 * time.Second); err != nil {
		t.Fatalf("terminate central: %v (stderr: %s)", err, central.Stderr())
	}
	for name, pid := range map[string]int{
		"central": central.PID(),
		"exec":    execProc.PID(),
		"worker":  workerPID,
		"client":  clientProc.PID(),
	} {
		if err := loopback.WaitProcessGone(pid, 3*time.Second); err != nil {
			t.Fatalf("%s process remained after shutdown: %v", name, err)
		}
	}
	if err := loopback.WaitUDPPortFree(workerPort, 3*time.Second); err != nil {
		t.Fatalf("worker UDP port after shutdown: %v", err)
	}
	if err := loopback.WaitUDPPortFree(clientPort, 3*time.Second); err != nil {
		t.Fatalf("client UDP port after shutdown: %v", err)
	}
	if !loopback.TCPAddressFree(centralAddr) {
		t.Fatalf("central TCP address %s is still bound after shutdown", centralAddr)
	}
}
