package proto

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
)

// Message is a decoded or constructed control-plane message.
//
// Requests and events use Payload; successful responses use Result; failed
// responses use Error. OK is nil for requests and events, and points to true
// or false for responses.
type Message struct {
	Version   int
	Type      MessageType
	ID        string
	ReplyTo   string
	SessionID string
	OK        *bool
	Payload   any
	Result    any
	Error     *Error
}

// wireMessage is the JSON representation of Message. Pointer/raw fields are
// used where a missing field must be distinguished from an explicit null.
type wireMessage struct {
	Version   *int            `json:"v"`
	Type      MessageType     `json:"type"`
	ID        string          `json:"id,omitempty"`
	ReplyTo   json.RawMessage `json:"replyTo,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
	OK        json.RawMessage `json:"ok,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     json.RawMessage `json:"error,omitempty"`
}

// Decode parses one JSON control message and performs full envelope and body
// validation. All failures are returned as *Error so callers can turn invalid
// input into a structured error response without panicking.
func Decode(data []byte) (*Message, error) {
	msg, err := decodeMessage(data)
	if err != nil {
		return nil, err
	}
	return msg, nil
}

// Encode marshals and validates a control message as JSON.
func Encode(m *Message) ([]byte, error) {
	if m == nil {
		return nil, invalid("message is nil")
	}
	return json.Marshal(m)
}

// AsError extracts a structured protocol error from err.
func AsError(err error) (*Error, bool) {
	if err == nil {
		return nil, false
	}
	var perr *Error
	if errors.As(err, &perr) {
		return perr, true
	}
	return nil, false
}

// Validate checks the envelope and typed payload/result of m.
func (m *Message) Validate() error {
	if err := m.validate(); err != nil {
		return err
	}
	return nil
}

func (m *Message) validate() *Error {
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
		if m.Payload != nil || m.Result != nil {
			return invalid("type error must not include payload or result")
		}
		if err := m.Error.validate(); err != nil {
			return err
		}
		return nil
	}

	if m.OK == nil {
		if m.ReplyTo != "" || m.Result != nil || m.Error != nil {
			return invalid("replyTo, result, and error require ok")
		}
		if isResponseOnly(m.Type) {
			return invalid("message type %q must be a response with ok", m.Type)
		}
		if requiresSession(m.Type) && strings.TrimSpace(m.SessionID) == "" {
			return invalid("sessionId is required for %s", m.Type)
		}
		if m.Payload == nil {
			return invalid("payload is required for %s", m.Type)
		}
		return validatePayloadForType(m.Type, m.Payload)
	}

	if strings.TrimSpace(m.ReplyTo) == "" {
		return invalid("replyTo is required for response")
	}
	if requiresSession(m.Type) && strings.TrimSpace(m.SessionID) == "" {
		return invalid("sessionId is required for %s", m.Type)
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
		return validateResultForType(m.Type, m.Result)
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
	return m.Error.validate()
}

// MarshalJSON validates m before encoding it.
func (m *Message) MarshalJSON() ([]byte, error) {
	if err := m.validate(); err != nil {
		return nil, err
	}
	version := m.Version
	w := wireMessage{
		Version:   &version,
		Type:      m.Type,
		ID:        m.ID,
		SessionID: m.SessionID,
	}
	if m.ReplyTo != "" {
		b, err := json.Marshal(m.ReplyTo)
		if err != nil {
			return nil, invalid("encode replyTo: %v", err)
		}
		w.ReplyTo = b
	}
	if m.OK != nil {
		b, err := json.Marshal(*m.OK)
		if err != nil {
			return nil, invalid("encode ok: %v", err)
		}
		w.OK = b
	}
	if m.Error != nil {
		b, err := json.Marshal(m.Error)
		if err != nil {
			return nil, invalid("encode error: %v", err)
		}
		w.Error = b
	}
	if m.Payload != nil {
		b, err := json.Marshal(m.Payload)
		if err != nil {
			return nil, invalid("encode payload: %v", err)
		}
		w.Payload = b
	}
	if m.Result != nil {
		b, err := json.Marshal(m.Result)
		if err != nil {
			return nil, invalid("encode result: %v", err)
		}
		w.Result = b
	}
	return json.Marshal(w)
}

