package pluginhost

import (
	"bytes"
	"math"
	"testing"

	"github.com/nyarla/plugwith/internal/clapfixture"
	"github.com/nyarla/plugwith/internal/vst2fixture"
	"github.com/nyarla/plugwith/internal/vst3fixture"
)

// pwn105Fixtures opens the named PWN-105 fixture variants through the same
// Hosted abstraction the wrapper and plugin-host processes use.
func pwn105Open(t *testing.T, format, variant string, opts OpenOptions) Hosted {
	t.Helper()
	if opts.SampleRate == 0 {
		opts.SampleRate = 48000
	}
	if opts.BlockSize == 0 {
		opts.BlockSize = 64
	}
	switch format {
	case "clap":
		requireNativeFixture(t, "C")
		path, err := clapfixture.BuildVariant(variant)
		if err != nil {
			t.Fatalf("build CLAP fixture %q: %v", variant, err)
		}
		host, err := openCLAPHosted(path, "", opts)
		if err != nil {
			t.Fatalf("open CLAP fixture %q: %v", variant, err)
		}
		t.Cleanup(func() { _ = host.Close() })
		return host
	case "vst3":
		requireNativeFixture(t, "C++")
		path, err := vst3fixture.BuildVariant(variant)
		if err != nil {
			t.Fatalf("build VST3 fixture %q: %v", variant, err)
		}
		host, err := openVST3Hosted(path, "", opts)
		if err != nil {
			t.Fatalf("open VST3 fixture %q: %v", variant, err)
		}
		t.Cleanup(func() { _ = host.Close() })
		return host
	case "vst2":
		requireNativeFixture(t, "C")
		path, err := vst2fixture.BuildVariant(variant)
		if err != nil {
			t.Fatalf("build VST2 fixture %q: %v", variant, err)
		}
		host, err := openVST2Hosted(path, opts)
		if err != nil {
			t.Fatalf("open VST2 fixture %q: %v", variant, err)
		}
		t.Cleanup(func() { _ = host.Close() })
		return host
	default:
		t.Fatalf("unknown format %q", format)
		return nil
	}
}

func pwn105Prepare(t *testing.T, host Hosted) {
	t.Helper()
	host.SetSampleRate(48000)
	host.SetBlockSize(64)
	if err := host.Resume(); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	t.Cleanup(host.Suspend)
}

func pwn105Channels(count, frames int, base float32) [][]float32 {
	channels := make([][]float32, count)
	for channel := range channels {
		channels[channel] = make([]float32, frames)
		for frame := range channels[channel] {
			channels[channel][frame] = base + float32(channel)*0.5 + float32(frame)*0.01
		}
	}
	return channels
}

