package vst3plugin

import (
	"bytes"
	"errors"
	"log"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/nyarla/plugwith/runtime/pluginhost"
)

func newEditTestBridge(t *testing.T) (*Bridge, *bytes.Buffer) {
	t.Helper()
	logs := &bytes.Buffer{}
	return &Bridge{logger: log.New(logs, "", 0)}, logs
}

func drainEdits(t *testing.T, pop func() (editEvent, bool)) []editEvent {
	t.Helper()
	var events []editEvent
	for {
		event, ok := pop()
		if !ok {
			return events
		}
		events = append(events, event)
	}
}

func TestEditQueueEmpty(t *testing.T) {
	t.Parallel()
	var queue editQueue
	if event, ok := queue.pop(); ok || event != (editEvent{}) {
		t.Fatalf("pop on an empty queue = %+v, %v; want zero, false", event, ok)
	}
	if pending, dropped := queue.stats(); pending != 0 || dropped != 0 {
		t.Fatalf("stats = %d/%d, want 0/0", pending, dropped)
	}
}

func TestEditQueueFIFOAcrossWrapAround(t *testing.T) {
	t.Parallel()
	var queue editQueue
	for index := 0; index < maxPendingEditEvents; index++ {
		if accepted, firstDrop := queue.push(editEvent{kind: editAutomate, param: int32(index)}); !accepted || firstDrop {
			t.Fatalf("push(%d) = %v/%v, want accepted", index, accepted, firstDrop)
		}
	}
	if pending, dropped := queue.stats(); pending != maxPendingEditEvents || dropped != 0 {
		t.Fatalf("stats = %d/%d, want %d/0", pending, dropped, maxPendingEditEvents)
	}
	for index := 0; index < maxPendingEditEvents; index++ {
		event, ok := queue.pop()
		if !ok {
			t.Fatalf("pop(%d) failed", index)
		}
		if event.param != int32(index) {
			t.Fatalf("pop(%d) = %+v, want param %d", index, event, index)
		}
	}
	// The head wrapped back to zero. Pushing again must reuse the buffer.
	for index := 0; index < 128; index++ {
		if accepted, _ := queue.push(editEvent{kind: editBeginEdit, param: int32(index)}); !accepted {
			t.Fatalf("push after wrap(%d) rejected", index)
		}
	}
	for index := 0; index < 128; index++ {
		event, ok := queue.pop()
		if !ok {
			t.Fatalf("pop after wrap(%d) failed", index)
		}
		if event.kind != editBeginEdit || event.param != int32(index) {
			t.Fatalf("pop after wrap(%d) = %+v", index, event)
		}
	}
}

func TestEditQueueFIFOWithPartiallyWrappedRing(t *testing.T) {
	t.Parallel()
	var queue editQueue
	const (
		initial = 4000
		popped  = 3000
		extra   = 3000
	)
	for index := 0; index < initial; index++ {
		if accepted, _ := queue.push(editEvent{kind: editAutomate, param: int32(index)}); !accepted {
			t.Fatalf("initial push(%d) rejected", index)
		}
	}
	for index := 0; index < popped; index++ {
		if _, ok := queue.pop(); !ok {
			t.Fatalf("initial pop(%d) failed", index)
		}
	}
	for index := 0; index < extra; index++ {
		if accepted, _ := queue.push(editEvent{kind: editAutomate, param: int32(initial + index)}); !accepted {
			t.Fatalf("extra push(%d) rejected", index)
		}
	}
	if pending, dropped := queue.stats(); pending != initial-popped+extra || dropped != 0 {
		t.Fatalf("stats = %d/%d, want %d/0", pending, dropped, initial-popped+extra)
	}
	for index := popped; index < initial+extra; index++ {
		event, ok := queue.pop()
		if !ok {
			t.Fatalf("pop(%d) failed", index)
		}
		if event.param != int32(index) {
			t.Fatalf("pop(%d) = %+v, want param %d", index, event, index)
		}
	}
	if event, ok := queue.pop(); ok {
		t.Fatalf("queue is not empty: %+v", event)
	}
}

