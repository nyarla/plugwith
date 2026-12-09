package vst3plugin_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	vst3host "github.com/nyarla/plugwith/format/vst3"
)

type vst3ThreadEvent struct {
	event string
	tid   uint64
}

func readVST3ThreadTrace(t *testing.T, path string) []vst3ThreadEvent {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read VST3 thread trace: %v", err)
	}
	var events []vst3ThreadEvent
	for lineNumber, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			t.Fatalf("trace line %d = %q, want two fields", lineNumber+1, line)
		}
		tid, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			t.Fatalf("trace line %d has an invalid thread id: %v", lineNumber+1, err)
		}
		events = append(events, vst3ThreadEvent{event: fields[0], tid: tid})
	}
	if len(events) == 0 {
		t.Fatal("VST3 thread trace is empty")
	}
	return events
}

func buildTracedVST3Inner(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping native plugin build in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native fixtures are not available on %s", runtime.GOOS)
	}
	cxx, err := exec.LookPath("g++")
	if err != nil {
		t.Skipf("C++ compiler not available: %v", err)
	}
	out := filepath.Join(t.TempDir(), "inner.vst3")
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

func buildVST3WrapperForThreadTest(t *testing.T) string {
	t.Helper()
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skipf("go tool not available: %v", err)
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "plugwith-vst3.so")
	cmd := exec.Command(goTool, "build", "-buildmode=c-shared", "-o", out,
		filepath.Join(root, "cmd", "plugwith-vst3"))
	cmd.Dir = root
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("c-shared build: %v\n%s", err, output)
	}
	return out
}

func callVST3OnAnotherThread(t *testing.T, fn func() error) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- fn() }()
	if err := <-done; err != nil {
		t.Fatalf("call on another thread: %v", err)
	}
}

func TestVST3WrapperKeepsVST3MainThread(t *testing.T) {
	inner := buildTracedVST3Inner(t)
	wrapper := buildVST3WrapperForThreadTest(t)
	trace := filepath.Join(t.TempDir(), "vst3-thread-trace")

	t.Setenv("PLUGWITH_VST3_PLUGIN", inner)
	t.Setenv("PLUGWITH_VST3_PLUGIN_ID", "")
	t.Setenv("PLUGWITH_VST3_CONFIG", "")
	t.Setenv("PLUGWITH_VST3_NAME", "")
	t.Setenv("PLUGWITH_VST3_VENDOR", "")
	t.Setenv("PLUGWITH_VST3_PRODUCT", "")
	t.Setenv("PW_VST3_THREAD_TRACE", trace)

	// A real VST3 host probes the factory before it creates an instance. The
	// wrapper opens a template inner plugin during that probe and adopts it
	// for the first component/controller.
	if _, err := vst3host.Probe(wrapper); err != nil {
		t.Fatalf("probe the VST3 wrapper: %v", err)
	}
	inst, err := vst3host.Open(wrapper, vst3host.OpenOptions{})
	if err != nil {
		t.Fatalf("open the VST3 wrapper: %v", err)
	}
	defer inst.Close()

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	in := [][]float32{make([]float32, 64), make([]float32, 64)}
	out := [][]float32{make([]float32, 64), make([]float32, 64)}
	callVST3OnAnotherThread(t, func() error { return inst.Activate(48000, 64, false) })
	callVST3OnAnotherThread(t, func() error {
		_, err := inst.ProcessFloat(64, in, out, nil)
		return err
	})
	callVST3OnAnotherThread(t, func() error { inst.Deactivate(); return nil })
	callVST3OnAnotherThread(t, func() error { return inst.Close() })

	events := readVST3ThreadTrace(t, trace)
	var initialize *vst3ThreadEvent
	for i := range events {
		if events[i].event == "component_initialize" {
			initialize = &events[i]
			break
		}
	}
	if initialize == nil {
		t.Fatalf("trace has no component_initialize event: %+v", events)
	}
	seen := make(map[string]int)
	for _, event := range events {
		seen[event.event]++
		if event.event == "component_process" {
			if event.tid == initialize.tid {
				t.Errorf("component_process ran on the main thread instead of the audio thread")
			}
			continue
		}
		if event.tid != initialize.tid {
			t.Errorf("%s ran on thread %d, want the main thread %d", event.event, event.tid, initialize.tid)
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
			t.Errorf("trace has no %s event: %+v", name, events)
		}
	}
	last := events[len(events)-1]
	if last.event != "component_terminate" && last.event != "controller_terminate" {
		t.Errorf("last event = %+v, want a terminate callback after Close", last)
	}
}
