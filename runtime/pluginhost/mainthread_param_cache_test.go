package pluginhost

import (
	"sync"
	"testing"
	"time"
)

// cacheTestHosted is a controllable inner host. It records how often the
// parameter methods run so the cache test can prove that audio-thread reads do
// not dispatch to the main thread.
type cacheTestHosted struct {
	nullHosted

	mu           sync.Mutex
	infos        []ParamInfo
	values       []float32
	changes      []ParamChange
	numCalls     int
	infoCalls    int
	valCalls     int
	mutateOnIdle bool
}

func newCacheTestHosted() *cacheTestHosted {
	return &cacheTestHosted{
		infos: []ParamInfo{
			{ID: 7, Name: "Gain", Unit: "dB", Automatable: true},
			{ID: 9, Name: "Mix", Unit: "%", Automatable: false},
		},
		values: []float32{0.25, 0.75},
	}
}

func (h *cacheTestHosted) NumParams() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.numCalls++
	return len(h.infos)
}

func (h *cacheTestHosted) ParamInfo(index int) ParamInfo {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.infoCalls++
	if index < 0 || index >= len(h.infos) {
		return ParamInfo{}
	}
	info := h.infos[index]
	info.Value = h.values[index]
	return info
}

func (h *cacheTestHosted) ParamValue(index int) float32 {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.valCalls++
	if index < 0 || index >= len(h.values) {
		return 0
	}
	return h.values[index]
}

func (h *cacheTestHosted) SetParamValue(index int, value float32) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if index < 0 || index >= len(h.values) {
		return
	}
	h.values[index] = value
}

func (h *cacheTestHosted) ParamName(index int) string { return h.ParamInfo(index).Name }
func (h *cacheTestHosted) ParamLabel(index int) string {
	return h.ParamInfo(index).Unit
}
func (h *cacheTestHosted) CanAutomate(index int) bool {
	return h.ParamInfo(index).Automatable
}

func (h *cacheTestHosted) TakeOutputParameterChanges() []ParamChange {
	h.mu.Lock()
	defer h.mu.Unlock()
	changes := h.changes
	h.changes = nil
	return changes
}

func (h *cacheTestHosted) SetState([]byte) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	for index := range h.values {
		h.values[index] = 0.1 * float32(index+1)
	}
	return nil
}

func (h *cacheTestHosted) EditorIdle() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.mutateOnIdle {
		return
	}
	for index := range h.values {
		h.values[index] = 0.9
	}
}

func (h *cacheTestHosted) counts() (num, info, value int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.numCalls, h.infoCalls, h.valCalls
}

func (h *cacheTestHosted) resetCounts() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.numCalls, h.infoCalls, h.valCalls = 0, 0, 0
}

func (h *cacheTestHosted) setInfos(infos []ParamInfo, values []float32) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.infos = infos
	h.values = values
}

func TestMainThreadHostedCachesParameterReads(t *testing.T) {
	t.Parallel()
	requireThreadIDs(t)

	inner := newCacheTestHosted()
	main := startMainThread()
	defer main.shutdown()
	host := newMainThreadHosted(inner, main, nil)

	if got := host.NumParams(); got != 2 {
		t.Fatalf("NumParams = %d, want 2", got)
	}
	if got := host.ParamName(0); got != "Gain" {
		t.Errorf("ParamName(0) = %q, want Gain", got)
	}
	if got := host.ParamLabel(0); got != "dB" {
		t.Errorf("ParamLabel(0) = %q, want dB", got)
	}
	if !host.CanAutomate(0) || host.CanAutomate(1) {
		t.Errorf("CanAutomate = %v/%v, want true/false", host.CanAutomate(0), host.CanAutomate(1))
	}
	if got := host.ParamValue(0); got != 0.25 {
		t.Errorf("ParamValue(0) = %v, want 0.25", got)
	}
	info := host.ParamInfo(0)
	if info.ID != 7 || info.Name != "Gain" || info.Value != 0.25 {
		t.Errorf("ParamInfo(0) = %+v", info)
	}

	// Occupy the executor. A cache read that still dispatches would block
	// for the duration of this task.
	entered := make(chan struct{})
	release := make(chan struct{})
	go func() {
		_ = main.run(func() {
			close(entered)
			<-release
		})
	}()
	<-entered
	inner.resetCounts()

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = host.NumParams()
		_ = host.ParamInfo(0)
		_ = host.ParamValue(0)
		_ = host.ParamName(0)
		_ = host.ParamLabel(0)
		_ = host.CanAutomate(0)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Error("parameter reads blocked on the main-thread executor")
	}
	close(release)

	if num, info, value := inner.counts(); num != 0 || info != 0 || value != 0 {
		t.Errorf("cache reads called the inner host: num=%d info=%d value=%d", num, info, value)
	}
}

