// Package pluginHost implements the framed local control IPC and supervisor-side
// process handling shared between the agent supervisor and pluginHosts.
//
// PWN-001 fixes the extension contract for this local IPC in
// docs/network/spec.md (section "任意プラグイン実行・パラメータ・音声/MIDI ストリーム仕様
// （PWN-001 で確定）"): instance.create carries optional plugin selection and
// sampleRate/framesPerPacket, instance info reports real ports and metadata,
// stream.open supports asymmetric audio and MIDI media, and param.*/event
// messages use the fixed parameterId and event conventions. PWN-003 implements
// those extensions on top of the current PoC protocol.
package pluginhost

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"github.com/nyarla/plugwith/network/audio"
	"github.com/nyarla/plugwith/network/proto"
)

const (
	// ProtocolVersion is the local pluginHost IPC protocol version.
	ProtocolVersion = 1

	// ShutdownStateStopped is the result state reported for a clean shutdown.
	ShutdownStateStopped = "stopped"

	// InstanceStateCreated is the state of a newly created plugin instance.
	InstanceStateCreated = "created"
	// InstanceStateStopped is the state of a destroyed plugin instance.
	InstanceStateStopped = "stopped"

	// StreamStateCreated is the state of an opened but unstarted stream.
	StreamStateCreated = "created"
	// StreamStateStarted is the state of a started stream.
	StreamStateStarted = "started"
	// StreamStateStopped is the state of a closed stream.
	StreamStateStopped = "stopped"
	// StreamStateFailed is the state of a stream stopped by a fatal error.
	StreamStateFailed = "failed"

	// MediaAudio and MediaMIDI identify local IPC stream media types.
	MediaAudio = "audio"
	MediaMIDI  = "midi"

	// Plugin formats accepted by local IPC plugin selection and metadata.
	PluginFormatVST2 = "vst2"
	PluginFormatVST3 = "vst3"
	PluginFormatCLAP = "clap"
)

// MessageType identifies a local pluginHost IPC message.
type MessageType string

const (
	TypeReady             MessageType = "ready"
	TypePing              MessageType = "ping"
	TypeShutdown          MessageType = "shutdown"
	TypeInstanceCreate    MessageType = "instance.create"
	TypeInstanceDestroy   MessageType = "instance.destroy"
	TypeStreamOpen        MessageType = "stream.open"
	TypeStreamStart       MessageType = "stream.start"
	TypeStreamClose       MessageType = "stream.close"
	TypeParamList         MessageType = "param.list"
	TypeParamGet          MessageType = "param.get"
	TypeParamSet          MessageType = "param.set"
	TypeEventParamChanged MessageType = "event.param_changed"
	TypeEventStreamState  MessageType = "event.stream_state"
	TypeError             MessageType = "error"
)

var knownMessageTypes = map[MessageType]struct{}{
	TypeReady:             {},
	TypePing:              {},
	TypeShutdown:          {},
	TypeInstanceCreate:    {},
	TypeInstanceDestroy:   {},
	TypeStreamOpen:        {},
	TypeStreamStart:       {},
	TypeStreamClose:       {},
	TypeParamList:         {},
	TypeParamGet:          {},
	TypeParamSet:          {},
	TypeEventParamChanged: {},
	TypeEventStreamState:  {},
	TypeError:             {},
}

// Valid reports whether t is a known local pluginHost IPC message type.
func (t MessageType) Valid() bool {
	_, ok := knownMessageTypes[t]
	return ok
}

// IsEvent reports whether t is a pluginHost-originated asynchronous event.
func (t MessageType) IsEvent() bool {
	return t == TypeReady || t == TypeEventParamChanged || t == TypeEventStreamState
}

// Message is one local pluginHost IPC envelope.
type Message struct {
	Version int          `json:"v"`
	Type    MessageType  `json:"type"`
	ID      string       `json:"id"`
	ReplyTo string       `json:"replyTo,omitempty"`
	OK      *bool        `json:"ok,omitempty"`
	Payload any          `json:"payload,omitempty"`
	Result  any          `json:"result,omitempty"`
	Error   *proto.Error `json:"error,omitempty"`
}

// UDPEndpoint is the pluginHost UDP socket address reported over local IPC.
type UDPEndpoint struct {
	Host string `json:"host"`
	Port uint16 `json:"port"`
}

func (e *UDPEndpoint) UnmarshalJSON(data []byte) error {
	if perr := rejectNullFields(data, "host", "port"); perr != nil {
		return perr
	}
	type alias UDPEndpoint
	var decoded alias
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*e = UDPEndpoint(decoded)
	return nil
}

func (e *UDPEndpoint) validate() *proto.Error {
	if e == nil {
		return invalid("udp endpoint is required")
	}
	if strings.TrimSpace(e.Host) == "" {
		return invalid("udp endpoint host is required")
	}
	if e.Port == 0 {
		return invalid("udp endpoint port must be between 1 and 65535")
	}
	return nil
}

// Ready is the startup notification payload sent by a pluginhost.
type Ready struct {
	PID         int          `json:"pid"`
	UDPEndpoint *UDPEndpoint `json:"udpEndpoint"`
}

func (r *Ready) UnmarshalJSON(data []byte) error {
	if perr := rejectNullFields(data, "pid", "udpEndpoint"); perr != nil {
		return perr
	}
	type alias Ready
	var decoded alias
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*r = Ready(decoded)
	return nil
}

func (r *Ready) validate() *proto.Error {
	if r == nil {
		return invalid("ready payload is required")
	}
	if r.PID <= 0 {
		return invalid("ready.pid must be positive")
	}
	if perr := r.UDPEndpoint.validate(); perr != nil {
		return invalid("ready.udpEndpoint: %s", perr.Message)
	}
	return nil
}

// Ping is the ping request payload.
type Ping struct{}

func (p *Ping) validate() *proto.Error {
	if p == nil {
		return invalid("ping payload is required")
	}
	return nil
}

// PingResult is the successful ping response result.
type PingResult struct {
	PID int `json:"pid"`
}

func (r *PingResult) UnmarshalJSON(data []byte) error {
	if perr := rejectNullFields(data, "pid"); perr != nil {
		return perr
	}
	type alias PingResult
	var decoded alias
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*r = PingResult(decoded)
	return nil
}

func (r *PingResult) validate() *proto.Error {
	if r == nil {
		return invalid("ping result is required")
	}
	if r.PID <= 0 {
		return invalid("ping result pid must be positive")
	}
	return nil
}

// Shutdown is the shutdown request payload.
type Shutdown struct {
	Reason string `json:"reason,omitempty"`
}

