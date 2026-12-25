package pluginhost

import (
	"math"
	"testing"

	"github.com/nyarla/plugwith/format/clap"
	vst3host "github.com/nyarla/plugwith/format/vst3"
	"github.com/nyarla/plugwith/lib/vst2"
)

func TestVST3ProcessContextFromTimeInfo(t *testing.T) {
	t.Parallel()
	if got := vst3ProcessContextFromTimeInfo(nil); got != (vst3host.ProcessContext{}) {
		t.Errorf("nil time info = %+v, want zero context", got)
	}

	info := &vst2.TimeInfo{
		SamplePos:          48000,
		SampleRate:         48000,
		NanoSeconds:        123,
		PpqPos:             4,
		Tempo:              140,
		BarStartPos:        4,
		CycleStartPos:      0,
		CycleEndPos:        8,
		TimeSigNumerator:   3,
		TimeSigDenominator: 4,
		SMPTEOffset:        12,
		SMPTEFrameRate:     vst2.SMPTE25fps,
		SamplesToNextClock: 24,
		Flags: vst2.NanosValid | vst2.PpqPosValid | vst2.TempoValid |
			vst2.BarsValid | vst2.CyclePosValid | vst2.TimeSigValid |
			vst2.SMPTEValid | vst2.ClockValid | vst2.TransportPlaying |
			vst2.TransportCycleActive | vst2.TransportRecording,
	}
	got := vst3ProcessContextFromTimeInfo(info)
	want := vst3host.ProcessContext{
		State: vst3host.ProcessPlaying | vst3host.ProcessCycleActive |
			vst3host.ProcessRecording | vst3host.ProcessSystemTimeValid |
			vst3host.ProcessContTimeValid | vst3host.ProcessProjectTimeValid |
			vst3host.ProcessBarPositionValid | vst3host.ProcessCycleValid |
			vst3host.ProcessTempoValid | vst3host.ProcessTimeSigValid |
			vst3host.ProcessSMPTEValid | vst3host.ProcessClockValid,
		SampleRate:            48000,
		ProjectTimeSamples:    48000,
		SystemTime:            123,
		ContinuousTimeSamples: 48000,
		ProjectTimeMusic:      4,
		BarPositionMusic:      4,
		CycleStartMusic:       0,
		CycleEndMusic:         8,
		Tempo:                 140,
		TimeSigNumerator:      3,
		TimeSigDenominator:    4,
		SMPTEOffsetSubframes:  12,
		FrameRateFPS:          25,
		SamplesToNextClock:    24,
	}
	if got != want {
		t.Errorf("context = %+v\nwant      %+v", got, want)
	}

	// Invalid flags must not leak stale values into the context.
	zero := vst3ProcessContextFromTimeInfo(&vst2.TimeInfo{SampleRate: 48000})
	if zero.State != vst3host.ProcessContTimeValid {
		t.Errorf("zero state = %#x, want only ProcessContTimeValid", zero.State)
	}
	if zero.Tempo != 0 || zero.ProjectTimeMusic != 0 || zero.CycleEndMusic != 0 {
		t.Errorf("zero context carries invalid fields: %+v", zero)
	}
}

func TestCLAPContextFromTimeInfo(t *testing.T) {
	t.Parallel()
	if got := clapContextFromTimeInfo(nil); got != nil {
		t.Errorf("nil time info = %+v, want nil", got)
	}

	info := &vst2.TimeInfo{
		SamplePos:          24000,
		SampleRate:         48000,
		PpqPos:             2,
		Tempo:              120,
		BarStartPos:        0,
		CycleStartPos:      0,
		CycleEndPos:        4,
		TimeSigNumerator:   3,
		TimeSigDenominator: 4,
		Flags: vst2.PpqPosValid | vst2.TempoValid | vst2.BarsValid |
			vst2.CyclePosValid | vst2.TimeSigValid | vst2.TransportPlaying |
			vst2.TransportCycleActive,
	}
	got := clapContextFromTimeInfo(info)
	want := &clap.ProcessContext{
		Flags: clap.TransportHasTempo | clap.TransportHasBeatsTimeline |
			clap.TransportHasSecondsTimeline | clap.TransportHasTimeSignature |
			clap.TransportIsPlaying | clap.TransportIsLoopActive,
		SongPosBeats:       2 << 31,
		SongPosSeconds:     1 << 30,
		Tempo:              120,
		LoopStartBeats:     0,
		LoopEndBeats:       4 << 31,
		LoopStartSeconds:   0,
		LoopEndSeconds:     2 << 31,
		BarStart:           0,
		TimeSigNumerator:   3,
		TimeSigDenominator: 4,
	}
	if *got != *want {
		t.Errorf("context = %+v\nwant      %+v", *got, *want)
	}

	// Without a tempo or sample rate the timelines stay invalid.
	sparse := clapContextFromTimeInfo(&vst2.TimeInfo{Flags: vst2.PpqPosValid})
	if sparse.Flags&clap.TransportHasTempo != 0 {
		t.Error("sparse context reports a tempo")
	}
	if sparse.Flags&clap.TransportHasSecondsTimeline != 0 {
		t.Error("sparse context reports a seconds timeline")
	}
	if sparse.Flags&clap.TransportHasBeatsTimeline == 0 {
		t.Error("sparse context does not report the beats timeline")
	}
}

