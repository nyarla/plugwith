package pluginhost

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func buildTracedCLAPFixture(t *testing.T, extraFlags ...string) string {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping native plugin build in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native fixture is not available on %s", runtime.GOOS)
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
		t.Fatalf("failed to build the traced CLAP fixture: %v\n%s", err, output)
	}
	return out
}

func buildTracedVST3Fixture(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping native plugin build in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native fixture is not available on %s", runtime.GOOS)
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
		t.Fatalf("failed to build the traced VST3 fixture: %v\n%s", err, output)
	}
	return out
}

// callOffMain runs fn from another goroutine while the test goroutine keeps
// its OS thread locked. Without main-thread dispatch, the plugin would see a
// different OS thread for calls made here; with dispatch, every call reaches
// the executor's one thread.
func callOffMain(t *testing.T, fn func() error) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- fn() }()
	if err := <-done; err != nil {
		t.Fatalf("call off the main thread: %v", err)
	}
}

type openedHost struct {
	host Hosted
	err  error
}

type pluginThreadEvent struct {
	Event string
	TID   uint64
	// Main and Audio are the clap.thread-check answers. VST3 traces do not
	// record them and leave both at -1.
	Main  int
	Audio int
}

func readPluginThreadTrace(t *testing.T, path string, withThreadCheck bool) []pluginThreadEvent {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read thread trace: %v", err)
	}
	var events []pluginThreadEvent
	for lineNumber, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		minimum := 2
		if withThreadCheck {
			minimum = 4
		}
		if len(fields) != minimum {
			t.Fatalf("trace line %d = %q, want %d fields", lineNumber+1, line, minimum)
		}
		tid, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			t.Fatalf("trace line %d has an invalid thread id: %v", lineNumber+1, err)
		}
		event := pluginThreadEvent{Event: fields[0], TID: tid, Main: -1, Audio: -1}
		if withThreadCheck {
			if event.Main, err = strconv.Atoi(fields[2]); err != nil {
				t.Fatalf("trace line %d has an invalid main-thread flag: %v", lineNumber+1, err)
			}
			if event.Audio, err = strconv.Atoi(fields[3]); err != nil {
				t.Fatalf("trace line %d has an invalid audio-thread flag: %v", lineNumber+1, err)
			}
		}
		events = append(events, event)
	}
	if len(events) == 0 {
		t.Fatalf("thread trace %s is empty", path)
	}
	return events
}

func findPluginThreadEvent(events []pluginThreadEvent, name string) (pluginThreadEvent, bool) {
	for _, event := range events {
		if event.Event == name {
			return event, true
		}
	}
	return pluginThreadEvent{}, false
}