func (s *Shutdown) UnmarshalJSON(data []byte) error {
	if perr := rejectNullFields(data, "reason"); perr != nil {
		return perr
	}
	type alias Shutdown
	var decoded alias
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*s = Shutdown(decoded)
	return nil
}

func (s *Shutdown) validate() *proto.Error {
	if s == nil {
		return invalid("shutdown payload is required")
	}
	return nil
}

// ShutdownResult is the successful shutdown response result.
type ShutdownResult struct {
	State string `json:"state"`
}

func (r *ShutdownResult) UnmarshalJSON(data []byte) error {
	if perr := rejectNullFields(data, "state"); perr != nil {
		return perr
	}
	type alias ShutdownResult
	var decoded alias
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*r = ShutdownResult(decoded)
	return nil
}

func (r *ShutdownResult) validate() *proto.Error {
	if r == nil {
		return invalid("shutdown result is required")
	}
	if r.State != ShutdownStateStopped {
		return invalid("shutdown result state must be %q", ShutdownStateStopped)
	}
	return nil
}

// PluginSelection identifies the plugin loaded by instance.create.
//
// Unlike the control-plane PluginSelection, a local IPC selection is optional
// as a whole. When any field is present, format and path are both required and
// vst2 must not carry an ID. An omitted or all-empty selection falls back to
// the pluginHost startup configuration for backward compatibility.
type PluginSelection struct {
	Format string `json:"format,omitempty"`
	Path   string `json:"path,omitempty"`
	ID     string `json:"id,omitempty"`
}

func (p *PluginSelection) UnmarshalJSON(data []byte) error {
	if perr := rejectNullFields(data, "format", "path", "id"); perr != nil {
		return perr
	}
	type alias PluginSelection
	var decoded alias
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*p = PluginSelection(decoded)
	return nil
}

func (p *PluginSelection) empty() bool {
	return p == nil || (p.Format == "" && p.Path == "" && p.ID == "")
}

func (p *PluginSelection) validate() *proto.Error {
	if p == nil || p.empty() {
		return nil
	}
	if !validPluginFormat(p.Format) {
		return invalid("plugin.format must be vst2, vst3, or clap")
	}
	if p.Path == "" || strings.TrimSpace(p.Path) == "" {
		return invalid("plugin.path is required")
	}
	if strings.ContainsRune(p.Path, '\x00') {
		return invalid("plugin.path must not contain NUL")
	}
	if p.ID != "" {
		if strings.TrimSpace(p.ID) == "" {
			return invalid("plugin.id must not be empty")
		}
		if strings.ContainsAny(p.ID, "\x00\r\n") {
			return invalid("plugin.id must not contain NUL or line breaks")
		}
	}
	if p.Format == PluginFormatVST2 && p.ID != "" {
		return invalid("plugin.id is not allowed for vst2")
	}
	return nil
}

func validPluginFormat(format string) bool {
	switch format {
	case PluginFormatVST2, PluginFormatVST3, PluginFormatCLAP:
		return true
	default:
		return false
	}
}

// InstanceCreate is the request payload that loads a plugin.
//
// PWN-001 extends it with optional plugin {format,path,id}, sampleRate, and
// framesPerPacket. Omitting plugin falls back to the configured -plugin path
// (and format/ID settings) for backward compatibility; partial plugin fields
// are invalid_message.
type InstanceCreate struct {
	Plugin          *PluginSelection `json:"plugin,omitempty"`
	SampleRate      uint32           `json:"sampleRate,omitempty"`
	FramesPerPacket uint16           `json:"framesPerPacket,omitempty"`
}

func (c *InstanceCreate) UnmarshalJSON(data []byte) error {
	if perr := rejectNullFields(data, "plugin", "sampleRate", "framesPerPacket"); perr != nil {
		return perr
	}
	type alias InstanceCreate
	var decoded alias
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*c = InstanceCreate(decoded)
	return nil
}

func (c *InstanceCreate) validate() *proto.Error {
	if c == nil {
		return invalid("instance.create payload is required")
	}
	if c.Plugin != nil && !c.Plugin.empty() {
		if perr := c.Plugin.validate(); perr != nil {
			return invalid("instance.create.plugin: %s", perr.Message)
		}
	}
	return nil
}

// InstanceInfo is the successful instance.create result.
//
// PWN-001 adds format, pluginId, vendor, midiIn, midiOut, latencySamples,
// tailSamples, and sampleFormats while preserving the existing fields. inputs /
// outputs are actual audio channel counts and midiIn/midiOut are 0/1 in v1.
type InstanceInfo struct {
	Name            string       `json:"name"`
	Inputs          int          `json:"inputs"`
	Outputs         int          `json:"outputs"`
	Format          string       `json:"format,omitempty"`
	PluginID        string       `json:"pluginId,omitempty"`
	Vendor          string       `json:"vendor,omitempty"`
	MidiIn          int          `json:"midiIn"`
	MidiOut         int          `json:"midiOut"`
	LatencySamples  *int         `json:"latencySamples,omitempty"`
	TailSamples     *int         `json:"tailSamples,omitempty"`
	SampleFormats   []string     `json:"sampleFormats,omitempty"`
	SampleRate      uint32       `json:"sampleRate"`
	FramesPerPacket uint16       `json:"framesPerPacket"`
	State           string       `json:"state"`
	UDPEndpoint     *UDPEndpoint `json:"udpEndpoint,omitempty"`
}

func (i *InstanceInfo) UnmarshalJSON(data []byte) error {
	if perr := rejectNullFields(data,
		"name", "inputs", "outputs", "format", "pluginId", "vendor",
		"midiIn", "midiOut", "sampleFormats", "sampleRate", "framesPerPacket",
		"state", "udpEndpoint"); perr != nil {
		return perr
	}
	type alias InstanceInfo
	var decoded alias
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*i = InstanceInfo(decoded)
	return nil
}

func (i *InstanceInfo) validate() *proto.Error {
	if i == nil {
		return invalid("instance.create result is required")
	}
	if i.Inputs < 0 || i.Outputs < 0 {
		return invalid("instance.create result channel counts must not be negative")
	}
	if i.MidiIn < 0 || i.MidiOut < 0 {
		return invalid("instance.create result MIDI port counts must not be negative")
	}
	if i.Format != "" && !validPluginFormat(i.Format) {
		return invalid("instance.create result format must be vst2, vst3, or clap")
	}
	if i.Format == PluginFormatVST2 && i.PluginID != "" {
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
		for _, sampleFormat := range i.SampleFormats {
			switch sampleFormat {
			case "float32":
				hasFloat32 = true
			case "float64":
			default:
				return invalid("instance.create result has unknown sample format %q", sampleFormat)
			}
			if _, exists := seen[sampleFormat]; exists {
				return invalid("instance.create result sampleFormats contains duplicate %q", sampleFormat)
			}
			seen[sampleFormat] = struct{}{}
		}
		if !hasFloat32 {
			return invalid("instance.create result sampleFormats must include float32")
		}
	}
	if i.SampleRate == 0 {
		return invalid("instance.create result sampleRate must be positive")
	}
	if i.FramesPerPacket == 0 {
		return invalid("instance.create result framesPerPacket must be positive")
	}
	if i.State != InstanceStateCreated {
		return invalid("instance.create result state must be %q", InstanceStateCreated)
	}
	if i.UDPEndpoint != nil {
		if perr := i.UDPEndpoint.validate(); perr != nil {
			return invalid("instance.create result udpEndpoint: %s", perr.Message)
		}
	}
	return nil
}