// UnmarshalJSON decodes and validates one control message.
func (m *Message) UnmarshalJSON(data []byte) error {
	if m == nil {
		return invalid("message is nil")
	}
	decoded, err := decodeMessage(data)
	if err != nil {
		return err
	}
	*m = *decoded
	return nil
}

func decodeMessage(data []byte) (*Message, *Error) {
	w, err := decodeWire(data)
	if err != nil {
		return nil, err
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

	replyTo, hasReplyTo, perr := decodeWireString(w.ReplyTo, "replyTo")
	if perr != nil {
		return nil, perr
	}
	okValue, hasOK, perr := decodeWireBool(w.OK)
	if perr != nil {
		return nil, perr
	}
	errorValue, hasError, perr := decodeWireError(w.Error)
	if perr != nil {
		return nil, perr
	}

	m := &Message{
		Version:   *w.Version,
		Type:      w.Type,
		ID:        w.ID,
		ReplyTo:   replyTo,
		SessionID: w.SessionID,
		OK:        okValue,
		Error:     errorValue,
	}

	if w.Type == TypeError {
		if len(bytes.TrimSpace(w.Payload)) > 0 {
			return nil, invalid("type error must not include payload")
		}
		if len(bytes.TrimSpace(w.Result)) > 0 {
			return nil, invalid("type error must not include result")
		}
		if err := m.validate(); err != nil {
			return nil, err
		}
		return m, nil
	}

	if !hasOK {
		if len(bytes.TrimSpace(w.Result)) > 0 {
			return nil, invalid("result requires ok")
		}
		if hasReplyTo {
			return nil, invalid("replyTo requires ok")
		}
		if hasError {
			return nil, invalid("error requires ok")
		}
		payload, err := decodePayload(w.Type, w.Payload)
		if err != nil {
			return nil, err
		}
		m.Payload = payload
	} else {
		if len(bytes.TrimSpace(w.Payload)) > 0 {
			return nil, invalid("response must not include payload")
		}
		if *okValue {
			if len(bytes.TrimSpace(w.Result)) == 0 {
				return nil, invalid("result is required when ok is true")
			}
			if hasError {
				return nil, invalid("error must not be set when ok is true")
			}
			result, err := decodeResult(w.Type, w.Result)
			if err != nil {
				return nil, err
			}
			m.Result = result
		} else {
			if len(bytes.TrimSpace(w.Result)) > 0 {
				return nil, invalid("result must not be present when ok is false")
			}
			if !hasError {
				return nil, invalid("error is required when ok is false")
			}
		}
	}

	if err := m.validate(); err != nil {
		return nil, err
	}
	return m, nil
}

func decodeWire(data []byte) (*wireMessage, *Error) {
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
	return &w, nil
}

func decodeWireString(raw json.RawMessage, field string) (string, bool, *Error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return "", false, nil
	}
	if bytes.Equal(trimmed, []byte("null")) {
		return "", true, invalid("%s must be a string", field)
	}
	var value string
	if err := json.Unmarshal(trimmed, &value); err != nil {
		return "", true, invalid("%s must be a string", field)
	}
	return value, true, nil
}

func decodeWireBool(raw json.RawMessage) (*bool, bool, *Error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, false, nil
	}
	if bytes.Equal(trimmed, []byte("null")) {
		return nil, true, invalid("ok must be a boolean")
	}
	var value bool
	if err := json.Unmarshal(trimmed, &value); err != nil {
		return nil, true, invalid("ok must be a boolean")
	}
	return &value, true, nil
}

func decodeWireError(raw json.RawMessage) (*Error, bool, *Error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, false, nil
	}
	if bytes.Equal(trimmed, []byte("null")) || trimmed[0] != '{' {
		return nil, true, invalid("error must be a JSON object")
	}
	var value Error
	if err := json.Unmarshal(trimmed, &value); err != nil {
		return nil, true, invalid("invalid error object: %v", err)
	}
	return &value, true, nil
}

