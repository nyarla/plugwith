package pluginhost

import (
	"math"

	"github.com/nyarla/plugwith/format/clap"
	vst3host "github.com/nyarla/plugwith/format/vst3"
	"github.com/nyarla/plugwith/lib/vst2"
)

const clapFixedPointFactor = 1 << 31

// VST3ProcessContextFromTimeInfo converts a VST2 time-info snapshot into the
// context VST3 plugins receive. JACK uses it to feed the same transport to a
// directly opened VST3 instance that Hosted.SetTimeInfo feeds to a wrapped
// instance.
func VST3ProcessContextFromTimeInfo(info *vst2.TimeInfo) vst3host.ProcessContext {
	return vst3ProcessContextFromTimeInfo(info)
}

// CLAPProcessContextFromTimeInfo converts a VST2 time-info snapshot into the
// transport CLAP plugins receive. A nil input returns nil so the caller can
// clear the context.
func CLAPProcessContextFromTimeInfo(info *vst2.TimeInfo) *clap.ProcessContext {
	return clapContextFromTimeInfo(info)
}

// vst3ProcessContextFromTimeInfo converts a VST2 time-info snapshot into the
// context VST3 plugins receive. VST2 has separate validity flags; the
// corresponding VST3 state flags are only set when the source field is valid.
// A nil input clears the context.
func vst3ProcessContextFromTimeInfo(info *vst2.TimeInfo) vst3host.ProcessContext {
	if info == nil {
		return vst3host.ProcessContext{}
	}
	ctx := vst3host.ProcessContext{
		SampleRate:            info.SampleRate,
		ProjectTimeSamples:    int64(info.SamplePos),
		ContinuousTimeSamples: int64(info.SamplePos),
	}
	if info.SampleRate > 0 {
		ctx.State |= vst3host.ProcessContTimeValid
	}
	if info.Flags&vst2.NanosValid != 0 {
		ctx.SystemTime = int64(info.NanoSeconds)
		ctx.State |= vst3host.ProcessSystemTimeValid
	}
	if info.Flags&vst2.PpqPosValid != 0 {
		ctx.ProjectTimeMusic = info.PpqPos
		ctx.State |= vst3host.ProcessProjectTimeValid
	}
	if info.Flags&vst2.TempoValid != 0 {
		ctx.Tempo = info.Tempo
		ctx.State |= vst3host.ProcessTempoValid
	}
	if info.Flags&vst2.BarsValid != 0 {
		ctx.BarPositionMusic = info.BarStartPos
		ctx.State |= vst3host.ProcessBarPositionValid
	}
	if info.Flags&vst2.CyclePosValid != 0 {
		ctx.CycleStartMusic = info.CycleStartPos
		ctx.CycleEndMusic = info.CycleEndPos
		ctx.State |= vst3host.ProcessCycleValid
	}
	if info.Flags&vst2.TimeSigValid != 0 {
		ctx.TimeSigNumerator = info.TimeSigNumerator
		ctx.TimeSigDenominator = info.TimeSigDenominator
		ctx.State |= vst3host.ProcessTimeSigValid
	}
	if info.Flags&vst2.SMPTEValid != 0 {
		ctx.SMPTEOffsetSubframes = info.SMPTEOffset
		ctx.FrameRateFPS = smpteFrameRate(info.SMPTEFrameRate)
		ctx.State |= vst3host.ProcessSMPTEValid
	}
	if info.Flags&vst2.ClockValid != 0 {
		ctx.SamplesToNextClock = info.SamplesToNextClock
		ctx.State |= vst3host.ProcessClockValid
	}
	if info.Flags&vst2.TransportPlaying != 0 {
		ctx.State |= vst3host.ProcessPlaying
	}
	if info.Flags&vst2.TransportCycleActive != 0 {
		ctx.State |= vst3host.ProcessCycleActive
	}
	if info.Flags&vst2.TransportRecording != 0 {
		ctx.State |= vst3host.ProcessRecording
	}
	return ctx
}

// clapContextFromTimeInfo converts a VST2 time-info snapshot into the transport
// CLAP plugins receive. Positions use the CLAP fixed-point factors. A nil
// input returns nil so the caller can clear the context.
func clapContextFromTimeInfo(info *vst2.TimeInfo) *clap.ProcessContext {
	if info == nil {
		return nil
	}
	ctx := &clap.ProcessContext{
		SongPosBeats:       clapFixed(info.PpqPos),
		SongPosSeconds:     clapSecondsFromSamples(info.SamplePos, info.SampleRate),
		LoopStartBeats:     clapFixed(info.CycleStartPos),
		LoopEndBeats:       clapFixed(info.CycleEndPos),
		LoopStartSeconds:   clapSecondsFromBeats(info.CycleStartPos, info.Tempo),
		LoopEndSeconds:     clapSecondsFromBeats(info.CycleEndPos, info.Tempo),
		BarStart:           clapFixed(info.BarStartPos),
		TimeSigNumerator:   clampUint16(info.TimeSigNumerator),
		TimeSigDenominator: clampUint16(info.TimeSigDenominator),
	}
	if info.Flags&vst2.TempoValid != 0 {
		ctx.Tempo = info.Tempo
		ctx.Flags |= clap.TransportHasTempo
	}
	if info.Flags&vst2.PpqPosValid != 0 || info.Flags&vst2.BarsValid != 0 ||
		info.Flags&vst2.CyclePosValid != 0 {
		ctx.Flags |= clap.TransportHasBeatsTimeline
	}
	if info.SampleRate > 0 {
		ctx.Flags |= clap.TransportHasSecondsTimeline
	}
	if info.Flags&vst2.TimeSigValid != 0 {
		ctx.Flags |= clap.TransportHasTimeSignature
	}
	if info.Flags&vst2.TransportPlaying != 0 {
		ctx.Flags |= clap.TransportIsPlaying
	}
	if info.Flags&vst2.TransportRecording != 0 {
		ctx.Flags |= clap.TransportIsRecording
	}
	if info.Flags&vst2.TransportCycleActive != 0 {
		ctx.Flags |= clap.TransportIsLoopActive
	}
	return ctx
}