func rejectNullFields(data []byte, fields ...string) *proto.Error {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil
	}
	for _, field := range fields {
		raw, ok := obj[field]
		if !ok {
			continue
		}
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return invalid("%s must not be null", field)
		}
	}
	return nil
}

func decodeOptionalObject(raw json.RawMessage, field string) (json.RawMessage, *proto.Error) {
	if !rawPresent(raw) {
		return nil, nil
	}
	trimmed := bytes.TrimSpace(raw)
	if bytes.Equal(trimmed, []byte("null")) {
		return nil, invalid("%s must not be null", field)
	}
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, invalid("%s must be an object", field)
	}
	return trimmed, nil
}

func decodeOptionalInt(raw json.RawMessage, field string) (*int, *proto.Error) {
	if !rawPresent(raw) {
		return nil, nil
	}
	trimmed := bytes.TrimSpace(raw)
	if bytes.Equal(trimmed, []byte("null")) {
		return nil, invalid("%s must not be null", field)
	}
	var value int
	if err := json.Unmarshal(trimmed, &value); err != nil {
		return nil, invalid("%s must be an integer", field)
	}
	return &value, nil
}

func decodeOptionalUint16(raw json.RawMessage, field string) (*uint16, *proto.Error) {
	if !rawPresent(raw) {
		return nil, nil
	}
	trimmed := bytes.TrimSpace(raw)
	if bytes.Equal(trimmed, []byte("null")) {
		return nil, invalid("%s must not be null", field)
	}
	var value uint16
	if err := json.Unmarshal(trimmed, &value); err != nil {
		return nil, invalid("%s must be an integer between 0 and 65535", field)
	}
	return &value, nil
}

func decodeOptionalEndpoint(raw json.RawMessage, field string) (*UDPEndpoint, *proto.Error) {
	if !rawPresent(raw) {
		return nil, nil
	}
	trimmed := bytes.TrimSpace(raw)
	if bytes.Equal(trimmed, []byte("null")) {
		return nil, invalid("%s must not be null", field)
	}
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, invalid("%s must be an object", field)
	}
	var endpoint UDPEndpoint
	if err := json.Unmarshal(trimmed, &endpoint); err != nil {
		return nil, invalid("invalid %s: %v", field, err)
	}
	return &endpoint, nil
}

// InstanceDestroy is the request payload that destroys the active instance.
type InstanceDestroy struct{}

func (d *InstanceDestroy) validate() *proto.Error {
	if d == nil {
		return invalid("instance.destroy payload is required")
	}
	return nil
}

// InstanceDestroyed is the successful instance.destroy result.
type InstanceDestroyed struct {
	State string `json:"state"`
}

func (d *InstanceDestroyed) UnmarshalJSON(data []byte) error {
	if perr := rejectNullFields(data, "state"); perr != nil {
		return perr
	}
	type alias InstanceDestroyed
	var decoded alias
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*d = InstanceDestroyed(decoded)
	return nil
}

func (d *InstanceDestroyed) validate() *proto.Error {
	if d == nil {
		return invalid("instance.destroy result is required")
	}
	if d.State != InstanceStateStopped {
		return invalid("instance.destroy result state must be %q", InstanceStateStopped)
	}
	return nil
}

// StreamOpen is the request payload that prepares a stream buffer.
//
// PWN-001 extends it with media=audio|midi (omitted/empty means audio) and
// independent audioIn/audioOut fields that distinguish omission from zero.
// Legacy symmetric channels remains the fallback. Local IPC audio fields may
// be omitted (0) to use the active instance/pluginHost defaults; MIDI requires
// explicit positive sampleRate/framesPerPacket and zero audio channels.
type StreamOpen struct {
	StreamID        uint64       `json:"streamId"`
	Media           string       `json:"media,omitempty"`
	Channels        uint16       `json:"channels,omitempty"`
	AudioIn         *uint16      `json:"audioIn,omitempty"`
	AudioOut        *uint16      `json:"audioOut,omitempty"`
	SampleRate      uint32       `json:"sampleRate,omitempty"`
	FramesPerPacket uint16       `json:"framesPerPacket,omitempty"`
	SendEndpoint    *UDPEndpoint `json:"sendEndpoint,omitempty"`
	ReceiveEndpoint *UDPEndpoint `json:"receiveEndpoint,omitempty"`
}

func (s *StreamOpen) UnmarshalJSON(data []byte) error {
	if perr := rejectNullFields(data,
		"streamId", "media", "channels", "audioIn", "audioOut",
		"sampleRate", "framesPerPacket", "sendEndpoint", "receiveEndpoint"); perr != nil {
		return perr
	}
	type alias StreamOpen
	var decoded alias
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*s = StreamOpen(decoded)
	return nil
}

func (s *StreamOpen) validate() *proto.Error {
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
	if media != MediaAudio && media != MediaMIDI {
		return invalid("stream.open.media must be audio or midi")
	}
	if media == MediaMIDI {
		if s.Channels != 0 ||
			(s.AudioIn != nil && *s.AudioIn != 0) ||
			(s.AudioOut != nil && *s.AudioOut != 0) {
			return invalid("stream.open MIDI stream requires zero audio channels")
		}
		if s.SampleRate == 0 {
			return invalid("stream.open.sampleRate must be positive for midi")
		}
		if s.FramesPerPacket == 0 {
			return invalid("stream.open.framesPerPacket must be positive for midi")
		}
	} else {
		var in, out uint16
		resolved := false
		if s.AudioIn != nil || s.AudioOut != nil {
			if s.AudioIn == nil || s.AudioOut == nil {
				return invalid("stream.open.audioIn and audioOut must be specified together")
			}
			in, out = *s.AudioIn, *s.AudioOut
			if in == 0 && out == 0 {
				return invalid("stream.open audio stream requires at least one channel")
			}
			if s.Channels != 0 && (s.Channels != in || s.Channels != out) {
				return invalid("stream.open.channels %d does not match audioIn %d / audioOut %d",
					s.Channels, in, out)
			}
			resolved = true
		} else if s.Channels != 0 {
			in, out = s.Channels, s.Channels
			resolved = true
		}
		if resolved && s.FramesPerPacket != 0 {
			if err := validateAudioChannelLimits(s.FramesPerPacket, in, out); err != nil {
				return err
			}
		}
	}
	if s.SendEndpoint != nil {
		if perr := s.SendEndpoint.validate(); perr != nil {
			return invalid("stream.open.sendEndpoint: %s", perr.Message)
		}
	}
	if s.ReceiveEndpoint != nil {
		if perr := s.ReceiveEndpoint.validate(); perr != nil {
			return invalid("stream.open.receiveEndpoint: %s", perr.Message)
		}
	}
	return nil
}

