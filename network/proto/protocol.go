// Package proto defines the control-plane JSON envelope, message types,
// validation rules, and structured errors shared by the network PoC.
//
// PWN-001 fixes the extension contract for arbitrary plugins, parameters, and
// audio/MIDI streams in docs/network/spec.md (section "任意プラグイン実行・パラメータ・
// 音声/MIDI ストリーム仕様（PWN-001 で確定）"). PWN-002 implements the control
// protocol extensions fixed there: param.* messages, optional plugin format
// selection, asymmetric stream fields, MIDI streams, instance metadata, and the
// parameter error codes, while keeping NET-001..NET-018 PoC messages compatible.
package proto

import (
	"fmt"
	"strings"
)

// ProtocolVersion is the control protocol version supported by this package.
const ProtocolVersion = 1

// MessageType identifies a control-plane message.
type MessageType string

const (
	TypeHello             MessageType = "hello"
	TypeWelcome           MessageType = "welcome"
	TypeHeartbeat         MessageType = "heartbeat"
	TypeHeartbeatAck      MessageType = "heartbeat.ack"
	TypeError             MessageType = "error"
	TypeSessionCreate     MessageType = "session.create"
	TypeSessionClose      MessageType = "session.close"
	TypeInstanceCreate    MessageType = "instance.create"
	TypeInstanceDestroy   MessageType = "instance.destroy"
	TypeConnectionCreate  MessageType = "connection.create"
	TypeConnectionRemove  MessageType = "connection.remove"
	TypeStreamOpen        MessageType = "stream.open"
	TypeStreamStart       MessageType = "stream.start"
	TypeStreamClose       MessageType = "stream.close"
	TypeParamList         MessageType = "param.list"
	TypeParamGet          MessageType = "param.get"
	TypeParamSet          MessageType = "param.set"
	TypeEventInstanceLost MessageType = "event.instance_lost"
	TypeEventStreamState  MessageType = "event.stream_state"
	TypeEventParamChanged MessageType = "event.param_changed"
)

var allMessageTypes = []MessageType{
	TypeHello,
	TypeWelcome,
	TypeHeartbeat,
	TypeHeartbeatAck,
	TypeError,
	TypeSessionCreate,
	TypeSessionClose,
	TypeInstanceCreate,
	TypeInstanceDestroy,
	TypeConnectionCreate,
	TypeConnectionRemove,
	TypeStreamOpen,
	TypeStreamStart,
	TypeStreamClose,
	TypeParamList,
	TypeParamGet,
	TypeParamSet,
	TypeEventInstanceLost,
	TypeEventStreamState,
	TypeEventParamChanged,
}

var knownMessageTypes = func() map[MessageType]struct{} {
	m := make(map[MessageType]struct{}, len(allMessageTypes))
	for _, t := range allMessageTypes {
		m[t] = struct{}{}
	}
	return m
}()

// Valid reports whether t is a message type known to the PoC protocol.
func (t MessageType) Valid() bool {
	_, ok := knownMessageTypes[t]
	return ok
}

// IsEvent reports whether t is a server-originated event message.
func (t MessageType) IsEvent() bool {
	switch t {
	case TypeEventInstanceLost, TypeEventStreamState, TypeEventParamChanged:
		return true
	default:
		return false
	}
}

// AllMessageTypes returns all known message types in declaration order.
func AllMessageTypes() []MessageType {
	out := make([]MessageType, len(allMessageTypes))
	copy(out, allMessageTypes)
	return out
}

// ErrorCode is a fixed control-plane error code.
type ErrorCode string

const (
	ErrorCodeInvalidMessage         ErrorCode = "invalid_message"
	ErrorCodeUnsupportedVersion     ErrorCode = "unsupported_version"
	ErrorCodeUnsupportedMessage     ErrorCode = "unsupported_message"
	ErrorCodeUnknownSession         ErrorCode = "unknown_session"
	ErrorCodeUnknownInstance        ErrorCode = "unknown_instance"
	ErrorCodePluginNotFound         ErrorCode = "plugin_not_found"
	ErrorCodePluginLoadFailed       ErrorCode = "plugin_load_failed"
	ErrorCodeEnvironmentUnavailable ErrorCode = "environment_unavailable"
	ErrorCodeArchitectureMismatch   ErrorCode = "architecture_mismatch"
	ErrorCodeSampleRateMismatch     ErrorCode = "sample_rate_mismatch"
	ErrorCodePortNotFound           ErrorCode = "port_not_found"
	ErrorCodeConnectionConflict     ErrorCode = "connection_conflict"
	ErrorCodeUDPUnreachable         ErrorCode = "udp_unreachable"
	ErrorCodeIPCGroupUnavailable    ErrorCode = "ipc_group_unavailable"
	ErrorCodeIPCGroupConflict       ErrorCode = "ipc_group_conflict"
	ErrorCodeTimeout                ErrorCode = "timeout"
	ErrorCodeNodeUnavailable        ErrorCode = "node_unavailable"
	ErrorCodePeerUnavailable        ErrorCode = "peer_unavailable"
	ErrorCodeStateTooLarge          ErrorCode = "state_too_large"
	ErrorCodePermissionDenied       ErrorCode = "permission_denied"
	ErrorCodeParameterNotFound      ErrorCode = "parameter_not_found"
	ErrorCodeParameterReadOnly      ErrorCode = "parameter_read_only"
	ErrorCodeInvalidParameterValue  ErrorCode = "invalid_parameter_value"
)

