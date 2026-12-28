package pwnetpluginhost

import (
	"errors"
	"fmt"
	"sync"

	"github.com/nyarla/plugwith/network/config"
	netpluginhost "github.com/nyarla/plugwith/network/pluginhost"
	"github.com/nyarla/plugwith/runtime/pluginhost"
)

const (
	// gainParameterID is the CLAP parameter ID of the gain fixture's Gain
	// control. NET-005 fixes this parameter to -6 dB for the PoC.
	gainParameterID = 1
	// gainMinDB and gainMaxDB are the Gain parameter range exposed by
	// lib/clap/testdata/gain.c. Hosted parameters use normalized values.
	gainMinDB = -20.0
	gainMaxDB = 20.0
	// initialGainDB is the fixed initial Gain value from NET-005. These
	// constants mirror network/fixture without importing that test/golden
	// package from the runtime; the golden comparison test catches drift.
	initialGainDB = -6.0
)

var (
	// ErrInstanceClosed reports a process call on a closed plugin instance.
	ErrInstanceClosed = errors.New("pwnetpluginhost: plugin instance is closed")
	// ErrInvalidAudioBuffer reports planar buffers that do not match the
	// configured channel count or frame count.
	ErrInvalidAudioBuffer = errors.New("pwnetpluginhost: invalid audio buffer")
)

// PluginInstance is the pluginHost's single hosted plugin instance. The plugin is
// loaded, activated and closed through runtime/pluginhost.Hosted so every
// lifecycle call runs on the shared fixed main thread. ProcessFloat runs on
// the caller's audio thread and does not wait for the plugin main thread.
//
// PWN-001 fixes the generic instance metadata, parameterId/API errors, and
// continuous audio/MIDI stream contract in docs/network/spec.md (section
// "任意プラグイン実行・パラメータ・音声/MIDI ストリーム仕様（PWN-001 で確定）").
// The gain-specific parameter setup below is the NET-005 PoC contract and is
// removed when PWN-102 generalizes instance loading.
type PluginInstance struct {
	mu sync.RWMutex

	host            pluginhost.Hosted
	name            string
	channels        int
	sampleRate      uint32
	framesPerPacket uint16
}

// NewPluginInstance loads the plugin selected by cfg and activates it with
// the configured audio parameters. The gain fixture's Gain parameter is set
// to the fixed -6 dB PoC value before activation. Any failure releases the
// partially opened plugin before returning the error.
func NewPluginInstance(cfg config.PluginHostConfig) (*PluginInstance, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	host, err := pluginhost.Open(pluginhost.Config{Plugin: cfg.PluginPath}, pluginhost.OpenOptions{
		SampleRate:     float64(cfg.Audio.SampleRate),
		BlockSize:      int(cfg.Audio.FramesPerPacket),
		MaxBlockFrames: int(cfg.Audio.FramesPerPacket),
	})
	if err != nil {
		return nil, fmt.Errorf("open plugin %q: %w", cfg.PluginPath, err)
	}
	closeWithError := func(cause error) (*PluginInstance, error) {
		if closeErr := host.Close(); closeErr != nil {
			return nil, errors.Join(cause, fmt.Errorf("close plugin after failed creation: %w", closeErr))
		}
		return nil, cause
	}

	desc := host.Describe()
	channels := int(cfg.Audio.Channels)
	if desc.Inputs != channels || desc.Outputs != channels {
		return closeWithError(fmt.Errorf("plugin channel layout is %d in / %d out, want %d / %d",
			desc.Inputs, desc.Outputs, channels, channels))
	}

	gainIndex := -1
	for index := 0; index < host.NumParams(); index++ {
		if host.ParamInfo(index).ID == gainParameterID {
			gainIndex = index
			break
		}
	}
	if gainIndex < 0 {
		return closeWithError(fmt.Errorf("plugin has no gain parameter with id %d", gainParameterID))
	}
	normalizedGain := float32((initialGainDB - gainMinDB) / (gainMaxDB - gainMinDB))
	host.SetParamValue(gainIndex, normalizedGain)
	if err := host.Resume(); err != nil {
		return closeWithError(fmt.Errorf("activate plugin: %w", err))
	}
	// The gain fixture requests a restart during activate. Apply and drain
	// those activation requests here, before returning the instance to the
	// audio path, so the periodic main-thread service cannot enter the
	// suspend handshake while a packet is being processed and leave the
	// output buffer unwritten.
	host.EditorIdle()

	return &PluginInstance{
		host:            host,
		name:            desc.Name,
		channels:        channels,
		sampleRate:      cfg.Audio.SampleRate,
		framesPerPacket: cfg.Audio.FramesPerPacket,
	}, nil
}

// Info returns the instance metadata reported by a local IPC instance.create
// response.
func (p *PluginInstance) Info() *netpluginhost.InstanceInfo {
	if p == nil {
		return nil
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.host == nil {
		return nil
	}
	return &netpluginhost.InstanceInfo{
		Name:            p.name,
		Inputs:          p.channels,
		Outputs:         p.channels,
		SampleRate:      p.sampleRate,
		FramesPerPacket: p.framesPerPacket,
		State:           netpluginhost.InstanceStateCreated,
	}
}

// ProcessFloat processes one float32 planar block with inputs and outputs in
// channel-major layout. Callers should reuse the channel slices so the audio
// path does not allocate. ProcessFloat runs on the calling (audio) goroutine
// and never dispatches to the plugin main thread. A caller must stop audio
// processing before calling Close; Close and ProcessFloat are serialized, so
// starting a new block while Close is waiting can block on the instance lock.
func (p *PluginInstance) ProcessFloat(frames int, inputs, outputs [][]float32) error {
	if p == nil {
		return ErrInstanceClosed
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.host == nil {
		return ErrInstanceClosed
	}
	if frames <= 0 {
		return fmt.Errorf("%w: frames must be positive", ErrInvalidAudioBuffer)
	}
	if len(inputs) != p.channels {
		return fmt.Errorf("%w: got %d input channels, want %d", ErrInvalidAudioBuffer, len(inputs), p.channels)
	}
	if len(outputs) != p.channels {
		return fmt.Errorf("%w: got %d output channels, want %d", ErrInvalidAudioBuffer, len(outputs), p.channels)
	}
	for channel := 0; channel < p.channels; channel++ {
		if len(inputs[channel]) < frames {
			return fmt.Errorf("%w: input channel %d has %d frames, want %d",
				ErrInvalidAudioBuffer, channel, len(inputs[channel]), frames)
		}
		if len(outputs[channel]) < frames {
			return fmt.Errorf("%w: output channel %d has %d frames, want %d",
				ErrInvalidAudioBuffer, channel, len(outputs[channel]), frames)
		}
	}
	if _, err := p.host.ProcessFloat(frames, inputs, outputs, nil); err != nil {
		return fmt.Errorf("process plugin: %w", err)
	}
	return nil
}

// Close deactivates and closes the plugin and releases its module resources.
// It is safe to call more than once and on a nil receiver.
func (p *PluginInstance) Close() error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.host == nil {
		return nil
	}
	host := p.host
	p.host = nil
	return host.Close()
}