func TestCLAPHostedKeepsMainThread(t *testing.T) {
	path := buildTracedCLAPFixture(t)
	tracePath := filepath.Join(t.TempDir(), "clap-thread-trace")
	t.Setenv("PWCLAP_THREAD_TRACE", tracePath)

	host, err := openCLAPHosted(path, "", OpenOptions{SampleRate: 48000, BlockSize: 64})
	if err != nil {
		t.Fatalf("openCLAPHosted: %v", err)
	}
	defer host.Close()

	// Keep the test goroutine on its own OS thread so the calls below cannot
	// be mistaken for calls on the plugin's main thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	callOffMain(t, func() error {
		host.SetSampleRate(44100)
		host.SetBlockSize(64)
		return host.Resume()
	})
	callOffMain(t, func() error {
		host.SetParamValue(0, 0.25)
		if got := host.ParamValue(0); got != 0.25 {
			t.Errorf("ParamValue = %v, want 0.25", got)
		}
		return nil
	})

	in := [][]float32{make([]float32, 64), make([]float32, 64)}
	out := [][]float32{make([]float32, 64), make([]float32, 64)}
	callOffMain(t, func() error {
		_, err := host.ProcessFloat(64, in, out, nil)
		return err
	})
	// The fixture requests a restart during activate. EditorIdle must apply
	// it on the same main thread as every other lifecycle callback.
	callOffMain(t, func() error { host.EditorIdle(); return nil })
	// Changing the block size while active deactivates and reactivates the
	// plugin on the main thread.
	callOffMain(t, func() error { host.SetBlockSize(128); return nil })
	callOffMain(t, func() error { host.EditorIdle(); return nil })
	callOffMain(t, func() error { host.SetParamValue(0, 0.5); return nil })
	callOffMain(t, func() error { host.Suspend(); return nil })
	callOffMain(t, func() error { return host.Close() })

	events := readPluginThreadTrace(t, tracePath, true)
	create, ok := findPluginThreadEvent(events, "create")
	if !ok {
		t.Fatalf("thread trace has no create event: %+v", events)
	}
	if create.Main != 1 {
		t.Fatalf("create event was not reported as the main thread: %+v", create)
	}
	mainTID := create.TID

	// The process and start_processing callbacks belong to the audio thread.
	// Everything else in this trace must stay on the instance's main thread.
	audioEvents := map[string]bool{
		"process":          true,
		"start_processing": true,
		"stop_processing":  true,
	}
	seen := make(map[string]int)
	for _, event := range events {
		seen[event.Event]++
		if audioEvents[event.Event] {
			if event.TID == mainTID {
				t.Errorf("%s ran on the main thread %d instead of the audio thread", event.Event, mainTID)
			}
			if event.Event == "process" {
				if event.Audio != 1 {
					t.Errorf("process was not reported as the audio thread: %+v", event)
				}
				if event.Main != 0 {
					t.Errorf("process was reported as the main thread: %+v", event)
				}
			}
			continue
		}
		if event.TID != mainTID {
			t.Errorf("%s ran on thread %d, want the main thread %d", event.Event, event.TID, mainTID)
		}
		if event.Main != 1 {
			t.Errorf("%s was not reported as the main thread: %+v", event.Event, event)
		}
	}
	for _, name := range []string{"init", "activate", "deactivate", "destroy", "process"} {
		if seen[name] == 0 {
			t.Errorf("thread trace has no %s event: %+v", name, events)
		}
	}
	if seen["activate"] < 2 {
		t.Errorf("activate events = %d, want at least the resume and reconfigure activations", seen["activate"])
	}
	if seen["deactivate"] < 2 {
		t.Errorf("deactivate events = %d, want at least the reconfigure deactivations", seen["deactivate"])
	}
	if last := events[len(events)-1]; last.Event != "destroy" {
		t.Errorf("last event = %+v, want destroy after Close", last)
	}
	for _, name := range []string{"create", "init", "activate", "deactivate", "destroy"} {
		event, ok := findPluginThreadEvent(events, name)
		if !ok {
			continue
		}
		if event.TID != mainTID || event.Main != 1 {
			t.Errorf("%s event = %+v, want thread %d and main=1", name, event, mainTID)
		}
	}
}

func TestVST3HostedKeepsMainThread(t *testing.T) {
	path := buildTracedVST3Fixture(t)
	tracePath := filepath.Join(t.TempDir(), "vst3-thread-trace")
	t.Setenv("PW_VST3_THREAD_TRACE", tracePath)

	host, err := openVST3Hosted(path, "", OpenOptions{SampleRate: 48000, BlockSize: 64})
	if err != nil {
		t.Fatalf("openVST3Hosted: %v", err)
	}
	defer host.Close()

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	callOffMain(t, func() error {
		host.SetSampleRate(44100)
		host.SetBlockSize(64)
		return host.Resume()
	})
	callOffMain(t, func() error {
		host.SetParamValue(0, 0.25)
		_ = host.ParamValue(0)
		return nil
	})

	in := [][]float32{make([]float32, 64), make([]float32, 64)}
	out := [][]float32{make([]float32, 64), make([]float32, 64)}
	callOffMain(t, func() error {
		_, err := host.ProcessFloat(64, in, out, nil)
		return err
	})
	callOffMain(t, func() error { host.EditorIdle(); return nil })
	// Changing the block size while active deactivates and reactivates the
	// plugin on the main thread.
	callOffMain(t, func() error { host.SetBlockSize(128); return nil })
	callOffMain(t, func() error { host.EditorIdle(); return nil })
	callOffMain(t, func() error { host.Suspend(); return nil })
	callOffMain(t, func() error { return host.Close() })

	events := readPluginThreadTrace(t, tracePath, false)
	initialize, ok := findPluginThreadEvent(events, "component_initialize")
	if !ok {
		t.Fatalf("thread trace has no component_initialize event: %+v", events)
	}
	mainTID := initialize.TID

	seen := make(map[string]int)
	for _, event := range events {
		seen[event.Event]++
		if event.Event == "component_process" {
			if event.TID == mainTID {
				t.Errorf("component_process ran on the main thread %d instead of the audio thread", mainTID)
			}
			continue
		}
		if event.TID != mainTID {
			t.Errorf("%s ran on thread %d, want the main thread %d", event.Event, event.TID, mainTID)
		}
	}
	for _, name := range []string{
		"controller_initialize",
		"component_set_active",
		"component_setup_processing",
		"component_set_processing",
		"component_process",
		"component_set_inactive",
		"component_terminate",
		"controller_terminate",
	} {
		if seen[name] == 0 {
			t.Errorf("thread trace has no %s event: %+v", name, events)
		}
	}
	if seen["component_set_active"] < 2 {
		t.Errorf("set_active events = %d, want the initial activation and a reactivation", seen["component_set_active"])
	}
	if seen["component_set_inactive"] < 2 {
		t.Errorf("set_inactive events = %d, want the reconfigure and suspend deactivations", seen["component_set_inactive"])
	}
	last := events[len(events)-1]
	if last.Event != "component_terminate" && last.Event != "controller_terminate" {
		t.Errorf("last event = %+v, want a terminate callback after Close", last)
	}
}