func validateAudioChannelLimits(frames, in, out uint16) *proto.Error {
	for _, channels := range []uint16{in, out} {
		if channels == 0 {
			continue
		}
		size := uint64(audio.HeaderSize) + uint64(frames)*uint64(channels)*uint64(audio.SampleBytes)
		if size > uint64(audio.MaxPacketSize) {
			return invalid("framesPerPacket %d with %d channels exceeds maximum packet size %d",
				frames, channels, audio.MaxPacketSize)
		}
	}
	return nil
}

// StreamOpenResult is the successful stream.open result.
type StreamOpenResult struct {
	StreamID    uint64       `json:"streamId"`
	State       string       `json:"state"`
	UDPEndpoint *UDPEndpoint `json:"udpEndpoint"`
}

func (s *StreamOpenResult) UnmarshalJSON(data []byte) error {
	if perr := rejectNullFields(data, "streamId", "state", "udpEndpoint"); perr != nil {
		return perr
	}
	type alias StreamOpenResult
	var decoded alias
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*s = StreamOpenResult(decoded)
	return nil
}

func (s *StreamOpenResult) validate() *proto.Error {
	if s == nil {
		return invalid("stream.open result is required")
	}
	if s.StreamID == 0 {
		return invalid("stream.open result streamId must be non-zero")
	}
	if s.State != StreamStateCreated {
		return invalid("stream.open result state must be %q", StreamStateCreated)
	}
	if perr := s.UDPEndpoint.validate(); perr != nil {
		return invalid("stream.open result udpEndpoint: %s", perr.Message)
	}
	return nil
}

// StreamStart is the request payload that starts stream processing.
type StreamStart struct {
	StreamID uint64 `json:"streamId"`
}

func (s *StreamStart) UnmarshalJSON(data []byte) error {
	if perr := rejectNullFields(data, "streamId"); perr != nil {
		return perr
	}
	type alias StreamStart
	var decoded alias
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*s = StreamStart(decoded)
	return nil
}

func (s *StreamStart) validate() *proto.Error {
	if s == nil {
		return invalid("stream.start payload is required")
	}
	if s.StreamID == 0 {
		return invalid("stream.start.streamId must be non-zero")
	}
	return nil
}

// StreamStartResult is the successful stream.start result.
type StreamStartResult struct {
	StreamID       uint64 `json:"streamId"`
	State          string `json:"state"`
	StartSamplePos uint64 `json:"startSamplePos,omitempty"`
}

func (s *StreamStartResult) UnmarshalJSON(data []byte) error {
	if perr := rejectNullFields(data, "streamId", "state", "startSamplePos"); perr != nil {
		return perr
	}
	type alias StreamStartResult
	var decoded alias
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*s = StreamStartResult(decoded)
	return nil
}

func (s *StreamStartResult) validate() *proto.Error {
	if s == nil {
		return invalid("stream.start result is required")
	}
	if s.StreamID == 0 {
		return invalid("stream.start result streamId must be non-zero")
	}
	if s.State != StreamStateStarted {
		return invalid("stream.start result state must be %q", StreamStateStarted)
	}
	return nil
}

// StreamClose is the request payload that stops the stream and releases its
// UDP socket and buffers.
type StreamClose struct {
	StreamID uint64 `json:"streamId"`
	Reason   string `json:"reason,omitempty"`
}

func (s *StreamClose) UnmarshalJSON(data []byte) error {
	if perr := rejectNullFields(data, "streamId", "reason"); perr != nil {
		return perr
	}
	type alias StreamClose
	var decoded alias
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*s = StreamClose(decoded)
	return nil
}

func (s *StreamClose) validate() *proto.Error {
	if s == nil {
		return invalid("stream.close payload is required")
	}
	if s.StreamID == 0 {
		return invalid("stream.close.streamId must be non-zero")
	}
	return nil
}

// StreamCloseResult is the successful stream.close result.
type StreamCloseResult struct {
	StreamID uint64 `json:"streamId"`
	State    string `json:"state"`
}

func (s *StreamCloseResult) UnmarshalJSON(data []byte) error {
	if perr := rejectNullFields(data, "streamId", "state"); perr != nil {
		return perr
	}
	type alias StreamCloseResult
	var decoded alias
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*s = StreamCloseResult(decoded)
	return nil
}

func (s *StreamCloseResult) validate() *proto.Error {
	if s == nil {
		return invalid("stream.close result is required")
	}
	if s.StreamID == 0 {
		return invalid("stream.close result streamId must be non-zero")
	}
	if s.State != StreamStateStopped {
		return invalid("stream.close result state must be %q", StreamStateStopped)
	}
	return nil
}

// ParamList is the local IPC param.list request payload.
type ParamList struct{}

func (p *ParamList) validate() *proto.Error {
	if p == nil {
		return invalid("param.list payload is required")
	}
	return nil
}

// ParamInfo describes one local parameter in a param.list result.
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
	if perr := rejectNullFields(data,
		"index", "parameterId", "name", "shortName", "module", "unit",
		"value", "display", "defaultValue", "stepCount", "automatable", "readOnly"); perr != nil {
		return perr
	}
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

func (p *ParamInfo) validate() *proto.Error {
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
	if perr := validateNormalizedValue(p.Value, "param.list parameter value"); perr != nil {
		return perr
	}
	if perr := validateNormalizedValue(p.DefaultValue, "param.list parameter defaultValue"); perr != nil {
		return perr
	}
	if p.StepCount < 0 {
		return invalid("param.list parameter stepCount must not be negative")
	}
	return nil
}

// ParamListResult is the successful param.list result.
type ParamListResult struct {
	Parameters []ParamInfo `json:"parameters"`
}

