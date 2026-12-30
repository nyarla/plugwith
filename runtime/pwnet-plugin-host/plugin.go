package pwnetpluginhost

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	plugformat "github.com/nyarla/plugwith/format"
	netaudio "github.com/nyarla/plugwith/network/audio"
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
	mu      sync.RWMutex
	paramMu sync.Mutex

	host            pluginhost.Hosted
	name            string
	format          string
	pluginID        string
	vendor          string
	inputs          int
	outputs         int
	sampleRate      uint32
	framesPerPacket uint16

	changes    *paramChangeQueue
	paramState atomic.Pointer[paramSnapshot]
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
	maxPacketSize := cfg.Audio.MaxPacketSize
	if maxPacketSize <= 0 {
		maxPacketSize = netaudio.MaxPacketSize
	}
	maxBlockFrames := (maxPacketSize - netaudio.HeaderSize) / netaudio.SampleBytes
	if maxBlockFrames < int(cfg.Audio.FramesPerPacket) {
		maxBlockFrames = int(cfg.Audio.FramesPerPacket)
	}
	host, err := pluginhost.Open(pluginhost.Config{
		Plugin:   cfg.PluginPath,
		PluginID: cfg.PluginID,
	}, pluginhost.OpenOptions{
		SampleRate:      float64(cfg.Audio.SampleRate),
		BlockSize:       maxBlockFrames,
		MaxBlockFrames:  maxBlockFrames,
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

	pluginID := cfg.PluginID
	if pluginID == "" && formatName != netpluginhost.PluginFormatVST2 {
		// Single-plugin CLAP/VST3 modules may be loaded without an explicit
		// selection ID. Report the ID of the class the plugin actually
		// selected so callers can address it later.
		pluginID = desc.SourceID
	}

	instance := &PluginInstance{
		host:            host,
		name:            desc.Name,
		format:          formatName,
		pluginID:        pluginID,
		vendor:          desc.Vendor,
		inputs:          desc.Inputs,
		outputs:         desc.Outputs,
		sampleRate:      cfg.Audio.SampleRate,
		framesPerPacket: cfg.Audio.FramesPerPacket,
		changes:         newParamChangeQueue(DefaultParamChangeQueueSize),
	}
	instance.rebuildParamSnapshotLocked()
	return instance, nil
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
// response. Static identity comes from the selected plugin and lifecycle;
// dynamic capabilities and latency/tail are read from the live Hosted so
// restarts or rescans that update them are reflected. Unknown latency/tail
// (Hosted Latency/Tail ok=false) is represented by omitted/nil pointers,
// distinct from a known zero.
func (p *PluginInstance) Info() *netpluginhost.InstanceInfo {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.host == nil {
		return nil
	}
	desc := p.host.Describe()
	if desc.Inputs < 0 {
		desc.Inputs = 0
	}
	if desc.Outputs < 0 {
		desc.Outputs = 0
	}
	p.inputs, p.outputs = desc.Inputs, desc.Outputs
	name := desc.Name
	if name == "" {
		name = p.name
	}
	vendor := desc.Vendor
	if vendor == "" {
		vendor = p.vendor
	}
	pluginID := p.pluginID
	if pluginID == "" && p.format != netpluginhost.PluginFormatVST2 && desc.SourceID != "" {
		pluginID = desc.SourceID
	}
	info := &netpluginhost.InstanceInfo{
		Name:            name,
		Inputs:          desc.Inputs,
		Outputs:         desc.Outputs,
		Format:          p.format,
		PluginID:        pluginID,
		Vendor:          vendor,
		SampleRate:      p.sampleRate,
		FramesPerPacket: p.framesPerPacket,
		State:           netpluginhost.InstanceStateCreated,
	}
	if p.host.CanReceiveMIDI() {
		info.MidiIn = 1
	}
	if p.host.CanSendMIDI() {
		info.MidiOut = 1
	}
	if latency, ok := p.host.Latency(); ok {
		value := latency
		info.LatencySamples = &value
	}
	if tail, ok := p.host.Tail(); ok {
		value := tail
		info.TailSamples = &value
	}
	info.SampleFormats = []string{"float32"}
	if p.host.SupportsDouble() {
		info.SampleFormats = append(info.SampleFormats, "float64")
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
	_, err := p.ProcessFloatWithMIDI(frames, inputs, outputs, nil)
	return err
}

// ProcessFloatWithMIDI processes one float32 planar block with MIDI events.
// Input events use sample offsets relative to the processed block; output
// events use the same offset convention. Invalid input frames are clamped to
// the block range and empty payloads are discarded so plugin adapters never
// see an out-of-range event. The returned output slice is owned by the plugin
// adapter and is only valid until the next process call, so callers must copy
// any data they need before processing another block. ProcessFloatWithMIDI
// holds the instance read lock for the whole plugin call and collects output
// parameter changes before returning.
func (p *PluginInstance) ProcessFloatWithMIDI(frames int, inputs, outputs [][]float32, events []pluginhost.MIDIEvent) ([]pluginhost.MIDIEvent, error) {
	if p == nil {
		return nil, ErrInstanceClosed
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.host == nil {
		return nil, ErrInstanceClosed
	}
	if frames <= 0 {
		return nil, fmt.Errorf("%w: frames must be positive", ErrInvalidAudioBuffer)
	}
	if len(inputs) != p.inputs {
		return nil, fmt.Errorf("%w: got %d input channels, want %d", ErrInvalidAudioBuffer, len(inputs), p.inputs)
	}
	if len(outputs) != p.outputs {
		return nil, fmt.Errorf("%w: got %d output channels, want %d", ErrInvalidAudioBuffer, len(outputs), p.outputs)
	}
	for channel := 0; channel < p.inputs; channel++ {
		if len(inputs[channel]) < frames {
			return nil, fmt.Errorf("%w: input channel %d has %d frames, want %d",
				ErrInvalidAudioBuffer, channel, len(inputs[channel]), frames)
		}
	}
	for channel := 0; channel < p.outputs; channel++ {
		if len(outputs[channel]) < frames {
			return nil, fmt.Errorf("%w: output channel %d has %d frames, want %d",
				ErrInvalidAudioBuffer, channel, len(outputs[channel]), frames)
		}
	}
	sanitized := sanitizeMIDIEvents(frames, events)
	out, err := p.host.ProcessFloat(frames, inputs, outputs, sanitized)
	if err != nil {
		return nil, fmt.Errorf("process plugin: %w", err)
	}
	p.collectOutputParameterChanges()
	return out, nil
}

// sanitizeMIDIEvents clamps out-of-range input event frames and discards
// empty payloads. It returns the original slice when no adjustment is needed
// so the normal audio/MIDI path does not allocate.
func sanitizeMIDIEvents(frames int, events []pluginhost.MIDIEvent) []pluginhost.MIDIEvent {
	if len(events) == 0 {
		return nil
	}
	needsCopy := false
	for _, event := range events {
		if len(event.Data) == 0 || event.Frame < 0 || int(event.Frame) >= frames {
			needsCopy = true
			break
		}
	}
	if !needsCopy {
		return events
	}
	out := make([]pluginhost.MIDIEvent, 0, len(events))
	for _, event := range events {
		if len(event.Data) == 0 {
			continue
		}
		frame := event.Frame
		if frame < 0 {
			frame = 0
		}
		if int(frame) >= frames {
			frame = int32(frames - 1)
		}
		out = append(out, pluginhost.MIDIEvent{Frame: frame, Data: event.Data})
	}
	return out
}

func (p *PluginInstance) audioChannelCounts() (inputs, outputs int) {
	if p == nil {
		return 0, 0
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.inputs, p.outputs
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