func TestMainThreadHostedRefreshesCachedParameterValues(t *testing.T) {
	t.Parallel()
	inner := newCacheTestHosted()
	main := startMainThread()
	defer main.shutdown()
	host := newMainThreadHosted(inner, main, nil)

	// A host write is applied by the inner plugin and the cache follows the
	// value the plugin actually kept.
	host.SetParamValue(0, 0.5)
	if got := host.ParamValue(0); got != 0.5 {
		t.Errorf("ParamValue after SetParamValue = %v, want 0.5", got)
	}

	// Output automation from the last process block updates the cache on the
	// audio thread without another dispatch.
	inner.mu.Lock()
	inner.changes = []ParamChange{{Index: 1, Value: 0.125}}
	inner.mu.Unlock()
	changes := host.TakeOutputParameterChanges()
	if len(changes) != 1 {
		t.Fatalf("TakeOutputParameterChanges = %+v", changes)
	}
	if got := host.ParamValue(1); got != 0.125 {
		t.Errorf("ParamValue after output change = %v, want 0.125", got)
	}

	// State restore may rescan parameters; the snapshot is rebuilt.
	inner.setInfos(
		[]ParamInfo{{ID: 11, Name: "Drive", Unit: "x", Automatable: true}},
		[]float32{0.3},
	)
	if err := host.SetState(nil); err != nil {
		t.Fatalf("SetState: %v", err)
	}
	if got := host.NumParams(); got != 1 {
		t.Fatalf("NumParams after SetState = %d, want 1", got)
	}
	if got := host.ParamName(0); got != "Drive" {
		t.Errorf("ParamName after SetState = %q, want Drive", got)
	}
	if got := host.ParamValue(0); got != 0.1 {
		t.Errorf("ParamValue after SetState = %v, want 0.1", got)
	}

	// Editor idle picks up changes made through the inner editor. Enable the
	// mutation only for this explicit call so the periodic main-thread service
	// does not overwrite values in the other cache tests.
	inner.mu.Lock()
	inner.mutateOnIdle = true
	inner.mu.Unlock()
	if err := host.Resume(); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	host.EditorIdle()
	if got := host.ParamValue(0); got != 0.9 {
		t.Errorf("ParamValue after EditorIdle = %v, want 0.9", got)
	}
}

func TestRefreshParametersRebuildsSnapshot(t *testing.T) {
	t.Parallel()
	inner := newCacheTestHosted()
	main := startMainThread()
	defer main.shutdown()
	host := newMainThreadHosted(inner, main, nil)

	inner.setInfos(
		[]ParamInfo{
			{ID: 1, Name: "A", Automatable: true},
			{ID: 2, Name: "B", Automatable: true},
			{ID: 3, Name: "C", Automatable: false},
		},
		[]float32{0.1, 0.2, 0.3},
	)
	RefreshParameters(host)
	if got := host.NumParams(); got != 3 {
		t.Fatalf("NumParams after RefreshParameters = %d, want 3", got)
	}
	if got := host.ParamName(2); got != "C" {
		t.Errorf("ParamName(2) = %q, want C", got)
	}
	if got := host.ParamValue(1); got != 0.2 {
		t.Errorf("ParamValue(1) = %v, want 0.2", got)
	}
}

func TestMainThreadHostedSetParameterDoesNotBlockAudio(t *testing.T) {
	t.Parallel()
	requireThreadIDs(t)

	inner := newCacheTestHosted()
	main := startMainThread()
	defer main.shutdown()
	host := newMainThreadHosted(inner, main, nil)

	entered := make(chan struct{})
	release := make(chan struct{})
	go func() {
		_ = main.run(func() {
			close(entered)
			<-release
		})
	}()
	<-entered

	done := make(chan struct{})
	go func() {
		defer close(done)
		host.SetParamValue(0, 0.5)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("SetParamValue blocked on the main-thread executor")
	}
	// The cache reflects the write immediately even though the inner plugin
	// has not been reached yet.
	if got := host.ParamValue(0); got != 0.5 {
		t.Errorf("cached ParamValue = %v, want 0.5", got)
	}
	inner.mu.Lock()
	before := inner.values[0]
	inner.mu.Unlock()
	if before != 0.25 {
		t.Fatalf("inner value changed while the executor was blocked: %v", before)
	}

	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for {
		inner.mu.Lock()
		applied := inner.values[0]
		inner.mu.Unlock()
		if applied == 0.5 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("queued parameter write was not applied, inner value = %v", applied)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestMainThreadHostedDeferredRingReportsLatestValue(t *testing.T) {
	t.Parallel()
	requireThreadIDs(t)

	inner := newCacheTestHosted()
	main := startMainThread()
	defer main.shutdown()
	host := newMainThreadHosted(inner, main, nil)

	entered := make(chan struct{})
	release := make(chan struct{})
	go func() {
		_ = main.run(func() {
			close(entered)
			<-release
		})
	}()
	<-entered

	for i := 0; i < 5000; i++ {
		host.SetParamValue(0, float32(i)/5000)
	}
	if got := host.ParamValue(0); got != 4999.0/5000 {
		t.Errorf("cached value = %v, want %v", got, 4999.0/5000)
	}
	close(release)

	deadline := time.Now().Add(2 * time.Second)
	for {
		inner.mu.Lock()
		applied := inner.values[0]
		inner.mu.Unlock()
		if applied == float32(4999.0/5000) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("overflowing ring did not converge to the latest value: %v", applied)
		}
		time.Sleep(time.Millisecond)
	}
}
