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
	"fmt"
	"io"
	"strings"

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
)

// MessageType identifies a local pluginHost IPC message.
type MessageType string

const (
	TypeReady           MessageType = "ready"
	TypePing            MessageType = "ping"
	TypeShutdown        MessageType = "shutdown"
	TypeInstanceCreate  MessageType = "instance.create"
	TypeInstanceDestroy MessageType = "instance.destroy"
	TypeStreamOpen      MessageType = "stream.open"
	TypeStreamStart     MessageType = "stream.start"
	TypeStreamClose     MessageType = "stream.close"
	TypeError           MessageType = "error"
)

var knownMessageTypes = map[MessageType]struct{}{
	TypeReady:           {},
	TypePing:            {},
	TypeShutdown:        {},
	TypeInstanceCreate:  {},
	TypeInstanceDestroy: {},
	TypeStreamOpen:      {},
	TypeStreamStart:     {},
	TypeStreamClose:     {},
	TypeError:           {},
}

// Valid reports whether t is a known local pluginHost IPC message type.
func (t MessageType) Valid() bool {
	_, ok := knownMessageTypes[t]
	return ok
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

func (r *ShutdownResult) validate() *proto.Error {
	if r == nil {
		return invalid("shutdown result is required")
	}
	if r.State != ShutdownStateStopped {
		return invalid("shutdown result state must be %q", ShutdownStateStopped)
	}
	return nil
}

// InstanceCreate is the request payload that loads the configured plugin.
//
// PWN-001 extends it with optional plugin {format,path,id}, sampleRate, and
// framesPerPacket. Omitting plugin falls back to the configured -plugin path for
// backward compatibility; partial plugin fields are invalid_message.
type InstanceCreate struct{}

func (c *InstanceCreate) validate() *proto.Error {
	if c == nil {
		return invalid("instance.create payload is required")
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
	SampleRate      uint32       `json:"sampleRate"`
	FramesPerPacket uint16       `json:"framesPerPacket"`
	State           string       `json:"state"`
	UDPEndpoint     *UDPEndpoint `json:"udpEndpoint,omitempty"`
}

func (i *InstanceInfo) validate() *proto.Error {
	if i == nil {
		return invalid("instance.create result is required")
	}
	if i.Inputs < 0 || i.Outputs < 0 {
		return invalid("instance.create result channel counts must not be negative")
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

func (d *InstanceDestroyed) validate() *proto.Error {
	if d == nil {
		return invalid("instance.destroy result is required")
	}
	if d.State != InstanceStateStopped {
		return invalid("instance.destroy result state must be %q", InstanceStateStopped)
	}
	return nil
}

// StreamOpen is the request payload that prepares the audio stream buffer.
//
// PWN-001 extends it with media=audio|midi (omitted/empty means audio) and
// independent audioIn/audioOut fields that distinguish omission from zero.
// Legacy symmetric channels remains the fallback; MIDI requires positive
// sampleRate/framesPerPacket and zero audio channels.
type StreamOpen struct {
	StreamID        uint64 `json:"streamId"`
	Media           string `json:"media,omitempty"`
	Channels        uint16 `json:"channels,omitempty"`
	SampleRate      uint32 `json:"sampleRate,omitempty"`
	FramesPerPacket uint16 `json:"framesPerPacket,omitempty"`
}

func (s *StreamOpen) validate() *proto.Error {
	if s == nil {
		return invalid("stream.open payload is required")
	}
	if s.StreamID == 0 {
		return invalid("stream.open.streamId must be non-zero")
	}
	if s.Media != "" && s.Media != "audio" {
		return invalid("stream.open.media must be audio")
	}
	return nil
}

// StreamOpenResult is the successful stream.open result.
type StreamOpenResult struct {
	StreamID    uint64       `json:"streamId"`
	State       string       `json:"state"`
	UDPEndpoint *UDPEndpoint `json:"udpEndpoint"`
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
	StreamID uint64 `json:"streamId"`
	State    string `json:"state"`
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
