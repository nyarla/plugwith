package pluginhost

import (
	"strconv"
	"sync/atomic"
	"testing"

	vst3host "github.com/nyarla/plugwith/format/vst3"
)

// TestCLAPHostedRestartRequests covers CL-19. The gain fixture adds a
// parameter and changes its latency/tail on the activate callback, which is
// exactly the request burst a plugin sends when it restarts. EditorIdle has to
// rebuild the parameter table, refresh Info and notify the outer host.
func TestCLAPHostedRestartRequests(t *testing.T) {
	path := buildTracedCLAPFixture(t)
	host, err := openCLAPHosted(path, "", OpenOptions{
		SampleRate: 44100,
		BlockSize:  64,
		Logger:     discardLogger(),
	})
	if err != nil {
		t.Fatalf("openCLAPHosted: %v", err)
	}
	defer host.Close()

	var updates int32
	host.SetCallbacks(Callbacks{
		UpdateDisplay: func() { atomic.AddInt32(&updates, 1) },
	})

	t.Setenv("PWCLAP_PARAM_EXTRA", "1")
	t.Setenv("PWCLAP_LATENCY", "256")
	t.Setenv("PWCLAP_TAIL", "512")

	callOffMain(t, host.Resume)
	if got := host.NumParams(); got != 10 {
		t.Fatalf("NumParams before the rescan = %d, want the table built by Open (10)", got)
	}
	callOffMain(t, func() error {
		host.EditorIdle()
		return nil
	})

	if got := host.NumParams(); got != 11 {
		t.Fatalf("NumParams after the rescan = %d, want 11", got)
	}
	info := host.ParamInfo(10)
	if info.ID != 11 || info.Name != "Extra" {
		t.Errorf("ParamInfo(10) = %+v, want id 11 name %q", info, "Extra")
	}
	if latency, ok := host.Latency(); !ok || latency != 256 {
		t.Errorf("Latency = %d/%v, want 256/true", latency, ok)
	}
	if tail, ok := host.Tail(); !ok || tail != 512 {
		t.Errorf("Tail = %d/%v, want 512/true", tail, ok)
	}
	if atomic.LoadInt32(&updates) == 0 {
		t.Error("the outer host was not asked to refresh the parameter display")
	}

	// A second idle must not lose the new table and must not report a stale
	// parameter count.
	callOffMain(t, func() error {
		host.EditorIdle()
		return nil
	})
	if got := host.NumParams(); got != 11 {
		t.Fatalf("NumParams after a second idle = %d, want 11", got)
	}
}

// TestCLAPHostedParameterClearDropsPendingValues covers the clear part of
// CL-19: clearing parameter references must remove host automation queued for
// the cleared ID without touching other parameters.
func TestCLAPHostedParameterClearDropsPendingValues(t *testing.T) {
	t.Parallel()
	path := buildTracedCLAPFixture(t)
	host, err := openCLAPHosted(path, "", OpenOptions{
		SampleRate: 44100,
		BlockSize:  64,
		Logger:     discardLogger(),
	})
	if err != nil {
		t.Fatalf("openCLAPHosted: %v", err)
	}
	defer host.Close()

	callOffMain(t, func() error {
		host.SetParamValue(1, 0.5) // fixture ID 2, cleared by gain_activate
		host.SetParamValue(0, 0.25)
		return nil
	})
	callOffMain(t, host.Resume)
	callOffMain(t, func() error {
		host.EditorIdle()
		return nil
	})
	inner, ok := host.(*mainThreadHosted).Hosted.(*clapHosted)
	if !ok {
		t.Fatalf("hosted adapter type = %T, want *clapHosted", host.(*mainThreadHosted).Hosted)
	}
	inner.mu.Lock()
	cleared := len(inner.pendingFlags) > 1 && inner.pendingFlags[1]
	kept := len(inner.pendingFlags) > 0 && inner.pendingFlags[0]
	held := float32(0)
	if len(inner.pendingValues) > 0 {
		held = inner.pendingValues[0]
	}
	inner.mu.Unlock()
	if cleared {
		t.Error("pending value for the cleared parameter was kept")
	}
	if !kept || held != 0.25 {
		t.Errorf("pending value for the other parameter = %v/%v, want 0.25/true", held, kept)
	}
}