func decodePayload(typ MessageType, raw json.RawMessage) (any, *Error) {
	dst := newPayload(typ)
	if dst == nil {
		if isResponseOnly(typ) {
			return nil, invalid("message type %q must be a response with ok", typ)
		}
		return nil, invalid("message type %q does not accept a payload", typ)
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, invalid("payload is required for %s", typ)
	}
	if trimmed[0] != '{' {
		return nil, invalid("payload for %s must be a JSON object", typ)
	}
	if err := json.Unmarshal(trimmed, dst); err != nil {
		var perr *Error
		if errors.As(err, &perr) && perr.Code != ErrorCodeInvalidMessage {
			return nil, perr
		}
		return nil, invalid("invalid payload for %s: %v", typ, err)
	}
	if err := dst.(interface{ validate() *Error }).validate(); err != nil {
		return nil, err
	}
	return dst, nil
}

func decodeResult(typ MessageType, raw json.RawMessage) (any, *Error) {
	dst := newResult(typ)
	if dst == nil {
		return nil, invalid("message type %q does not support a success result", typ)
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, invalid("result is required when ok is true")
	}
	if trimmed[0] != '{' {
		return nil, invalid("result for %s must be a JSON object", typ)
	}
	if err := json.Unmarshal(trimmed, dst); err != nil {
		var perr *Error
		if errors.As(err, &perr) && perr.Code != ErrorCodeInvalidMessage {
			return nil, perr
		}
		return nil, invalid("invalid result for %s: %v", typ, err)
	}
	if err := dst.(interface{ validate() *Error }).validate(); err != nil {
		return nil, err
	}
	return dst, nil
}

func validatePayloadForType(typ MessageType, payload any) *Error {
	expected := newPayload(typ)
	if expected == nil {
		if isResponseOnly(typ) {
			return invalid("message type %q must be a response with ok", typ)
		}
		return invalid("message type %q does not accept a payload", typ)
	}
	if reflect.TypeOf(payload) != reflect.TypeOf(expected) {
		return invalid("payload type %T does not match message type %s", payload, typ)
	}
	return payload.(interface{ validate() *Error }).validate()
}

func validateResultForType(typ MessageType, result any) *Error {
	expected := newResult(typ)
	if expected == nil {
		return invalid("message type %q does not support a success result", typ)
	}
	if reflect.TypeOf(result) != reflect.TypeOf(expected) {
		return invalid("result type %T does not match message type %s", result, typ)
	}
	return result.(interface{ validate() *Error }).validate()
}

func newPayload(typ MessageType) any {
	switch typ {
	case TypeHello:
		return &Hello{}
	case TypeHeartbeat:
		return &Heartbeat{}
	case TypeSessionCreate:
		return &SessionCreate{}
	case TypeSessionClose:
		return &SessionClose{}
	case TypeInstanceCreate:
		return &InstanceCreate{}
	case TypeInstanceDestroy:
		return &InstanceDestroy{}
	case TypeConnectionCreate:
		return &ConnectionCreate{}
	case TypeConnectionRemove:
		return &ConnectionRemove{}
	case TypeStreamOpen:
		return &StreamOpen{}
	case TypeStreamStart:
		return &StreamStart{}
	case TypeStreamClose:
		return &StreamClose{}
	case TypeParamList:
		return &ParamList{}
	case TypeParamGet:
		return &ParamGet{}
	case TypeParamSet:
		return &ParamSet{}
	case TypeEventInstanceLost:
		return &EventInstanceLost{}
	case TypeEventStreamState:
		return &EventStreamState{}
	case TypeEventParamChanged:
		return &EventParamChanged{}
	default:
		return nil
	}
}

