//go:build unix

package standalone

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fastProbeTimeouts keeps the pipe bounds short in tests. The production
// values are checked separately through TestProbeTimeoutsDefaults.
var fastProbeTimeouts = probeTimeouts{
	waitDelay:    150 * time.Millisecond,
	drainTimeout: 150 * time.Millisecond,
}

// writeProbeScript writes an executable shell script that plays the role of
// the re-executed probe child. The script receives the hidden command and the
// plugin path as arguments, but most tests only use fd 3 and the process
// group, so the arguments are ignored.
func writeProbeScript(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "probe.sh")
	content := "#!/bin/sh\nset -u\n" + body
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatalf("write probe script: %v", err)
	}
	return path
}

func TestProbeWithExecutableDecodesScriptedResult(t *testing.T) {
	script := writeProbeScript(t, `
printf '%s\n' '[{"path":"/scripted.so","format":"VST2","info":{"path":"/scripted.so","pluginName":"Scripted","headerAvailable":true,"inputs":2,"outputs":2}}]' >&3
`)
	infos, err := probeWithExecutable(script, "/ignored.so", options{timeout: 5 * time.Second}, fastProbeTimeouts)
	if err != nil {
		t.Fatalf("probeWithExecutable: %v", err)
	}
	if len(infos) != 1 || infos[0].VST2 == nil {
		t.Fatalf("probe results = %+v, want one VST2 info", infos)
	}
	info := infos[0].VST2
	if info.Path != "/scripted.so" || info.PluginName != "Scripted" {
		t.Errorf("decoded info = %+v", info)
	}
	if info.Inputs != 2 || info.Outputs != 2 {
		t.Errorf("decoded I/O = %d/%d, want 2/2", info.Inputs, info.Outputs)
	}
}

// TestProbeWithExecutableIgnoresPluginOutput checks that stdout and stderr
// written by the child cannot corrupt the JSON result on fd 3.
func TestProbeWithExecutableIgnoresPluginOutput(t *testing.T) {
	script := writeProbeScript(t, `
printf 'this would corrupt JSON on stdout\n' >&1
printf 'and this on stderr\n' >&2
printf '%s\n' '[{"path":"/noisy.so","format":"VST2","info":{"path":"/noisy.so","pluginName":"Noisy"}}]' >&3
`)
	infos, err := probeWithExecutable(script, "/ignored.so", options{timeout: 5 * time.Second}, fastProbeTimeouts)
	if err != nil {
		t.Fatalf("probeWithExecutable: %v", err)
	}
	if len(infos) != 1 || infos[0].VST2 == nil || infos[0].VST2.PluginName != "Noisy" {
		t.Fatalf("probe results = %+v, want one Noisy VST2 info", infos)
	}
}

func TestProbeWithExecutableWithoutTimeout(t *testing.T) {
	script := writeProbeScript(t, `
printf '%s\n' '[{"path":"/no-timeout.so","format":"VST2","info":{"path":"/no-timeout.so"}}]' >&3
`)
	infos, err := probeWithExecutable(script, "/ignored.so", options{}, fastProbeTimeouts)
	if err != nil {
		t.Fatalf("probeWithExecutable without a timeout: %v", err)
	}
	if len(infos) != 1 || infos[0].VST2 == nil {
		t.Fatalf("probe results = %+v, want one VST2 info", infos)
	}
}

func TestProbeWithExecutableVeryShortTimeout(t *testing.T) {
	script := writeProbeScript(t, "sleep 300\n")
	_, err := probeWithExecutable(script, "/ignored.so", options{timeout: time.Nanosecond}, fastProbeTimeouts)
	if err == nil {
		t.Fatal("probeWithExecutable succeeded with an already expired timeout")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error does not wrap context.DeadlineExceeded: %v", err)
	}
	if !strings.Contains(err.Error(), "timed out") {
		t.Errorf("error = %q, want a timeout explanation", err)
	}
}