// clapFixed converts a musical position to CLAP's 1<<31 fixed-point unit.
func clapFixed(value float64) int64 {
	return fixedPoint(value, 1)
}

// clapSecondsFromSamples converts a sample position to CLAP's fixed-point
// seconds. A missing or invalid sample rate yields zero.
func clapSecondsFromSamples(samples, sampleRate float64) int64 {
	if sampleRate <= 0 || math.IsNaN(sampleRate) || math.IsInf(sampleRate, 0) {
		return 0
	}
	return fixedPoint(samples/sampleRate, 1)
}

// clapSecondsFromBeats converts a quarter-note position to seconds using the
// supplied tempo. A missing tempo yields zero.
func clapSecondsFromBeats(beats, tempo float64) int64 {
	if tempo <= 0 || math.IsNaN(tempo) || math.IsInf(tempo, 0) {
		return 0
	}
	return fixedPoint(beats*60/tempo, 1)
}

func fixedPoint(value, scale float64) int64 {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return 0
	}
	value *= scale * clapFixedPointFactor
	if value > math.MaxInt64 {
		return math.MaxInt64
	}
	if value < math.MinInt64 {
		return math.MinInt64
	}
	return int64(value)
}

func clampUint16(value int32) uint16 {
	if value < 0 {
		return 0
	}
	if value > math.MaxUint16 {
		return math.MaxUint16
	}
	return uint16(value)
}

// smpteFrameRate maps the VST2 SMPTE enum to the frames per second value VST3
// reports. Drop-frame variants report their nominal rate; the frame-rate flag
// is not used by this host.
func smpteFrameRate(rate vst2.SMPTEFrameRate) int32 {
	switch rate {
	case vst2.SMPTE24fps:
		return 24
	case vst2.SMPTE25fps:
		return 25
	case vst2.SMPTE2997fps, vst2.SMPTE2997dfps:
		return 30
	case vst2.SMPTE30fps, vst2.SMPTE30dfps:
		return 30
	case vst2.SMPTEFilm16mm:
		return 24
	case vst2.SMPTEFilm35mm:
		return 24
	case vst2.SMPTE239fps:
		return 24
	case vst2.SMPTE249fps:
		return 25
	case vst2.SMPTE599fps:
		return 60
	case vst2.SMPTE60fps:
		return 60
	default:
		return 0
	}
}

// TimeInfoFromVST3ProcessContext converts the process context a VST3 host
// supplies to the VST2 time-info shape used by Hosted.SetTimeInfo. It is the
// inverse of VST3ProcessContextFromTimeInfo for the fields both formats
// represent.
func TimeInfoFromVST3ProcessContext(ctx vst3host.ProcessContext) *vst2.TimeInfo {
	info := &vst2.TimeInfo{
		SamplePos:  float64(ctx.ProjectTimeSamples),
		SampleRate: ctx.SampleRate,
	}
	if ctx.State&vst3host.ProcessSystemTimeValid != 0 {
		info.NanoSeconds = float64(ctx.SystemTime)
		info.Flags |= vst2.NanosValid
	}
	if ctx.State&vst3host.ProcessProjectTimeValid != 0 {
		info.PpqPos = ctx.ProjectTimeMusic
		info.Flags |= vst2.PpqPosValid
	}
	if ctx.State&vst3host.ProcessTempoValid != 0 {
		info.Tempo = ctx.Tempo
		info.Flags |= vst2.TempoValid
	}
	if ctx.State&vst3host.ProcessBarPositionValid != 0 {
		info.BarStartPos = ctx.BarPositionMusic
		info.Flags |= vst2.BarsValid
	}
	if ctx.State&vst3host.ProcessCycleValid != 0 {
		info.CycleStartPos = ctx.CycleStartMusic
		info.CycleEndPos = ctx.CycleEndMusic
		info.Flags |= vst2.CyclePosValid
	}
	if ctx.State&vst3host.ProcessTimeSigValid != 0 {
		info.TimeSigNumerator = ctx.TimeSigNumerator
		info.TimeSigDenominator = ctx.TimeSigDenominator
		info.Flags |= vst2.TimeSigValid
	}
	if ctx.State&vst3host.ProcessSMPTEValid != 0 {
		info.SMPTEOffset = ctx.SMPTEOffsetSubframes
		info.SMPTEFrameRate = vst2SMPTEFrameRate(ctx.FrameRateFPS)
		info.Flags |= vst2.SMPTEValid
	}
	if ctx.State&vst3host.ProcessClockValid != 0 {
		info.SamplesToNextClock = ctx.SamplesToNextClock
		info.Flags |= vst2.ClockValid
	}
	if ctx.State&vst3host.ProcessPlaying != 0 {
		info.Flags |= vst2.TransportPlaying
	}
	if ctx.State&vst3host.ProcessCycleActive != 0 {
		info.Flags |= vst2.TransportCycleActive
	}
	if ctx.State&vst3host.ProcessRecording != 0 {
		info.Flags |= vst2.TransportRecording
	}
	return info
}

func vst2SMPTEFrameRate(fps int32) vst2.SMPTEFrameRate {
	switch fps {
	case 24:
		return vst2.SMPTE24fps
	case 25:
		return vst2.SMPTE25fps
	case 30:
		return vst2.SMPTE30fps
	case 60:
		return vst2.SMPTE60fps
	default:
		return vst2.SMPTE30fps
	}
}