func TestEditQueueRejectsNewEventsWhenFull(t *testing.T) {
	t.Parallel()
	var queue editQueue
	for index := 0; index < maxPendingEditEvents-1; index++ {
		if accepted, _ := queue.push(editEvent{kind: editAutomate, param: int32(index), value: float32(index)}); !accepted {
			t.Fatalf("push(%d) rejected before the queue was full", index)
		}
	}
	if pending, dropped := queue.stats(); pending != maxPendingEditEvents-1 || dropped != 0 {
		t.Fatalf("stats at one below capacity = %d/%d, want %d/0", pending, dropped, maxPendingEditEvents-1)
	}
	// The capacity-th event is still accepted.
	if accepted, firstDrop := queue.push(editEvent{kind: editAutomate, param: int32(maxPendingEditEvents - 1), value: float32(maxPendingEditEvents - 1)}); !accepted || firstDrop {
		t.Fatalf("capacity push = %v/%v, want accepted", accepted, firstDrop)
	}
	if pending, dropped := queue.stats(); pending != maxPendingEditEvents || dropped != 0 {
		t.Fatalf("stats at capacity = %d/%d, want %d/0", pending, dropped, maxPendingEditEvents)
	}
	if accepted, firstDrop := queue.push(editEvent{kind: editEndEdit, param: 9999}); accepted || !firstDrop {
		t.Fatalf("first overflow push = %v/%v, want rejected/first", accepted, firstDrop)
	}
	if accepted, firstDrop := queue.push(editEvent{kind: editEndEdit, param: 9998}); accepted || firstDrop {
		t.Fatalf("second overflow push = %v/%v, want rejected/not-first", accepted, firstDrop)
	}
	if pending, dropped := queue.stats(); pending != maxPendingEditEvents || dropped != 2 {
		t.Fatalf("stats = %d/%d, want %d/2", pending, dropped, maxPendingEditEvents)
	}
	// Overflow must not overwrite the oldest events: they may include the
	// beginEdit that the host still needs.
	for index := 0; index < maxPendingEditEvents; index++ {
		event, ok := queue.pop()
		if !ok {
			t.Fatalf("pop(%d) failed", index)
		}
		if event.param != int32(index) || event.value != float32(index) {
			t.Fatalf("pop(%d) = %+v", index, event)
		}
	}
	if accepted, firstDrop := queue.push(editEvent{kind: editBeginEdit, param: 1}); !accepted || firstDrop {
		t.Fatalf("push after draining = %v/%v, want accepted", accepted, firstDrop)
	}
	if pending, dropped := queue.stats(); pending != 1 || dropped != 2 {
		t.Fatalf("stats after refill = %d/%d, want 1/2", pending, dropped)
	}
}

func TestEditQueueWithZeroCapacityDropsWithoutPanicking(t *testing.T) {
	t.Parallel()
	// maxPendingEditEvents is a constant, so a zero-length ring can only be
	// constructed directly. push must reject instead of dividing by zero.
	queue := editQueue{events: make([]editEvent, 0)}
	if accepted, firstDrop := queue.push(editEvent{kind: editBeginEdit, param: 1}); accepted || !firstDrop {
		t.Fatalf("push with zero capacity = %v/%v, want rejected/first", accepted, firstDrop)
	}
	if event, ok := queue.pop(); ok {
		t.Fatalf("pop with zero capacity = %+v", event)
	}
	if pending, dropped := queue.stats(); pending != 0 || dropped != 1 {
		t.Fatalf("stats = %d/%d, want 0/1", pending, dropped)
	}
}

func TestEditQueueReset(t *testing.T) {
	t.Parallel()
	var queue editQueue
	queue.push(editEvent{kind: editBeginEdit, param: 1})
	queue.push(editEvent{kind: editEndEdit, param: 1})
	queue.push(editEvent{kind: editAutomate, param: 1, value: 0.5})
	for index := 0; index < maxPendingEditEvents; index++ {
		queue.push(editEvent{kind: editAutomate})
	}
	if _, dropped := queue.stats(); dropped == 0 {
		t.Fatal("expected overflow before reset")
	}
	queue.reset()
	if pending, dropped := queue.stats(); pending != 0 || dropped != 0 {
		t.Fatalf("stats after reset = %d/%d, want 0/0", pending, dropped)
	}
	if event, ok := queue.pop(); ok {
		t.Fatalf("pop after reset = %+v", event)
	}
	// The ring must be usable after reset.
	if accepted, _ := queue.push(editEvent{kind: editUpdateDisplay}); !accepted {
		t.Fatal("push after reset rejected")
	}
	if event, ok := queue.pop(); !ok || event.kind != editUpdateDisplay {
		t.Fatalf("pop after reset = %+v, %v", event, ok)
	}
}

