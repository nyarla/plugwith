package pwnetpluginhost

import (
	"bytes"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nyarla/plugwith/internal/clapfixture"
	"github.com/nyarla/plugwith/internal/vst2fixture"
	"github.com/nyarla/plugwith/internal/vst3fixture"
	"github.com/nyarla/plugwith/network/audio"
	netpluginhost "github.com/nyarla/plugwith/network/pluginhost"
	"github.com/nyarla/plugwith/runtime/pluginhost"
)

func testKnownParamValue(value float32) *paramKnownValue {
	known := &paramKnownValue{}
	known.bits.Store(math.Float32bits(value))
	known.known.Store(true)
	return known
}

func TestParamChangeQueueCoalescesAndDropsOldest(t *testing.T) {
	queue := newParamChangeQueue(3)
	queue.enqueue(paramChange{parameterID: "id:1", value: 0.1, index: 0})
	queue.enqueue(paramChange{parameterID: "id:2", value: 0.2, index: 1})
	queue.enqueue(paramChange{parameterID: "id:1", value: 0.3, index: 0})
	// Same ID is coalesced to the latest value instead of taking a new slot.
	if got := queue.stats(); got.Coalesced != 1 || got.Queued != 2 || got.Dropped != 0 {
		t.Fatalf("stats after coalesce = %+v", got)
	}
	queue.enqueue(paramChange{parameterID: "id:3", value: 0.4, index: 2})
	queue.enqueue(paramChange{parameterID: "id:4", value: 0.5, index: 3})
	if got := queue.stats(); got.Dropped != 1 {
		t.Fatalf("stats after overflow = %+v, want 1 dropped", got)
	}
	want := []paramChange{
		{parameterID: "id:2", value: 0.2, index: 1},
		{parameterID: "id:3", value: 0.4, index: 2},
		{parameterID: "id:4", value: 0.5, index: 3},
	}
	for _, expected := range want {
		got, ok := queue.pop()
		if !ok || got != expected {
			t.Fatalf("pop = %+v/%v, want %+v/true", got, ok, expected)
		}
	}
	if _, ok := queue.pop(); ok {
		t.Fatal("queue still had entries after draining")
	}

	queue.enqueue(paramChange{parameterID: "id:5", value: 0.6, index: 4})
	if discarded := queue.disable(); discarded != 1 {
		t.Fatalf("disable discarded %d entries, want 1", discarded)
	}
	queue.enqueue(paramChange{parameterID: "id:6", value: 0.7, index: 5})
	if got := queue.stats(); got.Dropped != 3 {
		t.Fatalf("stats after disable = %+v, want 3 dropped", got)
	}
}

func TestPluginInstanceProcessOutputParamChangesValidationAndSuppression(t *testing.T) {
	cases := []struct {
		name       string
		format     string
		ids        []string
		infoIDs    []uint32
		changeIDs  []uint32
		mismatchID bool
	}{
		{
			name:      "clap",
			format:    netpluginhost.PluginFormatCLAP,
			ids:       []string{"id:1", "id:2"},
			infoIDs:   []uint32{1, 2},
			changeIDs: []uint32{1, 2},
		},
		{
			name:      "vst3",
			format:    netpluginhost.PluginFormatVST3,
			ids:       []string{"id:0", "id:5"},
			infoIDs:   []uint32{0, 5},
			changeIDs: []uint32{0, 5},
		},
		{
			name:      "vst2",
			format:    netpluginhost.PluginFormatVST2,
			ids:       []string{"index:0", "index:1"},
			infoIDs:   []uint32{0, 0},
			changeIDs: []uint32{0, 0},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			snapshot := &paramSnapshot{
				infos: []pluginhost.ParamInfo{{ID: tc.infoIDs[0]}, {ID: tc.infoIDs[1]}},
				ids:   append([]string(nil), tc.ids...),
				last:  []*paramKnownValue{testKnownParamValue(0.5), testKnownParamValue(0.25)},
			}
			instance := &PluginInstance{
				format:  tc.format,
				changes: newParamChangeQueue(8),
			}
			nan := float32(math.NaN())
			inf := float32(math.Inf(1))
			changes := []pluginhost.ParamChange{
				{Index: 0, ID: tc.changeIDs[0], Value: 0.5}, // same as last known
				{Index: 0, ID: tc.changeIDs[0], Value: 0.75},
				{Index: 0, ID: tc.changeIDs[0], Value: 0.75}, // same as just-recorded change
				{Index: 1, ID: tc.changeIDs[1], Value: 0.5},
				{Index: -1, ID: tc.changeIDs[0], Value: 0.1},
				{Index: 2, ID: tc.changeIDs[0], Value: 0.1},
				{Index: 0, ID: tc.changeIDs[0], Value: nan},
				{Index: 0, ID: tc.changeIDs[0], Value: inf},
				{Index: 0, ID: tc.changeIDs[0], Value: -0.1},
				{Index: 0, ID: tc.changeIDs[0], Value: 1.1},
			}
			invalid := 6
			if tc.format != netpluginhost.PluginFormatVST2 {
				changes = append(changes, pluginhost.ParamChange{Index: 0, ID: tc.changeIDs[0] + 99, Value: 0.1})
				invalid++
			}
			instance.processOutputParamChanges(snapshot, changes)
			stats := instance.ParamChangeStats()
			if stats.Sent != 0 || stats.SendFailed != 0 {
				t.Fatalf("unexpected send stats = %+v", stats)
			}
			if stats.Suppressed != 2 {
				t.Fatalf("suppressed = %d, want 2", stats.Suppressed)
			}
			if stats.Invalid != uint64(invalid) {
				t.Fatalf("invalid = %d, want %d", stats.Invalid, invalid)
			}
			got, ok := instance.changes.pop()
			if !ok || got.parameterID != tc.ids[0] || got.index != 0 || got.value != 0.75 {
				t.Fatalf("first queued change = %+v/%v, want %s=0.75", got, ok, tc.ids[0])
			}
			got, ok = instance.changes.pop()
			if !ok || got.parameterID != tc.ids[1] || got.index != 1 || got.value != 0.5 {
				t.Fatalf("second queued change = %+v/%v, want %s=0.5", got, ok, tc.ids[1])
			}
			if _, ok := instance.changes.pop(); ok {
				t.Fatal("unexpected extra queued change")
			}
		})
	}
}