func TestFixedPointConversion(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		value float64
		want  int64
	}{
		{"zero", 0, 0},
		{"one beat", 1, 1 << 31},
		{"negative", -1, -(1 << 31)},
		{"fraction", 0.5, 1 << 30},
		{"NaN", math.NaN(), 0},
		{"positive infinity", math.Inf(1), 0},
		{"negative infinity", math.Inf(-1), 0},
		{"huge", math.MaxFloat64, math.MaxInt64},
		{"tiny", -math.MaxFloat64, math.MinInt64},
	}
	for _, test := range tests {
		if got := clapFixed(test.value); got != test.want {
			t.Errorf("%s: clapFixed(%v) = %d, want %d", test.name, test.value, got, test.want)
		}
	}
}

func TestTimeInfoFromVST3ProcessContext(t *testing.T) {
	t.Parallel()
	ctx := vst3host.ProcessContext{
		State: vst3host.ProcessPlaying | vst3host.ProcessCycleActive |
			vst3host.ProcessRecording | vst3host.ProcessSystemTimeValid |
			vst3host.ProcessProjectTimeValid | vst3host.ProcessBarPositionValid |
			vst3host.ProcessCycleValid | vst3host.ProcessTempoValid |
			vst3host.ProcessTimeSigValid | vst3host.ProcessSMPTEValid |
			vst3host.ProcessClockValid,
		SampleRate:           48000,
		ProjectTimeSamples:   24000,
		SystemTime:           1234,
		ProjectTimeMusic:     2,
		BarPositionMusic:     0,
		CycleStartMusic:      0,
		CycleEndMusic:        4,
		Tempo:                120,
		TimeSigNumerator:     3,
		TimeSigDenominator:   4,
		SMPTEOffsetSubframes: 12,
		FrameRateFPS:         25,
		SamplesToNextClock:   24,
	}
	info := TimeInfoFromVST3ProcessContext(ctx)
	if info.SamplePos != 24000 || info.SampleRate != 48000 {
		t.Errorf("sample position = %v/%v", info.SamplePos, info.SampleRate)
	}
	if info.PpqPos != 2 || info.BarStartPos != 0 || info.CycleEndPos != 4 {
		t.Errorf("musical positions = %v/%v/%v", info.PpqPos, info.BarStartPos, info.CycleEndPos)
	}
	if info.Tempo != 120 || info.TimeSigNumerator != 3 || info.TimeSigDenominator != 4 {
		t.Errorf("tempo/signature = %v %d/%d", info.Tempo, info.TimeSigNumerator, info.TimeSigDenominator)
	}
	if info.NanoSeconds != 1234 || info.SMPTEOffset != 12 ||
		info.SMPTEFrameRate != vst2.SMPTE25fps || info.SamplesToNextClock != 24 {
		t.Errorf("system/SMPTE/clock = %v/%d/%v/%d",
			info.NanoSeconds, info.SMPTEOffset, info.SMPTEFrameRate, info.SamplesToNextClock)
	}
	for _, flag := range []vst2.TimeInfoFlag{
		vst2.NanosValid, vst2.PpqPosValid, vst2.BarsValid, vst2.CyclePosValid,
		vst2.TempoValid, vst2.TimeSigValid, vst2.SMPTEValid, vst2.ClockValid,
		vst2.TransportPlaying, vst2.TransportCycleActive, vst2.TransportRecording,
	} {
		if info.Flags&flag == 0 {
			t.Errorf("Flags = %#x, missing %#x", info.Flags, flag)
		}
	}
}

func TestVST3ContextRoundTrip(t *testing.T) {
	t.Parallel()
	original := &vst2.TimeInfo{
		SamplePos:          100,
		SampleRate:         44100,
		PpqPos:             1.5,
		Tempo:              90,
		BarStartPos:        0,
		CycleStartPos:      0,
		CycleEndPos:        4,
		TimeSigNumerator:   6,
		TimeSigDenominator: 8,
		Flags: vst2.PpqPosValid | vst2.TempoValid | vst2.BarsValid |
			vst2.CyclePosValid | vst2.TimeSigValid | vst2.TransportPlaying,
	}
	roundTrip := TimeInfoFromVST3ProcessContext(VST3ProcessContextFromTimeInfo(original))
	if roundTrip.SamplePos != original.SamplePos || roundTrip.SampleRate != original.SampleRate {
		t.Errorf("sample position = %v/%v", roundTrip.SamplePos, roundTrip.SampleRate)
	}
	if roundTrip.PpqPos != original.PpqPos || roundTrip.Tempo != original.Tempo ||
		roundTrip.CycleEndPos != original.CycleEndPos {
		t.Errorf("round trip = %+v", roundTrip)
	}
	if roundTrip.Flags&vst2.TransportPlaying == 0 || roundTrip.Flags&vst2.TimeSigValid == 0 {
		t.Errorf("round-trip flags = %#x", roundTrip.Flags)
	}
}