func TestEditQueueConcurrentProducersAndConsumer(t *testing.T) {
	t.Parallel()
	var queue editQueue
	const (
		producers   = 8
		perProducer = 400
		total       = producers * perProducer
	)
	var wait sync.WaitGroup
	start := make(chan struct{})
	for producer := 0; producer < producers; producer++ {
		wait.Add(1)
		go func(producer int) {
			defer wait.Done()
			<-start
			for index := 0; index < perProducer; index++ {
				accepted, _ := queue.push(editEvent{
					kind:  editAutomate,
					param: int32(producer),
					value: float32(index),
				})
				if !accepted {
					t.Errorf("producer %d push %d rejected", producer, index)
				}
			}
		}(producer)
	}

	seen := make(map[[2]int]bool, total)
	consumerDone := make(chan struct{})
	consumerErr := make(chan string, 1)
	stop := make(chan struct{})
	go func() {
		defer close(consumerDone)
		for len(seen) < total {
			event, ok := queue.pop()
			if ok {
				key := [2]int{int(event.param), int(event.value)}
				if seen[key] {
					t.Errorf("duplicate event %v", key)
				}
				seen[key] = true
				continue
			}
			select {
			case <-stop:
				consumerErr <- "consumer stopped before every event was received"
				return
			default:
				runtime.Gosched()
			}
		}
	}()

	close(start)
	wait.Wait()
	close(stop)
	<-consumerDone
	select {
	case message := <-consumerErr:
		t.Fatal(message)
	default:
	}

	if len(seen) != total {
		t.Fatalf("consumed %d events, want %d", len(seen), total)
	}
	for producer := 0; producer < producers; producer++ {
		for index := 0; index < perProducer; index++ {
			if !seen[[2]int{producer, index}] {
				t.Fatalf("producer %d event %d is missing", producer, index)
			}
		}
	}
	if pending, dropped := queue.stats(); pending != 0 || dropped != 0 {
		t.Fatalf("stats = %d/%d, want 0/0", pending, dropped)
	}
}

func TestBridgeRoutesAutomationAndControlToSeparateQueues(t *testing.T) {
	t.Parallel()
	bridge, _ := newEditTestBridge(t)
	callbacks := bridge.callbacks()

	callbacks.Automate(3, 0.25)
	callbacks.BeginEdit(3)
	callbacks.Automate(3, 0.5)
	callbacks.EndEdit(3)
	callbacks.UpdateDisplay()
	callbacks.Automate(4, 0.75)

	automation := drainEdits(t, bridge.takeAutomationEdit)
	wantAutomation := []editEvent{
		{kind: editAutomate, param: 3, value: 0.25},
		{kind: editAutomate, param: 3, value: 0.5},
		{kind: editAutomate, param: 4, value: 0.75},
	}
	if len(automation) != len(wantAutomation) {
		t.Fatalf("automation events = %+v, want %+v", automation, wantAutomation)
	}
	for index := range wantAutomation {
		if automation[index] != wantAutomation[index] {
			t.Fatalf("automation[%d] = %+v, want %+v", index, automation[index], wantAutomation[index])
		}
	}

	control := drainEdits(t, bridge.takeControlEdit)
	wantControl := []editEvent{
		{kind: editBeginEdit, param: 3},
		{kind: editEndEdit, param: 3},
		{kind: editUpdateDisplay},
	}
	if len(control) != len(wantControl) {
		t.Fatalf("control events = %+v, want %+v", control, wantControl)
	}
	for index := range wantControl {
		if control[index] != wantControl[index] {
			t.Fatalf("control[%d] = %+v, want %+v", index, control[index], wantControl[index])
		}
	}
}