func TestProbeWithExecutableReportsChildExitFailure(t *testing.T) {
	script := writeProbeScript(t, "exit 7\n")
	infos, err := probeWithExecutable(script, "/ignored.so", options{timeout: 5 * time.Second}, fastProbeTimeouts)
	if err == nil {
		t.Fatal("probeWithExecutable succeeded for a failing child")
	}
	if len(infos) != 0 {
		t.Fatalf("got %d results from a failing child", len(infos))
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("error does not wrap *exec.ExitError: %v", err)
	}
	if exitErr.ExitCode() != 7 {
		t.Errorf("exit code = %d, want 7", exitErr.ExitCode())
	}
	if !strings.Contains(err.Error(), "probe process failed") {
		t.Errorf("error = %q, want a probe process failure", err)
	}
}

func TestProbeWithExecutableRejectsInvalidJSON(t *testing.T) {
	script := writeProbeScript(t, "printf 'this is not json\\n' >&3\n")
	_, err := probeWithExecutable(script, "/ignored.so", options{timeout: 5 * time.Second}, fastProbeTimeouts)
	if err == nil {
		t.Fatal("probeWithExecutable accepted invalid JSON")
	}
	if !strings.Contains(err.Error(), "invalid probe result") {
		t.Errorf("error = %q, want an invalid result explanation", err)
	}
}

func TestProbeWithExecutableRejectsEmptyOutput(t *testing.T) {
	script := writeProbeScript(t, "exit 0\n")
	_, err := probeWithExecutable(script, "/ignored.so", options{timeout: 5 * time.Second}, fastProbeTimeouts)
	if err == nil {
		t.Fatal("probeWithExecutable accepted empty output")
	}
	if !strings.Contains(err.Error(), "empty output") {
		t.Errorf("error = %q, want an empty output explanation", err)
	}
}

func TestProbeWithExecutableTimesOutAndKillsProcessGroup(t *testing.T) {
	tickFile := filepath.Join(t.TempDir(), "ticks")
	pidFile := filepath.Join(t.TempDir(), "grandchild.pid")
	t.Setenv("PROBE_TICK_FILE", tickFile)
	t.Setenv("PROBE_PID_FILE", pidFile)

	// The direct child hangs and its background grandchild keeps running.
	// Both are in the probe's process group, so the timeout must kill both.
	// The ticker makes it observable whether the grandchild survived.
	script := writeProbeScript(t, `
(
	while :; do
		printf 'x' >> "$PROBE_TICK_FILE"
		sleep 0.05
	done
) &
echo "$!" > "$PROBE_PID_FILE"
sleep 300
`)

	start := time.Now()
	infos, err := probeWithExecutable(script, "/ignored.so", options{timeout: 400 * time.Millisecond}, fastProbeTimeouts)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("probeWithExecutable succeeded for a hanging probe")
	}
	if len(infos) != 0 {
		t.Fatalf("got %d results from a hanging probe", len(infos))
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error does not wrap context.DeadlineExceeded: %v", err)
	}
	if elapsed > 5*time.Second {
		t.Errorf("hanging probe took %s, want less than 5s", elapsed)
	}

	if _, err := os.Stat(pidFile); err != nil {
		t.Errorf("grandchild pid file was not written: %v", err)
	}
	before := fileSize(t, tickFile)
	if before == 0 {
		t.Fatal("background grandchild never ran")
	}
	time.Sleep(300 * time.Millisecond)
	after := fileSize(t, tickFile)
	if after != before {
		t.Errorf("background grandchild still ran after the probe returned: %d -> %d bytes", before, after)
	}
}

