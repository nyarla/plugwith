package vst2

import (
	"testing"
	"unsafe"

	upstream "pipelined.dev/audio/vst2"
	"pipelined.dev/signal"
)

func TestReusedTypesAreAliases(t *testing.T) {
	t.Parallel()
	// These assignments only compile if the local names are aliases of the
	// upstream types rather than copies.
	var upstreamFloat upstream.FloatBuffer = NewFloatBuffer(1, 1)
	var localFloat FloatBuffer = upstreamFloat
	upstreamFloat = localFloat
	localFloat.Free()

	var upstreamDouble upstream.DoubleBuffer = NewDoubleBuffer(1, 1)
	var localDouble DoubleBuffer = upstreamDouble
	upstreamDouble = localDouble
	localDouble.Free()

	var timeInfo TimeInfo
	var upstreamTimeInfo upstream.TimeInfo = timeInfo
	timeInfo = upstreamTimeInfo

	var props ParameterProperties
	var upstreamProps upstream.ParameterProperties = props
	props = upstreamProps

	var pin PinProperties
	var upstreamPin upstream.PinProperties = pin
	pin = upstreamPin

	var editor EditorRectangle
	var upstreamEditor upstream.EditorRectangle = editor
	editor = upstreamEditor

	var arrangement SpeakerArrangement
	var upstreamArrangement upstream.SpeakerArrangement = arrangement
	arrangement = upstreamArrangement

	var host Host
	var callback HostCallbackFunc = host.Callback()
	_ = callback

	var event Event = &MIDIEvent{}
	var upstreamEvent upstream.Event = event
	event = upstreamEvent
}

func TestReusedConstants(t *testing.T) {
	t.Parallel()
	if EffectMagic != upstream.EffectMagic {
		t.Errorf("EffectMagic = %#x", EffectMagic)
	}
	if FileExtension != upstream.FileExtension {
		t.Errorf("FileExtension = %q", FileExtension)
	}
	if PluginHasEditor != upstream.PluginHasEditor ||
		PluginFloatProcessing != upstream.PluginFloatProcessing ||
		PluginProgramChunks != upstream.PluginProgramChunks ||
		PluginIsSynth != upstream.PluginIsSynth ||
		PluginNoSoundInStop != upstream.PluginNoSoundInStop ||
		PluginDoubleProcessing != upstream.PluginDoubleProcessing {
		t.Error("plugin flag aliases do not match upstream")
	}
	if PluginCategoryEffect != upstream.PluginCategoryEffect ||
		PluginCategorySynth != upstream.PluginCategorySynth ||
		PluginCategoryGenerator != upstream.PluginCategoryGenerator {
		t.Error("plugin category aliases do not match upstream")
	}
	if ProcessLevelRealtime != upstream.ProcessLevelRealtime ||
		ProcessLevelOffline != upstream.ProcessLevelOffline {
		t.Error("process level aliases do not match upstream")
	}
	if YesCanDo != upstream.YesCanDo || NoCanDo != upstream.NoCanDo || MaybeCanDo != upstream.MaybeCanDo {
		t.Error("can-do aliases do not match upstream")
	}
}

func TestReusedEventsAndBuffers(t *testing.T) {
	t.Parallel()
	midi := &MIDIEvent{Data: [3]byte{0x90, 60, 100}}
	events := Events(midi)
	defer events.Free()
	if got := events.NumEvents(); got != 1 {
		t.Fatalf("NumEvents = %d", got)
	}
	if _, ok := events.Event(0).(*MIDIEvent); !ok {
		t.Fatalf("Event(0) type = %T", events.Event(0))
	}

	sysex := SysExData([]byte{1, 2, 3})
	defer sysex.Free()
	if got := sysex.Bytes(); len(got) != 3 || got[0] != 1 || got[2] != 3 {
		t.Fatalf("SysExData bytes = %v", got)
	}

	host := Host{
		GetSampleRate: func() signal.Frequency { return 48000 },
	}
	callback := host.Callback()
	if got := callback(HostGetSampleRate, 0, 0, nil, 0); got != 48000 {
		t.Fatalf("host callback sample rate = %d", got)
	}
}

func TestScanPathsMatchesUpstream(t *testing.T) {
	t.Parallel()
	local := ScanPaths()
	want := upstream.ScanPaths()
	if len(local) != len(want) {
		t.Fatalf("len(ScanPaths) = %d, want %d", len(local), len(want))
	}
	for i := range want {
		if local[i] != want[i] {
			t.Errorf("ScanPaths[%d] = %q, want %q", i, local[i], want[i])
		}
	}
}

func TestReusedPointerTypes(t *testing.T) {
	t.Parallel()
	var p *Plugin
	_ = p
	var events *EventsPtr
	_ = events
	var info *TimeInfo
	_ = info
	var ptr unsafe.Pointer
	_ = ptr
}