func TestBridgeConsumersCannotStealEachOthersEvents(t *testing.T) {
	t.Parallel()
	bridge, _ := newEditTestBridge(t)
	callbacks := bridge.callbacks()

	for index := 0; index < 64; index++ {
		callbacks.BeginEdit(int32(index))
		callbacks.Automate(int32(index), float32(index)/64)
		callbacks.EndEdit(int32(index))
	}

	// The audio consumer only sees automation. Every control event is still
	// queued afterwards, so a beginEdit can not be dropped by process.
	automation := drainEdits(t, bridge.takeAutomationEdit)
	if len(automation) != 64 {
		t.Fatalf("automation events = %d, want 64", len(automation))
	}
	for index, event := range automation {
		if event.kind != editAutomate || event.param != int32(index) {
			t.Fatalf("automation[%d] = %+v", index, event)
		}
	}
	if pending, dropped := bridge.controlEdits.stats(); pending != 128 || dropped != 0 {
		t.Fatalf("control stats after automation drain = %d/%d, want 128/0", pending, dropped)
	}

	// The controller consumer only sees gestures/display. No automation can
	// be mistaken for a performEdit.
	control := drainEdits(t, bridge.takeControlEdit)
	if len(control) != 128 {
		t.Fatalf("control events = %d, want 128", len(control))
	}
	for index, event := range control {
		wantKind := editBeginEdit
		if index%2 == 1 {
			wantKind = editEndEdit
		}
		if event.kind != wantKind || event.param != int32(index/2) {
			t.Fatalf("control[%d] = %+v", index, event)
		}
	}
	if pending, dropped := bridge.automationEdits.stats(); pending != 0 || dropped != 0 {
		t.Fatalf("automation stats after control drain = %d/%d, want 0/0", pending, dropped)
	}
}

func TestBridgeKeepsBeginAndEndEditAcrossManyProcessDrains(t *testing.T) {
	t.Parallel()
	bridge, _ := newEditTestBridge(t)
	callbacks := bridge.callbacks()

	for index := 0; index < 512; index++ {
		callbacks.BeginEdit(1)
		callbacks.Automate(1, 0.5)
		callbacks.EndEdit(1)
		// Simulate the audio thread draining its queue after every block.
		if event, ok := bridge.takeAutomationEdit(); !ok || event.kind != editAutomate {
			t.Fatalf("iteration %d automation = %+v, %v", index, event, ok)
		}
		if event, ok := bridge.takeAutomationEdit(); ok {
			t.Fatalf("iteration %d unexpected automation %+v", index, event)
		}
	}
	control := drainEdits(t, bridge.takeControlEdit)
	if len(control) != 1024 {
		t.Fatalf("control events = %d, want 1024", len(control))
	}
	for index := 0; index < 512; index++ {
		if control[index*2].kind != editBeginEdit || control[index*2].param != 1 {
			t.Fatalf("beginEdit %d = %+v", index, control[index*2])
		}
		if control[index*2+1].kind != editEndEdit || control[index*2+1].param != 1 {
			t.Fatalf("endEdit %d = %+v", index, control[index*2+1])
		}
	}
}

func TestBridgeOverflowLogsOncePerQueue(t *testing.T) {
	t.Parallel()
	bridge, logs := newEditTestBridge(t)
	callbacks := bridge.callbacks()

	for index := 0; index <= maxPendingEditEvents; index++ {
		callbacks.Automate(int32(index), 0.5)
	}
	for index := 0; index <= maxPendingEditEvents; index++ {
		callbacks.BeginEdit(int32(index))
	}

	text := logs.String()
	if got := strings.Count(text, "parameter automation queue overflow"); got != 1 {
		t.Fatalf("automation overflow log count = %d, want 1\n%s", got, text)
	}
	if got := strings.Count(text, "parameter control queue overflow"); got != 1 {
		t.Fatalf("control overflow log count = %d, want 1\n%s", got, text)
	}
	if pending, dropped := bridge.automationEdits.stats(); pending != maxPendingEditEvents || dropped != 1 {
		t.Fatalf("automation stats = %d/%d, want %d/1", pending, dropped, maxPendingEditEvents)
	}
	if pending, dropped := bridge.controlEdits.stats(); pending != maxPendingEditEvents || dropped != 1 {
		t.Fatalf("control stats = %d/%d, want %d/1", pending, dropped, maxPendingEditEvents)
	}

	// An overflow in one queue must not corrupt or consume the other. The
	// oldest events are the ones the host has not seen yet, so they must be
	// the ones that survive.
	automation := drainEdits(t, bridge.takeAutomationEdit)
	if len(automation) != maxPendingEditEvents {
		t.Fatalf("automation events = %d, want %d", len(automation), maxPendingEditEvents)
	}
	for index, event := range automation {
		if event.kind != editAutomate || event.param != int32(index) || event.value != 0.5 {
			t.Fatalf("automation[%d] = %+v", index, event)
		}
	}
	control := drainEdits(t, bridge.takeControlEdit)
	if len(control) != maxPendingEditEvents {
		t.Fatalf("control events = %d, want %d", len(control), maxPendingEditEvents)
	}
	for index, event := range control {
		if event.kind != editBeginEdit || event.param != int32(index) {
			t.Fatalf("control[%d] = %+v", index, event)
		}
	}
}

