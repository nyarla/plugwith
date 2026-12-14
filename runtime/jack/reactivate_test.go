package jack

import (
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nyarla/plugwith/format/clap"
	vst3host "github.com/nyarla/plugwith/format/vst3"
)

// buildJACKCLAPFixture builds the lib/clap gain plugin with the thread trace
// enabled. It is the same fixture the pluginhost tests use; the JACK runtime
// tests need the trace to see which thread ran stop_processing.
func buildJACKCLAPFixture(t *testing.T, extraFlags ...string) string {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping native plugin build in short mode")
	}
	if goruntime.GOOS != "linux" {
		t.Skipf("native fixture is not available on %s", goruntime.GOOS)
	}
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skipf("C compiler not available: %v", err)
	}
	out := filepath.Join(t.TempDir(), "gain.clap")
	args := []string{
		"-std=c11", "-shared", "-fPIC", "-Wall", "-Wextra", "-Werror",
		"-I", filepath.Join("..", "..", "lib", "clap", "include"),
		"-DPWCLAP_THREAD_TRACE=1",
	}
	args = append(args, extraFlags...)
	args = append(args,
		"-o", out,
		filepath.Join("..", "..", "lib", "clap", "testdata", "gain.c"),
		"-lm",
	)
	cmd := exec.Command(cc, args...)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("failed to build the CLAP fixture: %v\n%s", err, output)
	}
	return out
}

// buildJACKVST3Fixture builds the minimal VST3 plugin used by the format
// tests. It can be told to reject a sample rate through
// PW_VST3_FIXTURE_REJECT_SAMPLE_RATE.
func buildJACKVST3Fixture(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping native plugin build in short mode")
	}
	if goruntime.GOOS != "linux" {
		t.Skipf("native fixture is not available on %s", goruntime.GOOS)
	}
	cxx, err := exec.LookPath("g++")
	if err != nil {
		t.Skipf("C++ compiler not available: %v", err)
	}
	out := filepath.Join(t.TempDir(), "minimal.vst3")
	cmd := exec.Command(cxx,
		"-std=c++17", "-shared", "-fPIC",
		"-I", filepath.Join("..", "..", "lib", "vst3", "include"),
		"-DPW_VST3_THREAD_TRACE=1",
		"-o", out,
		filepath.Join("..", "..", "format", "vst3", "testdata", "minimal.cpp"),
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("failed to build the VST3 fixture: %v\n%s", err, output)
	}
	return out
}

type jackThreadEvent struct {
	Event string
	TID   uint64
	Main  int
	Audio int
}

func readJACKThreadTrace(t *testing.T, path string) []jackThreadEvent {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read thread trace: %v", err)
	}
	var events []jackThreadEvent
	for lineNumber, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 4 {
			t.Fatalf("trace line %d = %q, want 4 fields", lineNumber+1, line)
		}
		tid, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			t.Fatalf("trace line %d has an invalid thread id: %v", lineNumber+1, err)
		}
		main, err := strconv.Atoi(fields[2])
		if err != nil {
			t.Fatalf("trace line %d has an invalid main flag: %v", lineNumber+1, err)
		}
		audio, err := strconv.Atoi(fields[3])
		if err != nil {
			t.Fatalf("trace line %d has an invalid audio flag: %v", lineNumber+1, err)
		}
		events = append(events, jackThreadEvent{Event: fields[0], TID: tid, Main: main, Audio: audio})
	}
	if len(events) == 0 {
		t.Fatalf("thread trace %s is empty", path)
	}
	return events
}

func openJACKCLAPFixtureInstance(t *testing.T) *clap.Instance {
	t.Helper()
	inst, err := clap.Open(buildJACKCLAPFixture(t), clap.OpenOptions{})
	if err != nil {
		t.Fatalf("clap.Open: %v", err)
	}
	t.Cleanup(func() { _ = inst.Close() })
	if err := inst.Activate(44100, 1, defaultMaxBlock); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	return inst
}

func newJACKCLAPTestRuntime(inst *clap.Instance) *clapRuntime {
	return &clapRuntime{
		inst:       inst,
		logger:     log.New(io.Discard, "", 0),
		done:       make(chan struct{}),
		sampleRate: 44100,
		maxFrames:  defaultMaxBlock,
	}
}

func TestCLAPRuntimeStopProcessingFallsBackWhenAudioThreadIsGone(t *testing.T) {
	// Mirror runCLAPClient: pin the plugin main thread. clap.thread-check
	// records the thread that created the host, so an unpinned test goroutine
	// can hand the fallback thread the same OS thread and turn the trace into
	// Main=1.
	goruntime.LockOSThread()
	defer goruntime.UnlockOSThread()

	tracePath := filepath.Join(t.TempDir(), "clap-thread-trace")
	t.Setenv("PWCLAP_THREAD_TRACE", tracePath)

	inst := openJACKCLAPFixtureInstance(t)
	if err := inst.StartProcessing(); err != nil {
		t.Fatalf("StartProcessing: %v", err)
	}
	r := newJACKCLAPTestRuntime(inst)
	// No JACK client is connected, so no process callback can arrive and the
	// runtime has to deliver stop_processing from a host audio thread.
	r.stopProcessing(10 * time.Millisecond)
	if inst.IsProcessing() {
		t.Fatal("stop_processing was not delivered")
	}

	events := readJACKThreadTrace(t, tracePath)
	found := false
	for _, event := range events {
		if event.Event != "stop_processing" {
			continue
		}
		found = true
		if event.Audio != 1 {
			t.Errorf("stop_processing was not reported as the audio thread: %+v", event)
		}
		if event.Main != 0 {
			t.Errorf("stop_processing was reported as the main thread: %+v", event)
		}
	}
	if !found {
		t.Fatalf("thread trace has no stop_processing event: %+v", events)
	}
}

