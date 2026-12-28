package proto

import (
	"math"
	"strings"
)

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
	Format PluginFormat `json:"format"`
	ID     string       `json:"id,omitempty"`
	Path   string       `json:"path,omitempty"`
}

func (p *PluginSelection) validate() *Error {
	if p == nil {
		return invalid("plugin selection is required")
	}
	if !p.Format.valid() {
		return invalid("plugin.format must be vst2, vst3, or clap")
	}
	if strings.TrimSpace(p.ID) == "" && strings.TrimSpace(p.Path) == "" {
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
	Plugin     PluginSelection `json:"plugin"`
	SampleRate uint32          `json:"sampleRate,omitempty"`
	Channels   AudioPorts      `json:"channels,omitempty"`
	Target     *InstanceTarget `json:"target,omitempty"`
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
	InstanceID  string        `json:"instanceId"`
	NodeID      string        `json:"nodeId,omitempty"`
	Environment *Environment  `json:"environment,omitempty"`
	UDPEndpoint *UDPEndpoint  `json:"udpEndpoint,omitempty"`
	Ports       AudioPorts    `json:"ports,omitempty"`
	State       InstanceState `json:"state,omitempty"`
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
	Channels        uint16      `json:"channels,omitempty"`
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
	return nil
}

// ConnectionInfo is the success result payload for connection.create.
type ConnectionInfo struct {
	ConnectionID string      `json:"connectionId"`
	StreamID     uint64      `json:"streamId"`
	State        StreamState `json:"state,omitempty"`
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
	Media           MediaType    `json:"media"`
	Channels        uint16       `json:"channels,omitempty"`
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
	if !s.Media.valid() {
		return invalid("stream.open.media must be audio or midi")
	}
	if s.Media == MediaAudio && s.Channels == 0 {
		return invalid("stream.open.channels must be positive for audio")
	}
	if s.SampleRate == 0 {
		return invalid("stream.open.sampleRate must be positive")
	}
	if s.FramesPerPacket == 0 {
		return invalid("stream.open.framesPerPacket must be positive")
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

// StreamStart is the stream.start request payload.
type StreamStart struct {
	StreamID uint64 `json:"streamId"`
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
	StreamID uint64      `json:"streamId"`
	State    StreamState `json:"state,omitempty"`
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
	if math.IsNaN(e.Value) || math.IsInf(e.Value, 0) {
		return invalid("event.param_changed.value must be finite")
	}
	return nil
}