func TestPWN105AsymmetricChannelFixtures(t *testing.T) {
	cases := []struct {
		name      string
		inSuffix  string
		in, out   int
		clapGain  float32
		otherGain float32
	}{
		{name: "1in-2out", inSuffix: "1in-2out", in: 1, out: 2, clapGain: 1.0, otherGain: 0.5},
		{name: "2in-1out", inSuffix: "2in-1out", in: 2, out: 1, clapGain: 1.0, otherGain: 0.5},
		{name: "0in-2out", inSuffix: "0in-2out", in: 0, out: 2, clapGain: 1.0, otherGain: 0.5},
		{name: "2in-0out", inSuffix: "2in-0out", in: 2, out: 0, clapGain: 1.0, otherGain: 0.5},
	}
	formats := []struct {
		format string
		prefix string
		isCLAP bool
	}{
		{format: "clap", prefix: "gain-asym-", isCLAP: true},
		{format: "vst3", prefix: "gain-asym-"},
		{format: "vst2", prefix: "plugin-asym-"},
	}
	for _, format := range formats {
		for _, tc := range cases {
			t.Run(format.format+"/"+tc.name, func(t *testing.T) {
				host := pwn105Open(t, format.format, format.prefix+tc.inSuffix, OpenOptions{})
				desc := host.Describe()
				if desc.Inputs != tc.in || desc.Outputs != tc.out {
					t.Fatalf("Describe inputs/outputs = %d/%d, want %d/%d", desc.Inputs, desc.Outputs, tc.in, tc.out)
				}
				pwn105Prepare(t, host)
				const frames = 8
				input := pwn105Channels(tc.in, frames, 1.0)
				output := pwn105Channels(tc.out, frames, float32(math.NaN()))
				if _, err := host.ProcessFloat(frames, input, output, nil); err != nil {
					t.Fatalf("ProcessFloat: %v", err)
				}
				gain := tc.otherGain
				if format.isCLAP {
					gain = tc.clapGain
				}
				for channel := 0; channel < tc.out; channel++ {
					for frame := 0; frame < frames; frame++ {
						var want float32
						if channel < tc.in {
							want = input[channel][frame] * gain
						} else if tc.in == 0 {
							want = 0.25 * gain
						}
						if output[channel][frame] != want {
							t.Fatalf("output[%d][%d] = %v, want %v", channel, frame, output[channel][frame], want)
						}
					}
				}
				doubleInput := make([][]float64, tc.in)
				for channel := 0; channel < tc.in; channel++ {
					doubleInput[channel] = make([]float64, frames)
					for frame := 0; frame < frames; frame++ {
						doubleInput[channel][frame] = float64(input[channel][frame])
					}
				}
				doubleOutput := make([][]float64, tc.out)
				for channel := 0; channel < tc.out; channel++ {
					doubleOutput[channel] = make([]float64, frames)
				}
				if _, err := host.ProcessDouble(frames, doubleInput, doubleOutput, nil); err != nil {
					t.Fatalf("ProcessDouble: %v", err)
				}
				for channel := 0; channel < tc.out; channel++ {
					for frame := 0; frame < frames; frame++ {
						var want float64
						if channel < tc.in {
							want = doubleInput[channel][frame] * float64(gain)
						} else if tc.in == 0 {
							want = 0.25 * float64(gain)
						}
						if diff := math.Abs(doubleOutput[channel][frame] - want); diff > 1e-6 {
							t.Fatalf("double output[%d][%d] = %v, want %v", channel, frame, doubleOutput[channel][frame], want)
						}
					}
				}
			})
		}
	}
}

func TestPWN105ParameterFixtures(t *testing.T) {
	t.Run("clap", func(t *testing.T) {
		host := pwn105Open(t, "clap", "gain", OpenOptions{})
		if got := host.NumParams(); got != 10 {
			t.Fatalf("NumParams = %d, want 10", got)
		}
		gain := host.ParamInfo(0)
		if gain.Name != "Gain" || gain.StepCount != 0 || !gain.Automatable || gain.ReadOnly {
			t.Errorf("ParamInfo(0) = %+v", gain)
		}
		if got := host.ParamDisplay(0); got != "+0.00 dB" {
			t.Errorf("ParamDisplay(0) = %q, want +0.00 dB", got)
		}
		mode := host.ParamInfo(1)
		if mode.Name != "Mode" || mode.StepCount != 2 || !mode.Automatable {
			t.Errorf("ParamInfo(1) = %+v", mode)
		}
		readonly := host.ParamInfo(2)
		if readonly.Name != "Readonly" || !readonly.ReadOnly {
			t.Errorf("ParamInfo(2) = %+v", readonly)
		}
		host.SetParamValue(2, 0.5)
		if got := host.ParamValue(2); got != 0 {
			t.Errorf("read-only ParamValue after set = %v, want 0", got)
		}
	})

	t.Run("vst3", func(t *testing.T) {
		host := pwn105Open(t, "vst3", "gain", OpenOptions{})
		if got := host.NumParams(); got != 4 {
			t.Fatalf("NumParams = %d, want 4", got)
		}
		gain := host.ParamInfo(0)
		if gain.ID != 0 || gain.Name != "Gain" || gain.Unit != "dB" ||
			gain.StepCount != 100 || !gain.Automatable || gain.ReadOnly {
			t.Errorf("ParamInfo(0) = %+v", gain)
		}
		if got := host.ParamDisplay(0); got != "+50.00" {
			t.Errorf("ParamDisplay(0) = %q, want +50.00", got)
		}
		mode := host.ParamInfo(1)
		if mode.ID != 1 || mode.StepCount != 1 || mode.Name != "Mode" {
			t.Errorf("ParamInfo(1) = %+v", mode)
		}
		readonly := host.ParamInfo(3)
		if readonly.ID != 3 || readonly.Name != "Read Only" || !readonly.ReadOnly {
			t.Errorf("ParamInfo(3) = %+v", readonly)
		}
		host.SetParamValue(3, 0.25)
		if got := host.ParamValue(3); got != 0.5 {
			t.Errorf("read-only ParamValue after set = %v, want 0.5", got)
		}
	})

	t.Run("vst2", func(t *testing.T) {
		host := pwn105Open(t, "vst2", "plugin", OpenOptions{})
		if got := host.NumParams(); got != 2 {
			t.Fatalf("NumParams = %d, want 2", got)
		}
		gain := host.ParamInfo(0)
		if gain.Name != "Gain" || gain.Unit != "dB" || gain.StepCount != 100 ||
			!gain.IntegerRange || !gain.FloatSteps || !gain.Automatable {
			t.Errorf("ParamInfo(0) = %+v", gain)
		}
		if got := host.ParamDisplay(0); got != "0.50" {
			t.Errorf("ParamDisplay(0) = %q, want 0.50", got)
		}
		mode := host.ParamInfo(1)
		if mode.Name != "Mode" || !mode.Switch || mode.StepCount != 1 || mode.Automatable {
			t.Errorf("ParamInfo(1) = %+v", mode)
		}
		host.SetParamValue(0, 0.25)
		if got := host.ParamValue(0); got != 0.25 {
			t.Errorf("ParamValue(0) after set = %v, want 0.25", got)
		}
		if got := host.ParamDisplay(0); got != "0.25" {
			t.Errorf("ParamDisplay(0) after set = %q, want 0.25", got)
		}
	})
}

