package fixture_test

import (
	"encoding/json"
	"flag"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/nyarla/plugwith/format/clap"
	"github.com/nyarla/plugwith/internal/clapfixture"
	core "github.com/nyarla/plugwith/lib/clap"
	"github.com/nyarla/plugwith/network/audio"
	"github.com/nyarla/plugwith/network/fixture"
)

var updateGolden = flag.Bool("update", false, "update testdata/gain_golden.json from the fixture output")

var (
	gainModule  string
	fixtureErr  error
	fixtureSkip string
)

func TestMain(m *testing.M) {
	flag.Parse()
	code := func() int {
		if testing.Short() || runtime.GOOS != "linux" {
			return m.Run()
		}
		if _, err := clapfixture.Compiler(); err != nil {
			fixtureSkip = "C compiler not available: " + err.Error()
			return m.Run()
		}
		dir, err := os.MkdirTemp("", "plugwith-network-fixture-")
		if err != nil {
			fixtureErr = err
			return m.Run()
		}
		defer os.RemoveAll(dir)
		gainModule, err = fixture.BuildGainCLAP(dir)
		if err != nil {
			fixtureErr = err
			return m.Run()
		}
		return m.Run()
	}()
	os.Exit(code)
}

func requireGainFixture(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping native CLAP fixture in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native CLAP fixture is not available on %s", runtime.GOOS)
	}
	if fixtureSkip != "" {
		t.Skip(fixtureSkip)
	}
	if fixtureErr != nil {
		t.Fatal(fixtureErr)
	}
	if gainModule == "" {
		t.Fatal("gain fixture module was not prepared")
	}
	return gainModule
}

func TestFixedParameters(t *testing.T) {
	if fixture.PluginFormat != "clap" {
		t.Fatalf("PluginFormat = %q, want clap", fixture.PluginFormat)
	}
	if fixture.PluginID != "jp.nyarla.plugwith.gain" {
		t.Fatalf("PluginID = %q", fixture.PluginID)
	}
	if fixture.SampleRate != audio.SampleRate {
		t.Fatalf("SampleRate = %d, want %d", fixture.SampleRate, audio.SampleRate)
	}
	if fixture.SampleRate != 48000 {
		t.Fatalf("SampleRate = %d, want 48000", fixture.SampleRate)
	}
	if fixture.Channels != int(audio.Channels) {
		t.Fatalf("Channels = %d, want %d", fixture.Channels, audio.Channels)
	}
	if fixture.Channels != 2 {
		t.Fatalf("Channels = %d, want 2", fixture.Channels)
	}
	if fixture.FramesPerPacket != int(audio.FramesPerPacket) {
		t.Fatalf("FramesPerPacket = %d, want %d", fixture.FramesPerPacket, audio.FramesPerPacket)
	}
	if fixture.FramesPerPacket != 128 {
		t.Fatalf("FramesPerPacket = %d, want 128", fixture.FramesPerPacket)
	}
	if fixture.Blocks != 4 {
		t.Fatalf("Blocks = %d, want 4", fixture.Blocks)
	}
	if fixture.Frames != 512 {
		t.Fatalf("Frames = %d, want 512", fixture.Frames)
	}
	if fixture.GainParameterID != 1 {
		t.Fatalf("GainParameterID = %d, want 1", fixture.GainParameterID)
	}
	if fixture.GainDB != -6 {
		t.Fatalf("GainDB = %v, want -6", fixture.GainDB)
	}
	if fixture.Tolerance != 1e-6 {
		t.Fatalf("Tolerance = %g, want 1e-6", fixture.Tolerance)
	}
	if fixture.WaveformName != "ramp-pair-v1" {
		t.Fatalf("WaveformName = %q", fixture.WaveformName)
	}
}