var knownErrorCodes = map[ErrorCode]struct{}{
	ErrorCodeInvalidMessage:         {},
	ErrorCodeUnsupportedVersion:     {},
	ErrorCodeUnsupportedMessage:     {},
	ErrorCodeUnknownSession:         {},
	ErrorCodeUnknownInstance:        {},
	ErrorCodePluginNotFound:         {},
	ErrorCodePluginLoadFailed:       {},
	ErrorCodeEnvironmentUnavailable: {},
	ErrorCodeArchitectureMismatch:   {},
	ErrorCodeSampleRateMismatch:     {},
	ErrorCodePortNotFound:           {},
	ErrorCodeConnectionConflict:     {},
	ErrorCodeUDPUnreachable:         {},
	ErrorCodeIPCGroupUnavailable:    {},
	ErrorCodeIPCGroupConflict:       {},
	ErrorCodeTimeout:                {},
	ErrorCodeNodeUnavailable:        {},
	ErrorCodePeerUnavailable:        {},
	ErrorCodeStateTooLarge:          {},
	ErrorCodePermissionDenied:       {},
	ErrorCodeParameterNotFound:      {},
	ErrorCodeParameterReadOnly:      {},
	ErrorCodeInvalidParameterValue:  {},
}

// Valid reports whether c is a known control-plane error code.
func (c ErrorCode) Valid() bool {
	_, ok := knownErrorCodes[c]
	return ok
}

// Error is the structured error object carried by error responses and events.
// It implements error so decode/validation failures can be returned directly.
type Error struct {
	Code    ErrorCode `json:"code"`
	Message string    `json:"message"`
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Message == "" {
		return string(e.Code)
	}
	return string(e.Code) + ": " + e.Message
}

func (e *Error) validate() *Error {
	if e == nil {
		return invalid("error is required")
	}
	if strings.TrimSpace(string(e.Code)) == "" {
		return invalid("error.code is required")
	}
	if !e.Code.Valid() {
		return invalid("unknown error code %q", e.Code)
	}
	if strings.TrimSpace(e.Message) == "" {
		return invalid("error.message is required")
	}
	return nil
}

func sprintf(format string, args ...any) string {
	return fmt.Sprintf(format, args...)
}

func invalid(format string, args ...any) *Error {
	return &Error{
		Code:    ErrorCodeInvalidMessage,
		Message: sprintf(format, args...),
	}
}

func unsupportedVersion(version int) *Error {
	return &Error{
		Code:    ErrorCodeUnsupportedVersion,
		Message: sprintf("unsupported protocol version %d", version),
	}
}

func unsupportedMessage(typ MessageType) *Error {
	return &Error{
		Code:    ErrorCodeUnsupportedMessage,
		Message: sprintf("unsupported message type %q", typ),
	}
}

// NodeRole identifies the role announced in hello.
type NodeRole string

const (
	RoleCtl   NodeRole = "ctl"
	RoleAgent NodeRole = "agent"
)

func (r NodeRole) valid() bool {
	return r == RoleCtl || r == RoleAgent
}

// PluginFormat identifies a plugin format in catalog and instance messages.
type PluginFormat string

const (
	FormatCLAP PluginFormat = "clap"
	FormatVST2 PluginFormat = "vst2"
	FormatVST3 PluginFormat = "vst3"
)

func (f PluginFormat) valid() bool {
	return f == FormatCLAP || f == FormatVST2 || f == FormatVST3
}

// MediaType identifies the stream media kind.
type MediaType string

const (
	MediaAudio MediaType = "audio"
	MediaMIDI  MediaType = "midi"
)

func (m MediaType) valid() bool {
	return m == MediaAudio || m == MediaMIDI
}

// SessionState is the lifecycle state of a session.
type SessionState string

const (
	SessionConfiguring SessionState = "configuring"
	SessionRunning     SessionState = "running"
	SessionStopped     SessionState = "stopped"
	SessionFailed      SessionState = "failed"
)

func (s SessionState) valid() bool {
	switch s {
	case SessionConfiguring, SessionRunning, SessionStopped, SessionFailed:
		return true
	default:
		return false
	}
}

// InstanceState is the lifecycle state of an instance.
type InstanceState string

const (
	InstanceCreated InstanceState = "created"
	InstanceStarted InstanceState = "started"
	InstanceStopped InstanceState = "stopped"
	InstanceFailed  InstanceState = "failed"
)

func (s InstanceState) valid() bool {
	switch s {
	case InstanceCreated, InstanceStarted, InstanceStopped, InstanceFailed:
		return true
	default:
		return false
	}
}

// StreamState is the lifecycle state of a stream or connection.
type StreamState string

const (
	StreamCreated StreamState = "created"
	StreamStarted StreamState = "started"
	StreamStopped StreamState = "stopped"
	StreamFailed  StreamState = "failed"
)

func (s StreamState) valid() bool {
	switch s {
	case StreamCreated, StreamStarted, StreamStopped, StreamFailed:
		return true
	default:
		return false
	}
}