// TestVST3HostedLatencyRestart covers the kLatencyChanged branch of V3-11.
// The plugin changes getLatencySamples after the wrapper has cached it, and
// the restart request has to refresh the value without a full reactivation.
func TestVST3HostedLatencyRestart(t *testing.T) {
	path := buildVST3HostedFixture(t)
	host, err := openVST3Hosted(path, "", OpenOptions{
		SampleRate: 44100,
		BlockSize:  64,
		Logger:     discardLogger(),
	})
	if err != nil {
		t.Fatalf("openVST3Hosted: %v", err)
	}
	defer host.Close()

	callOffMain(t, host.Resume)
	if latency, ok := host.Latency(); !ok || latency != 7 {
		t.Fatalf("initial Latency = %d/%v, want 7/true", latency, ok)
	}
	t.Setenv("PW_VST3_FIXTURE_LATENCY", "99")
	t.Setenv("PW_VST3_FIXTURE_RESTART_FLAGS", strconv.Itoa(int(vst3host.RestartLatencyChanged)))
	callOffMain(t, func() error {
		host.SetParamValue(2, 1)
		return nil
	})
	callOffMain(t, func() error {
		host.EditorIdle()
		return nil
	})
	if latency, ok := host.Latency(); !ok || latency != 99 {
		t.Errorf("Latency after kLatencyChanged = %d/%v, want 99/true", latency, ok)
	}
}

// TestVST3HostedIOChangedRebuildsBuses covers the kIoChanged branch of V3-11.
// The fixture changes its main audio bus from stereo to mono, so the wrapper
// has to deactivate, re-read the buses and accept mono processing afterwards.
func TestVST3HostedIOChangedRebuildsBuses(t *testing.T) {
	path := buildVST3HostedFixture(t)
	host, err := openVST3Hosted(path, "", OpenOptions{
		SampleRate: 44100,
		BlockSize:  64,
		Logger:     discardLogger(),
	})
	if err != nil {
		t.Fatalf("openVST3Hosted: %v", err)
	}
	defer host.Close()

	callOffMain(t, host.Resume)
	if desc := host.Describe(); desc.Inputs != 2 || desc.Outputs != 2 {
		t.Fatalf("initial I/O = %d/%d, want 2/2", desc.Inputs, desc.Outputs)
	}
	t.Setenv("PW_VST3_FIXTURE_IO_CHANNELS", "1")
	t.Setenv("PW_VST3_FIXTURE_RESTART_FLAGS", strconv.Itoa(int(vst3host.RestartIOChanged)))
	callOffMain(t, func() error {
		host.SetParamValue(2, 1)
		return nil
	})
	callOffMain(t, func() error {
		host.EditorIdle()
		return nil
	})
	if desc := host.Describe(); desc.Inputs != 1 || desc.Outputs != 1 {
		t.Fatalf("I/O after kIoChanged = %d/%d, want 1/1", desc.Inputs, desc.Outputs)
	}
	in := [][]float32{make([]float32, 64)}
	out := [][]float32{make([]float32, 64)}
	if _, err := host.ProcessFloat(64, in, out, nil); err != nil {
		t.Fatalf("ProcessFloat after the bus change: %v", err)
	}
}

