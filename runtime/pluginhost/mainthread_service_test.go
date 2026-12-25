package pluginhost

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// serviceIdleHosted records the periodic idle work a wrapper expects from the
// main-thread service. It never opens an editor.
type serviceIdleHosted struct {
	nullHosted

	mu     sync.Mutex
	idles  int
	dirty  bool
	panics bool
}

func (h *serviceIdleHosted) EditorIdle() {
	h.mu.Lock()
	h.idles++
	panicOnIdle := h.panics
	h.mu.Unlock()
	if panicOnIdle {
		panic("service idle panic")
	}
}

func (h *serviceIdleHosted) idleCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.idles
}

func (h *serviceIdleHosted) TakeParamTableDirty() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	dirty := h.dirty
	h.dirty = false
	return dirty
}

func waitFor(t *testing.T, timeout time.Duration, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestMainThreadServiceIdlesWithoutAnEditor(t *testing.T) {
	t.Parallel()
	main := startMainThread()
	defer main.shutdown()

	inner := &serviceIdleHosted{}
	host := newMainThreadHosted(inner, main, nil)

	// No OpenEditor call: the service must drive OnMainThread / timers /
	// requests on its own (X-20).
	waitFor(t, 2*time.Second, "the periodic EditorIdle", func() bool {
		return inner.idleCount() > 0
	})

	if err := host.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	stoppedAt := inner.idleCount()
	time.Sleep(4 * mainThreadServiceInterval)
	if got := inner.idleCount(); got != stoppedAt {
		t.Fatalf("EditorIdle ran %d more times after Close", got-stoppedAt)
	}
}

func TestMainThreadServiceRefreshesDirtyParameterTable(t *testing.T) {
	t.Parallel()
	main := startMainThread()
	defer main.shutdown()

	inner := &serviceDirtyParamsHosted{}
	inner.markDirty(1)
	host := newMainThreadHosted(inner, main, nil)
	if count := host.NumParams(); count != 1 {
		t.Fatalf("NumParams before the rescan = %d, want 1", count)
	}

	inner.markDirty(2)
	waitFor(t, 2*time.Second, "the wrapper parameter cache refresh", func() bool {
		return host.NumParams() == 2
	})
	if got := host.ParamName(1); got != "param-1" {
		t.Fatalf("ParamName(1) = %q, want the refreshed descriptor", got)
	}
	if err := host.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

// serviceDirtyParamsHosted changes its parameter list from EditorIdle and
// reports it through TakeParamTableDirty, like the CLAP / VST3 adapters do
// after a rescan or restartComponent request.
type serviceDirtyParamsHosted struct {
	nullHosted

	params atomic.Int32
	dirty  atomic.Bool
}

func (h *serviceDirtyParamsHosted) markDirty(count int) {
	h.params.Store(int32(count))
	h.dirty.Store(true)
}

func (h *serviceDirtyParamsHosted) EditorIdle() {}

func (h *serviceDirtyParamsHosted) TakeParamTableDirty() bool {
	return h.dirty.Swap(false)
}

func (h *serviceDirtyParamsHosted) NumParams() int {
	return int(h.params.Load())
}

func (h *serviceDirtyParamsHosted) ParamInfo(index int) ParamInfo {
	return ParamInfo{ID: uint32(index + 1), Name: "param-" + string(rune('0'+index))}
}

func (h *serviceDirtyParamsHosted) ParamValue(index int) float32 { return 0.5 }

func TestMainThreadServicePanicDoesNotStopOtherHosts(t *testing.T) {
	t.Parallel()
	main := startMainThread()
	defer main.shutdown()

	broken := &serviceIdleHosted{}
	healthy := &serviceIdleHosted{}
	brokenHost := newMainThreadHosted(broken, main, nil)
	healthyHost := newMainThreadHosted(healthy, main, nil)

	broken.mu.Lock()
	broken.panics = true
	broken.mu.Unlock()

	waitFor(t, 2*time.Second, "the healthy host idle after a service panic", func() bool {
		return healthy.idleCount() > 0
	})

	if err := brokenHost.Close(); err != nil {
		t.Fatalf("Close broken: %v", err)
	}
	if err := healthyHost.Close(); err != nil {
		t.Fatalf("Close healthy: %v", err)
	}
}