func newResult(typ MessageType) any {
	switch typ {
	case TypeWelcome:
		return &Welcome{}
	case TypeHeartbeatAck:
		return &HeartbeatAck{}
	case TypeSessionCreate:
		return &SessionCreated{}
	case TypeSessionClose:
		return &SessionClosed{}
	case TypeInstanceCreate:
		return &InstanceInfo{}
	case TypeInstanceDestroy:
		return &InstanceDestroyed{}
	case TypeConnectionCreate:
		return &ConnectionInfo{}
	case TypeConnectionRemove:
		return &ConnectionRemoved{}
	case TypeStreamOpen:
		return &StreamOpenResult{}
	case TypeStreamStart:
		return &StreamStartResult{}
	case TypeStreamClose:
		return &StreamCloseResult{}
	case TypeParamList:
		return &ParamListResult{}
	case TypeParamGet:
		return &ParamValue{}
	case TypeParamSet:
		return &ParamValue{}
	default:
		return nil
	}
}

func isResponseOnly(typ MessageType) bool {
	return typ == TypeWelcome || typ == TypeHeartbeatAck
}

func requiresSession(typ MessageType) bool {
	switch typ {
	case TypeSessionClose,
		TypeInstanceCreate, TypeInstanceDestroy,
		TypeConnectionCreate, TypeConnectionRemove,
		TypeStreamOpen, TypeStreamStart, TypeStreamClose,
		TypeParamList, TypeParamGet, TypeParamSet:
		return true
	default:
		return typ.IsEvent()
	}
}

func boolPtr(v bool) *bool {
	return &v
}

// NewRequest constructs and validates a request message.
func NewRequest(id string, typ MessageType, sessionID string, payload any) (*Message, error) {
	m := &Message{
		Version:   ProtocolVersion,
		Type:      typ,
		ID:        id,
		SessionID: sessionID,
		Payload:   payload,
	}
	if err := m.validate(); err != nil {
		return nil, err
	}
	return m, nil
}

// NewEvent constructs and validates an event message.
func NewEvent(id string, typ MessageType, sessionID string, payload any) (*Message, error) {
	if !typ.IsEvent() {
		return nil, invalid("message type %q is not an event", typ)
	}
	m := &Message{
		Version:   ProtocolVersion,
		Type:      typ,
		ID:        id,
		SessionID: sessionID,
		Payload:   payload,
	}
	if err := m.validate(); err != nil {
		return nil, err
	}
	return m, nil
}

// NewSuccessResponse constructs and validates a successful response to req.
func NewSuccessResponse(req *Message, id string, result any) (*Message, error) {
	if req == nil {
		return nil, invalid("request is required")
	}
	if err := req.validate(); err != nil {
		return nil, err
	}
	if req.OK != nil || req.Type == TypeError {
		return nil, invalid("response requires a request message")
	}
	typ := req.Type
	switch req.Type {
	case TypeHello:
		typ = TypeWelcome
	case TypeHeartbeat:
		typ = TypeHeartbeatAck
	}
	m := &Message{
		Version:   ProtocolVersion,
		Type:      typ,
		ID:        id,
		ReplyTo:   req.ID,
		SessionID: req.SessionID,
		OK:        boolPtr(true),
		Result:    result,
	}
	if err := m.validate(); err != nil {
		return nil, err
	}
	return m, nil
}

// NewErrorResponse constructs and validates an error response to req. If req
// is nil, it constructs an unsolicited error message with type "error".
func NewErrorResponse(req *Message, id string, perr *Error) (*Message, error) {
	if perr == nil {
		return nil, invalid("error is required")
	}
	m := &Message{
		Version: ProtocolVersion,
		Type:    TypeError,
		ID:      id,
		OK:      boolPtr(false),
		Error:   perr,
	}
	if req != nil {
		if err := req.validate(); err != nil {
			return nil, err
		}
		if req.OK != nil || req.Type == TypeError {
			return nil, invalid("response requires a request message")
		}
		m.Type = req.Type
		m.ReplyTo = req.ID
		m.SessionID = req.SessionID
	}
	if err := m.validate(); err != nil {
		return nil, err
	}
	return m, nil
}
