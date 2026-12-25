package jack

import (
	"sync"
	"testing"

	claphost "github.com/nyarla/plugwith/format/clap"
	vst3host "github.com/nyarla/plugwith/format/vst3"
	"github.com/nyarla/plugwith/lib/vst2"
	"github.com/nyarla/plugwith/runtime/pluginhost"
)

func TestJACKTransportTimeInfo(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		snapshot jackTransport
		previous *jackTransport
		check    func(*testing.T, vst2.TimeInfo)
	}{
		{
			name: "4/4 rolling",
			snapshot: jackTransport{
				State:        jackTransportRoll,
				Valid:        jackPositionBBT,
				Frame:        48000,
				FrameRate:    48000,
				Bar:          2,
				Beat:         3,
				Tick:         0,
				BeatsPerBar:  4,
				BeatType:     4,
				TicksPerBeat: 960,
				Tempo:        120,
			},
			check: func(t *testing.T, info vst2.TimeInfo) {
				if info.SamplePos != 48000 || info.SampleRate != 48000 {
					t.Errorf("sample position = %v/%v", info.SamplePos, info.SampleRate)
				}
				if info.PpqPos != 6 {
					t.Errorf("PpqPos = %v, want 6", info.PpqPos)
				}
				if info.BarStartPos != 4 {
					t.Errorf("BarStartPos = %v, want 4", info.BarStartPos)
				}
				if info.Tempo != 120 || info.TimeSigNumerator != 4 || info.TimeSigDenominator != 4 {
					t.Errorf("tempo/signature = %v %d/%d", info.Tempo, info.TimeSigNumerator, info.TimeSigDenominator)
				}
				for _, flag := range []vst2.TimeInfoFlag{
					vst2.PpqPosValid, vst2.BarsValid, vst2.TempoValid,
					vst2.TimeSigValid, vst2.TransportPlaying,
				} {
					if info.Flags&flag == 0 {
						t.Errorf("Flags = %#x, missing %#x", info.Flags, flag)
					}
				}
				if info.Flags&vst2.TransportChanged != 0 {
					t.Error("first snapshot reported TransportChanged")
				}
			},
		},
		{
			name: "6/8 fractional beat",
			snapshot: jackTransport{
				State:        jackTransportStop,
				Valid:        jackPositionBBT | jackTickDouble,
				Frame:        1000,
				FrameRate:    48000,
				Bar:          1,
				Beat:         2,
				Tick:         120,
				TickDouble:   120,
				BeatsPerBar:  6,
				BeatType:     8,
				TicksPerBeat: 480,
				Tempo:        90,
			},
			previous: &jackTransport{State: jackTransportRoll},
			check: func(t *testing.T, info vst2.TimeInfo) {
				// A denominator-8 beat is half a quarter note: beat 2 starts
				// at 0.5 and tick 120 of 480 adds another 0.125.
				if info.PpqPos != 0.625 {
					t.Errorf("PpqPos = %v, want 0.625", info.PpqPos)
				}
				if info.BarStartPos != 0 {
					t.Errorf("BarStartPos = %v, want 0", info.BarStartPos)
				}
				if info.TimeSigNumerator != 6 || info.TimeSigDenominator != 8 {
					t.Errorf("signature = %d/%d, want 6/8", info.TimeSigNumerator, info.TimeSigDenominator)
				}
				if info.Flags&vst2.TransportPlaying != 0 {
					t.Error("stopped transport reported TransportPlaying")
				}
				if info.Flags&vst2.TransportChanged == 0 {
					t.Error("state change did not report TransportChanged")
				}
			},
		},
		{
			name: "BBT without beat type",
			snapshot: jackTransport{
				State:        jackTransportRoll,
				Valid:        jackPositionBBT,
				Frame:        10,
				FrameRate:    48000,
				Bar:          1,
				Beat:         1,
				BeatsPerBar:  4,
				BeatType:     0,
				TicksPerBeat: 960,
				Tempo:        120,
			},
			check: func(t *testing.T, info vst2.TimeInfo) {
				if info.Flags&(vst2.PpqPosValid|vst2.BarsValid|vst2.TimeSigValid) != 0 {
					t.Errorf("zero beat type produced musical flags: %#x", info.Flags)
				}
				if info.Flags&vst2.TransportPlaying == 0 {
					t.Error("rolling transport did not report TransportPlaying")
				}
			},
		},
		{
			name: "no BBT fields",
			snapshot: jackTransport{
				State:     jackTransportRoll,
				Frame:     123,
				FrameRate: 44100,
			},
			check: func(t *testing.T, info vst2.TimeInfo) {
				if info.SamplePos != 123 || info.SampleRate != 44100 {
					t.Errorf("sample position = %v/%v", info.SamplePos, info.SampleRate)
				}
				if info.Flags&(vst2.PpqPosValid|vst2.TempoValid|vst2.TimeSigValid|vst2.BarsValid) != 0 {
					t.Errorf("invalid BBT fields leaked into Flags: %#x", info.Flags)
				}
				if info.Flags&vst2.TransportPlaying == 0 {
					t.Error("rolling transport did not report TransportPlaying")
				}
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			info := test.snapshot.timeInfo(test.previous)
			test.check(t, info)
		})
	}
}