func TestProbeWithExecutableChildExitWithInheritedPipesDoesNotHang(t *testing.T) {
	tickFile := filepath.Join(t.TempDir(), "ticks")
	pidFile := filepath.Join(t.TempDir(), "grandchild.pid")
	t.Setenv("PROBE_TICK_FILE", tickFile)
	t.Setenv("PROBE_PID_FILE", pidFile)

	// The direct child exits immediately, but the background grandchild
	// inherits stdout, stderr and fd 3 and keeps them open. Without
	// Cmd.WaitDelay the parent would wait for them forever; the process group
	// cleanup must also stop the ticker.
	script := writeProbeScript(t, `
(
	while :; do
		printf 'x' >> "$PROBE_TICK_FILE"
		sleep 0.05
	done
) &
echo "$!" > "$PROBE_PID_FILE"
exit 0
`)

	start := time.Now()
	infos, err := probeWithExecutable(script, "/ignored.so", options{timeout: 30 * time.Second}, fastProbeTimeouts)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("probeWithExecutable succeeded although the child wrote no result")
	}
	if len(infos) != 0 {
		t.Fatalf("got %d results from a child that left its pipes open", len(infos))
	}
	if !errors.Is(err, exec.ErrWaitDelay) {
		t.Errorf("error does not wrap exec.ErrWaitDelay: %v", err)
	}
	if elapsed > 5*time.Second {
		t.Errorf("probe took %s after the child exited, want less than 5s", elapsed)
	}

	if _, err := os.Stat(pidFile); err != nil {
		t.Errorf("grandchild pid file was not written: %v", err)
	}
	before := fileSize(t, tickFile)
	if before == 0 {
		t.Fatal("background grandchild never ran")
	}
	time.Sleep(300 * time.Millisecond)
	after := fileSize(t, tickFile)
	if after != before {
		t.Errorf("background grandchild still ran after the probe returned: %d -> %d bytes", before, after)
	}
}

func TestReadProbeResultHonorsDeadline(t *testing.T) {
	t.Parallel()
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	defer pr.Close()
	defer pw.Close()

	done := make(chan probeRead, 1)
	go func() {
		data, readErr := io.ReadAll(pr)
		done <- probeRead{data: data, err: readErr}
	}()

	payload := []byte(`[{"path":"/pipe.so","format":"VST2","info":{}}]`)
	if _, err := pw.Write(payload); err != nil {
		t.Fatalf("write payload: %v", err)
	}

	start := time.Now()
	result := readProbeResult(pr, done, 150*time.Millisecond)
	elapsed := time.Since(start)

	if !bytes.Equal(result.data, payload) {
		t.Errorf("result data = %q, want %q", result.data, payload)
	}
	if elapsed < 50*time.Millisecond {
		t.Errorf("read returned after %s, want it to wait for the deadline", elapsed)
	}
	if elapsed > 5*time.Second {
		t.Errorf("read took %s, want less than 5s", elapsed)
	}
	if !errors.Is(result.err, os.ErrDeadlineExceeded) {
		t.Errorf("read error = %v, want os.ErrDeadlineExceeded", result.err)
	}
}

func TestReadProbeResultReturnsBufferedDataAtEOF(t *testing.T) {
	t.Parallel()
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	defer pr.Close()
	defer pw.Close()

	done := make(chan probeRead, 1)
	go func() {
		data, readErr := io.ReadAll(pr)
		done <- probeRead{data: data, err: readErr}
	}()

	payload := []byte("complete result")
	if _, err := pw.Write(payload); err != nil {
		t.Fatalf("write payload: %v", err)
	}
	if err := pw.Close(); err != nil {
		t.Fatalf("close write side: %v", err)
	}

	start := time.Now()
	result := readProbeResult(pr, done, 10*time.Second)
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("read waited %s for data that was already buffered", elapsed)
	}
	if !bytes.Equal(result.data, payload) {
		t.Errorf("result data = %q, want %q", result.data, payload)
	}
	if result.err != nil {
		t.Errorf("read error = %v, want nil", result.err)
	}
}

func fileSize(t *testing.T, path string) int64 {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0
		}
		t.Fatalf("stat %s: %v", path, err)
	}
	return info.Size()
}