// TestVST3HostedMIDICCRefresh covers the kMidiCCAssignmentChanged branch. The
// fixture does not implement IMidiMapping, so the request has to leave the
// plugin usable with a null mapping.
func TestVST3HostedMIDICCRefresh(t *testing.T) {
	path := buildVST3HostedFixture(t)
	host, err := openVST3Hosted(path, "", OpenOptions{
		SampleRate: 44100,
		BlockSize:  64,
		Logger:     discardLogger(),
	})
	if err != nil {
		t.Fatalf("openVST3Hosted: %v", err)
	}
	defer host.Close()

	callOffMain(t, host.Resume)
	t.Setenv("PW_VST3_FIXTURE_RESTART_FLAGS", strconv.Itoa(int(vst3host.RestartMIDICCAssignmentChanged)))
	callOffMain(t, func() error {
		host.SetParamValue(2, 1)
		return nil
	})
	callOffMain(t, func() error {
		host.EditorIdle()
		return nil
	})
	if err := processHostedBlock(host); err != nil {
		t.Fatalf("ProcessFloat after kMidiCCAssignmentChanged: %v", err)
	}
}

// TestCLAPHostedInactiveFlushAndPortRefresh covers the inactive branches of
// CL-19: a parameter flush runs on the main thread while the plugin is
// deactivated, and an audio port rescan is applied immediately instead of
// being deferred. The restart request is still pending when Suspend runs, so
// EditorIdle has to drain it without activating the plugin again.
func TestCLAPHostedInactiveFlushAndPortRefresh(t *testing.T) {
	path := buildTracedCLAPFixture(t)
	host, err := openCLAPHosted(path, "", OpenOptions{
		SampleRate: 44100,
		BlockSize:  64,
		Logger:     discardLogger(),
	})
	if err != nil {
		t.Fatalf("openCLAPHosted: %v", err)
	}
	defer host.Close()

	var updates int32
	host.SetCallbacks(Callbacks{
		UpdateDisplay: func() { atomic.AddInt32(&updates, 1) },
	})
	t.Setenv("PWCLAP_PARAM_EXTRA", "1")
	t.Setenv("PWCLAP_LATENCY", "200")

	callOffMain(t, func() error {
		host.SetParamValue(1, 0.5)
		return nil
	})
	callOffMain(t, host.Resume)
	// The activate requests are still queued in clap_host; Suspend does not
	// drain them.
	callOffMain(t, func() error {
		host.Suspend()
		return nil
	})
	callOffMain(t, func() error {
		host.EditorIdle()
		return nil
	})

	if got := host.NumParams(); got != 11 {
		t.Errorf("NumParams = %d, want 11 after the rescan", got)
	}
	if latency, ok := host.Latency(); !ok || latency != 200 {
		t.Errorf("Latency = %d/%v, want 200/true after the port rescan", latency, ok)
	}
	if atomic.LoadInt32(&updates) == 0 {
		t.Error("the outer host was not asked to refresh the parameter display")
	}
}

// TestVST3HostedRestartActivationFailureIsFatal covers the restart path that
// deactivates and fails to activate the plugin again. It has to enter the
// sticky fatal state instead of processing with an inactive plugin.
func TestVST3HostedRestartActivationFailureIsFatal(t *testing.T) {
	path := buildVST3HostedFixture(t)
	host, err := openVST3Hosted(path, "", OpenOptions{
		SampleRate: 44100,
		BlockSize:  64,
		Logger:     discardLogger(),
	})
	if err != nil {
		t.Fatalf("openVST3Hosted: %v", err)
	}
	defer host.Close()

	callOffMain(t, host.Resume)
	t.Setenv("PW_VST3_FIXTURE_RESTART_FLAGS", strconv.Itoa(int(vst3host.RestartIOChanged)))
	callOffMain(t, func() error {
		host.SetParamValue(2, 1)
		return nil
	})
	// Make the reactivation that follows the IO refresh fail.
	t.Setenv("PW_VST3_FIXTURE_FAIL_SETACTIVE", "1")
	callOffMain(t, func() error {
		host.EditorIdle()
		return nil
	})
	if err := host.Resume(); err == nil {
		t.Error("Resume succeeded after a failed restart reactivation")
	}
	if err := processHostedBlock(host); err == nil {
		t.Error("ProcessFloat succeeded after a failed restart reactivation")
	}
}
