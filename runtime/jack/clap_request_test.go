package jack

import (
	"io"
	"log"
	"path/filepath"
	"testing"

	"github.com/nyarla/plugwith/format/clap"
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
		logger: log.New(io.Discard, "", 0),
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
		logger:     log.New(io.Discard, "", 0),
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
