package fixture

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
)

// Golden is the checked-in expected output for the fixed gain fixture input.
// Samples use channel-major planar layout for all Frames: Samples[ch*Frames+frame].
type Golden struct {
	Format          string    `json:"format"`
	PluginID        string    `json:"pluginId"`
	Waveform        string    `json:"waveform"`
	SampleRate      uint32    `json:"sampleRate"`
	Channels        int       `json:"channels"`
	FramesPerPacket int       `json:"framesPerPacket"`
	Blocks          int       `json:"blocks"`
	Frames          int       `json:"frames"`
	GainParameterID uint32    `json:"gainParameterId"`
	GainDB          float64   `json:"gainDb"`
	Tolerance       float32   `json:"tolerance"`
	Samples         []float32 `json:"samples"`
}

//go:embed testdata/gain_golden.json
var goldenData []byte

// LoadGolden decodes and validates the checked-in golden output.
func LoadGolden() (Golden, error) {
	var golden Golden
	if err := json.Unmarshal(goldenData, &golden); err != nil {
		return Golden{}, fmt.Errorf("fixture: decode golden: %w", err)
	}
	if err := golden.Validate(); err != nil {
		return Golden{}, err
	}
	return golden, nil
}

// Validate checks that the golden metadata matches the fixed fixture contract
// and that every expected sample is finite.
func (g Golden) Validate() error {
	if g.Format != PluginFormat {
		return fmt.Errorf("fixture: golden format = %q, want %q", g.Format, PluginFormat)
	}
	if g.PluginID != PluginID {
		return fmt.Errorf("fixture: golden plugin ID = %q, want %q", g.PluginID, PluginID)
	}
	if g.Waveform != WaveformName {
		return fmt.Errorf("fixture: golden waveform = %q, want %q", g.Waveform, WaveformName)
	}
	if g.SampleRate != SampleRate {
		return fmt.Errorf("fixture: golden sample rate = %d, want %d", g.SampleRate, SampleRate)
	}
	if g.Channels != Channels {
		return fmt.Errorf("fixture: golden channels = %d, want %d", g.Channels, Channels)
	}
	if g.FramesPerPacket != FramesPerPacket {
		return fmt.Errorf("fixture: golden frames per packet = %d, want %d", g.FramesPerPacket, FramesPerPacket)
	}
	if g.Blocks != Blocks {
		return fmt.Errorf("fixture: golden blocks = %d, want %d", g.Blocks, Blocks)
	}
	if g.Frames != Frames {
		return fmt.Errorf("fixture: golden frames = %d, want %d", g.Frames, Frames)
	}
	if g.GainParameterID != GainParameterID {
		return fmt.Errorf("fixture: golden gain parameter ID = %d, want %d", g.GainParameterID, GainParameterID)
	}
	if g.GainDB != GainDB {
		return fmt.Errorf("fixture: golden gain = %v dB, want %v dB", g.GainDB, GainDB)
	}
	if g.Tolerance != Tolerance {
		return fmt.Errorf("fixture: golden tolerance = %g, want %g", g.Tolerance, Tolerance)
	}
	if len(g.Samples) != Channels*Frames {
		return fmt.Errorf("fixture: golden sample count = %d, want %d", len(g.Samples), Channels*Frames)
	}
	for index, sample := range g.Samples {
		if math.IsNaN(float64(sample)) || math.IsInf(float64(sample), 0) {
			return fmt.Errorf("fixture: golden sample %d is not finite: %v", index, sample)
		}
	}
	return nil
}

// Block returns one packet-sized block of the golden output in channel-major
// planar layout.
func (g Golden) Block(block int) ([]float32, error) {
	return BlockSamples(g.Samples, block)
}
