package proto

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"

	"github.com/nyarla/plugwith/network/audio"
)

const (
	sampleFormatFloat32 = "float32"
	sampleFormatFloat64 = "float64"
)

func validParameterID(id string) bool {
	prefix, value, ok := strings.Cut(id, ":")
	if !ok || (prefix != "index" && prefix != "id") || value == "" {
		return false
	}
	if len(value) > 1 && value[0] == '0' {
		return false
	}
	for i := 0; i < len(value); i++ {
		if value[i] < '0' || value[i] > '9' {
			return false
		}
	}
	if _, err := strconv.ParseUint(value, 10, 32); err != nil {
		return false
	}
	return true
}

func validateNormalizedValue(v float64, field string) *Error {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1 {
		return invalid("%s must be finite and between 0 and 1", field)
	}
	return nil
}

func validateAudioPacketSize(frames uint16, channels uint16) *Error {
	if frames == 0 || channels == 0 {
		return nil
	}
	size := uint64(audio.HeaderSize) + uint64(frames)*uint64(channels)*uint64(audio.SampleBytes)
	if size > uint64(audio.MaxPacketSize) {
		return invalid("framesPerPacket %d with %d channels exceeds maximum packet size %d",
			frames, channels, audio.MaxPacketSize)
	}
	return nil
}

func validateAudioChannelLimits(frames uint16, in, out uint16) *Error {
	if err := validateAudioPacketSize(frames, in); err != nil {
		return err
	}
	if err := validateAudioPacketSize(frames, out); err != nil {
		return err
	}
	return nil
}

// UDPEndpoint is a host/port pair used by a UDP media stream.
type UDPEndpoint struct {
	Host string `json:"host"`
	Port uint16 `json:"port"`
}

func (e *UDPEndpoint) validate() *Error {
	if e == nil {
		return invalid("endpoint is required")
	}
	if strings.TrimSpace(e.Host) == "" {
		return invalid("endpoint.host is required")
	}
	if e.Port == 0 {
		return invalid("endpoint.port must be between 1 and 65535")
	}
	return nil
}

// CatalogEntry describes one plugin exposed by an agent.
//
// PWN-001 fixes ID as an optional stable catalog identifier: it is always empty
// for VST2 and may be populated for VST3/CLAP; name is display-only; path is the
// exact configured allowlist path used for selection matching.
type CatalogEntry struct {
	ID     string       `json:"id,omitempty"`
	Format PluginFormat `json:"format"`
	Name   string       `json:"name,omitempty"`
	Path   string       `json:"path,omitempty"`
}

func (e *CatalogEntry) validate() *Error {
	if e == nil {
		return invalid("catalog entry is required")
	}
	if !e.Format.valid() {
		return invalid("catalog entry format must be vst2, vst3, or clap")
	}
	if e.Format == FormatVST2 && e.ID != "" {
		return invalid("catalog entry for vst2 must not include id")
	}
	if strings.TrimSpace(e.ID) == "" && strings.TrimSpace(e.Path) == "" {
		return invalid("catalog entry requires id or path")
	}
	return nil
}

// Environment identifies an execution environment.
type Environment struct {
	ID         string `json:"id,omitempty"`
	OS         string `json:"os,omitempty"`
	Arch       string `json:"arch,omitempty"`
	Runtime    string `json:"runtime,omitempty"`
	WinePrefix string `json:"winePrefix,omitempty"`
}

func (e *Environment) validate() *Error {
	if e == nil {
		return invalid("environment is required")
	}
	if strings.TrimSpace(e.ID) == "" &&
		strings.TrimSpace(e.OS) == "" &&
		strings.TrimSpace(e.Runtime) == "" &&
		strings.TrimSpace(e.WinePrefix) == "" {
		return invalid("environment must identify at least one attribute")
	}
	return nil
}

// AudioPorts describes channel/port counts for an instance or connection.
type AudioPorts struct {
	AudioIn  int `json:"audioIn,omitempty"`
	AudioOut int `json:"audioOut,omitempty"`
	MidiIn   int `json:"midiIn,omitempty"`
	MidiOut  int `json:"midiOut,omitempty"`
}

func (p *AudioPorts) validate() *Error {
	if p == nil {
		return invalid("ports are required")
	}
	if p.AudioIn < 0 || p.AudioOut < 0 || p.MidiIn < 0 || p.MidiOut < 0 {
		return invalid("port counts must not be negative")
	}
	return nil
}

// Hello is the hello request payload sent by a node to the daemon.
type Hello struct {
	Role         NodeRole       `json:"role"`
	Name         string         `json:"name,omitempty"`
	Capabilities []string       `json:"capabilities,omitempty"`
	UDPEndpoint  *UDPEndpoint   `json:"udpEndpoint,omitempty"`
	Catalog      []CatalogEntry `json:"catalog,omitempty"`
}

