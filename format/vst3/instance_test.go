package vst3

import (
	"errors"
	"math"
	"os"
	"sync"
	"testing"

	core "github.com/nyarla/plugwith/lib/vst3"
)

func TestActivateValidation(t *testing.T) {
	t.Parallel()
	module := buildModule(t)
	inst, err := Open(module, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	for _, tc := range []struct {
		name       string
		sampleRate float64
		maxFrames  int
	}{
		{"zero sample rate", 0, 256},
		{"negative sample rate", -48000, 256},
		{"NaN sample rate", math.NaN(), 256},
		{"infinite sample rate", math.Inf(1), 256},
		{"zero block size", 48000, 0},
		{"negative block size", 48000, -1},
	} {
		if err := inst.Activate(tc.sampleRate, tc.maxFrames, false); err == nil {
			t.Errorf("%s: Activate succeeded", tc.name)
		}
		if inst.IsActive() {
			t.Errorf("%s: IsActive = true after a failed Activate", tc.name)
		}
	}

	if err := inst.Activate(48000, 256, false); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	if !inst.IsActive() {
		t.Error("IsActive = false after Activate")
	}
	inst.Deactivate()
	if inst.IsActive() {
		t.Error("IsActive = true after Deactivate")
	}
}

func TestReactivateWithoutDeactivate(t *testing.T) {
	t.Parallel()
	module := buildModule(t)
	inst, err := Open(module, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	if err := inst.Activate(48000, 64, false); err != nil {
		t.Fatalf("Activate float: %v", err)
	}
	if err := inst.Activate(44100, 32, true); err != nil {
		t.Fatalf("Activate double without Deactivate: %v", err)
	}
	if !inst.IsActive() {
		t.Error("IsActive = false after reactivation")
	}

	in := [][]float64{{1, 2}, {3, 4}}
	out := [][]float64{make([]float64, 2), make([]float64, 2)}
	if _, err := inst.ProcessDouble(2, in, out, nil); err != nil {
		t.Fatalf("ProcessDouble after reactivation: %v", err)
	}
}

func TestFloatOnlyRejectsDouble(t *testing.T) {
	t.Parallel()
	module := fixtureModule(t, "floatonly")
	inst, err := Open(module, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	if !inst.SupportsFloat() {
		t.Error("SupportsFloat = false")
	}
	if inst.SupportsDouble() {
		t.Error("SupportsDouble = true")
	}
	if err := inst.Activate(48000, 256, true); err == nil {
		t.Fatal("Activate(double) succeeded on a float-only plugin")
	}
	if inst.IsActive() {
		t.Error("IsActive = true after a failed activation")
	}
	if err := inst.Activate(48000, 256, false); err != nil {
		t.Fatalf("Activate(float): %v", err)
	}
}

func TestProcessValidation(t *testing.T) {
	t.Parallel()
	module := buildModule(t)
	inst, err := Open(module, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	in := [][]float32{{0, 0, 0, 0}, {0, 0, 0, 0}}
	out := [][]float32{make([]float32, 4), make([]float32, 4)}
	if _, err := inst.ProcessFloat(4, in, out, nil); !errors.Is(err, core.ErrNotActivated) {
		t.Fatalf("Process before Activate = %v, want ErrNotActivated", err)
	}

	if err := inst.Activate(48000, 8, false); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	for _, tc := range []struct {
		name    string
		frames  int
		inputs  [][]float32
		outputs [][]float32
	}{
		{"wrong input count", 4, in[:1], out},
		{"wrong output count", 4, in, out[:1]},
		{"short input channel", 4, [][]float32{{0, 0}, {0, 0, 0, 0}}, out},
		{"short output channel", 4, in, [][]float32{{0}, {0, 0, 0, 0}}},
		{"zero frames", 0, in, out},
		{"negative frames", -1, in, out},
		{"frames above the maximum", 9, in, out},
	} {
		if _, err := inst.ProcessFloat(tc.frames, tc.inputs, tc.outputs, nil); err == nil {
			t.Errorf("%s: ProcessFloat succeeded", tc.name)
		}
	}

	// A double block must be rejected while the instance is set up for
	// float32.
	doubleIn := [][]float64{{0, 0, 0, 0}, {0, 0, 0, 0}}
	doubleOut := [][]float64{make([]float64, 4), make([]float64, 4)}
	if _, err := inst.ProcessDouble(4, doubleIn, doubleOut, nil); err == nil {
		t.Fatal("ProcessDouble succeeded while activated for float32")
	}

	if _, err := inst.ProcessFloat(4, in, out, nil); err != nil {
		t.Fatalf("ProcessFloat with valid buffers: %v", err)
	}
}

func TestInPlaceProcessing(t *testing.T) {
	t.Parallel()
	module := buildModule(t)
	inst, err := Open(module, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	if err := inst.Activate(48000, 4, false); err != nil {
		t.Fatalf("Activate: %v", err)
	}

	buffers := [][]float32{
		{0.1, 0.2, 0.3, 0.4},
		{-0.1, -0.2, -0.3, -0.4},
	}
	if _, err := inst.ProcessFloat(4, buffers, buffers, nil); err != nil {
		t.Fatalf("in-place ProcessFloat: %v", err)
	}
	want := [][]float32{
		{0.1, 0.2, 0.3, 0.4},
		{-0.1, -0.2, -0.3, -0.4},
	}
	for ch := range want {
		for frame := range want[ch] {
			if buffers[ch][frame] != want[ch][frame] {
				t.Errorf("buffers[%d][%d] = %v, want %v", ch, frame,
					buffers[ch][frame], want[ch][frame])
			}
		}
	}
}

func TestTakeRestartFlags(t *testing.T) {
	t.Parallel()
	info, module := probeMulti(t)
	inst, err := Open(module, OpenOptions{PluginID: info.UniqueID})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	if flags := inst.TakeRestartFlags(); flags != 0 {
		t.Fatalf("TakeRestartFlags = %d, want 0", flags)
	}
	// The fixture's Trigger parameter asks the host to refresh the
	// parameter values when it is turned on.
	if !inst.SetParameterValue(2, 1) {
		t.Fatal("SetParameterValue(Trigger) = false")
	}
	flags := inst.TakeRestartFlags()
	if flags&core.RestartParamValuesChanged == 0 {
		t.Errorf("TakeRestartFlags = %d, want RestartParamValuesChanged", flags)
	}
	if again := inst.TakeRestartFlags(); again != 0 {
		t.Errorf("TakeRestartFlags did not clear the flags: %d", again)
	}
}

func TestClosedInstance(t *testing.T) {
	t.Parallel()
	module := buildModule(t)
	inst, err := Open(module, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := inst.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := inst.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}

	if inst.IsActive() {
		t.Error("IsActive = true after Close")
	}
	if got := inst.TakeRestartFlags(); got != 0 {
		t.Errorf("TakeRestartFlags after Close = %d", got)
	}
	if inst.HasEditor() {
		t.Error("HasEditor = true after Close")
	}

	in := [][]float32{{0, 0}, {0, 0}}
	out := [][]float32{make([]float32, 2), make([]float32, 2)}
	if err := inst.Activate(48000, 2, false); !errors.Is(err, core.ErrClosed) {
		t.Errorf("Activate after Close = %v, want ErrClosed", err)
	}
	if _, err := inst.ProcessFloat(2, in, out, nil); !errors.Is(err, core.ErrClosed) {
		t.Errorf("ProcessFloat after Close = %v, want ErrClosed", err)
	}
	doubleIn := [][]float64{{0, 0}, {0, 0}}
	doubleOut := [][]float64{make([]float64, 2), make([]float64, 2)}
	if _, err := inst.ProcessDouble(2, doubleIn, doubleOut, nil); !errors.Is(err, core.ErrClosed) {
		t.Errorf("ProcessDouble after Close = %v, want ErrClosed", err)
	}
	if err := inst.CreateView(); !errors.Is(err, core.ErrClosed) {
		t.Errorf("CreateView after Close = %v, want ErrClosed", err)
	}
	if err := inst.AttachView(0x1234); !errors.Is(err, core.ErrClosed) {
		t.Errorf("AttachView after Close = %v, want ErrClosed", err)
	}
	if err := inst.OnViewSize(100, 100); !errors.Is(err, core.ErrClosed) {
		t.Errorf("OnViewSize after Close = %v, want ErrClosed", err)
	}
	if _, _, ok := inst.ViewSize(); ok {
		t.Error("ViewSize after Close succeeded")
	}
	if inst.ViewCanResize() {
		t.Error("ViewCanResize after Close = true")
	}
	if _, _, ok := inst.CheckViewSize(100, 100); ok {
		t.Error("CheckViewSize after Close succeeded")
	}
	if _, _, ok := inst.TakeViewResize(); ok {
		t.Error("TakeViewResize after Close succeeded")
	}
	if fds := inst.RunLoopFDs(); fds != nil {
		t.Errorf("RunLoopFDs after Close = %v", fds)
	}
	// These are void and must simply not panic.
	inst.Deactivate()
	inst.DestroyView()
	inst.DetachView()
	inst.SetViewFocus(true)
	inst.DispatchRunLoopFD(7)
	inst.PumpRunLoopTimers()
}

func TestNilInstance(t *testing.T) {
	t.Parallel()
	var inst *Instance
	if inst.SupportsFloat() || inst.SupportsDouble() {
		t.Error("nil instance supports processing")
	}
	if inst.AudioInputs() != 0 || inst.AudioOutputs() != 0 {
		t.Error("nil instance reported audio channels")
	}
	if inst.HasMIDIInput() || inst.HasMIDIOutput() || inst.HasEditor() {
		t.Error("nil instance reported capabilities")
	}
	if inst.IsActive() {
		t.Error("nil instance is active")
	}
	if err := inst.Activate(48000, 64, false); err == nil {
		t.Error("nil instance accepted Activate")
	}
	if _, err := inst.ProcessFloat(1, nil, nil, nil); err == nil {
		t.Error("nil instance accepted ProcessFloat")
	}
	if _, err := inst.ProcessDouble(1, nil, nil, nil); err == nil {
		t.Error("nil instance accepted ProcessDouble")
	}
	if inst.ParameterCount() != 0 {
		t.Error("nil instance reported parameters")
	}
	if _, ok := inst.Parameter(0); ok {
		t.Error("nil instance returned a parameter")
	}
	if inst.SetParameterValue(0, 0.5) {
		t.Error("nil instance accepted a parameter change")
	}
	if inst.RunLoopFDs() != nil {
		t.Error("nil instance reported run loop descriptors")
	}
	if err := inst.Close(); err != nil {
		t.Errorf("nil instance Close = %v", err)
	}
	inst.Deactivate()
	inst.DestroyView()
	inst.DetachView()
	inst.SetViewFocus(true)
	inst.DispatchRunLoopFD(-1)
	inst.PumpRunLoopTimers()
}

func TestConcurrentProcessSerialized(t *testing.T) {
	t.Parallel()
	module := buildModule(t)
	inst, err := Open(module, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	if err := inst.Activate(48000, 16, false); err != nil {
		t.Fatalf("Activate: %v", err)
	}

	const workers = 4
	const blocks = 8
	const frames = 16
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for block := 0; block < blocks; block++ {
				in := [][]float32{
					make([]float32, frames),
					make([]float32, frames),
				}
				for frame := range in[0] {
					in[0][frame] = float32(worker + 1)
					in[1][frame] = float32(-(worker + 1))
				}
				out := [][]float32{make([]float32, frames), make([]float32, frames)}
				if _, err := inst.ProcessFloat(frames, in, out, nil); err != nil {
					errs <- err
					return
				}
				for ch := range in {
					for frame := range in[ch] {
						if out[ch][frame] != in[ch][frame] {
							errs <- errors.New("concurrent processing produced a mixed block")
							return
						}
					}
				}
			}
		}(worker)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

func TestOpenRejectsNonPlugin(t *testing.T) {
	t.Parallel()
	path := t.TempDir() + "/notes.txt"
	if err := os.WriteFile(path, []byte("not a plugin"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path, OpenOptions{}); err == nil {
		t.Fatal("Open accepted a text file")
	}
	if _, err := Open(t.TempDir()+"/missing.vst3", OpenOptions{}); err == nil {
		t.Fatal("Open accepted a missing file")
	}
}

func TestConcurrentCloseAndProcess(t *testing.T) {
	t.Parallel()
	module := buildModule(t)
	inst, err := Open(module, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := inst.Activate(48000, 8, false); err != nil {
		t.Fatalf("Activate: %v", err)
	}

	start := make(chan struct{})
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		<-start
		for block := 0; block < 64; block++ {
			in := [][]float32{{0, 0, 0, 0}, {0, 0, 0, 0}}
			out := [][]float32{make([]float32, 4), make([]float32, 4)}
			if _, err := inst.ProcessFloat(4, in, out, nil); err != nil {
				if !errors.Is(err, core.ErrClosed) {
					errs <- err
				}
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		<-start
		for block := 0; block < 64; block++ {
			_ = inst.ParameterCount()
			_, _ = inst.Parameter(0)
			_, _ = inst.ParameterValue(0)
		}
	}()
	go func() {
		defer wg.Done()
		<-start
		if err := inst.Close(); err != nil {
			errs <- err
		}
	}()
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

func TestRefreshLatencyTail(t *testing.T) {
	inst, err := Open(buildModule(t), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	if err := inst.Activate(48000, 64, false); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	if inst.Info.LatencySamples == nil || *inst.Info.LatencySamples != 7 {
		t.Fatalf("initial latency = %+v, want 7", inst.Info.LatencySamples)
	}
	t.Setenv("PW_VST3_FIXTURE_LATENCY", "99")
	latency, _ := inst.RefreshLatencyTail()
	if latency != 99 {
		t.Fatalf("RefreshLatencyTail latency = %d, want 99", latency)
	}
	if inst.Info.LatencySamples == nil || *inst.Info.LatencySamples != 99 {
		t.Errorf("Info.LatencySamples = %+v, want 99", inst.Info.LatencySamples)
	}
	inst.RefreshMidiMapping()
}