func TestBridgeCloseClearsEditQueues(t *testing.T) {
	t.Parallel()
	bridge, _ := newEditTestBridge(t)
	host := newStateTestHosted(1)
	bridge.host = host
	callbacks := bridge.callbacks()
	callbacks.Automate(0, 0.5)
	callbacks.BeginEdit(0)
	callbacks.EndEdit(0)
	callbacks.UpdateDisplay()

	bridge.Close()

	if bridge.host != nil {
		t.Fatal("Close left the host attached")
	}
	if host.closes != 1 {
		t.Fatalf("host.Close called %d times, want 1", host.closes)
	}
	if pending, dropped := bridge.automationEdits.stats(); pending != 0 || dropped != 0 {
		t.Fatalf("automation stats after Close = %d/%d, want 0/0", pending, dropped)
	}
	if pending, dropped := bridge.controlEdits.stats(); pending != 0 || dropped != 0 {
		t.Fatalf("control stats after Close = %d/%d, want 0/0", pending, dropped)
	}
}

func TestBridgeSetStateClearsPendingEdits(t *testing.T) {
	t.Parallel()
	bridge, _ := newStateTestBridge(t, config{Plugin: "/opt/plugins/one.vst3"}, newStateTestHosted(1))
	callbacks := bridge.callbacks()
	callbacks.Automate(0, 0.5)
	callbacks.BeginEdit(0)

	state := vst3StateFor(t, bridge.cfg, []stateParam{{Index: 0, Value: 0.75}}, nil)
	if !bridge.SetState(state) {
		t.Fatal("SetState rejected a matching state")
	}
	if pending, dropped := bridge.automationEdits.stats(); pending != 0 || dropped != 0 {
		t.Fatalf("automation stats after SetState = %d/%d, want 0/0", pending, dropped)
	}
	if pending, dropped := bridge.controlEdits.stats(); pending != 0 || dropped != 0 {
		t.Fatalf("control stats after SetState = %d/%d, want 0/0", pending, dropped)
	}
}

func TestBridgeRejectedSetStateKeepsPendingEdits(t *testing.T) {
	t.Parallel()
	bridge, _ := newStateTestBridge(t, config{Plugin: "/opt/plugins/one.vst3"}, newStateTestHosted(1))
	callbacks := bridge.callbacks()
	callbacks.Automate(0, 0.5)
	callbacks.BeginEdit(0)

	state := vst3StateFor(t, config{Plugin: "/opt/plugins/two.vst3"},
		[]stateParam{{Index: 0, Value: 0.75}}, nil)
	if bridge.SetState(state) {
		t.Fatal("SetState accepted a state for a different plugin")
	}
	if pending, _ := bridge.automationEdits.stats(); pending != 1 {
		t.Fatalf("automation pending = %d, want 1", pending)
	}
	if pending, _ := bridge.controlEdits.stats(); pending != 1 {
		t.Fatalf("control pending = %d, want 1", pending)
	}
}

func TestBridgeFailedInnerChunkKeepsPendingEdits(t *testing.T) {
	t.Parallel()
	host := newStateTestHosted(1)
	host.chunkErr = errors.New("inner chunk rejected")
	bridge, logs := newStateTestBridge(t, config{Plugin: "/opt/plugins/one.vst3"}, host)
	callbacks := bridge.callbacks()
	callbacks.Automate(0, 0.5)
	callbacks.BeginEdit(0)
	callbacks.EndEdit(0)

	state := vst3StateFor(t, bridge.cfg, []stateParam{{Index: 0, Value: 0.75}}, []byte{1, 2, 3})
	if bridge.SetState(state) {
		t.Fatal("SetState succeeded although the inner chunk was rejected")
	}
	if pending, _ := bridge.automationEdits.stats(); pending != 1 {
		t.Fatalf("automation pending = %d, want 1", pending)
	}
	if pending, _ := bridge.controlEdits.stats(); pending != 2 {
		t.Fatalf("control pending = %d, want 2", pending)
	}
	if !strings.Contains(logs.String(), "cannot restore inner plugin state") {
		t.Fatalf("missing restore error in log: %s", logs.String())
	}
}

