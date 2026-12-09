package pluginhost

import (
	"math"
	"testing"

	"github.com/nyarla/plugwith/format/clap"
	vst3host "github.com/nyarla/plugwith/format/vst3"
	"github.com/nyarla/plugwith/lib/vst2"
)

func TestVST3ProcessContextFromTimeInfo(t *testing.T) {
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