func TestPWN105OutputParameterChangeFixtures(t *testing.T) {
	t.Run("clap", func(t *testing.T) {
		host := pwn105Open(t, "clap", "gain-param-step", OpenOptions{})
		pwn105Prepare(t, host)
		const frames = 8
		values := make([]float32, 0, 3)
		for call := 0; call < 3; call++ {
			in := pwn105Channels(2, frames, 0)
			out := pwn105Channels(2, frames, 0)
			if _, err := host.ProcessFloat(frames, in, out, nil); err != nil {
				t.Fatalf("ProcessFloat %d: %v", call, err)
			}
			found := false
			for _, change := range host.TakeOutputParameterChanges() {
				if change.ID == 2 && change.Index == 1 {
					values = append(values, change.Value)
					found = true
				}
			}
			if !found {
				t.Fatalf("process %d emitted no change for parameter ID 2", call)
			}
		}
		if len(values) != 3 || values[0] != 0.5 || values[1] != 1.0 || values[2] != 0.0 {
			t.Errorf("CLAP parameter 2 changes = %v, want [0.5 1 0]", values)
		}
	})

	t.Run("vst3", func(t *testing.T) {
		host := pwn105Open(t, "vst3", "gain-param-step", OpenOptions{})
		pwn105Prepare(t, host)
		const frames = 8
		values := make([]float32, 0, 2)
		for call := 0; call < 2; call++ {
			in := pwn105Channels(2, frames, 0)
			out := pwn105Channels(2, frames, 0)
			if _, err := host.ProcessFloat(frames, in, out, nil); err != nil {
				t.Fatalf("ProcessFloat %d: %v", call, err)
			}
			found := false
			for _, change := range host.TakeOutputParameterChanges() {
				if change.ID == 0 && change.Index == 0 {
					values = append(values, change.Value)
					found = true
				}
			}
			if !found {
				t.Fatalf("process %d emitted no change for parameter ID 0", call)
			}
		}
		if len(values) != 2 || values[0] != 0.75 || values[1] != 0.25 {
			t.Errorf("VST3 parameter 0 changes = %v, want [0.75 0.25]", values)
		}
	})

	t.Run("vst2", func(t *testing.T) {
		type automation struct {
			index int32
			value float32
		}
		var got []automation
		host := pwn105Open(t, "vst2", "plugin-param-step", OpenOptions{
			Callbacks: Callbacks{
				Automate: func(index int32, value float32) {
					got = append(got, automation{index: index, value: value})
				},
			},
		})
		pwn105Prepare(t, host)
		const frames = 8
		for call := 0; call < 2; call++ {
			in := pwn105Channels(2, frames, 0)
			out := pwn105Channels(2, frames, 0)
			if _, err := host.ProcessFloat(frames, in, out, nil); err != nil {
				t.Fatalf("ProcessFloat %d: %v", call, err)
			}
		}
		if len(got) != 2 {
			t.Fatalf("VST2 automation calls = %+v, want 2", got)
		}
		if got[0].index != 1 || got[0].value != 0 || got[1].index != 1 || got[1].value != 1 {
			t.Errorf("VST2 automation calls = %+v, want index 1 values 0,1", got)
		}
	})
}