func TestCLAPRuntimeReactivateFailureIsFatal(t *testing.T) {
	inst := openJACKCLAPFixtureInstance(t)
	r := newJACKCLAPTestRuntime(inst)
	// Reject the new rate and the previous rate, so the rollback fails too.
	t.Setenv("PWCLAP_REJECT_SAMPLE_RATE", "44100,48000")

	r.reactivate(48000)

	if err := r.fatal.load(); err == nil {
		t.Fatal("reactivate failure was not recorded as fatal")
	} else if !strings.Contains(err.Error(), "cannot restore") {
		t.Errorf("fatal error = %v, want a failed previous-rate restore", err)
	}
	if !r.paused.Load() {
		t.Error("runtime resumed processing after a failed reactivation")
	}
	select {
	case <-r.done:
	default:
		t.Error("run loop was not woken after a failed reactivation")
	}
}

func TestCLAPRuntimeReactivateFailureKeepsPreviousRate(t *testing.T) {
	t.Setenv("PWCLAP_REJECT_SAMPLE_RATE", "48000")
	inst := openJACKCLAPFixtureInstance(t)
	r := newJACKCLAPTestRuntime(inst)

	r.reactivate(48000)

	if err := r.fatal.load(); err != nil {
		t.Fatalf("reactivate rolled back but was reported as fatal: %v", err)
	}
	if r.paused.Load() {
		t.Error("runtime stayed paused after a successful rollback")
	}
	if r.sampleRate != 44100 {
		t.Errorf("sample rate = %d, want the previous 44100", r.sampleRate)
	}
	select {
	case <-r.done:
		t.Error("run loop was woken without a fatal error")
	default:
	}
}

func newJACKVST3TestRuntime(t *testing.T, inst *vst3host.Instance) *vst3Runtime {
	t.Helper()
	return &vst3Runtime{
		inst:       inst,
		logger:     log.New(io.Discard, "", 0),
		done:       make(chan struct{}),
		mode:       processModeFloat,
		sampleRate: 44100,
		maxFrames:  defaultMaxBlock,
	}
}

func openJACKVST3FixtureInstance(t *testing.T) *vst3host.Instance {
	t.Helper()
	inst, err := vst3host.Open(buildJACKVST3Fixture(t), vst3host.OpenOptions{KeepModuleLoaded: true})
	if err != nil {
		t.Fatalf("vst3host.Open: %v", err)
	}
	t.Cleanup(func() { _ = inst.Close() })
	if err := inst.Activate(44100, defaultMaxBlock, false); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	return inst
}

func TestVST3RuntimeReactivateFailureIsFatal(t *testing.T) {
	inst := openJACKVST3FixtureInstance(t)
	r := newJACKVST3TestRuntime(t, inst)
	// Reject the new rate and the previous rate, so the rollback fails too.
	t.Setenv("PW_VST3_FIXTURE_REJECT_SAMPLE_RATE", "44100,48000")

	r.reactivate(48000)

	if err := r.fatal.load(); err == nil {
		t.Fatal("reactivate failure was not recorded as fatal")
	} else if !strings.Contains(err.Error(), "cannot restore") {
		t.Errorf("fatal error = %v, want a failed previous-rate restore", err)
	}
	if !r.failed.Load() {
		t.Error("process callback would still call the inactive plugin")
	}
	select {
	case <-r.done:
	default:
		t.Error("run loop was not woken after a failed reactivation")
	}
	if inst.IsActive() {
		t.Error("plugin is still active after a failed reactivation and restore")
	}
}

func TestVST3RuntimeReactivateFailureKeepsPreviousRate(t *testing.T) {
	t.Setenv("PW_VST3_FIXTURE_REJECT_SAMPLE_RATE", "48000")
	inst := openJACKVST3FixtureInstance(t)
	r := newJACKVST3TestRuntime(t, inst)

	r.reactivate(48000)

	if err := r.fatal.load(); err != nil {
		t.Fatalf("reactivate rolled back but was reported as fatal: %v", err)
	}
	if r.failed.Load() {
		t.Error("runtime marked itself as failed after a successful rollback")
	}
	if r.sampleRate != 44100 {
		t.Errorf("sample rate = %d, want the previous 44100", r.sampleRate)
	}
	if !inst.IsActive() {
		t.Error("plugin is not active after a successful rollback")
	}
	select {
	case <-r.done:
		t.Error("run loop was woken without a fatal error")
	default:
	}
}
