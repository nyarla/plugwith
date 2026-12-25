package pluginhost

import (
	"io"
	"log"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func discardLogger() *log.Logger { return log.New(io.Discard, "", 0) }

// processHostedBlock runs one small stereo block and reports the adapter error.
func processHostedBlock(host Hosted) error {
	in := [][]float32{make([]float32, 64), make([]float32, 64)}
	out := [][]float32{make([]float32, 64), make([]float32, 64)}
	_, err := host.ProcessFloat(64, in, out, nil)
	return err
}

// processHostedGain runs one block filled with value and returns the output.
// Both fixtures pass audio through unchanged at their default settings.
func processHostedGain(host Hosted, value float32) ([][]float32, error) {
	in := [][]float32{make([]float32, 64), make([]float32, 64)}
	out := [][]float32{make([]float32, 64), make([]float32, 64)}
	for ch := range in {
		for i := range in[ch] {
			in[ch][i] = value
		}
	}
	_, err := host.ProcessFloat(64, in, out, nil)
	return out, err
}

// TestCLAPHostedSuspendRunsStopProcessingOnAudioThread covers CL-05. The outer
// host deactivates the wrapper from its main thread after it stopped calling
// process, so no process callback is left to run stop_processing. The adapter
// still has to deliver the call on a thread clap.thread-check reports as the
// audio thread instead of dropping it.
// assertStopProcessingOnAudioThread checks that every stop_processing call was
// made from a thread clap.thread-check reports as audio, and that it ran before
// the last deactivate. processTIDs lets a caller prove that the process
// callback path, not the fallback thread, delivered the call.
func assertStopProcessingOnAudioThread(t *testing.T, events []pluginThreadEvent) {
	t.Helper()
	create, ok := findPluginThreadEvent(events, "create")
	if !ok {
		t.Fatalf("thread trace has no create event: %+v", events)
	}
	if create.Main != 1 {
		t.Fatalf("create was not reported as the main thread: %+v", create)
	}
	stopIndex := -1
	stopCount := 0
	for index, event := range events {
		if event.Event != "stop_processing" {
			continue
		}
		stopCount++
		stopIndex = index
		if event.Audio != 1 {
			t.Errorf("stop_processing was not reported as the audio thread: %+v", event)
		}
		if event.Main != 0 {
			t.Errorf("stop_processing was reported as the main thread: %+v", event)
		}
		if event.TID == create.TID {
			t.Errorf("stop_processing ran on the main thread %d", create.TID)
		}
	}
	if stopCount == 0 {
		t.Fatalf("thread trace has no stop_processing event: %+v", events)
	}
	lastDeactivate := -1
	for index, event := range events {
		if event.Event == "deactivate" {
			lastDeactivate = index
		}
	}
	if lastDeactivate < 0 {
		t.Fatalf("thread trace has no deactivate event: %+v", events)
	}
	if stopIndex > lastDeactivate {
		t.Errorf("stop_processing at %d ran after deactivate at %d", stopIndex, lastDeactivate)
	}
}

// TestCLAPHostedSuspendWithoutAudioThreadRunsStopProcessing covers the fallback
// half of CL-05: the outer host stops calling process, so no callback can run
// stop_processing and the adapter has to deliver it on a host audio thread.
func TestCLAPHostedSuspendWithoutAudioThreadRunsStopProcessing(t *testing.T) {
	path := buildTracedCLAPFixture(t)
	tracePath := filepath.Join(t.TempDir(), "clap-thread-trace")
	t.Setenv("PWCLAP_THREAD_TRACE", tracePath)

	host, err := openCLAPHosted(path, "", OpenOptions{SampleRate: 44100, BlockSize: 64, Logger: discardLogger()})
	if err != nil {
		t.Fatalf("openCLAPHosted: %v", err)
	}
	defer host.Close()

	callOffMain(t, host.Resume)
	// The first process call runs start_processing on the audio thread.
	if err := processHostedBlock(host); err != nil {
		t.Fatalf("ProcessFloat: %v", err)
	}
	callOffMain(t, func() error { host.Suspend(); return nil })

	assertStopProcessingOnAudioThread(t, readPluginThreadTrace(t, tracePath, true))
}

// TestCLAPHostedSuspendStopsOnTheProcessThread covers the callback half of
// CL-05. When the outer host is still processing during the handshake window,
// the process callback itself has to run stop_processing with the audio-thread
// marker set; otherwise clap.thread-check reports it as a main-thread call.
func TestCLAPHostedSuspendStopsOnTheProcessThread(t *testing.T) {
	path := buildTracedCLAPFixture(t)
	tracePath := filepath.Join(t.TempDir(), "clap-thread-trace")
	t.Setenv("PWCLAP_THREAD_TRACE", tracePath)
	// Widen the handshake so the pinned process loop reliably lands in the
	// window between requestAudioStopLocked and the fallback.
	previousTimeout := clapAudioStopTimeout
	clapAudioStopTimeout = time.Second
	defer func() { clapAudioStopTimeout = previousTimeout }()

	host, err := openCLAPHosted(path, "", OpenOptions{SampleRate: 44100, BlockSize: 64, Logger: discardLogger()})
	if err != nil {
		t.Fatalf("openCLAPHosted: %v", err)
	}
	defer host.Close()

	callOffMain(t, host.Resume)

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	running := make(chan struct{})
	go func() {
		defer wg.Done()
		goruntime.LockOSThread()
		defer goruntime.UnlockOSThread()
		for {
			select {
			case <-stop:
				return
			default:
			}
			if processHostedBlock(host) != nil {
				return
			}
			select {
			case running <- struct{}{}:
			default:
			}
		}
	}()
	<-running
	callOffMain(t, func() error { host.Suspend(); return nil })
	close(stop)
	wg.Wait()

	events := readPluginThreadTrace(t, tracePath, true)
	assertStopProcessingOnAudioThread(t, events)
	processTID := uint64(0)
	for _, event := range events {
		if event.Event == "process" {
			processTID = event.TID
			break
		}
	}
	if processTID == 0 {
		t.Fatalf("thread trace has no process event: %+v", events)
	}
	callbackStop := false
	for _, event := range events {
		if event.Event == "stop_processing" && event.TID == processTID {
			callbackStop = true
		}
	}
	if !callbackStop {
		t.Fatalf("no stop_processing ran on process thread %d: %+v", processTID, events)
	}
}

func TestCLAPHostedReactivateFailureIsFatal(t *testing.T) {
	path := buildTracedCLAPFixture(t)
	tracePath := filepath.Join(t.TempDir(), "clap-thread-trace")
	t.Setenv("PWCLAP_THREAD_TRACE", tracePath)

	host, err := openCLAPHosted(path, "", OpenOptions{SampleRate: 44100, BlockSize: 64, Logger: discardLogger()})
	if err != nil {
		t.Fatalf("openCLAPHosted: %v", err)
	}
	defer host.Close()

	callOffMain(t, host.Resume)
	if err := processHostedBlock(host); err != nil {
		t.Fatalf("ProcessFloat: %v", err)
	}
	// The adapter activates at 44100. Changing the rate deactivates and
	// reactivates the plugin; both the new and the previous rate are rejected.
	t.Setenv("PWCLAP_REJECT_SAMPLE_RATE", "44100,48000")
	callOffMain(t, func() error { host.SetSampleRate(48000); return nil })

	if err := host.Resume(); err == nil {
		t.Fatal("Resume succeeded after a failed reactivation")
	} else if !strings.Contains(err.Error(), "reactivate the CLAP plugin") {
		t.Errorf("Resume error = %v, want a reactivation failure", err)
	}
	if err := processHostedBlock(host); err == nil {
		t.Fatal("ProcessFloat returned silence after a failed reactivation")
	}
}

func TestCLAPHostedReactivateFailureKeepsPreviousSetup(t *testing.T) {
	path := buildTracedCLAPFixture(t)
	tracePath := filepath.Join(t.TempDir(), "clap-thread-trace")
	t.Setenv("PWCLAP_THREAD_TRACE", tracePath)
	// Only the new rate is rejected, so the adapter can roll back to 44100.
	t.Setenv("PWCLAP_REJECT_SAMPLE_RATE", "48000")

	host, err := openCLAPHosted(path, "", OpenOptions{SampleRate: 44100, BlockSize: 64, Logger: discardLogger()})
	if err != nil {
		t.Fatalf("openCLAPHosted: %v", err)
	}
	defer host.Close()

	callOffMain(t, host.Resume)
	callOffMain(t, func() error { host.SetSampleRate(48000); return nil })

	// The adapter kept the plugin active with the previous sample rate and
	// did not enter the fatal state.
	out, err := processHostedGain(host, 0.25)
	if err != nil {
		t.Fatalf("ProcessFloat after a rolled-back reactivation: %v", err)
	}
	for ch := range out {
		for i, sample := range out[ch] {
			if sample != 0.25 {
				t.Fatalf("output[%d][%d] = %v, want the plugin to keep processing 0.25", ch, i, sample)
			}
		}
	}
}

func TestVST3HostedReactivateFailureIsFatal(t *testing.T) {
	path := buildTracedVST3Fixture(t)
	tracePath := filepath.Join(t.TempDir(), "vst3-thread-trace")
	t.Setenv("PW_VST3_THREAD_TRACE", tracePath)

	host, err := openVST3Hosted(path, "", OpenOptions{SampleRate: 44100, BlockSize: 64, Logger: discardLogger()})
	if err != nil {
		t.Fatalf("openVST3Hosted: %v", err)
	}
	defer host.Close()

	callOffMain(t, host.Resume)
	if err := processHostedBlock(host); err != nil {
		t.Fatalf("ProcessFloat: %v", err)
	}
	// The adapter activates at 44100. Changing the rate deactivates and
	// reactivates the plugin; both the new and the previous rate are rejected.
	t.Setenv("PW_VST3_FIXTURE_REJECT_SAMPLE_RATE", "44100,48000")
	callOffMain(t, func() error { host.SetSampleRate(48000); return nil })

	if err := host.Resume(); err == nil {
		t.Fatal("Resume succeeded after a failed reactivation")
	} else if !strings.Contains(err.Error(), "reactivate the VST3 plugin") {
		t.Errorf("Resume error = %v, want a reactivation failure", err)
	}
	if err := processHostedBlock(host); err == nil {
		t.Fatal("ProcessFloat returned silence after a failed reactivation")
	}
	inDouble := [][]float64{make([]float64, 64), make([]float64, 64)}
	outDouble := [][]float64{make([]float64, 64), make([]float64, 64)}
	if _, err := host.ProcessDouble(64, inDouble, outDouble, nil); err == nil {
		t.Fatal("ProcessDouble returned silence after a failed reactivation")
	}
}

func TestVST3HostedReactivateFailureKeepsPreviousSetup(t *testing.T) {
	path := buildTracedVST3Fixture(t)
	tracePath := filepath.Join(t.TempDir(), "vst3-thread-trace")
	t.Setenv("PW_VST3_THREAD_TRACE", tracePath)
	// Only the new rate is rejected, so the adapter can roll back to 44100.
	t.Setenv("PW_VST3_FIXTURE_REJECT_SAMPLE_RATE", "48000")

	host, err := openVST3Hosted(path, "", OpenOptions{SampleRate: 44100, BlockSize: 64, Logger: discardLogger()})
	if err != nil {
		t.Fatalf("openVST3Hosted: %v", err)
	}
	defer host.Close()

	callOffMain(t, host.Resume)
	callOffMain(t, func() error { host.SetSampleRate(48000); return nil })

	out, err := processHostedGain(host, 0.25)
	if err != nil {
		t.Fatalf("ProcessFloat after a rolled-back reactivation: %v", err)
	}
	for ch := range out {
		for i, sample := range out[ch] {
			if sample != 0.25 {
				t.Fatalf("output[%d][%d] = %v, want the plugin to keep processing 0.25", ch, i, sample)
			}
		}
	}
}

func TestReconfigureActiveRollsBackOnce(t *testing.T) {
	t.Parallel()
	var events []string
	rate, block := 48000.0, 128
	failed := false
	reconfigureActive(reactivation{
		format:   "TEST",
		oldRate:  44100,
		oldBlock: 64,
		newRate:  48000,
		newBlock: 128,
		deactivate: func() {
			events = append(events, "deactivate")
		},
		setSettings: func(r float64, b int) {
			rate, block = r, b
			events = append(events, "settings")
		},
		activate: func() error {
			events = append(events, "activate")
			if rate == 48000 {
				return io.EOF
			}
			return nil
		},
		fail: func(error) {
			failed = true
		},
		logf: func(string, ...any) {},
	})
	if failed {
		t.Fatal("successful rollback entered the fatal state")
	}
	if rate != 44100 || block != 64 {
		t.Errorf("settings = %v/%d, want restored 44100/64", rate, block)
	}
	want := []string{"deactivate", "activate", "settings", "activate"}
	if len(events) != len(want) {
		t.Fatalf("events = %v, want %v", events, want)
	}
	for i := range want {
		if events[i] != want[i] {
			t.Errorf("events = %v, want %v", events, want)
			break
		}
	}
}

func TestReconfigureActiveFailsWhenRollbackFails(t *testing.T) {
	t.Parallel()
	rate, block := 44100.0, 64
	var failure error
	reconfigureActive(reactivation{
		format:     "TEST",
		oldRate:    rate,
		oldBlock:   block,
		newRate:    48000,
		newBlock:   128,
		deactivate: func() {},
		setSettings: func(r float64, b int) {
			rate, block = r, b
		},
		activate: func() error {
			return io.EOF
		},
		fail: func(err error) {
			failure = err
		},
		logf: func(string, ...any) {},
	})
	if failure == nil || !strings.Contains(failure.Error(), "cannot restore 44100 Hz / 64 frames") {
		t.Errorf("failure = %v, want rollback failure", failure)
	}
	if rate != 48000 || block != 128 {
		t.Errorf("settings after failed rollback = %v/%d, want new settings", rate, block)
	}
}

func TestReconfigureActiveWithoutSettingsChange(t *testing.T) {
	t.Parallel()
	var failure error
	activations := 0
	reconfigureActive(reactivation{
		format:     "TEST",
		oldRate:    44100,
		oldBlock:   64,
		newRate:    44100,
		newBlock:   64,
		deactivate: func() {},
		setSettings: func(float64, int) {
			t.Error("setSettings called without a settings change")
		},
		activate: func() error {
			activations++
			return io.EOF
		},
		fail: func(err error) {
			failure = err
		},
		logf: func(string, ...any) {},
	})
	if activations != 1 || failure == nil {
		t.Errorf("activations = %d failure = %v", activations, failure)
	}
}