func TestBridgeAutomationUsesStableParameterIDs(t *testing.T) {
	t.Parallel()
	host := newStateTestHosted(3)
	bridge, _ := newStateTestBridge(t, config{}, host)
	callbacks := bridge.callbacks()
	callbacks.Automate(-1, 0.1)
	callbacks.Automate(2, 0.3)
	callbacks.Automate(0, 0.2)
	callbacks.Automate(9999, 0.4)

	// Indices outside the host parameter list are dropped; the rest are
	// translated to the stable ParamID the outer VST3 host knows (V3-12).
	want := []struct {
		param uint32
		value float32
	}{
		{102, 0.3}, {100, 0.2},
	}
	for index, expected := range want {
		param, value, ok := takeAutomateEvent(bridge)
		if !ok || param != expected.param || value != expected.value {
			t.Fatalf("automation[%d] = %d/%v/%v, want %d/%v", index, param, value, ok, expected.param, expected.value)
		}
	}
	if param, value, ok := takeAutomateEvent(bridge); ok || param != 0 || value != 0 {
		t.Fatalf("extra automation = %d/%v/%v, want zero/false", param, value, ok)
	}
}

func TestBridgeAutomationUsesIndexWithoutHost(t *testing.T) {
	t.Parallel()
	bridge, _ := newEditTestBridge(t)
	callbacks := bridge.callbacks()
	callbacks.Automate(0, 0.2)
	callbacks.Automate(9999, 0.3)

	for index, expected := range []uint32{0, 9999} {
		param, value, ok := takeAutomateEvent(bridge)
		if !ok || param != expected || value != float32(index+2)/10 {
			t.Fatalf("automation[%d] = %d/%v/%v, want %d", index, param, value, ok, expected)
		}
	}
}

func TestBridgeCallbackWiringMatchesHostedCallbacks(t *testing.T) {
	t.Parallel()
	bridge, _ := newEditTestBridge(t)
	var callbacks pluginhost.Callbacks = bridge.callbacks()
	if callbacks.Automate == nil || callbacks.BeginEdit == nil || callbacks.EndEdit == nil ||
		callbacks.UpdateDisplay == nil {
		t.Fatal("callback set is incomplete")
	}
}

func TestBridgeServiceIdleWithoutControllerIsSafe(t *testing.T) {
	t.Parallel()
	bridge, _ := newEditTestBridge(t)
	// No outer controller was created, so the C++ registry lookup is empty.
	bridge.ServiceIdle()
	bridge.closed.Store(true)
	// A stale service tick after Close must not touch the bridge.
	bridge.ServiceIdle()
}

func TestTakeEventCoresReadTheirOwnQueue(t *testing.T) {
	t.Parallel()
	bridge, _ := newEditTestBridge(t)
	bridge.queueAutomationEdit(7, 0.25)
	bridge.queueControlEdit(editBeginEdit, 7, 0.5)

	param, value, ok := takeAutomateEvent(bridge)
	if !ok || param != 7 || value != 0.25 {
		t.Fatalf("takeAutomateEvent = %d/%v/%v, want 7/0.25/true", param, value, ok)
	}
	if param, value, ok := takeAutomateEvent(bridge); ok || param != 0 || value != 0 {
		t.Fatalf("second takeAutomateEvent = %d/%v/%v, want zero/false", param, value, ok)
	}

	kind, param, value, ok := takeControlEvent(bridge)
	if !ok || kind != editBeginEdit || param != 7 || value != 0.5 {
		t.Fatalf("takeControlEvent = %d/%d/%v/%v, want %d/7/0.5/true", kind, param, value, ok, editBeginEdit)
	}
	if kind, param, value, ok := takeControlEvent(bridge); ok || kind != 0 || param != 0 || value != 0 {
		t.Fatalf("second takeControlEvent = %d/%d/%v/%v, want zero/false", kind, param, value, ok)
	}
}

func TestTakeEventCoreOrderIsFIFO(t *testing.T) {
	t.Parallel()
	bridge, _ := newEditTestBridge(t)
	for index := 0; index < 8; index++ {
		bridge.queueAutomationEdit(int32(index), float32(index)/8)
	}
	for index := 0; index < 8; index++ {
		param, value, ok := takeAutomateEvent(bridge)
		if !ok || param != uint32(index) || value != float32(index)/8 {
			t.Fatalf("takeAutomateEvent(%d) = %d/%v/%v", index, param, value, ok)
		}
	}
}