func TestJACKTransportContexts(t *testing.T) {
	t.Parallel()
	info := jackTransport{
		State:        jackTransportRoll,
		Valid:        jackPositionBBT,
		Frame:        24000,
		FrameRate:    48000,
		Bar:          1,
		Beat:         2,
		BeatsPerBar:  4,
		BeatType:     4,
		TicksPerBeat: 960,
		Tempo:        120,
	}.timeInfo(nil)

	vst3Context := pluginhost.VST3ProcessContextFromTimeInfo(&info)
	if vst3Context.ProjectTimeSamples != 24000 || vst3Context.Tempo != 120 {
		t.Errorf("VST3 context = %+v", vst3Context)
	}
	if vst3Context.State&vst3host.ProcessPlaying == 0 {
		t.Errorf("VST3 context does not report playing: %#x", vst3Context.State)
	}

	clapContext := pluginhost.CLAPProcessContextFromTimeInfo(&info)
	if clapContext == nil {
		t.Fatal("CLAP context is nil")
	}
	if clapContext.Tempo != 120 || clapContext.Flags&claphost.TransportIsPlaying == 0 {
		t.Errorf("CLAP context = %+v", clapContext)
	}
	if clapContext.SongPosBeats != 1<<31 {
		t.Errorf("SongPosBeats = %d, want one quarter note in fixed point", clapContext.SongPosBeats)
	}
	if clapContext.SongPosSeconds != 1<<30 {
		t.Errorf("SongPosSeconds = %d, want half a second in fixed point", clapContext.SongPosSeconds)
	}
}

func TestJACKTransportTimeInfoFunc(t *testing.T) {
	t.Parallel()
	runtime := &vst2Runtime{}
	if got := runtime.timeInfoFunc(0); got != nil {
		t.Fatalf("timeInfoFunc without transport = %+v, want nil", got)
	}
	info := vst2.TimeInfo{SamplePos: 7}
	runtime.timeInfo.Store(&info)
	if got := runtime.timeInfoFunc(0); got == nil || got.SamplePos != 7 {
		t.Fatalf("timeInfoFunc = %+v, want SamplePos 7", got)
	}
}

func TestLatencyTailStrings(t *testing.T) {
	t.Parallel()
	zero := uint32(0)
	finite := uint32(321)
	infinite := ^uint32(0)
	tests := []struct {
		name string
		got  string
		want string
	}{
		{"latency unknown", latencyString(nil), "unknown"},
		{"latency zero", latencyString(&zero), "none"},
		{"latency finite", latencyString(&finite), "321 samples"},
		{"tail unknown", tailString(nil), "unknown"},
		{"tail zero", tailString(&zero), "none"},
		{"tail finite", tailString(&finite), "321 samples"},
		{"tail infinite", tailString(&infinite), "infinite"},
	}
	for _, test := range tests {
		if test.got != test.want {
			t.Errorf("%s = %q, want %q", test.name, test.got, test.want)
		}
	}
	lines := latencyTailLines(&finite, &infinite)
	if len(lines) != 2 || lines[0] != "Latency: 321 samples" || lines[1] != "Tail: infinite" {
		t.Errorf("latencyTailLines = %v", lines)
	}
}

func TestJACKTransportTimeInfoFuncConcurrent(t *testing.T) {
	t.Parallel()
	runtime := &vst2Runtime{}
	info := vst2.TimeInfo{SamplePos: 1}
	runtime.timeInfo.Store(&info)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 1000; i++ {
			next := vst2.TimeInfo{SamplePos: float64(i)}
			runtime.timeInfo.Store(&next)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 1000; i++ {
			_ = runtime.timeInfoFunc(0)
		}
	}()
	wg.Wait()
}

func TestLatencyToPublish(t *testing.T) {
	t.Parallel()
	zero := uint32(0)
	finite := uint32(64)
	infinite := ^uint32(0)
	tests := []struct {
		name    string
		latency *uint32
		want    uint32
		ok      bool
	}{
		{"nil", nil, 0, false},
		{"zero", &zero, 0, true},
		{"finite", &finite, 64, true},
		{"infinite", &infinite, 0, false},
	}
	for _, test := range tests {
		got, ok := latencyToPublish(test.latency)
		if got != test.want || ok != test.ok {
			t.Errorf("%s: latencyToPublish = %d/%v, want %d/%v", test.name, got, ok, test.want, test.ok)
		}
	}
}