func (p *ParamListResult) validate() *proto.Error {
	if p == nil {
		return invalid("param.list result is required")
	}
	if p.Parameters == nil {
		return invalid("param.list result parameters is required")
	}
	prevIndex := -1
	for i := range p.Parameters {
		if perr := p.Parameters[i].validate(); perr != nil {
			return invalid("param.list result parameters[%d]: %s", i, perr.Message)
		}
		if i > 0 && p.Parameters[i].Index <= prevIndex {
			return invalid("param.list result parameters must be sorted by ascending index")
		}
		prevIndex = p.Parameters[i].Index
	}
	return nil
}

// ParamGet is the local IPC param.get request payload.
type ParamGet struct {
	Index       *int   `json:"index,omitempty"`
	ParameterID string `json:"parameterId,omitempty"`
}

func (p *ParamGet) UnmarshalJSON(data []byte) error {
	if perr := rejectNullFields(data, "index", "parameterId"); perr != nil {
		return perr
	}
	type rawParamGet struct {
		Index       json.RawMessage `json:"index"`
		ParameterID string          `json:"parameterId"`
	}
	var raw rawParamGet
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	index, perr := decodeOptionalInt(raw.Index, "param.get.index")
	if perr != nil {
		return perr
	}
	*p = ParamGet{Index: index, ParameterID: raw.ParameterID}
	return nil
}

func (p *ParamGet) validate() *proto.Error {
	if p == nil {
		return invalid("param.get payload is required")
	}
	return validateParamSelector(p.Index, p.ParameterID, "param.get")
}

// ParamSet is the local IPC param.set request payload.
type ParamSet struct {
	Index       *int    `json:"index,omitempty"`
	ParameterID string  `json:"parameterId,omitempty"`
	Value       float64 `json:"value"`
}

func (p *ParamSet) UnmarshalJSON(data []byte) error {
	if perr := rejectNullFields(data, "index", "parameterId"); perr != nil {
		return perr
	}
	type rawParamSet struct {
		Index       json.RawMessage `json:"index"`
		ParameterID string          `json:"parameterId"`
		Value       json.RawMessage `json:"value"`
	}
	var raw rawParamSet
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	index, perr := decodeOptionalInt(raw.Index, "param.set.index")
	if perr != nil {
		return perr
	}
	valueRaw := bytes.TrimSpace(raw.Value)
	if len(valueRaw) == 0 || bytes.Equal(valueRaw, []byte("null")) {
		return invalid("param.set.value is required")
	}
	var value float64
	if err := json.Unmarshal(valueRaw, &value); err != nil {
		if len(valueRaw) > 0 && (valueRaw[0] == '-' || (valueRaw[0] >= '0' && valueRaw[0] <= '9')) {
			return &proto.Error{
				Code:    proto.ErrorCodeInvalidParameterValue,
				Message: "param.set.value must be finite and between 0 and 1",
			}
		}
		return err
	}
	*p = ParamSet{Index: index, ParameterID: raw.ParameterID, Value: value}
	return nil
}

func (p *ParamSet) validate() *proto.Error {
	if p == nil {
		return invalid("param.set payload is required")
	}
	if perr := validateParamSelector(p.Index, p.ParameterID, "param.set"); perr != nil {
		return perr
	}
	return validateParameterSetValue(p.Value)
}

func validateParameterSetValue(value float64) *proto.Error {
	if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 || value > 1 {
		return &proto.Error{
			Code:    proto.ErrorCodeInvalidParameterValue,
			Message: "param.set.value must be finite and between 0 and 1",
		}
	}
	return nil
}