func TestPluginMainThreadIsSharedBetweenFormats(t *testing.T) {
	clapPath := buildTracedCLAPFixture(t)
	vst3Path := buildTracedVST3Fixture(t)
	clapTrace := filepath.Join(t.TempDir(), "clap-thread-trace")
	vst3Trace := filepath.Join(t.TempDir(), "vst3-thread-trace")

	t.Setenv("PWCLAP_THREAD_TRACE", clapTrace)
	t.Setenv("PW_VST3_THREAD_TRACE", vst3Trace)

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// Open both formats concurrently from two goroutines that are pinned to
	// distinct OS threads. Without a shared main thread the two plugin
	// instances would observe different "main" threads and the comparison
	// below would fail.
	clapCh := make(chan openedHost, 1)
	vst3Ch := make(chan openedHost, 1)
	ready := make(chan struct{}, 2)
	start := make(chan struct{})
	launch := func(dst chan openedHost, fn func() (Hosted, error)) {
		go func() {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			ready <- struct{}{}
			<-start
			host, err := fn()
			dst <- openedHost{host: host, err: err}
		}()
	}
	launch(clapCh, func() (Hosted, error) {
		return openCLAPHosted(clapPath, "", OpenOptions{SampleRate: 48000, BlockSize: 64})
	})
	launch(vst3Ch, func() (Hosted, error) {
		return openVST3Hosted(vst3Path, "", OpenOptions{SampleRate: 48000, BlockSize: 64})
	})
	<-ready
	<-ready
	close(start)
	clapResult := <-clapCh
	vst3Result := <-vst3Ch
	if clapResult.err != nil {
		t.Fatalf("openCLAPHosted: %v", clapResult.err)
	}
	if vst3Result.err != nil {
		t.Fatalf("openVST3Hosted: %v", vst3Result.err)
	}
	clapHost := clapResult.host
	vst3Host := vst3Result.host
	defer clapHost.Close()
	defer vst3Host.Close()

	// Give both plugins a chance to observe the main thread before the trace
	// files are read. Resume is enough: it is a main-thread callback for both
	// formats and does not require a GUI or audio thread.
	callOffMain(t, clapHost.Resume)
	callOffMain(t, vst3Host.Resume)
	callOffMain(t, clapHost.Close)
	callOffMain(t, vst3Host.Close)

	clapEvents := readPluginThreadTrace(t, clapTrace, true)
	vst3Events := readPluginThreadTrace(t, vst3Trace, false)
	clapCreate, ok := findPluginThreadEvent(clapEvents, "create")
	if !ok {
		t.Fatalf("CLAP trace has no create event: %+v", clapEvents)
	}
	vst3Initialize, ok := findPluginThreadEvent(vst3Events, "component_initialize")
	if !ok {
		t.Fatalf("VST3 trace has no component_initialize event: %+v", vst3Events)
	}
	if clapCreate.TID != vst3Initialize.TID {
		t.Fatalf("CLAP main thread = %d, VST3 main thread = %d; want the same thread",
			clapCreate.TID, vst3Initialize.TID)
	}
}

func TestMainThreadHostedReturnsNestedErrors(t *testing.T) {
	// A small direct test for the decorator: Close and Resume must return the
	// inner error instead of losing it while crossing the executor.
	inner := &errorHosted{closeErr: fmt.Errorf("inner close"), resumeErr: fmt.Errorf("inner resume")}
	main := startMainThread()
	defer main.shutdown()
	host := newMainThreadHosted(inner, main, nil)
	if err := host.Resume(); err == nil || err.Error() != "inner resume" {
		t.Errorf("Resume error = %v, want inner resume", err)
	}
	if err := host.Close(); err == nil || err.Error() != "inner close" {
		t.Errorf("Close error = %v, want inner close", err)
	}
	if _, err := host.ProcessFloat(1, nil, nil, nil); err != nil {
		t.Errorf("ProcessFloat: %v", err)
	}
}

// errorHosted is a minimal Hosted implementation for dispatcher tests.
type errorHosted struct {
	nullHosted
	closeErr  error
	resumeErr error
}

func (h *errorHosted) Resume() error { return h.resumeErr }
func (h *errorHosted) Close() error  { return h.closeErr }
