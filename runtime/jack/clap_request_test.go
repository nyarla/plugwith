package jack

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nyarla/plugwith/format/clap"
	"github.com/nyarla/plugwith/logging"
)

func TestCLAPRuntimeServiceHandlesLatencyTail(t *testing.T) {
	path := buildJACKCLAPFixture(t)
	inst, err := clap.Open(path, clap.OpenOptions{})
	if err != nil {
		t.Fatalf("clap.Open: %v", err)
	}
	defer inst.Close()
	if err := inst.Activate(44100, 1, defaultMaxBlock); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	r := &clapRuntime{
		inst:   inst,
		logger: discardLogger,
		done:   make(chan struct{}),
	}
	if inst.Info.LatencySamples == nil || *inst.Info.LatencySamples != 64 {
		t.Fatalf("initial latency = %+v, want 64", inst.Info.LatencySamples)
	}
	t.Setenv("PWCLAP_LATENCY", "256")
	t.Setenv("PWCLAP_TAIL", "512")
	// service consumes the activate-time requests (restart, rescan, clear,
	// flush, state dirty, latency and port rescans) without panicking and
	// refreshes the values the plugin changed.
	r.service()
	if inst.Info.LatencySamples == nil || *inst.Info.LatencySamples != 256 {
		t.Errorf("latency after the service = %+v, want 256", inst.Info.LatencySamples)
	}
	if inst.Info.TailSamples == nil || *inst.Info.TailSamples != 512 {
		t.Errorf("tail after the service = %+v, want 512", inst.Info.TailSamples)
	}
}

func TestCLAPRuntimeServiceDrainsRestartRequests(t *testing.T) {
	tracePath := filepath.Join(t.TempDir(), "clap-thread-trace")
	t.Setenv("PWCLAP_THREAD_TRACE", tracePath)
	path := buildJACKCLAPFixture(t)
	inst, err := clap.Open(path, clap.OpenOptions{})
	if err != nil {
		t.Fatalf("clap.Open: %v", err)
	}
	defer inst.Close()
	if err := inst.Activate(44100, 1, defaultMaxBlock); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	r := &clapRuntime{
		inst:       inst,
		logger:     discardLogger,
		done:       make(chan struct{}),
		sampleRate: 44100,
		maxFrames:  defaultMaxBlock,
	}
	r.service()
	activations := countJACKTraceEvent(readJACKThreadTrace(t, tracePath), "activate")
	if activations < 2 {
		t.Fatalf("activate events after the first service = %d, want at least the initial activate and the restart", activations)
	}
	// The fixture requests a restart from activate. Without the post-restart
	// drain every service tick would deactivate and activate it again.
	for i := 0; i < 3; i++ {
		r.service()
	}
	if got := countJACKTraceEvent(readJACKThreadTrace(t, tracePath), "activate"); got != activations {
		t.Errorf("activate events after three more service calls = %d, want %d", got, activations)
	}
}

func countJACKTraceEvent(events []jackThreadEvent, name string) int {
	count := 0
	for _, event := range events {
		if event.Event == name {
			count++
		}
	}
	return count
}

func TestCLAPRuntimeServiceHandlesNilLogger(t *testing.T) {
	t.Parallel()
	path := buildJACKCLAPFixture(t)
	inst, err := clap.Open(path, clap.OpenOptions{})
	if err != nil {
		t.Fatalf("clap.Open: %v", err)
	}
	defer inst.Close()
	if err := inst.Activate(44100, 1, defaultMaxBlock); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	r := &clapRuntime{
		inst:       inst,
		done:       make(chan struct{}),
		sampleRate: 44100,
		maxFrames:  defaultMaxBlock,
	}
	// The fixture requests a restart on every activate, so this exercises the
	// nil logger path in both handleRequests and reactivate.
	r.service()
	if inst.Info == nil {
		t.Error("the instance was closed by the service call")
	}
}

func TestCLAPDoubleUnsupportedFailsBeforeJACK(t *testing.T) {
	t.Parallel()
	path := buildJACKCLAPFixture(t, "-DPWCLAP_NO_64=1")
	err := runCLAPClient(path, config{double: true})
	if err == nil || !strings.Contains(err.Error(), "64-bit audio") {
		t.Fatalf("runCLAPClient error = %v, want unsupported 64-bit error", err)
	}
}

func TestRunRejectsDoubleForNonCLAP(t *testing.T) {
	t.Parallel()
	// format.Detect decides from the extension, so no plugin file is needed.
	dir := t.TempDir()
	path := filepath.Join(dir, "fake.vst3")
	err := Run([]string{"-log-file", filepath.Join(dir, "jack.log"), "-double", path})
	if err == nil || !strings.Contains(err.Error(), "-double is only supported for CLAP plugins") {
		t.Fatalf("Run error = %v, want -double rejection", err)
	}
}

func TestCLAPRuntimeKeepLoadedOnStartupFailure(t *testing.T) {
	path := buildJACKCLAPFixture(t, "-DPWCLAP_NO_64=1", "-DPWCLAP_ENTRY_TRACE=1")
	trace := filepath.Join(t.TempDir(), "entry-trace")
	t.Setenv("PWCLAP_ENTRY_TRACE", trace)

	if err := runCLAPClient(path, config{double: true}); err == nil {
		t.Fatal("runCLAPClient accepted an unsupported -double request")
	}
	// The JACK CLAP runtime opens with KeepModuleLoaded: true. An error after
	// Open must still leave the library initialized and mapped, without a
	// JACK server (X-22).
	data, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(data); got != "I" {
		t.Fatalf("entry trace = %q, want %q", got, "I")
	}
}

func TestCLAPRuntimeServiceLogsRequestLevels(t *testing.T) {
	path := buildJACKCLAPFixture(t)
	inst, err := clap.Open(path, clap.OpenOptions{})
	if err != nil {
		t.Fatalf("clap.Open: %v", err)
	}
	defer inst.Close()
	if err := inst.Activate(44100, 1, defaultMaxBlock); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	var output bytes.Buffer
	logger := newJACKTestLogger(t, logging.LevelDebug, &output)
	r := &clapRuntime{
		inst:       inst,
		logger:     logger,
		done:       make(chan struct{}),
		sampleRate: 44100,
		maxFrames:  defaultMaxBlock,
	}
	r.service()
	got := output.String()
	for _, want := range []string{
		"[DEBUG] plugin requested a parameter rescan",
		"[DEBUG] plugin requested processing",
		"[DEBUG] plugin marked its state dirty",
		"[INFO] plugin requested a restart",
		"[INFO] plugin changed latency/tail:",
		"[WARN] plugin requested a port rescan",
		"[DEBUG] stream state: format=CLAP",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("CLAP service log = %q, missing %q", got, want)
		}
	}
}

func TestRunDebugFlagEnablesDebugLogging(t *testing.T) {
	path := buildJACKCLAPFixture(t, "-DPWCLAP_NO_64=1")
	logPath := filepath.Join(t.TempDir(), "debug.log")
	err := Run([]string{"-debug", "-double", "-log-file", logPath, path})
	if err == nil || !strings.Contains(err.Error(), "64-bit audio") {
		t.Fatalf("Run error = %v, want unsupported 64-bit error", err)
	}
	data, readErr := os.ReadFile(logPath)
	if readErr != nil {
		t.Fatalf("read log file: %v", readErr)
	}
	got := string(data)
	if !strings.Contains(got, "[DEBUG] plugin:") {
		t.Errorf("debug log file = %q, want plugin debug entry", got)
	}
	if !strings.Contains(got, "[ERROR]") {
		t.Errorf("debug log file = %q, want error entry", got)
	}
}