func assertMIDIEvents(t *testing.T, got, want []MIDIEvent) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("events = %+v, want %+v", got, want)
	}
	for index := range want {
		if got[index].Frame != want[index].Frame || !bytes.Equal(got[index].Data, want[index].Data) {
			t.Errorf("event %d = %+v, want %+v", index, got[index], want[index])
		}
	}
}

func TestPWN105MIDIPassthroughFixtures(t *testing.T) {
	events := []MIDIEvent{
		{Frame: 2, Data: []byte{0x90, 60, 100}},
		{Frame: 5, Data: []byte{0xF0, 0x7d, 0x01, 0x02, 0xF7}},
		{Frame: 7, Data: []byte{0xC0, 5}},
	}
	formats := []struct {
		format  string
		variant string
		cc      bool
	}{
		{format: "clap", variant: "gain", cc: true},
		{format: "vst3", variant: "gain"},
		{format: "vst2", variant: "plugin", cc: true},
	}
	for _, tc := range formats {
		t.Run(tc.format, func(t *testing.T) {
			host := pwn105Open(t, tc.format, tc.variant, OpenOptions{})
			pwn105Prepare(t, host)
			const frames = 16
			in := pwn105Channels(2, frames, 0)
			out := pwn105Channels(2, frames, 0)
			inputEvents := events
			if !tc.cc {
				inputEvents = events[:2] // VST3 default only echoes notes and SysEx
			}
			got, err := host.ProcessFloat(frames, in, out, inputEvents)
			if err != nil {
				t.Fatalf("ProcessFloat: %v", err)
			}
			assertMIDIEvents(t, got, inputEvents)
		})
	}

	t.Run("vst3-midi-cc", func(t *testing.T) {
		host := pwn105Open(t, "vst3", "gain-midi-cc", OpenOptions{})
		pwn105Prepare(t, host)
		const frames = 16
		in := pwn105Channels(2, frames, 0)
		out := pwn105Channels(2, frames, 0)
		want := []MIDIEvent{{Frame: 4, Data: []byte{0xB0, 7, 64}}}
		got, err := host.ProcessFloat(frames, in, out, want)
		if err != nil {
			t.Fatalf("ProcessFloat: %v", err)
		}
		assertMIDIEvents(t, got, want)
	})
}

func TestPWN105MIDIOnlyFixtures(t *testing.T) {
	formats := []struct {
		format  string
		variant string
	}{
		{format: "clap", variant: "gain-midi-only"},
		{format: "vst3", variant: "gain-midi-only"},
		{format: "vst2", variant: "plugin-midi-only"},
	}
	for _, tc := range formats {
		t.Run(tc.format, func(t *testing.T) {
			host := pwn105Open(t, tc.format, tc.variant, OpenOptions{})
			desc := host.Describe()
			if desc.Inputs != 0 || desc.Outputs != 0 {
				t.Fatalf("Describe inputs/outputs = %d/%d, want 0/0", desc.Inputs, desc.Outputs)
			}
			if !host.CanReceiveMIDI() || !host.CanSendMIDI() {
				t.Fatalf("MIDI capabilities = receive:%v send:%v, want both", host.CanReceiveMIDI(), host.CanSendMIDI())
			}
			pwn105Prepare(t, host)
			want := []MIDIEvent{
				{Frame: 1, Data: []byte{0x90, 64, 90}},
				{Frame: 6, Data: []byte{0xF0, 0x7d, 0x04, 0xF7}},
			}
			got, err := host.ProcessFloat(16, nil, nil, want)
			if err != nil {
				t.Fatalf("ProcessFloat: %v", err)
			}
			assertMIDIEvents(t, got, want)
		})
	}
}
