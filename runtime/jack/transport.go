package jack

import (
	"math"
	"strconv"

	"github.com/nyarla/plugwith/lib/vst2"
	"github.com/nyarla/plugwith/runtime/pluginhost"
	jacklib "github.com/xthexder/go-jack"
)

// JACK transport position validity bits from jack/types.h.
const (
	jackPositionBBT   = 0x10
	jackTickDouble    = 0x200
	jackTransportStop = 0
	jackTransportRoll = 1
)

// jackTransport is the snapshot returned by jack_transport_query. It keeps the
// fields in the JACK units so the conversion to each plugin format stays
// explicit and testable without a running JACK server.
type jackTransport struct {
	State        int
	Valid        uint32
	Frame        uint32
	FrameRate    uint32
	Bar          int32
	Beat         int32
	Tick         int32
	BarStart     float64
	BeatsPerBar  float32
	BeatType     float32
	TicksPerBeat float64
	Tempo        float64
	TickDouble   float64
	FrameTime    float64
}

// timeInfo converts a JACK transport snapshot to the VST2 time-info shape.
// The same snapshot is converted to VST3 and CLAP contexts by
// pluginhost.VST3ProcessContextFromTimeInfo and
// pluginhost.CLAPProcessContextFromTimeInfo.
func (t jackTransport) timeInfo(previous *jackTransport) vst2.TimeInfo {
	info := vst2.TimeInfo{
		SamplePos:  float64(t.Frame),
		SampleRate: float64(t.FrameRate),
	}
	if t.Valid&jackPositionBBT != 0 && t.BeatType > 0 && t.TicksPerBeat > 0 {
		// JACK reports bar and beat one-based and ticks relative to the
		// current beat. VST2 expresses musical positions in quarter notes.
		// JackBBTFrameOffset and bar_start_tick are not used; the position is
		// derived from the BBT fields at the current cycle start.
		quarterPerBeat := 4 / float64(t.BeatType)
		barStart := float64(t.Bar-1) * float64(t.BeatsPerBar) * quarterPerBeat
		tick := float64(t.Tick)
		if t.Valid&jackTickDouble != 0 {
			tick = t.TickDouble
		}
		info.PpqPos = barStart + float64(t.Beat-1)*quarterPerBeat + tick/t.TicksPerBeat*quarterPerBeat
		info.BarStartPos = barStart
		info.Flags |= vst2.PpqPosValid | vst2.BarsValid
		if t.Tempo > 0 {
			info.Tempo = t.Tempo
			info.Flags |= vst2.TempoValid
		}
		if t.BeatsPerBar > 0 {
			info.TimeSigNumerator = int32(math.Round(float64(t.BeatsPerBar)))
			info.TimeSigDenominator = int32(math.Round(float64(t.BeatType)))
			info.Flags |= vst2.TimeSigValid
		}
	}
	if t.State == jackTransportRoll {
		info.Flags |= vst2.TransportPlaying
	}
	if previous != nil && previous.State != t.State {
		info.Flags |= vst2.TransportChanged
	}
	return info
}

// updateTransport queries JACK and stores the converted time info for the VST2
// host callback. It returns the snapshot so the VST3 and CLAP runtimes can
// convert the same query result.
func (r *vst2Runtime) updateTransport() {
	snapshot, ok := queryJACKTransport(r.client)
	if !ok {
		return
	}
	previous := r.transport
	r.transport = snapshot
	info := snapshot.timeInfo(&previous)
	r.timeInfo.Store(&info)
}

// timeInfoFunc answers audioMasterGetTime from the audio thread. The plugin
// must not retain the returned pointer beyond the callback.
func (r *vst2Runtime) timeInfoFunc(vst2.TimeInfoFlag) *vst2.TimeInfo {
	return r.timeInfo.Load()
}

// updateTransport converts the current JACK transport for a directly opened
// VST3 instance. It uses the same conversion that Hosted.SetTimeInfo applies
// inside a wrapper.
func (r *vst3Runtime) updateTransport() {
	snapshot, ok := queryJACKTransport(r.client)
	if !ok {
		return
	}
	previous := r.transport
	r.transport = snapshot
	r.hasTransport = true
	info := snapshot.timeInfo(&previous)
	r.inst.SetProcessContext(pluginhost.VST3ProcessContextFromTimeInfo(&info))
}

// updateTransport converts the current JACK transport for a directly opened
// CLAP instance.
func (r *clapRuntime) updateTransport() {
	snapshot, ok := queryJACKTransport(r.client)
	if !ok {
		return
	}
	previous := r.transport
	r.transport = snapshot
	r.hasTransport = true
	info := snapshot.timeInfo(&previous)
	r.inst.SetProcessContext(pluginhost.CLAPProcessContextFromTimeInfo(&info))
}

// applyLatency reports the plugin latency on its JACK output ports. JACK has
// no separate latency for an input port, and an unknown latency (nil) or an
// infinite value is not a finite delay, so only a finite latency is
// published. Zero is a valid latency and resets a previously published value.
func applyLatency(ports []*jacklib.Port, latency *uint32) {
	value, ok := latencyToPublish(latency)
	if !ok {
		return
	}
	for _, port := range ports {
		setJACKPortLatency(port, value)
	}
}

// latencyToPublish converts the plugin latency to the value JACK can
// represent. nil means the format does not expose latency and UINT32_MAX is an
// infinite or unknown value; neither can be published. Zero is a real latency
// and resets a value set by an earlier request.
func latencyToPublish(latency *uint32) (uint32, bool) {
	if latency == nil || *latency == ^uint32(0) {
		return 0, false
	}
	return *latency, true
}

func latencyString(samples *uint32) string {
	if samples == nil {
		return "unknown"
	}
	if *samples == 0 {
		return "none"
	}
	return strconv.FormatUint(uint64(*samples), 10) + " samples"
}

func tailString(samples *uint32) string {
	if samples == nil {
		return "unknown"
	}
	if *samples == ^uint32(0) {
		return "infinite"
	}
	if *samples == 0 {
		return "none"
	}
	return strconv.FormatUint(uint64(*samples), 10) + " samples"
}

// latencyTailLines returns the startup lines shared by all JACK runtimes.
func latencyTailLines(latency, tail *uint32) []string {
	return []string{
		"Latency: " + latencyString(latency),
		"Tail: " + tailString(tail),
	}
}