func TestInputSamplesFixed(t *testing.T) {
	samples := fixture.InputSamples()
	if len(samples) != fixture.Channels*fixture.Frames {
		t.Fatalf("sample count = %d, want %d", len(samples), fixture.Channels*fixture.Frames)
	}
	if !slices.Equal(samples, fixture.InputSamples()) {
		t.Fatal("InputSamples is not deterministic")
	}

	checks := []struct {
		frame int
		left  float32
		right float32
	}{
		{frame: 0, left: -1, right: -0.5},
		{frame: 127, left: -129.0 / 256.0, right: -1.0 / 256.0},
		{frame: 128, left: -0.5, right: 0},
		{frame: 256, left: 0, right: 0.5},
		{frame: 384, left: 0.5, right: -1},
		{frame: 511, left: 255.0 / 256.0, right: -129.0 / 256.0},
	}
	for _, check := range checks {
		if got := samples[check.frame]; got != check.left {
			t.Errorf("left sample %d = %v, want %v", check.frame, got, check.left)
		}
		if got := samples[fixture.Frames+check.frame]; got != check.right {
			t.Errorf("right sample %d = %v, want %v", check.frame, got, check.right)
		}
	}
}

func TestBlockSamples(t *testing.T) {
	samples := fixture.InputSamples()
	for block := 0; block < fixture.Blocks; block++ {
		got, err := fixture.BlockSamples(samples, block)
		if err != nil {
			t.Fatalf("BlockSamples(%d): %v", block, err)
		}
		if len(got) != fixture.Channels*fixture.FramesPerPacket {
			t.Fatalf("block %d sample count = %d", block, len(got))
		}
		inputBlock, err := fixture.InputBlock(block)
		if err != nil {
			t.Fatalf("InputBlock(%d): %v", block, err)
		}
		if !slices.Equal(got, inputBlock) {
			t.Fatalf("InputBlock(%d) differs from BlockSamples", block)
		}
		start := block * fixture.FramesPerPacket
		for channel := 0; channel < fixture.Channels; channel++ {
			src := samples[channel*fixture.Frames+start : channel*fixture.Frames+start+fixture.FramesPerPacket]
			dst := got[channel*fixture.FramesPerPacket : (channel+1)*fixture.FramesPerPacket]
			if !slices.Equal(src, dst) {
				t.Fatalf("block %d channel %d differs from full samples", block, channel)
			}
		}
	}
	if _, err := fixture.BlockSamples(samples[:len(samples)-1], 0); err == nil {
		t.Fatal("BlockSamples accepted a short sample slice")
	}
	if _, err := fixture.BlockSamples(samples, -1); err == nil {
		t.Fatal("BlockSamples accepted a negative block")
	}
	if _, err := fixture.BlockSamples(samples, fixture.Blocks); err == nil {
		t.Fatal("BlockSamples accepted an out-of-range block")
	}
	if _, err := fixture.InputBlock(-1); err == nil {
		t.Fatal("InputBlock accepted a negative block")
	}
	if _, err := fixture.InputBlock(fixture.Blocks); err == nil {
		t.Fatal("InputBlock accepted an out-of-range block")
	}
}

func TestGoldenData(t *testing.T) {
	golden, err := fixture.LoadGolden()
	if err != nil {
		t.Fatalf("LoadGolden: %v", err)
	}
	if err := golden.Validate(); err != nil {
		t.Fatalf("golden Validate: %v", err)
	}
	if golden.Format != fixture.PluginFormat ||
		golden.PluginID != fixture.PluginID ||
		golden.Waveform != fixture.WaveformName ||
		golden.SampleRate != fixture.SampleRate ||
		golden.Channels != fixture.Channels ||
		golden.FramesPerPacket != fixture.FramesPerPacket ||
		golden.Blocks != fixture.Blocks ||
		golden.Frames != fixture.Frames ||
		golden.GainParameterID != fixture.GainParameterID ||
		golden.GainDB != fixture.GainDB ||
		golden.Tolerance != fixture.Tolerance {
		t.Fatalf("golden metadata does not match fixture constants: %+v", golden)
	}
	if len(golden.Samples) != fixture.Channels*fixture.Frames {
		t.Fatalf("golden sample count = %d, want %d", len(golden.Samples), fixture.Channels*fixture.Frames)
	}

	linear := float32(math.Pow(10, fixture.GainDB/20))
	input := fixture.InputSamples()
	want := make([]float32, len(input))
	for index, sample := range input {
		want[index] = sample * linear
	}
	if err := fixture.CompareSamples(want, golden.Samples); err != nil {
		t.Fatalf("golden output does not match fixed transformation: %v", err)
	}
	for block := 0; block < fixture.Blocks; block++ {
		wantBlock, err := fixture.InputBlock(block)
		if err != nil {
			t.Fatalf("InputBlock(%d): %v", block, err)
		}
		for index := range wantBlock {
			wantBlock[index] *= linear
		}
		gotBlock, err := golden.Block(block)
		if err != nil {
			t.Fatalf("golden.Block(%d): %v", block, err)
		}
		if err := fixture.CompareSamples(wantBlock, gotBlock); err != nil {
			t.Fatalf("golden block %d: %v", block, err)
		}
	}
	if _, err := golden.Block(-1); err == nil {
		t.Fatal("Golden.Block accepted a negative block")
	}
	if _, err := golden.Block(fixture.Blocks); err == nil {
		t.Fatal("Golden.Block accepted an out-of-range block")
	}
}

