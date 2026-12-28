package pwnetpluginhost

import (
	"errors"
	"fmt"
	"sync"

	plugformat "github.com/nyarla/plugwith/format"
	"github.com/nyarla/plugwith/network/config"
	netpluginhost "github.com/nyarla/plugwith/network/pluginhost"
	"github.com/nyarla/plugwith/runtime/pluginhost"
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
// PWN-102 removes the gain-fixture-specific initial parameter and channel
// checks: any VST2 / VST3 / CLAP plugin selected by configuration or local IPC
// is loaded with its real audio port layout, including asymmetric and
// zero-channel directions.
type PluginInstance struct {
	mu sync.RWMutex

	host            pluginhost.Hosted
	name            string
	format          string
	pluginID        string
	vendor          string
	inputs          int
	outputs         int
	midiIn          int
	midiOut         int
	latencySamples  *int
	tailSamples     *int
	sampleFormats   []string
	sampleRate      uint32
	framesPerPacket uint16
}

// NewPluginInstance loads the plugin selected by cfg and activates it with
// the configured audio parameters. It does not apply any fixture-specific
// default parameters; callers configure parameters explicitly through the
// instance parameter API. Any failure releases the partially opened plugin
// before returning the error.
func NewPluginInstance(cfg config.PluginHostConfig) (*PluginInstance, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	formatName, err := resolvePluginFormat(cfg.PluginPath, cfg.PluginFormat, cfg.PluginID)
	if err != nil {
		return nil, err
	}
	host, err := pluginhost.Open(pluginhost.Config{
		Plugin:   cfg.PluginPath,
		PluginID: cfg.PluginID,
	}, pluginhost.OpenOptions{
		SampleRate:      float64(cfg.Audio.SampleRate),
		BlockSize:       int(cfg.Audio.FramesPerPacket),
		MaxBlockFrames:  int(cfg.Audio.FramesPerPacket),
		RequirePluginID: true,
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
	// Drain setup/main-thread requests before activate so restart/rescan flags
	// raised while loading cannot race with the first audio callback.
	host.EditorIdle()
	if err := host.Resume(); err != nil {
		return closeWithError(fmt.Errorf("activate plugin: %w", err))
	}
	// Plugins may request a restart, parameter rescan or main-thread callback
	// from activate. Apply and drain those generic lifecycle requests here,
	// before returning the instance to the audio path, so the periodic
	// main-thread service cannot enter a suspend/reactivate handshake while a
	// packet is being processed.
	host.EditorIdle()

	var latencySamples *int
	if latency, ok := host.Latency(); ok {
		latencySamples = &latency
	}
	var tailSamples *int
	if tail, ok := host.Tail(); ok {
		tailSamples = &tail
	}
	sampleFormats := []string{"float32"}
	if host.SupportsDouble() {
		sampleFormats = append(sampleFormats, "float64")
	}
	midiIn := 0
	if host.CanReceiveMIDI() {
		midiIn = 1
	}
	midiOut := 0
	if host.CanSendMIDI() {
		midiOut = 1
	}

	return &PluginInstance{
		host:            host,
		name:            desc.Name,
		format:          formatName,
		pluginID:        cfg.PluginID,
		vendor:          desc.Vendor,
		inputs:          desc.Inputs,
		outputs:         desc.Outputs,
		midiIn:          midiIn,
		midiOut:         midiOut,
		latencySamples:  latencySamples,
		tailSamples:     tailSamples,
		sampleFormats:   sampleFormats,
		sampleRate:      cfg.Audio.SampleRate,
		framesPerPacket: cfg.Audio.FramesPerPacket,
	}, nil
}

func pluginFormatName(format plugformat.Format) string {
	switch format {
	case plugformat.VST2:
		return netpluginhost.PluginFormatVST2
	case plugformat.VST3:
		return netpluginhost.PluginFormatVST3
	case plugformat.CLAP:
		return netpluginhost.PluginFormatCLAP
	default:
		return ""
	}
}

func resolvePluginFormat(path, configuredFormat, pluginID string) (string, error) {
	formatName := configuredFormat
	if detected, err := plugformat.Detect(path); err == nil {
		detectedName := pluginFormatName(detected.Format)
		if detectedName != "" {
			if formatName != "" && formatName != detectedName {
				return "", fmt.Errorf("plugin format %q does not match detected format %q for %q",
					formatName, detectedName, path)
			}
			formatName = detectedName
		}
	}
	if formatName == netpluginhost.PluginFormatVST2 && pluginID != "" {
		return "", errors.New("plugin id is not allowed for vst2")
	}
	return formatName, nil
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
	info := &netpluginhost.InstanceInfo{
		Name:            p.name,
		Inputs:          p.inputs,
		Outputs:         p.outputs,
		Format:          p.format,
		PluginID:        p.pluginID,
		Vendor:          p.vendor,
		MidiIn:          p.midiIn,
		MidiOut:         p.midiOut,
		SampleRate:      p.sampleRate,
		FramesPerPacket: p.framesPerPacket,
		State:           netpluginhost.InstanceStateCreated,
	}
	if p.latencySamples != nil {
		v := *p.latencySamples
		info.LatencySamples = &v
	}
	if p.tailSamples != nil {
		v := *p.tailSamples
		info.TailSamples = &v
	}
	if len(p.sampleFormats) > 0 {
		info.SampleFormats = append([]string(nil), p.sampleFormats...)
	}
	return info
}

// ProcessFloat processes one float32 planar block with inputs and outputs in
// channel-major layout. Callers should reuse the channel slices so the audio
// path does not allocate. ProcessFloat runs on the calling (audio) thread and
// never dispatches to the plugin main thread. The input and output channel
// counts are independent; a zero-channel direction requires an empty slice.
// A caller must stop audio processing before calling Close; Close and
// ProcessFloat are serialized, so starting a new block while Close is waiting
// can block on the instance lock.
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
	if len(inputs) != p.inputs {
		return fmt.Errorf("%w: got %d input channels, want %d", ErrInvalidAudioBuffer, len(inputs), p.inputs)
	}
	if len(outputs) != p.outputs {
		return fmt.Errorf("%w: got %d output channels, want %d", ErrInvalidAudioBuffer, len(outputs), p.outputs)
	}
	for channel := 0; channel < p.inputs; channel++ {
		if len(inputs[channel]) < frames {
			return fmt.Errorf("%w: input channel %d has %d frames, want %d",
				ErrInvalidAudioBuffer, channel, len(inputs[channel]), frames)
		}
	}
	for channel := 0; channel < p.outputs; channel++ {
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