func validateParamSelector(index *int, parameterID string, msgType string) *proto.Error {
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

// ParamValue is the local param.get and param.set success result.
type ParamValue struct {
	Index       int     `json:"index"`
	ParameterID string  `json:"parameterId"`
	Value       float64 `json:"value"`
	Display     string  `json:"display"`
}

func (p *ParamValue) UnmarshalJSON(data []byte) error {
	if perr := rejectNullFields(data, "index", "parameterId", "value", "display"); perr != nil {
		return perr
	}
	type rawParamValue struct {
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
		Index:       *raw.Index,
		ParameterID: raw.ParameterID,
		Value:       *raw.Value,
		Display:     raw.Display,
	}
	return nil
}

func (p *ParamValue) validate() *proto.Error {
	if p == nil {
		return invalid("parameter value result is required")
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
	return validateNormalizedValue(p.Value, "parameter value")
}

// EventStreamState is the local pluginHost-originated stream failure event.
// PWN-303 uses it to notify the agent when the continuous pump stops on a
// fatal plugin processing error.
type EventStreamState struct {
	StreamID uint64       `json:"streamId"`
	State    string       `json:"state"`
	Error    *proto.Error `json:"error,omitempty"`
}

func (e *EventStreamState) UnmarshalJSON(data []byte) error {
	if perr := rejectNullFields(data, "streamId", "state", "error"); perr != nil {
		return perr
	}
	type alias EventStreamState
	var decoded alias
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*e = EventStreamState(decoded)
	return nil
}

func (e *EventStreamState) validate() *proto.Error {
	if e == nil {
		return invalid("event.stream_state payload is required")
	}
	if e.StreamID == 0 {
		return invalid("event.stream_state.streamId must be non-zero")
	}
	if e.State != StreamStateFailed && e.State != StreamStateStopped {
		return invalid("event.stream_state.state must be failed or stopped")
	}
	if e.Error != nil {
		if err := validateError(e.Error); err != nil {
			return invalid("event.stream_state.error: %s", err.Message)
		}
	}
	return nil
}

// EventParamChanged is the local pluginHost-originated parameter change event.
type EventParamChanged struct {
	ParameterID string  `json:"parameterId"`
	Value       float64 `json:"value"`
	Index       *int    `json:"index,omitempty"`
	Display     string  `json:"display,omitempty"`
}

func (e *EventParamChanged) UnmarshalJSON(data []byte) error {
	if perr := rejectNullFields(data, "parameterId", "value", "index", "display"); perr != nil {
		return perr
	}
	type rawEventParamChanged struct {
		ParameterID string          `json:"parameterId"`
		Value       json.RawMessage `json:"value"`
		Index       json.RawMessage `json:"index"`
		Display     string          `json:"display"`
	}
	var raw rawEventParamChanged
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	valueRaw := bytes.TrimSpace(raw.Value)
	if len(valueRaw) == 0 || bytes.Equal(valueRaw, []byte("null")) {
		return invalid("event.param_changed.value is required")
	}
	var value float64
	if err := json.Unmarshal(valueRaw, &value); err != nil {
		return invalid("event.param_changed.value must be a finite number")
	}
	index, perr := decodeOptionalInt(raw.Index, "event.param_changed.index")
	if perr != nil {
		return perr
	}
	*e = EventParamChanged{
		ParameterID: raw.ParameterID,
		Value:       value,
		Index:       index,
		Display:     raw.Display,
	}
	return nil
}

func (e *EventParamChanged) validate() *proto.Error {
	if e == nil {
		return invalid("event.param_changed payload is required")
	}
	if strings.TrimSpace(e.ParameterID) == "" {
		return invalid("event.param_changed.parameterId is required")
	}
	if !validParameterID(e.ParameterID) {
		return invalid("event.param_changed.parameterId %q has invalid syntax", e.ParameterID)
	}
	if math.IsNaN(e.Value) || math.IsInf(e.Value, 0) || e.Value < 0 || e.Value > 1 {
		return invalid("event.param_changed.value must be finite and between 0 and 1")
	}
	if e.Index != nil && *e.Index < 0 {
		return invalid("event.param_changed.index must not be negative")
	}
	return nil
}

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

func validateNormalizedValue(v float64, field string) *proto.Error {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1 {
		return invalid("%s must be finite and between 0 and 1", field)
	}
	return nil
}

type wireMessage struct {
	Version *int            `json:"v"`
	Type    MessageType     `json:"type"`
	ID      string          `json:"id"`
	ReplyTo json.RawMessage `json:"replyTo,omitempty"`
	OK      json.RawMessage `json:"ok,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   json.RawMessage `json:"error,omitempty"`
}

func invalid(format string, args ...any) *proto.Error {
	return &proto.Error{
		Code:    proto.ErrorCodeInvalidMessage,
		Message: fmt.Sprintf(format, args...),
	}
}

func unsupportedVersion(version int) *proto.Error {
	return &proto.Error{
		Code:    proto.ErrorCodeUnsupportedVersion,
		Message: fmt.Sprintf("unsupported local IPC protocol version %d", version),
	}
}

func unsupportedMessage(typ MessageType) *proto.Error {
	return &proto.Error{
		Code:    proto.ErrorCodeUnsupportedMessage,
		Message: fmt.Sprintf("unsupported local IPC message type %q", typ),
	}
}

// Decode parses one local IPC JSON message and validates its envelope and
// typed body. Malformed input is returned as a structured *proto.Error.
func Decode(data []byte) (*Message, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, invalid("invalid JSON: empty input")
	}
	if trimmed[0] != '{' {
		return nil, invalid("message must be a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	var w wireMessage
	if err := dec.Decode(&w); err != nil {
		return nil, invalid("invalid JSON: %v", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, invalid("invalid JSON: multiple values")
		}
		return nil, invalid("invalid JSON: %v", err)
	}
	if w.Version == nil {
		return nil, invalid("v is required")
	}
	if *w.Version != ProtocolVersion {
		return nil, unsupportedVersion(*w.Version)
	}
	if w.Type == "" {
		return nil, invalid("type is required")
	}
	if !w.Type.Valid() {
		return nil, unsupportedMessage(w.Type)
	}
	if strings.TrimSpace(w.ID) == "" {
		return nil, invalid("id is required")
	}

	replyTo, hasReplyTo, perr := decodeWireString(w.ReplyTo, "replyTo")
	if perr != nil {
		return nil, perr
	}
	okValue, hasOK, perr := decodeWireBool(w.OK)
	if perr != nil {
		return nil, perr
	}
	hasPayload := rawPresent(w.Payload)
	hasResult := rawPresent(w.Result)
	hasError := rawPresent(w.Error)

	m := &Message{
		Version: *w.Version,
		Type:    w.Type,
		ID:      w.ID,
		ReplyTo: replyTo,
		OK:      okValue,
	}

	if m.Type == TypeError {
		if !hasOK {
			return nil, invalid("type error requires ok")
		}
		if *okValue {
			return nil, invalid("type error must have ok false")
		}
		if hasReplyTo && strings.TrimSpace(replyTo) == "" {
			return nil, invalid("replyTo must not be empty")
		}
		if hasPayload || hasResult {
			return nil, invalid("type error must not include payload or result")
		}
		if !hasError {
			return nil, invalid("error is required for type error")
		}
		errValue, err := decodeWireError(w.Error)
		if err != nil {
			return nil, err
		}
		m.Error = errValue
		if err := m.Validate(); err != nil {
			return nil, err
		}
		return m, nil
	}

	if !hasOK {
		if hasReplyTo || hasResult || hasError {
			return nil, invalid("replyTo, result, and error require ok")
		}
		if !hasPayload {
			return nil, invalid("payload is required for %s", m.Type)
		}
		payload, err := decodePayload(m.Type, w.Payload)
		if err != nil {
			return nil, err
		}
		m.Payload = payload
	} else {
		if !hasReplyTo || strings.TrimSpace(replyTo) == "" {
			return nil, invalid("replyTo is required for response")
		}
		if hasPayload {
			return nil, invalid("payload must not be set on a response")
		}
		if *okValue {
			if hasError {
				return nil, invalid("error must not be set when ok is true")
			}
			if !hasResult {
				return nil, invalid("result is required when ok is true")
			}
			result, err := decodeResult(m.Type, w.Result)
			if err != nil {
				return nil, err
			}
			m.Result = result
		} else {
			if hasResult {
				return nil, invalid("result must not be set when ok is false")
			}
			if !hasError {
				return nil, invalid("error is required when ok is false")
			}
			errValue, err := decodeWireError(w.Error)
			if err != nil {
				return nil, err
			}
			m.Error = errValue
		}
	}

	if err := m.Validate(); err != nil {
		return nil, err
	}
	return m, nil
}

func rawPresent(raw json.RawMessage) bool {
	return len(bytes.TrimSpace(raw)) > 0
}

func decodeWireString(raw json.RawMessage, field string) (string, bool, *proto.Error) {
	if !rawPresent(raw) {
		return "", false, nil
	}
	trimmed := bytes.TrimSpace(raw)
	if bytes.Equal(trimmed, []byte("null")) || trimmed[0] != '"' {
		return "", true, invalid("%s must be a string", field)
	}
	var value string
	if err := json.Unmarshal(trimmed, &value); err != nil {
		return "", true, invalid("%s must be a string", field)
	}
	return value, true, nil
}

func decodeWireBool(raw json.RawMessage) (*bool, bool, *proto.Error) {
	if !rawPresent(raw) {
		return nil, false, nil
	}
	trimmed := bytes.TrimSpace(raw)
	if bytes.Equal(trimmed, []byte("null")) {
		return nil, true, invalid("ok must be a boolean")
	}
	var value bool
	if err := json.Unmarshal(trimmed, &value); err != nil {
		return nil, true, invalid("ok must be a boolean")
	}
	return &value, true, nil
}

func decodeWireError(raw json.RawMessage) (*proto.Error, *proto.Error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || trimmed[0] != '{' {
		return nil, invalid("error must be a JSON object")
	}
	var value proto.Error
	if err := json.Unmarshal(trimmed, &value); err != nil {
		return nil, invalid("invalid error object: %v", err)
	}
	if err := validateError(&value); err != nil {
		return nil, err
	}
	return &value, nil
}

func decodePayload(typ MessageType, raw json.RawMessage) (any, *proto.Error) {
	var dst any
	switch typ {
	case TypeReady:
		dst = &Ready{}
	case TypePing:
		dst = &Ping{}
	case TypeShutdown:
		dst = &Shutdown{}
	case TypeInstanceCreate:
		dst = &InstanceCreate{}
	case TypeInstanceDestroy:
		dst = &InstanceDestroy{}
	case TypeStreamOpen:
		dst = &StreamOpen{}
	case TypeStreamStart:
		dst = &StreamStart{}
	case TypeStreamClose:
		dst = &StreamClose{}
	case TypeParamList:
		dst = &ParamList{}
	case TypeParamGet:
		dst = &ParamGet{}
	case TypeParamSet:
		dst = &ParamSet{}
	case TypeEventParamChanged:
		dst = &EventParamChanged{}
	case TypeEventStreamState:
		dst = &EventStreamState{}
	default:
		return nil, invalid("message type %q does not accept a payload", typ)
	}
	if err := decodeObject(raw, dst, "payload", typ); err != nil {
		return nil, err
	}
	if err := validatePayload(typ, dst); err != nil {
		return nil, err
	}
	return dst, nil
}

func decodeResult(typ MessageType, raw json.RawMessage) (any, *proto.Error) {
	var dst any
	switch typ {
	case TypePing:
		dst = &PingResult{}
	case TypeShutdown:
		dst = &ShutdownResult{}
	case TypeInstanceCreate:
		dst = &InstanceInfo{}
	case TypeInstanceDestroy:
		dst = &InstanceDestroyed{}
	case TypeStreamOpen:
		dst = &StreamOpenResult{}
	case TypeStreamStart:
		dst = &StreamStartResult{}
	case TypeStreamClose:
		dst = &StreamCloseResult{}
	case TypeParamList:
		dst = &ParamListResult{}
	case TypeParamGet, TypeParamSet:
		dst = &ParamValue{}
	default:
		return nil, invalid("message type %q does not support a success result", typ)
	}
	if err := decodeObject(raw, dst, "result", typ); err != nil {
		return nil, err
	}
	if err := validateResult(typ, dst); err != nil {
		return nil, err
	}
	return dst, nil
}

func decodeObject(raw json.RawMessage, dst any, field string, typ MessageType) *proto.Error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || trimmed[0] != '{' {
		return invalid("%s for %s must be a JSON object", field, typ)
	}
	if err := json.Unmarshal(trimmed, dst); err != nil {
		var perr *proto.Error
		if errors.As(err, &perr) && perr.Code != proto.ErrorCodeInvalidMessage {
			return perr
		}
		return invalid("invalid %s for %s: %v", field, typ, err)
	}
	return nil
}

func validateError(err *proto.Error) *proto.Error {
	if err == nil {
		return invalid("error is required")
	}
	if strings.TrimSpace(string(err.Code)) == "" || !err.Code.Valid() {
		return invalid("unknown error code %q", err.Code)
	}
	if strings.TrimSpace(err.Message) == "" {
		return invalid("error.message is required")
	}
	return nil
}

// Encode validates and marshals one local IPC message as JSON.
func Encode(m *Message) ([]byte, error) {
	if m == nil {
		return nil, invalid("message is nil")
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	data, err := json.Marshal(m)
	if err != nil {
		return nil, invalid("encode message: %v", err)
	}
	return data, nil
}

// Validate checks the local IPC envelope and typed payload/result.
func (m *Message) Validate() error {
	if m == nil {
		return invalid("message is nil")
	}
	if m.Version == 0 {
		return invalid("v is required")
	}
	if m.Version != ProtocolVersion {
		return unsupportedVersion(m.Version)
	}
	if m.Type == "" {
		return invalid("type is required")
	}
	if !m.Type.Valid() {
		return unsupportedMessage(m.Type)
	}
	if strings.TrimSpace(m.ID) == "" {
		return invalid("id is required")
	}

	if m.Type == TypeError {
		if m.OK == nil {
			return invalid("type error requires ok")
		}
		if *m.OK {
			return invalid("type error must have ok false")
		}
		if m.ReplyTo != "" && strings.TrimSpace(m.ReplyTo) == "" {
			return invalid("replyTo must not be empty")
		}
		if m.Payload != nil || m.Result != nil {
			return invalid("type error must not include payload or result")
		}
		if err := validateError(m.Error); err != nil {
			return err
		}
		return nil
	}

	if m.OK == nil {
		if m.ReplyTo != "" || m.Result != nil || m.Error != nil {
			return invalid("replyTo, result, and error require ok")
		}
		if m.Payload == nil {
			return invalid("payload is required for %s", m.Type)
		}
		if perr := validatePayload(m.Type, m.Payload); perr != nil {
			return perr
		}
		return nil
	}

	if strings.TrimSpace(m.ReplyTo) == "" {
		return invalid("replyTo is required for response")
	}
	if *m.OK {
		if m.Error != nil {
			return invalid("error must not be set when ok is true")
		}
		if m.Payload != nil {
			return invalid("payload must not be set on a response")
		}
		if m.Result == nil {
			return invalid("result is required when ok is true")
		}
		if perr := validateResult(m.Type, m.Result); perr != nil {
			return perr
		}
		return nil
	}
	if m.Error == nil {
		return invalid("error is required when ok is false")
	}
	if m.Result != nil {
		return invalid("result must not be set when ok is false")
	}
	if m.Payload != nil {
		return invalid("payload must not be set on a response")
	}
	if perr := validateError(m.Error); perr != nil {
		return perr
	}
	return nil
}

func validatePayload(typ MessageType, payload any) *proto.Error {
	switch typ {
	case TypeReady:
		switch p := payload.(type) {
		case *Ready:
			return p.validate()
		case Ready:
			return p.validate()
		default:
			return invalid("ready payload has unexpected type %T", payload)
		}
	case TypePing:
		switch p := payload.(type) {
		case *Ping:
			return p.validate()
		case Ping:
			return p.validate()
		default:
			return invalid("ping payload has unexpected type %T", payload)
		}
	case TypeShutdown:
		switch p := payload.(type) {
		case *Shutdown:
			return p.validate()
		case Shutdown:
			return p.validate()
		default:
			return invalid("shutdown payload has unexpected type %T", payload)
		}
	case TypeInstanceCreate:
		switch p := payload.(type) {
		case *InstanceCreate:
			return p.validate()
		case InstanceCreate:
			return p.validate()
		default:
			return invalid("instance.create payload has unexpected type %T", payload)
		}
	case TypeInstanceDestroy:
		switch p := payload.(type) {
		case *InstanceDestroy:
			return p.validate()
		case InstanceDestroy:
			return p.validate()
		default:
			return invalid("instance.destroy payload has unexpected type %T", payload)
		}
	case TypeStreamOpen:
		switch p := payload.(type) {
		case *StreamOpen:
			return p.validate()
		case StreamOpen:
			return p.validate()
		default:
			return invalid("stream.open payload has unexpected type %T", payload)
		}
	case TypeStreamStart:
		switch p := payload.(type) {
		case *StreamStart:
			return p.validate()
		case StreamStart:
			return p.validate()
		default:
			return invalid("stream.start payload has unexpected type %T", payload)
		}
	case TypeStreamClose:
		switch p := payload.(type) {
		case *StreamClose:
			return p.validate()
		case StreamClose:
			return p.validate()
		default:
			return invalid("stream.close payload has unexpected type %T", payload)
		}
	case TypeParamList:
		switch p := payload.(type) {
		case *ParamList:
			return p.validate()
		case ParamList:
			return p.validate()
		default:
			return invalid("param.list payload has unexpected type %T", payload)
		}
	case TypeParamGet:
		switch p := payload.(type) {
		case *ParamGet:
			return p.validate()
		case ParamGet:
			return p.validate()
		default:
			return invalid("param.get payload has unexpected type %T", payload)
		}
	case TypeParamSet:
		switch p := payload.(type) {
		case *ParamSet:
			return p.validate()
		case ParamSet:
			return p.validate()
		default:
			return invalid("param.set payload has unexpected type %T", payload)
		}
	case TypeEventParamChanged:
		switch p := payload.(type) {
		case *EventParamChanged:
			return p.validate()
		case EventParamChanged:
			return p.validate()
		default:
			return invalid("event.param_changed payload has unexpected type %T", payload)
		}
	case TypeEventStreamState:
		switch p := payload.(type) {
		case *EventStreamState:
			return p.validate()
		case EventStreamState:
			return p.validate()
		default:
			return invalid("event.stream_state payload has unexpected type %T", payload)
		}
	default:
		return invalid("message type %q does not accept a payload", typ)
	}
}

func validateResult(typ MessageType, result any) *proto.Error {
	switch typ {
	case TypePing:
		switch r := result.(type) {
		case *PingResult:
			return r.validate()
		case PingResult:
			return r.validate()
		default:
			return invalid("ping result has unexpected type %T", result)
		}
	case TypeShutdown:
		switch r := result.(type) {
		case *ShutdownResult:
			return r.validate()
		case ShutdownResult:
			return r.validate()
		default:
			return invalid("shutdown result has unexpected type %T", result)
		}
	case TypeInstanceCreate:
		switch r := result.(type) {
		case *InstanceInfo:
			return r.validate()
		case InstanceInfo:
			return r.validate()
		default:
			return invalid("instance.create result has unexpected type %T", result)
		}
	case TypeInstanceDestroy:
		switch r := result.(type) {
		case *InstanceDestroyed:
			return r.validate()
		case InstanceDestroyed:
			return r.validate()
		default:
			return invalid("instance.destroy result has unexpected type %T", result)
		}
	case TypeStreamOpen:
		switch r := result.(type) {
		case *StreamOpenResult:
			return r.validate()
		case StreamOpenResult:
			return r.validate()
		default:
			return invalid("stream.open result has unexpected type %T", result)
		}
	case TypeStreamStart:
		switch r := result.(type) {
		case *StreamStartResult:
			return r.validate()
		case StreamStartResult:
			return r.validate()
		default:
			return invalid("stream.start result has unexpected type %T", result)
		}
	case TypeStreamClose:
		switch r := result.(type) {
		case *StreamCloseResult:
			return r.validate()
		case StreamCloseResult:
			return r.validate()
		default:
			return invalid("stream.close result has unexpected type %T", result)
		}
	case TypeParamList:
		switch r := result.(type) {
		case *ParamListResult:
			return r.validate()
		case ParamListResult:
			return r.validate()
		default:
			return invalid("param.list result has unexpected type %T", result)
		}
	case TypeParamGet:
		switch r := result.(type) {
		case *ParamValue:
			return r.validate()
		case ParamValue:
			return r.validate()
		default:
			return invalid("param.get result has unexpected type %T", result)
		}
	case TypeParamSet:
		switch r := result.(type) {
		case *ParamValue:
			return r.validate()
		case ParamValue:
			return r.validate()
		default:
			return invalid("param.set result has unexpected type %T", result)
		}
	default:
		return invalid("message type %q does not support a success result", typ)
	}
}

// NewRequest constructs and validates a request or notification message.
func NewRequest(id string, typ MessageType, payload any) (*Message, error) {
	m := &Message{
		Version: ProtocolVersion,
		Type:    typ,
		ID:      id,
		Payload: payload,
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return m, nil
}

// NewNotification constructs and validates an event/notification message.
func NewNotification(id string, typ MessageType, payload any) (*Message, error) {
	return NewRequest(id, typ, payload)
}

// NewSuccessResponse constructs and validates a success response to req.
func NewSuccessResponse(req *Message, id string, result any) (*Message, error) {
	if req == nil {
		return nil, invalid("request is nil")
	}
	if req.OK != nil || req.Type == TypeError {
		return nil, invalid("request must not be a response")
	}
	ok := true
	m := &Message{
		Version: ProtocolVersion,
		Type:    req.Type,
		ID:      id,
		ReplyTo: req.ID,
		OK:      &ok,
		Result:  result,
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return m, nil
}

// NewErrorResponse constructs and validates an error response to req.
func NewErrorResponse(req *Message, id string, perr *proto.Error) (*Message, error) {
	if req == nil {
		return nil, invalid("request is nil")
	}
	if req.OK != nil || req.Type == TypeError {
		return nil, invalid("request must not be a response")
	}
	return newErrorMessage(id, req.ID, perr)
}

// NewErrorNotification constructs and validates an unsolicited error message.
func NewErrorNotification(id string, perr *proto.Error) (*Message, error) {
	return newErrorMessage(id, "", perr)
}

func newErrorMessage(id, replyTo string, perr *proto.Error) (*Message, error) {
	ok := false
	m := &Message{
		Version: ProtocolVersion,
		Type:    TypeError,
		ID:      id,
		ReplyTo: replyTo,
		OK:      &ok,
		Error:   perr,
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return m, nil
}

// AsError extracts a structured local IPC error from err.
func AsError(err error) (*proto.Error, bool) {
	return proto.AsError(err)
}