func TestGoldenValidateRejectsChanges(t *testing.T) {
	base, err := fixture.LoadGolden()
	if err != nil {
		t.Fatalf("LoadGolden: %v", err)
	}
	tests := []struct {
		name   string
		mutate func(*fixture.Golden)
	}{
		{name: "format", mutate: func(g *fixture.Golden) { g.Format = "vst3" }},
		{name: "plugin id", mutate: func(g *fixture.Golden) { g.PluginID = "other" }},
		{name: "waveform", mutate: func(g *fixture.Golden) { g.Waveform = "other" }},
		{name: "sample rate", mutate: func(g *fixture.Golden) { g.SampleRate = 44100 }},
		{name: "channels", mutate: func(g *fixture.Golden) { g.Channels = 1 }},
		{name: "frames per packet", mutate: func(g *fixture.Golden) { g.FramesPerPacket = 64 }},
		{name: "blocks", mutate: func(g *fixture.Golden) { g.Blocks = 2 }},
		{name: "frames", mutate: func(g *fixture.Golden) { g.Frames = 256 }},
		{name: "gain parameter id", mutate: func(g *fixture.Golden) { g.GainParameterID = 2 }},
		{name: "gain", mutate: func(g *fixture.Golden) { g.GainDB = 0 }},
		{name: "tolerance", mutate: func(g *fixture.Golden) { g.Tolerance = 1e-3 }},
		{name: "short samples", mutate: func(g *fixture.Golden) { g.Samples = g.Samples[:len(g.Samples)-1] }},
		{name: "NaN sample", mutate: func(g *fixture.Golden) { g.Samples[0] = float32(math.NaN()) }},
		{name: "Inf sample", mutate: func(g *fixture.Golden) { g.Samples[0] = float32(math.Inf(1)) }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			golden := base
			golden.Samples = append([]float32(nil), base.Samples...)
			test.mutate(&golden)
			if err := golden.Validate(); err == nil {
				t.Fatal("Validate accepted mutated golden data")
			}
		})
	}
}

func TestCompareSamples(t *testing.T) {
	want := []float32{0.25, -0.5, 0, 1}
	actual := append([]float32(nil), want...)
	if err := fixture.CompareSamples(actual, want); err != nil {
		t.Fatalf("identical samples: %v", err)
	}

	actual[0] = want[0] + fixture.Tolerance/2
	if err := fixture.CompareSamples(actual, want); err != nil {
		t.Fatalf("sample within tolerance: %v", err)
	}
	actual[0] = want[0] + fixture.Tolerance*2
	if err := fixture.CompareSamples(actual, want); err == nil {
		t.Fatal("CompareSamples accepted a sample outside tolerance")
	}

	if err := fixture.CompareSamples(actual[:len(actual)-1], want); err == nil {
		t.Fatal("CompareSamples accepted a length mismatch")
	}

	actual = append([]float32(nil), want...)
	actual[1] = float32(math.NaN())
	if err := fixture.CompareSamples(actual, want); err == nil {
		t.Fatal("CompareSamples accepted NaN")
	}
	actual[1] = float32(math.Inf(1))
	if err := fixture.CompareSamples(actual, want); err == nil {
		t.Fatal("CompareSamples accepted +Inf")
	}
	actual[1] = float32(math.Inf(-1))
	if err := fixture.CompareSamples(actual, want); err == nil {
		t.Fatal("CompareSamples accepted -Inf")
	}

	badWant := append([]float32(nil), want...)
	badWant[2] = float32(math.NaN())
	if err := fixture.CompareSamples(want, badWant); err == nil {
		t.Fatal("CompareSamples accepted NaN in expected samples")
	}
	badWant[2] = float32(math.Inf(1))
	if err := fixture.CompareSamples(want, badWant); err == nil {
		t.Fatal("CompareSamples accepted Inf in expected samples")
	}
}

