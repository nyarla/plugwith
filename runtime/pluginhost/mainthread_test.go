package pluginhost

import (
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// requireThreadIDs skips thread identity checks on platforms where the
// executor cannot report a kernel thread id.
func requireThreadIDs(t *testing.T) {
	t.Helper()
	if currentThreadID() == 0 {
		t.Skip("kernel thread ids are not available on this platform")
	}
}

func TestMainThreadRunsOnOneOSThread(t *testing.T) {
	t.Parallel()
	requireThreadIDs(t)

	m := startMainThread()
	defer m.shutdown()

	const tasks = 32
	threads := make([]int, 0, tasks)
	for i := 0; i < tasks; i++ {
		thread := 0
		if err := m.run(func() { thread = currentThreadID() }); err != nil {
			t.Fatalf("run: %v", err)
		}
		threads = append(threads, thread)
	}
	if len(threads) != tasks {
		t.Fatalf("recorded %d thread ids, want %d", len(threads), tasks)
	}
	want := threads[0]
	if want == 0 {
		t.Fatal("executor did not report a thread id")
	}
	for i, thread := range threads {
		if thread != want {
			t.Fatalf("task %d ran on thread %d, want %d", i, thread, want)
		}
	}
	if got := m.tid.Load(); int(got) != want {
		t.Fatalf("executor tid = %d, want %d", got, want)
	}
}

func TestMainThreadSerializesConcurrentRuns(t *testing.T) {
	t.Parallel()
	requireThreadIDs(t)

	m := startMainThread()
	defer m.shutdown()

	var inFlight atomic.Int32
	var maxInFlight atomic.Int32
	var mu sync.Mutex
	threads := make(map[int]int)

	var wg sync.WaitGroup
	for worker := 0; worker < 4; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 16; i++ {
				if err := m.run(func() {
					current := inFlight.Add(1)
					for {
						maximum := maxInFlight.Load()
						if current <= maximum || maxInFlight.CompareAndSwap(maximum, current) {
							break
						}
					}
					runtime.Gosched()
					mu.Lock()
					threads[currentThreadID()]++
					mu.Unlock()
					time.Sleep(time.Millisecond)
					inFlight.Add(-1)
				}); err != nil {
					t.Errorf("run: %v", err)
					return
				}
			}
		}()
	}
	wg.Wait()

	if got := maxInFlight.Load(); got != 1 {
		t.Errorf("maximum concurrent tasks = %d, want 1", got)
	}
	if len(threads) != 1 {
		t.Fatalf("tasks ran on %d threads: %v", len(threads), threads)
	}
}

func TestMainThreadRecoversPanicAndKeepsRunning(t *testing.T) {
	t.Parallel()
	requireThreadIDs(t)

	m := startMainThread()
	defer m.shutdown()

	err := m.run(func() { panic("boom") })
	if err == nil {
		t.Fatal("run returned nil for a panicking task")
	}
	if !strings.Contains(err.Error(), "boom") {
		t.Fatalf("run error = %v, want it to include the panic value", err)
	}
	if !strings.Contains(err.Error(), "main thread") {
		t.Errorf("run error = %v, want it to identify the main thread", err)
	}

	ran := false
	if err := m.run(func() { ran = true }); err != nil {
		t.Fatalf("run after panic: %v", err)
	}
	if !ran {
		t.Fatal("the executor stopped after a panicking task")
	}
}

func TestMainThreadNestedRunExecutesInline(t *testing.T) {
	t.Parallel()
	requireThreadIDs(t)

	m := startMainThread()
	defer m.shutdown()

	done := make(chan error, 1)
	var order []string
	var outerThread, innerThread int
	var nestedErr error
	go func() {
		done <- m.run(func() {
			outerThread = currentThreadID()
			order = append(order, "outer")
			nestedErr = m.run(func() {
				innerThread = currentThreadID()
				order = append(order, "inner")
			})
			order = append(order, "after")
		})
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("nested run: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("nested main-thread call deadlocked")
	}
	if nestedErr != nil {
		t.Fatalf("nested run: %v", nestedErr)
	}
	if outerThread == 0 || innerThread != outerThread {
		t.Fatalf("threads = outer %d inner %d, want the same non-zero thread", outerThread, innerThread)
	}
	if got := strings.Join(order, ","); got != "outer,inner,after" {
		t.Fatalf("execution order = %q, want outer,inner,after", got)
	}
}

func TestMainThreadRejectsRunsAfterShutdown(t *testing.T) {
	t.Parallel()
	m := startMainThread()
	m.shutdown()

	ran := false
	err := m.run(func() { ran = true })
	if err == nil {
		t.Fatal("run after shutdown returned nil")
	}
	if err != errMainThreadStopped {
		t.Fatalf("run after shutdown error = %v, want %v", err, errMainThreadStopped)
	}
	if ran {
		t.Fatal("run after shutdown executed the task")
	}
}

func TestPluginMainThreadIsShared(t *testing.T) {
	t.Parallel()
	first := pluginMainThread()
	second := pluginMainThread()
	if first == nil || first != second {
		t.Fatal("pluginMainThread did not return one shared executor")
	}
}
