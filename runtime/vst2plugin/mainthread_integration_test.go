package vst2plugin_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	vst2host "github.com/nyarla/plugwith/format/vst2"
	"github.com/nyarla/plugwith/lib/vst2"
	"pipelined.dev/signal"
)

type clapThreadEvent struct {
	event string
	tid   uint64
	main  int
	audio int
}

func readCLAPThreadTrace(t *testing.T, path string) []clapThreadEvent {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read CLAP thread trace: %v", err)
	}
	var events []clapThreadEvent
	for lineNumber, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 4 {
			t.Fatalf("trace line %d = %q, want four fields", lineNumber+1, line)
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
		events = append(events, clapThreadEvent{event: fields[0], tid: tid, main: main, audio: audio})
	}
	if len(events) == 0 {
		t.Fatal("CLAP thread trace is empty")
	}
	return events
}

func buildTracedCLAPForVST2Wrapper(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping native plugin build in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native fixtures are not available on %s", runtime.GOOS)
	}
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skipf("C compiler not available: %v", err)
	}
	out := filepath.Join(t.TempDir(), "gain.clap")
	cmd := exec.Command(cc,
		"-std=c11", "-shared", "-fPIC", "-Wall", "-Wextra", "-Werror",
		"-I", filepath.Join("..", "..", "lib", "clap", "include"),
		"-DPWCLAP_THREAD_TRACE=1",
		"-o", out,
		filepath.Join("..", "..", "lib", "clap", "testdata", "gain.c"),
		"-lm",
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("failed to build the traced CLAP fixture: %v\n%s", err, output)
	}
	return out
}

func buildVST2Wrapper(t *testing.T) string {
	t.Helper()
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skipf("go tool not available: %v", err)
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "plugwith-vst2.so")
	cmd := exec.Command(goTool, "build", "-buildmode=c-shared", "-o", out,
		filepath.Join(root, "cmd", "plugwith-vst2"))
	cmd.Dir = root
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("c-shared build: %v\n%s", err, output)
	}
	return out
}

func callOnAnotherThread(t *testing.T, fn func() error) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- fn() }()
	if err := <-done; err != nil {
		t.Fatalf("call on another thread: %v", err)
	}
}

func TestVST2WrapperKeepsCLAPMainThread(t *testing.T) {
	inner := buildTracedCLAPForVST2Wrapper(t)
	wrapper := buildVST2Wrapper(t)
	trace := filepath.Join(t.TempDir(), "clap-thread-trace")

	// The VST2 wrapper reads its configuration with the Go runtime's cached
	// environment, which does not necessarily see os.Setenv calls made by the
	// test process after the c-shared library was loaded (X-28). Use the
	// sidecar file, which is resolved from the library path instead.
	sidecar := wrapper + ".conf"
	if err := os.WriteFile(sidecar, []byte("plugin = "+inner+"\n"), 0o644); err != nil {
		t.Fatalf("write the wrapper sidecar: %v", err)
	}
	t.Setenv("PLUGWITH_VST2_PLUGIN", "")
	t.Setenv("PLUGWITH_VST2_PLUGIN_ID", "")
	t.Setenv("PLUGWITH_VST2_CONFIG", "")
	t.Setenv("PLUGWITH_VST2_NAME", "")
	t.Setenv("PLUGWITH_VST2_VENDOR", "")
	t.Setenv("PLUGWITH_VST2_PRODUCT", "")
	t.Setenv("PWCLAP_THREAD_TRACE", trace)

	inst, err := vst2host.Open(wrapper, vst2host.Options{
		SampleRate: signal.Frequency(48000),
		BufferSize: 64,
	})
	if err != nil {
		t.Fatalf("open the VST2 wrapper: %v", err)
	}
	defer inst.Close()
	plugin := inst.Plugin()
	if plugin == nil {
		t.Fatal("wrapper returned a nil VST2 plugin")
	}

	// Keep this goroutine on its own OS thread. The wrapper's entry points are
	// then called from other OS threads, which is what a real host does.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	callOnAnotherThread(t, func() error { plugin.Resume(); return nil })
	in := vst2.NewFloatBuffer(2, 64)
	defer in.Free()
	out := vst2.NewFloatBuffer(2, 64)
	defer out.Free()
	callOnAnotherThread(t, func() error {
		plugin.ProcessFloat(in, out)
		return nil
	})
	// Let the wrapper dispatch its idle callbacks to the inner CLAP plugin.
	callOnAnotherThread(t, func() error {
		plugin.Dispatch(vst2.PlugIdle, 0, 0, nil, 0)
		plugin.Dispatch(vst2.PlugEditIdle, 0, 0, nil, 0)
		return nil
	})
	callOnAnotherThread(t, func() error { plugin.Suspend(); return nil })
	callOnAnotherThread(t, func() error { return inst.Close() })

	events := readCLAPThreadTrace(t, trace)
	var create *clapThreadEvent
	for i := range events {
		if events[i].event == "create" {
			create = &events[i]
			break
		}
	}
	if create == nil {
		t.Fatalf("trace has no create event: %+v", events)
	}
	if create.main != 1 {
		t.Fatalf("create was not on the main thread: %+v", *create)
	}
	seen := make(map[string]int)
	for _, event := range events {
		seen[event.event]++
		switch event.event {
		case "process", "start_processing", "stop_processing":
			if event.tid == create.tid {
				t.Errorf("%s ran on the plugin main thread", event.event)
			}
			if event.event == "process" && event.audio != 1 {
				t.Errorf("process was not reported on the audio thread: %+v", event)
			}
		default:
			if event.tid != create.tid {
				t.Errorf("%s ran on thread %d, want the main thread %d", event.event, event.tid, create.tid)
			}
			if event.main != 1 {
				t.Errorf("%s was not reported as the main thread: %+v", event.event, event)
			}
		}
	}
	for _, name := range []string{"init", "activate", "deactivate", "process", "destroy"} {
		if seen[name] == 0 {
			t.Errorf("trace has no %s event: %+v", name, events)
		}
	}
	if last := events[len(events)-1]; last.event != "destroy" {
		t.Errorf("last event = %+v, want destroy after closing the wrapper", last)
	}
}