func (h *Hello) validate() *Error {
	if h == nil {
		return invalid("hello payload is required")
	}
	if !h.Role.valid() {
		return invalid("hello.role must be ctl or agent")
	}
	if h.UDPEndpoint != nil {
		if err := h.UDPEndpoint.validate(); err != nil {
			return invalid("hello.udpEndpoint: %s", err.Message)
		}
	}
	for i := range h.Catalog {
		if err := h.Catalog[i].validate(); err != nil {
			return invalid("hello.catalog[%d]: %s", i, err.Message)
		}
	}
	return nil
}

// Welcome is the success result payload returned in response to hello.
type Welcome struct {
	NodeID       string   `json:"nodeId"`
	DaemonID     string   `json:"daemonId,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
}

func (w *Welcome) validate() *Error {
	if w == nil {
		return invalid("welcome result is required")
	}
	if strings.TrimSpace(w.NodeID) == "" {
		return invalid("welcome.nodeId is required")
	}
	return nil
}

// Heartbeat is the heartbeat request payload.
type Heartbeat struct {
	NodeID        string  `json:"nodeId,omitempty"`
	ActiveStreams int     `json:"activeStreams,omitempty"`
	Load          float64 `json:"load,omitempty"`
}

func (h *Heartbeat) validate() *Error {
	if h == nil {
		return invalid("heartbeat payload is required")
	}
	if h.ActiveStreams < 0 {
		return invalid("heartbeat.activeStreams must not be negative")
	}
	if math.IsNaN(h.Load) || math.IsInf(h.Load, 0) || h.Load < 0 {
		return invalid("heartbeat.load must be a non-negative finite number")
	}
	return nil
}

// HeartbeatAck is the success result payload for heartbeat.
type HeartbeatAck struct {
	ActiveStreams int `json:"activeStreams,omitempty"`
}

func (h *HeartbeatAck) validate() *Error {
	if h == nil {
		return invalid("heartbeat.ack result is required")
	}
	if h.ActiveStreams < 0 {
		return invalid("heartbeat.ack.activeStreams must not be negative")
	}
	return nil
}

// SessionCreate is the session.create request payload.
type SessionCreate struct {
	SampleRate uint32 `json:"sampleRate"`
	Name       string `json:"name,omitempty"`
}

func (s *SessionCreate) validate() *Error {
	if s == nil {
		return invalid("session.create payload is required")
	}
	if s.SampleRate == 0 {
		return invalid("session.create.sampleRate must be positive")
	}
	return nil
}

// SessionCreated is the success result payload for session.create.
type SessionCreated struct {
	SessionID string       `json:"sessionId"`
	State     SessionState `json:"state,omitempty"`
}

func (s *SessionCreated) validate() *Error {
	if s == nil {
		return invalid("session.create result is required")
	}
	if strings.TrimSpace(s.SessionID) == "" {
		return invalid("session.create result sessionId is required")
	}
	if s.State != "" && !s.State.valid() {
		return invalid("session.create result has invalid state %q", s.State)
	}
	return nil
}

// SessionClose is the session.close request payload.
type SessionClose struct {
	Reason string `json:"reason,omitempty"`
}

func (s *SessionClose) validate() *Error {
	if s == nil {
		return invalid("session.close payload is required")
	}
	return nil
}

// SessionClosed is the success result payload for session.close.
type SessionClosed struct {
	SessionID string       `json:"sessionId,omitempty"`
	State     SessionState `json:"state,omitempty"`
}

func (s *SessionClosed) validate() *Error {
	if s == nil {
		return invalid("session.close result is required")
	}
	if s.State != "" && !s.State.valid() {
		return invalid("session.close result has invalid state %q", s.State)
	}
	return nil
}

// PluginSelection identifies a plugin selected from an agent catalog.
//
// PWN-001 fixes the selection contract: format may be empty to resolve one
// unique catalog entry; path and ID are matched exactly and at least one is
// required; a non-empty ID with format=vst2 is rejected as invalid_message;
// zero matches return plugin_not_found and multiple matches invalid_message.
type PluginSelection struct {
	Format PluginFormat `json:"format,omitempty"`
	ID     string       `json:"id,omitempty"`
	Path   string       `json:"path,omitempty"`
}

func (p *PluginSelection) validate() *Error {
	if p == nil {
		return invalid("plugin selection is required")
	}
	if p.Format != "" && !p.Format.valid() {
		return invalid("plugin.format must be vst2, vst3, or clap")
	}
	if p.Path != "" {
		if strings.TrimSpace(p.Path) == "" {
			return invalid("plugin.path must not be empty")
		}
		if strings.ContainsRune(p.Path, '\x00') {
			return invalid("plugin.path must not contain NUL")
		}
	}
	if p.ID != "" && strings.TrimSpace(p.ID) == "" {
		return invalid("plugin.id must not be empty")
	}
	if p.Format == FormatVST2 && p.ID != "" {
		return invalid("plugin.id is not allowed for vst2")
	}
	if p.ID == "" && p.Path == "" {
		return invalid("plugin requires id or path")
	}
	return nil
}

// InstanceTarget optionally narrows the execution target for instance.create.
type InstanceTarget struct {
	NodeID      string       `json:"nodeId,omitempty"`
	Environment *Environment `json:"environment,omitempty"`
}

func (t *InstanceTarget) validate() *Error {
	if t == nil {
		return invalid("target is required")
	}
	if strings.TrimSpace(t.NodeID) == "" && t.Environment == nil {
		return invalid("target requires nodeId or environment")
	}
	if t.Environment != nil {
		if err := t.Environment.validate(); err != nil {
			return invalid("target.environment: %s", err.Message)
		}
	}
	return nil
}

// InstanceCreate is the instance.create request payload.
//
// PWN-001 adds optional framesPerPacket and treats zero channel fields as
// unconstrained; nonzero requested ports are checked against the real plugin
// layout after loading instead of the agent's configured channel count.
type InstanceCreate struct {
	Plugin          PluginSelection `json:"plugin"`
	SampleRate      uint32          `json:"sampleRate,omitempty"`
	FramesPerPacket uint16          `json:"framesPerPacket,omitempty"`
	Channels        AudioPorts      `json:"channels,omitempty"`
	Target          *InstanceTarget `json:"target,omitempty"`
}

func (i *InstanceCreate) validate() *Error {
	if i == nil {
		return invalid("instance.create payload is required")
	}
	if err := i.Plugin.validate(); err != nil {
		return invalid("instance.create.plugin: %s", err.Message)
	}
	if err := i.Channels.validate(); err != nil {
		return invalid("instance.create.channels: %s", err.Message)
	}
	if i.Target != nil {
		if err := i.Target.validate(); err != nil {
			return invalid("instance.create.target: %s", err.Message)
		}
	}
	return nil
}

// InstanceInfo is the success result payload for instance.create.
//
// PWN-001 adds format, name, vendor, pluginId, latencySamples, tailSamples,
// sampleFormats, sampleRate, and framesPerPacket while keeping the existing PoC
// fields. New producers populate all required metadata; latency/tail unknown is
// omitted (tail -1 means infinite) for backward-compatible decoding.
type InstanceInfo struct {
	InstanceID      string        `json:"instanceId"`
	NodeID          string        `json:"nodeId,omitempty"`
	Environment     *Environment  `json:"environment,omitempty"`
	UDPEndpoint     *UDPEndpoint  `json:"udpEndpoint,omitempty"`
	Ports           AudioPorts    `json:"ports,omitempty"`
	Format          PluginFormat  `json:"format,omitempty"`
	Name            string        `json:"name,omitempty"`
	Vendor          string        `json:"vendor,omitempty"`
	PluginID        string        `json:"pluginId,omitempty"`
	LatencySamples  *int          `json:"latencySamples,omitempty"`
	TailSamples     *int          `json:"tailSamples,omitempty"`
	SampleFormats   []string      `json:"sampleFormats,omitempty"`
	SampleRate      uint32        `json:"sampleRate,omitempty"`
	FramesPerPacket uint16        `json:"framesPerPacket,omitempty"`
	State           InstanceState `json:"state,omitempty"`
}

func (i *InstanceInfo) validate() *Error {
	if i == nil {
		return invalid("instance.create result is required")
	}
	if strings.TrimSpace(i.InstanceID) == "" {
		return invalid("instance.create result instanceId is required")
	}
	if i.Environment != nil {
		if err := i.Environment.validate(); err != nil {
			return invalid("instance.create result environment: %s", err.Message)
		}
	}
	if i.UDPEndpoint != nil {
		if err := i.UDPEndpoint.validate(); err != nil {
			return invalid("instance.create result udpEndpoint: %s", err.Message)
		}
	}
	if err := i.Ports.validate(); err != nil {
		return invalid("instance.create result ports: %s", err.Message)
	}
	if i.Format != "" && !i.Format.valid() {
		return invalid("instance.create result format must be vst2, vst3, or clap")
	}
	if i.Format == FormatVST2 && i.PluginID != "" {
		return invalid("instance.create result pluginId must be empty for vst2")
	}
	if i.LatencySamples != nil && *i.LatencySamples < 0 {
		return invalid("instance.create result latencySamples must not be negative")
	}
	if i.TailSamples != nil && *i.TailSamples < -1 {
		return invalid("instance.create result tailSamples must be -1 or greater")
	}
	if len(i.SampleFormats) > 0 {
		seen := make(map[string]struct{}, len(i.SampleFormats))
		hasFloat32 := false
		for _, format := range i.SampleFormats {
			switch format {
			case sampleFormatFloat32:
				hasFloat32 = true
			case sampleFormatFloat64:
			default:
				return invalid("instance.create result has unknown sample format %q", format)
			}
			if _, exists := seen[format]; exists {
				return invalid("instance.create result sampleFormats contains duplicate %q", format)
			}
			seen[format] = struct{}{}
		}
		if !hasFloat32 {
			return invalid("instance.create result sampleFormats must include float32")
		}
	}
	if i.State != "" && !i.State.valid() {
		return invalid("instance.create result has invalid state %q", i.State)
	}
	return nil
}

// InstanceDestroy is the instance.destroy request payload.
type InstanceDestroy struct {
	InstanceID string `json:"instanceId"`
}

func (i *InstanceDestroy) validate() *Error {
	if i == nil {
		return invalid("instance.destroy payload is required")
	}
	if strings.TrimSpace(i.InstanceID) == "" {
		return invalid("instance.destroy.instanceId is required")
	}
	return nil
}

// InstanceDestroyed is the success result payload for instance.destroy.
type InstanceDestroyed struct {
	InstanceID string        `json:"instanceId,omitempty"`
	State      InstanceState `json:"state,omitempty"`
}

func (i *InstanceDestroyed) validate() *Error {
	if i == nil {
		return invalid("instance.destroy result is required")
	}
	if i.State != "" && !i.State.valid() {
		return invalid("instance.destroy result has invalid state %q", i.State)
	}
	return nil
}

// EndpointRef identifies a control client or instance endpoint in a connection.
type EndpointRef struct {
	NodeID     string `json:"nodeId,omitempty"`
	InstanceID string `json:"instanceId,omitempty"`
	Port       string `json:"port,omitempty"`
}

func (e *EndpointRef) validate() *Error {
	if e == nil {
		return invalid("endpoint reference is required")
	}
	if strings.TrimSpace(e.NodeID) == "" && strings.TrimSpace(e.InstanceID) == "" {
		return invalid("endpoint reference requires nodeId or instanceId")
	}
	return nil
}

// ConnectionCreate is the connection.create request payload.
//
// PWN-001 adds media (omitted/empty means audio) and independent audioIn/
// audioOut channels. Omitted differs from explicit zero for one-directional
// streams; legacy symmetric channels remains supported. MIDI requires audio
// channels zero and explicit sampleRate/framesPerPacket.
type ConnectionCreate struct {
	Source          EndpointRef `json:"source"`
	Destination     EndpointRef `json:"destination"`
	Media           MediaType   `json:"media,omitempty"`
	Channels        uint16      `json:"channels,omitempty"`
	AudioIn         *uint16     `json:"audioIn,omitempty"`
	AudioOut        *uint16     `json:"audioOut,omitempty"`
	SampleRate      uint32      `json:"sampleRate,omitempty"`
	FramesPerPacket uint16      `json:"framesPerPacket,omitempty"`
}

func (c *ConnectionCreate) validate() *Error {
	if c == nil {
		return invalid("connection.create payload is required")
	}
	if err := c.Source.validate(); err != nil {
		return invalid("connection.create.source: %s", err.Message)
	}
	if err := c.Destination.validate(); err != nil {
		return invalid("connection.create.destination: %s", err.Message)
	}
	media := c.Media
	if media == "" {
		media = MediaAudio
	}
	if !media.valid() {
		return invalid("connection.create.media must be audio or midi")
	}
	if media == MediaMIDI {
		if c.Channels != 0 ||
			(c.AudioIn != nil && *c.AudioIn != 0) ||
			(c.AudioOut != nil && *c.AudioOut != 0) {
			return invalid("connection.create MIDI stream requires zero audio channels")
		}
		if c.SampleRate == 0 {
			return invalid("connection.create.sampleRate must be positive for midi")
		}
		if c.FramesPerPacket == 0 {
			return invalid("connection.create.framesPerPacket must be positive for midi")
		}
		return nil
	}
	var in, out uint16
	validateMTU := true
	if c.AudioIn != nil || c.AudioOut != nil {
		if c.AudioIn == nil || c.AudioOut == nil {
			return invalid("connection.create.audioIn and audioOut must be specified together")
		}
		in, out = *c.AudioIn, *c.AudioOut
		if in == 0 && out == 0 {
			return invalid("connection.create audio stream requires at least one channel")
		}
		if c.Channels != 0 && (c.Channels != in || c.Channels != out) {
			return invalid("connection.create.channels %d does not match audioIn %d / audioOut %d",
				c.Channels, in, out)
		}
	} else if c.Channels != 0 {
		in, out = c.Channels, c.Channels
	} else {
		// Channel counts are resolved by the daemon from the destination or
		// source instance's real ports; validate the MTU after resolution.
		validateMTU = false
	}
	if validateMTU {
		frames := c.FramesPerPacket
		if frames == 0 {
			frames = audio.FramesPerPacket
		}
		if err := validateAudioChannelLimits(frames, in, out); err != nil {
			return err
		}
	}
	return nil
}

// ConnectionInfo is the success result payload for connection.create.
// StartSamplePos is the instance-wide sample position at which both source and
// destination streams begin. It is zero for the first stream and may be
// omitted by older nodes.
type ConnectionInfo struct {
	ConnectionID   string      `json:"connectionId"`
	StreamID       uint64      `json:"streamId"`
	State          StreamState `json:"state,omitempty"`
	StartSamplePos uint64      `json:"startSamplePos,omitempty"`
}

func (c *ConnectionInfo) validate() *Error {
	if c == nil {
		return invalid("connection.create result is required")
	}
	if strings.TrimSpace(c.ConnectionID) == "" {
		return invalid("connection.create result connectionId is required")
	}
	if c.StreamID == 0 {
		return invalid("connection.create result streamId must be non-zero")
	}
	if c.State != "" && !c.State.valid() {
		return invalid("connection.create result has invalid state %q", c.State)
	}
	return nil
}

// ConnectionRemove is the connection.remove request payload.
type ConnectionRemove struct {
	ConnectionID string `json:"connectionId"`
}

func (c *ConnectionRemove) validate() *Error {
	if c == nil {
		return invalid("connection.remove payload is required")
	}
	if strings.TrimSpace(c.ConnectionID) == "" {
		return invalid("connection.remove.connectionId is required")
	}
	return nil
}

// ConnectionRemoved is the success result payload for connection.remove.
type ConnectionRemoved struct {
	ConnectionID string `json:"connectionId,omitempty"`
}

func (c *ConnectionRemoved) validate() *Error {
	if c == nil {
		return invalid("connection.remove result is required")
	}
	return nil
}

// StreamOpen is the stream.open request payload.
//
// PWN-001 adds independent audioIn/audioOut with the same omission semantics as
// ConnectionCreate, keeps legacy channels as the symmetric fallback, permits
// MIDI with zero audio channels, and validates per-stream framesPerPacket
// against MTU limits and the instance's real ports.
type StreamOpen struct {
	StreamID        uint64       `json:"streamId"`
	Media           MediaType    `json:"media,omitempty"`
	Channels        uint16       `json:"channels,omitempty"`
	AudioIn         *uint16      `json:"audioIn,omitempty"`
	AudioOut        *uint16      `json:"audioOut,omitempty"`
	SampleRate      uint32       `json:"sampleRate"`
	FramesPerPacket uint16       `json:"framesPerPacket"`
	SendEndpoint    *UDPEndpoint `json:"sendEndpoint,omitempty"`
	ReceiveEndpoint *UDPEndpoint `json:"receiveEndpoint,omitempty"`
}

func (s *StreamOpen) validate() *Error {
	if s == nil {
		return invalid("stream.open payload is required")
	}
	if s.StreamID == 0 {
		return invalid("stream.open.streamId must be non-zero")
	}
	media := s.Media
	if media == "" {
		media = MediaAudio
	}
	if !media.valid() {
		return invalid("stream.open.media must be audio or midi")
	}
	if s.SampleRate == 0 {
		return invalid("stream.open.sampleRate must be positive")
	}
	if s.FramesPerPacket == 0 {
		return invalid("stream.open.framesPerPacket must be positive")
	}
	if media == MediaMIDI {
		if s.Channels != 0 ||
			(s.AudioIn != nil && *s.AudioIn != 0) ||
			(s.AudioOut != nil && *s.AudioOut != 0) {
			return invalid("stream.open MIDI stream requires zero audio channels")
		}
	} else if s.AudioIn != nil || s.AudioOut != nil {
		if s.AudioIn == nil || s.AudioOut == nil {
			return invalid("stream.open.audioIn and audioOut must be specified together")
		}
		in, out := *s.AudioIn, *s.AudioOut
		if in == 0 && out == 0 {
			return invalid("stream.open audio stream requires at least one channel")
		}
		if s.Channels != 0 && (s.Channels != in || s.Channels != out) {
			return invalid("stream.open.channels %d does not match audioIn %d / audioOut %d",
				s.Channels, in, out)
		}
		if err := validateAudioChannelLimits(s.FramesPerPacket, in, out); err != nil {
			return err
		}
	} else {
		if s.Channels == 0 {
			return invalid("stream.open.channels must be positive for audio")
		}
		if err := validateAudioChannelLimits(s.FramesPerPacket, s.Channels, s.Channels); err != nil {
			return err
		}
	}
	if s.SendEndpoint != nil {
		if err := s.SendEndpoint.validate(); err != nil {
			return invalid("stream.open.sendEndpoint: %s", err.Message)
		}
	}
	if s.ReceiveEndpoint != nil {
		if err := s.ReceiveEndpoint.validate(); err != nil {
			return invalid("stream.open.receiveEndpoint: %s", err.Message)
		}
	}
	return nil
}

// StreamStart is the stream.start request payload. StartSamplePos is an
// optional instance-wide start position supplied by the daemon to the source
// endpoint after the destination stream has started. When omitted the source
// uses its configured start position (zero by default).
type StreamStart struct {
	StreamID       uint64  `json:"streamId"`
	StartSamplePos *uint64 `json:"startSamplePos,omitempty"`
}

func (s *StreamStart) validate() *Error {
	if s == nil {
		return invalid("stream.start payload is required")
	}
	if s.StreamID == 0 {
		return invalid("stream.start.streamId must be non-zero")
	}
	return nil
}

// StreamClose is the stream.close request payload.
type StreamClose struct {
	StreamID uint64 `json:"streamId"`
	Reason   string `json:"reason,omitempty"`
}

func (s *StreamClose) validate() *Error {
	if s == nil {
		return invalid("stream.close payload is required")
	}
	if s.StreamID == 0 {
		return invalid("stream.close.streamId must be non-zero")
	}
	return nil
}

// StreamOpenResult is the success result payload for stream.open.
type StreamOpenResult struct {
	StreamID uint64      `json:"streamId"`
	State    StreamState `json:"state,omitempty"`
}

func (s *StreamOpenResult) validate() *Error {
	if s == nil {
		return invalid("stream.open result is required")
	}
	if s.StreamID == 0 {
		return invalid("stream.open result streamId must be non-zero")
	}
	if s.State != "" && !s.State.valid() {
		return invalid("stream.open result has invalid state %q", s.State)
	}
	return nil
}

// StreamStartResult is the success result payload for stream.start.
type StreamStartResult struct {
	StreamID       uint64      `json:"streamId"`
	State          StreamState `json:"state,omitempty"`
	StartSamplePos uint64      `json:"startSamplePos,omitempty"`
}

func (s *StreamStartResult) validate() *Error {
	if s == nil {
		return invalid("stream.start result is required")
	}
	if s.StreamID == 0 {
		return invalid("stream.start result streamId must be non-zero")
	}
	if s.State != "" && !s.State.valid() {
		return invalid("stream.start result has invalid state %q", s.State)
	}
	return nil
}

// StreamCloseResult is the success result payload for stream.close.
type StreamCloseResult struct {
	StreamID uint64      `json:"streamId"`
	State    StreamState `json:"state,omitempty"`
}

func (s *StreamCloseResult) validate() *Error {
	if s == nil {
		return invalid("stream.close result is required")
	}
	if s.StreamID == 0 {
		return invalid("stream.close result streamId must be non-zero")
	}
	if s.State != "" && !s.State.valid() {
		return invalid("stream.close result has invalid state %q", s.State)
	}
	return nil
}

// EventInstanceLost is the event.instance_lost payload.
type EventInstanceLost struct {
	InstanceID string    `json:"instanceId"`
	Code       ErrorCode `json:"code,omitempty"`
	Message    string    `json:"message,omitempty"`
}

func (e *EventInstanceLost) validate() *Error {
	if e == nil {
		return invalid("event.instance_lost payload is required")
	}
	if strings.TrimSpace(e.InstanceID) == "" {
		return invalid("event.instance_lost.instanceId is required")
	}
	if e.Code != "" && !e.Code.Valid() {
		return invalid("event.instance_lost has unknown error code %q", e.Code)
	}
	return nil
}

// EventStreamState is the event.stream_state payload.
type EventStreamState struct {
	StreamID        uint64      `json:"streamId"`
	State           StreamState `json:"state"`
	Error           *Error      `json:"error,omitempty"`
	PacketsReceived uint64      `json:"packetsReceived,omitempty"`
	PacketsLost     uint64      `json:"packetsLost,omitempty"`
}

func (e *EventStreamState) validate() *Error {
	if e == nil {
		return invalid("event.stream_state payload is required")
	}
	if e.StreamID == 0 {
		return invalid("event.stream_state.streamId must be non-zero")
	}
	if !e.State.valid() {
		return invalid("event.stream_state.state is invalid")
	}
	if e.Error != nil {
		if err := e.Error.validate(); err != nil {
			return invalid("event.stream_state.error: %s", err.Message)
		}
	}
	return nil
}

// EventParamChanged is the event.param_changed payload.
//
// PWN-001 fixes parameterId encoding (index:<n> for VST2, id:<n> for VST3/CLAP)
// and the event flow: only plugin-originated output parameter changes are
// emitted (never host param.set echoes), with optional index/display fields.
type EventParamChanged struct {
	InstanceID  string  `json:"instanceId"`
	ParameterID string  `json:"parameterId"`
	Value       float64 `json:"value"`
	Index       *int    `json:"index,omitempty"`
	Display     string  `json:"display,omitempty"`
}

func (e *EventParamChanged) UnmarshalJSON(data []byte) error {
	type rawEventParamChanged struct {
		InstanceID  string   `json:"instanceId"`
		ParameterID string   `json:"parameterId"`
		Value       *float64 `json:"value"`
		Index       *int     `json:"index"`
		Display     string   `json:"display"`
	}
	var raw rawEventParamChanged
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if raw.Value == nil {
		return invalid("event.param_changed.value is required")
	}
	*e = EventParamChanged{
		InstanceID:  raw.InstanceID,
		ParameterID: raw.ParameterID,
		Value:       *raw.Value,
		Index:       raw.Index,
		Display:     raw.Display,
	}
	return nil
}

func (e *EventParamChanged) validate() *Error {
	if e == nil {
		return invalid("event.param_changed payload is required")
	}
	if strings.TrimSpace(e.InstanceID) == "" {
		return invalid("event.param_changed.instanceId is required")
	}
	if strings.TrimSpace(e.ParameterID) == "" {
		return invalid("event.param_changed.parameterId is required")
	}
	// Legacy PoC events may carry non-canonical parameterId strings such as
	// "gain"; the control event keeps accepting non-empty IDs for backward
	// compatibility. Local IPC validates the canonical encoding in PWN-003.
	if math.IsNaN(e.Value) || math.IsInf(e.Value, 0) || e.Value < 0 || e.Value > 1 {
		return invalid("event.param_changed.value must be finite and between 0 and 1")
	}
	if e.Index != nil && *e.Index < 0 {
		return invalid("event.param_changed.index must not be negative")
	}
	return nil
}

// ParamList is the param.list request payload.
//
// PWN-001 fixes the control-plane parameter API: values are normalized [0, 1],
// parameterId is index:<n> for VST2 and id:<n> for VST3/CLAP, and parameter
// messages are scoped to a session and daemon-assigned instance.
type ParamList struct {
	InstanceID string `json:"instanceId"`
}

func (p *ParamList) validate() *Error {
	if p == nil {
		return invalid("param.list payload is required")
	}
	if strings.TrimSpace(p.InstanceID) == "" {
		return invalid("param.list.instanceId is required")
	}
	return nil
}

// ParamInfo describes one parameter in a param.list result.
type ParamInfo struct {
	Index        int     `json:"index"`
	ParameterID  string  `json:"parameterId"`
	Name         string  `json:"name"`
	ShortName    string  `json:"shortName"`
	Module       string  `json:"module"`
	Unit         string  `json:"unit"`
	Value        float64 `json:"value"`
	Display      string  `json:"display"`
	DefaultValue float64 `json:"defaultValue"`
	StepCount    int     `json:"stepCount"`
	Automatable  bool    `json:"automatable"`
	ReadOnly     bool    `json:"readOnly"`
}

func (p *ParamInfo) UnmarshalJSON(data []byte) error {
	type rawParamInfo struct {
		Index        *int     `json:"index"`
		ParameterID  string   `json:"parameterId"`
		Name         string   `json:"name"`
		ShortName    string   `json:"shortName"`
		Module       string   `json:"module"`
		Unit         string   `json:"unit"`
		Value        *float64 `json:"value"`
		Display      string   `json:"display"`
		DefaultValue *float64 `json:"defaultValue"`
		StepCount    int      `json:"stepCount"`
		Automatable  bool     `json:"automatable"`
		ReadOnly     bool     `json:"readOnly"`
	}
	var raw rawParamInfo
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if raw.Index == nil {
		return invalid("param info index is required")
	}
	if raw.Value == nil {
		return invalid("param info value is required")
	}
	if raw.DefaultValue == nil {
		return invalid("param info defaultValue is required")
	}
	*p = ParamInfo{
		Index:        *raw.Index,
		ParameterID:  raw.ParameterID,
		Name:         raw.Name,
		ShortName:    raw.ShortName,
		Module:       raw.Module,
		Unit:         raw.Unit,
		Value:        *raw.Value,
		Display:      raw.Display,
		DefaultValue: *raw.DefaultValue,
		StepCount:    raw.StepCount,
		Automatable:  raw.Automatable,
		ReadOnly:     raw.ReadOnly,
	}
	return nil
}

func (p *ParamInfo) validate() *Error {
	if p == nil {
		return invalid("param.list parameter info is required")
	}
	if p.Index < 0 {
		return invalid("param.list parameter index must not be negative")
	}
	if strings.TrimSpace(p.ParameterID) == "" {
		return invalid("param.list parameterId is required")
	}
	if !validParameterID(p.ParameterID) {
		return invalid("param.list parameterId %q has invalid syntax", p.ParameterID)
	}
	if err := validateNormalizedValue(p.Value, "param.list parameter value"); err != nil {
		return err
	}
	if err := validateNormalizedValue(p.DefaultValue, "param.list parameter defaultValue"); err != nil {
		return err
	}
	if p.StepCount < 0 {
		return invalid("param.list parameter stepCount must not be negative")
	}
	return nil
}

// ParamListResult is the success result payload for param.list.
type ParamListResult struct {
	InstanceID string      `json:"instanceId"`
	Parameters []ParamInfo `json:"parameters"`
}

func (p *ParamListResult) validate() *Error {
	if p == nil {
		return invalid("param.list result is required")
	}
	if strings.TrimSpace(p.InstanceID) == "" {
		return invalid("param.list result instanceId is required")
	}
	if p.Parameters == nil {
		return invalid("param.list result parameters is required")
	}
	prevIndex := -1
	for i := range p.Parameters {
		if err := p.Parameters[i].validate(); err != nil {
			return invalid("param.list result parameters[%d]: %s", i, err.Message)
		}
		if i > 0 && p.Parameters[i].Index <= prevIndex {
			return invalid("param.list result parameters must be sorted by ascending index")
		}
		prevIndex = p.Parameters[i].Index
	}
	return nil
}

// ParamGet is the param.get request payload. At least one of index and
// parameterId must be specified; index is a pointer so index 0 is distinct from
// an omitted index.
type ParamGet struct {
	InstanceID  string `json:"instanceId"`
	Index       *int   `json:"index,omitempty"`
	ParameterID string `json:"parameterId,omitempty"`
}

func (p *ParamGet) validate() *Error {
	if p == nil {
		return invalid("param.get payload is required")
	}
	if strings.TrimSpace(p.InstanceID) == "" {
		return invalid("param.get.instanceId is required")
	}
	if err := validateParamSelector(p.Index, p.ParameterID, "param.get"); err != nil {
		return err
	}
	return nil
}

// ParamSet is the param.set request payload. Value is required on the wire and
// must be a finite normalized value in [0, 1].
type ParamSet struct {
	InstanceID  string  `json:"instanceId"`
	Index       *int    `json:"index,omitempty"`
	ParameterID string  `json:"parameterId,omitempty"`
	Value       float64 `json:"value"`
}

func (p *ParamSet) UnmarshalJSON(data []byte) error {
	type rawParamSet struct {
		InstanceID  string          `json:"instanceId"`
		Index       *int            `json:"index"`
		ParameterID string          `json:"parameterId"`
		Value       json.RawMessage `json:"value"`
	}
	var raw rawParamSet
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	valueRaw := strings.TrimSpace(string(raw.Value))
	if valueRaw == "" || valueRaw == "null" {
		return invalid("param.set.value is required")
	}
	var value float64
	if err := json.Unmarshal([]byte(valueRaw), &value); err != nil {
		// A JSON number that overflows float64 (for example 1e309) is an
		// invalid parameter value rather than an envelope type error.
		if valueRaw[0] == '-' || (valueRaw[0] >= '0' && valueRaw[0] <= '9') {
			return &Error{
				Code:    ErrorCodeInvalidParameterValue,
				Message: "param.set.value must be finite and between 0 and 1",
			}
		}
		return err
	}
	*p = ParamSet{
		InstanceID:  raw.InstanceID,
		Index:       raw.Index,
		ParameterID: raw.ParameterID,
		Value:       value,
	}
	return nil
}

func (p *ParamSet) validate() *Error {
	if p == nil {
		return invalid("param.set payload is required")
	}
	if strings.TrimSpace(p.InstanceID) == "" {
		return invalid("param.set.instanceId is required")
	}
	if err := validateParamSelector(p.Index, p.ParameterID, "param.set"); err != nil {
		return err
	}
	if math.IsNaN(p.Value) || math.IsInf(p.Value, 0) || p.Value < 0 || p.Value > 1 {
		return &Error{
			Code:    ErrorCodeInvalidParameterValue,
			Message: "param.set.value must be finite and between 0 and 1",
		}
	}
	return nil
}

func validateParamSelector(index *int, parameterID string, msgType string) *Error {
	if index == nil && parameterID == "" {
		return invalid("%s requires index or parameterId", msgType)
	}
	if index != nil && *index < 0 {
		return invalid("%s.index must not be negative", msgType)
	}
	if parameterID != "" && !validParameterID(parameterID) {
		return invalid("%s.parameterId %q has invalid syntax", msgType, parameterID)
	}
	return nil
}

// ParamValue is the param.get and param.set success result payload.
type ParamValue struct {
	InstanceID  string  `json:"instanceId"`
	Index       int     `json:"index"`
	ParameterID string  `json:"parameterId"`
	Value       float64 `json:"value"`
	Display     string  `json:"display"`
}

func (p *ParamValue) UnmarshalJSON(data []byte) error {
	type rawParamValue struct {
		InstanceID  string   `json:"instanceId"`
		Index       *int     `json:"index"`
		ParameterID string   `json:"parameterId"`
		Value       *float64 `json:"value"`
		Display     string   `json:"display"`
	}
	var raw rawParamValue
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if raw.Index == nil {
		return invalid("parameter value index is required")
	}
	if raw.Value == nil {
		return invalid("parameter value is required")
	}
	*p = ParamValue{
		InstanceID:  raw.InstanceID,
		Index:       *raw.Index,
		ParameterID: raw.ParameterID,
		Value:       *raw.Value,
		Display:     raw.Display,
	}
	return nil
}

func (p *ParamValue) validate() *Error {
	if p == nil {
		return invalid("parameter value result is required")
	}
	if strings.TrimSpace(p.InstanceID) == "" {
		return invalid("parameter value instanceId is required")
	}
	if p.Index < 0 {
		return invalid("parameter value index must not be negative")
	}
	if strings.TrimSpace(p.ParameterID) == "" {
		return invalid("parameter value parameterId is required")
	}
	if !validParameterID(p.ParameterID) {
		return invalid("parameter value parameterId %q has invalid syntax", p.ParameterID)
	}
	if err := validateNormalizedValue(p.Value, "parameter value"); err != nil {
		return err
	}
	return nil
}