func TestGainFixtureMatchesGolden(t *testing.T) {
	path := requireGainFixture(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	inst, err := clap.Open(path, clap.OpenOptions{
		SampleRate: float64(fixture.SampleRate),
		MinFrames:  uint32(fixture.FramesPerPacket),
		MaxFrames:  uint32(fixture.FramesPerPacket),
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() {
		if err := inst.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()
	if inst.Info == nil || inst.Info.Details.ID != fixture.PluginID {
		t.Fatalf("plugin info = %+v, want ID %q", inst.Info, fixture.PluginID)
	}

	inst.QueueParameter(fixture.GainParameterID, fixture.GainDB)
	if err := inst.Activate(float64(fixture.SampleRate), uint32(fixture.FramesPerPacket), uint32(fixture.FramesPerPacket)); err != nil {
		t.Fatalf("Activate: %v", err)
	}

	input := fixture.InputSamples()
	output := make([]float32, len(input))
	for block := 0; block < fixture.Blocks; block++ {
		inputs := make([][]float32, fixture.Channels)
		outputs := make([][]float32, fixture.Channels)
		start := block * fixture.FramesPerPacket
		for channel := 0; channel < fixture.Channels; channel++ {
			inStart := channel*fixture.Frames + start
			outStart := channel*fixture.Frames + start
			inputs[channel] = input[inStart : inStart+fixture.FramesPerPacket]
			outputs[channel] = output[outStart : outStart+fixture.FramesPerPacket]
		}
		result, err := inst.Process(clap.ProcessFrame{
			Frames:  fixture.FramesPerPacket,
			Inputs:  inputs,
			Outputs: outputs,
		})
		if err != nil {
			t.Fatalf("Process block %d: %v", block, err)
		}
		if result.Status != int32(core.ProcessContinue) {
			t.Fatalf("block %d status = %d, want continue", block, result.Status)
		}
	}
	if value, ok := inst.ParameterValue(fixture.GainParameterID); !ok || value != fixture.GainDB {
		t.Fatalf("gain parameter = %v (%v), want %v", value, ok, fixture.GainDB)
	}

	if *updateGolden {
		golden := fixture.Golden{
			Format:          fixture.PluginFormat,
			PluginID:        fixture.PluginID,
			Waveform:        fixture.WaveformName,
			SampleRate:      fixture.SampleRate,
			Channels:        fixture.Channels,
			FramesPerPacket: fixture.FramesPerPacket,
			Blocks:          fixture.Blocks,
			Frames:          fixture.Frames,
			GainParameterID: fixture.GainParameterID,
			GainDB:          fixture.GainDB,
			Tolerance:       fixture.Tolerance,
			Samples:         append([]float32(nil), output...),
		}
		if err := golden.Validate(); err != nil {
			t.Fatalf("generated golden validation: %v", err)
		}
		data, err := json.MarshalIndent(golden, "", "  ")
		if err != nil {
			t.Fatalf("encode golden: %v", err)
		}
		data = append(data, '\n')
		if err := os.WriteFile(goldenFilePath(t), data, 0o644); err != nil {
			t.Fatalf("write golden: %v", err)
		}
		return
	}

	golden, err := fixture.LoadGolden()
	if err != nil {
		t.Fatalf("LoadGolden: %v", err)
	}
	if err := fixture.CompareSamples(output, golden.Samples); err != nil {
		t.Fatalf("fixture output does not match golden: %v", err)
	}
	for block := 0; block < fixture.Blocks; block++ {
		gotBlock, err := fixture.BlockSamples(output, block)
		if err != nil {
			t.Fatalf("BlockSamples(output, %d): %v", block, err)
		}
		wantBlock, err := golden.Block(block)
		if err != nil {
			t.Fatalf("golden.Block(%d): %v", block, err)
		}
		if err := fixture.CompareSamples(gotBlock, wantBlock); err != nil {
			t.Fatalf("fixture output block %d does not match golden: %v", block, err)
		}
	}
}

func goldenFilePath(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Join(filepath.Dir(file), "testdata", "gain_golden.json")
}