func TestPluginInstanceSetParamUpdatesLastKnownForSuppression(t *testing.T) {
	requireNativeFormatFixtures(t)
	path, err := clapfixture.BuildVariant("gain")
	if err != nil {
		t.Fatalf("build CLAP fixture: %v", err)
	}
	instance, err := NewPluginInstance(pluginTestConfig(t, path))
	if err != nil {
		t.Fatalf("NewPluginInstance: %v", err)
	}
	defer func() {
		if err := instance.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()
	set, perr := instance.SetParam(nil, "id:1", 0.25)
	if perr != nil {
		t.Fatalf("SetParam: %v", perr)
	}
	snapshot := instance.paramState.Load()
	if snapshot == nil {
		t.Fatal("parameter snapshot is nil")
	}
	instance.processOutputParamChanges(snapshot, []pluginhost.ParamChange{{
		Index: 0,
		ID:    snapshot.infos[0].ID,
		Value: float32(set.Value),
	}})
	if stats := instance.ParamChangeStats(); stats.Suppressed != 1 || stats.Queued != 0 {
		t.Fatalf("stats after same-value plugin change = %+v", stats)
	}
	instance.processOutputParamChanges(snapshot, []pluginhost.ParamChange{{
		Index: 0,
		ID:    snapshot.infos[0].ID,
		Value: 0.5,
	}})
	if stats := instance.ParamChangeStats(); stats.Suppressed != 1 || stats.Queued != 1 {
		t.Fatalf("stats after changed plugin value = %+v", stats)
	}
	change, ok := instance.changes.pop()
	if !ok || change.parameterID != "id:1" || change.value != 0.5 || change.index != 0 {
		t.Fatalf("queued change = %+v/%v", change, ok)
	}
}

func TestPluginInstanceOutputParameterChangeAllFormats(t *testing.T) {
	requireNativeFormatFixtures(t)
	paths := map[string]string{}
	clapPath, err := clapfixture.BuildVariant("gain-param-step")
	if err != nil {
		t.Fatalf("build CLAP param-step fixture: %v", err)
	}
	paths[netpluginhost.PluginFormatCLAP] = clapPath
	vst2Path, err := vst2fixture.BuildVariant("plugin-param-step")
	if err != nil {
		t.Fatalf("build VST2 param-step fixture: %v", err)
	}
	paths[netpluginhost.PluginFormatVST2] = vst2Path
	vst3Path, err := vst3fixture.BuildVariant("gain-param-step")
	if err != nil {
		t.Fatalf("build VST3 param-step fixture: %v", err)
	}
	paths[netpluginhost.PluginFormatVST3] = vst3Path
	cases := []struct {
		name    string
		format  string
		wantID  string
		wantIdx int
		wantSeq []float64
	}{
		{name: "clap", format: netpluginhost.PluginFormatCLAP, wantID: "id:2", wantIdx: 1, wantSeq: []float64{0.5, 1}},
		{name: "vst3", format: netpluginhost.PluginFormatVST3, wantID: "id:0", wantIdx: 0, wantSeq: []float64{0.75, 0.25}},
		{name: "vst2", format: netpluginhost.PluginFormatVST2, wantID: "index:1", wantIdx: 1, wantSeq: []float64{0, 1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := pluginTestConfig(t, paths[tc.format])
			cfg.PluginFormat = tc.format
			instance, err := NewPluginInstance(cfg)
			if err != nil {
				t.Fatalf("NewPluginInstance: %v", err)
			}
			defer func() {
				if err := instance.Close(); err != nil {
					t.Errorf("Close: %v", err)
				}
			}()
			frames := int(cfg.Audio.FramesPerPacket)
			inputs := [][]float32{make([]float32, frames), make([]float32, frames)}
			outputs := [][]float32{make([]float32, frames), make([]float32, frames)}
			for call, want := range tc.wantSeq {
				if err := instance.ProcessFloat(frames, inputs, outputs); err != nil {
					t.Fatalf("ProcessFloat %d: %v", call, err)
				}
				change, ok := instance.changes.pop()
				if !ok || change.parameterID != tc.wantID || change.index != tc.wantIdx || math.Abs(change.value-want) > 1e-6 {
					t.Fatalf("process %d change = %+v/%v, want %s index %d value %v",
						call, change, ok, tc.wantID, tc.wantIdx, want)
				}
			}
		})
	}
}

func TestPluginHostLocalIPCDeliversParamChangeEvent(t *testing.T) {
	requireNativeFixture(t)
	requireNativeFormatFixtures(t)
	path, err := clapfixture.BuildVariant("gain-param-step")
	if err != nil {
		t.Fatalf("build CLAP param-step fixture: %v", err)
	}
	cfg := pluginTestConfig(t, path)
	cfg.PluginFormat = netpluginhost.PluginFormatCLAP
	session, _ := startPluginHostTestSession(t, cfg)
	session.expectSuccess(netpluginhost.TypeInstanceCreate, &netpluginhost.InstanceCreate{
		Plugin: &netpluginhost.PluginSelection{
			Format: netpluginhost.PluginFormatCLAP,
			Path:   path,
		},
		SampleRate:      48000,
		FramesPerPacket: 128,
	})
	const streamID uint64 = 31
	openMsg := session.expectSuccess(netpluginhost.TypeStreamOpen, &netpluginhost.StreamOpen{
		StreamID:        streamID,
		Media:           netpluginhost.MediaAudio,
		Channels:        2,
		SampleRate:      48000,
		FramesPerPacket: 128,
	})
	opened, ok := openMsg.Result.(*netpluginhost.StreamOpenResult)
	if !ok || opened == nil || opened.UDPEndpoint == nil {
		t.Fatalf("stream.open result = %#v", openMsg.Result)
	}
	session.expectSuccess(netpluginhost.TypeStreamStart, &netpluginhost.StreamStart{StreamID: streamID})

	peer := newTestUDPPeer(t)
	pluginHostAddr := pluginHostUDPAddr(t, opened.UDPEndpoint)
	codec := audio.DefaultCodec()
	for packetIndex, want := range []float64{0.5, 1.0} {
		packet, err := codec.EncodeAudio(audio.AudioPacket{
			StreamID:  streamID,
			Sequence:  uint32(packetIndex),
			SamplePos: uint64(packetIndex * 128),
			Frames:    128,
			Samples:   make([]float32, 2*128),
		})
		if err != nil {
			t.Fatalf("EncodeAudio %d: %v", packetIndex, err)
		}
		if _, err := peer.WriteToUDP(packet, pluginHostAddr); err != nil {
			t.Fatalf("write audio packet %d: %v", packetIndex, err)
		}
		msg := session.readMessage()
		if msg.Type != netpluginhost.TypeEventParamChanged || msg.ReplyTo != "" || msg.ID == "" ||
			!strings.HasPrefix(msg.ID, "evt-") {
			t.Fatalf("event message %d = %#v", packetIndex, msg)
		}
		event, ok := msg.Payload.(*netpluginhost.EventParamChanged)
		if !ok || event == nil || event.ParameterID != "id:2" ||
			math.Abs(event.Value-want) > 1e-6 || event.Index == nil || *event.Index != 1 {
			t.Fatalf("event payload %d = %#v, want id:2 value %v index 1", packetIndex, msg.Payload, want)
		}
	}
	session.expectSuccess(netpluginhost.TypeStreamClose, &netpluginhost.StreamClose{StreamID: streamID})
	session.expectSuccess(netpluginhost.TypeInstanceDestroy, &netpluginhost.InstanceDestroy{})
	session.expectSuccess(netpluginhost.TypeShutdown, &netpluginhost.Shutdown{})
	if err := session.waitExit(); err != nil {
		t.Fatalf("Run after shutdown: %v", err)
	}
}

type failingTestWriter struct{}

func (failingTestWriter) Write([]byte) (int, error) {
	return 0, errors.New("injected write failure")
}

func TestParamChangeDispatcherWritesAndHandlesSendFailure(t *testing.T) {
	t.Run("writes event", func(t *testing.T) {
		var out bytes.Buffer
		queue := newParamChangeQueue(4)
		instance := &PluginInstance{changes: queue}
		state := &runtimeState{
			writer:        netpluginhost.NewFrameWriter(&out, netpluginhost.DefaultMaxFrameBytes),
			eventIDPrefix: "evt-",
		}
		state.startParamChangeDispatcher(instance)
		defer state.stopParamChangeDispatcher()
		queue.enqueue(paramChange{parameterID: "id:2", value: 0.5, index: 1})
		deadline := time.Now().Add(2 * time.Second)
		for queue.stats().Sent == 0 && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		if stats := queue.stats(); stats.Sent != 1 {
			t.Fatalf("stats = %+v, want 1 sent", stats)
		}
		state.stopParamChangeDispatcher()
		msgs := readAllMessages(t, out.Bytes())
		if len(msgs) != 1 {
			t.Fatalf("messages = %#v, want 1 event", msgs)
		}
		msg := msgs[0]
		if msg.Type != netpluginhost.TypeEventParamChanged || msg.ID != "evt-1" || msg.ReplyTo != "" ||
			msg.OK != nil {
			t.Fatalf("event message = %#v", msg)
		}
		event, ok := msg.Payload.(*netpluginhost.EventParamChanged)
		if !ok || event == nil || event.ParameterID != "id:2" || event.Value != 0.5 ||
			event.Index == nil || *event.Index != 1 {
			t.Fatalf("event payload = %#v", msg.Payload)
		}
	})

	t.Run("send failure disables queue without blocking audio", func(t *testing.T) {
		queue := newParamChangeQueue(4)
		instance := &PluginInstance{changes: queue}
		state := &runtimeState{
			writer:        netpluginhost.NewFrameWriter(failingTestWriter{}, netpluginhost.DefaultMaxFrameBytes),
			eventIDPrefix: "evt-",
		}
		state.startParamChangeDispatcher(instance)
		queue.enqueue(paramChange{parameterID: "id:1", value: 0.25, index: 0})
		select {
		case <-state.paramDone:
		case <-time.After(2 * time.Second):
			t.Fatal("dispatcher did not stop after send failure")
		}
		if stats := queue.stats(); stats.SendFailed != 1 || stats.Sent != 0 {
			t.Fatalf("stats after send failure = %+v", stats)
		}
		queue.enqueue(paramChange{parameterID: "id:1", value: 0.5, index: 0})
		if stats := queue.stats(); stats.Dropped != 1 {
			t.Fatalf("stats after enqueue on disabled queue = %+v, want 1 dropped", stats)
		}
		state.stopParamChangeDispatcher()
	})
}

func TestPluginHostLocalIPCDoesNotEmitParamSetEvent(t *testing.T) {
	requireNativeFixture(t)
	path, err := clapfixture.BuildVariant("gain")
	if err != nil {
		t.Fatalf("build CLAP gain fixture: %v", err)
	}
	cfg := pluginTestConfig(t, path)
	session, _ := startPluginHostTestSession(t, cfg)
	session.expectSuccess(netpluginhost.TypeInstanceCreate, &netpluginhost.InstanceCreate{
		Plugin: &netpluginhost.PluginSelection{
			Format: netpluginhost.PluginFormatCLAP,
			Path:   path,
		},
	})
	session.expectSuccess(netpluginhost.TypeParamSet, &netpluginhost.ParamSet{
		ParameterID: "id:1", Value: 0.25,
	})
	session.expectSuccess(netpluginhost.TypeParamGet, &netpluginhost.ParamGet{ParameterID: "id:1"})
	session.expectSuccess(netpluginhost.TypeInstanceDestroy, &netpluginhost.InstanceDestroy{})
	session.expectSuccess(netpluginhost.TypeShutdown, &netpluginhost.Shutdown{})
	if err := session.waitExit(); err != nil {
		t.Fatalf("Run after shutdown: %v", err)
	}
	// The session helper would fail if any extra event frame appeared before
	// the expected responses; param.set itself must not emit param_changed.
}
