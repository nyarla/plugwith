package pluginhost

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/nyarla/plugwith/network/proto"
)

func mustRequest(t *testing.T, id string, typ MessageType, payload any) *Message {
	t.Helper()
	m, err := NewRequest(id, typ, payload)
	if err != nil {
		t.Fatalf("NewRequest(%q, %s): %v", id, typ, err)
	}
	return m
}

func mustSuccess(t *testing.T, req *Message, id string, result any) *Message {
	t.Helper()
	m, err := NewSuccessResponse(req, id, result)
	if err != nil {
		t.Fatalf("NewSuccessResponse: %v", err)
	}
	return m
}

func mustErrorMessage(t *testing.T, id, replyTo string, code proto.ErrorCode) *Message {
	t.Helper()
	ok := false
	m := &Message{
		Version: ProtocolVersion,
		Type:    TypeError,
		ID:      id,
		ReplyTo: replyTo,
		OK:      &ok,
		Error:   &proto.Error{Code: code, Message: "bad message"},
	}
	if err := m.Validate(); err != nil {
		t.Fatalf("error message Validate: %v", err)
	}
	return m
}

func TestMessageRoundTrip(t *testing.T) {
	pingReq := mustRequest(t, "p-1", TypePing, &Ping{})
	shutdownReq := mustRequest(t, "s-1", TypeShutdown, &Shutdown{Reason: "done"})
	createReq := mustRequest(t, "c-1", TypeInstanceCreate, &InstanceCreate{})
	destroyReq := mustRequest(t, "d-1", TypeInstanceDestroy, &InstanceDestroy{})
	ready := mustRequest(t, "r-1", TypeReady, &Ready{PID: 1234, UDPEndpoint: &UDPEndpoint{Host: "127.0.0.1", Port: 20001}})

	cases := []struct {
		name string
		msg  *Message
	}{
		{name: "ready event", msg: ready},
		{name: "ping request", msg: pingReq},
		{name: "shutdown request", msg: shutdownReq},
		{name: "instance create request", msg: createReq},
		{name: "instance destroy request", msg: destroyReq},
		{name: "ping response", msg: mustSuccess(t, pingReq, "p-2", &PingResult{PID: 1234})},
		{name: "shutdown response", msg: mustSuccess(t, shutdownReq, "s-2", &ShutdownResult{State: ShutdownStateStopped})},
		{name: "instance create response", msg: mustSuccess(t, createReq, "c-2", &InstanceInfo{
			Name: "Gain", Inputs: 2, Outputs: 2, SampleRate: 48000, FramesPerPacket: 128, State: InstanceStateCreated,
		})},
		{name: "instance destroy response", msg: mustSuccess(t, destroyReq, "d-2", &InstanceDestroyed{State: InstanceStateStopped})},
		{name: "stream open request", msg: mustRequest(t, "so-1", TypeStreamOpen, &StreamOpen{StreamID: 7, Media: "audio", Channels: 2, SampleRate: 48000, FramesPerPacket: 128})},
		{name: "stream start request", msg: mustRequest(t, "ss-1", TypeStreamStart, &StreamStart{StreamID: 7})},
		{name: "stream close request", msg: mustRequest(t, "sc-1", TypeStreamClose, &StreamClose{StreamID: 7, Reason: "done"})},
		{name: "stream open response", msg: mustSuccess(t, mustRequest(t, "so-1", TypeStreamOpen, &StreamOpen{StreamID: 7}), "so-2", &StreamOpenResult{StreamID: 7, State: StreamStateCreated, UDPEndpoint: &UDPEndpoint{Host: "127.0.0.1", Port: 20000}})},
		{name: "stream start response", msg: mustSuccess(t, mustRequest(t, "ss-1", TypeStreamStart, &StreamStart{StreamID: 7}), "ss-2", &StreamStartResult{StreamID: 7, State: StreamStateStarted})},
		{name: "stream close response", msg: mustSuccess(t, mustRequest(t, "sc-1", TypeStreamClose, &StreamClose{StreamID: 7}), "sc-2", &StreamCloseResult{StreamID: 7, State: StreamStateStopped})},
		{name: "error response", msg: mustErrorMessage(t, "e-1", "p-1", proto.ErrorCodeInvalidMessage)},
		{name: "error notification", msg: mustErrorMessage(t, "e-2", "", proto.ErrorCodeInvalidMessage)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data, err := Encode(tc.msg)
			if err != nil {
				t.Fatalf("Encode: %v", err)
			}
			decoded, err := Decode(data)
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}
			if decoded.Version != tc.msg.Version || decoded.Type != tc.msg.Type ||
				decoded.ID != tc.msg.ID || decoded.ReplyTo != tc.msg.ReplyTo {
				t.Fatalf("decoded envelope = %+v, want %+v", decoded, tc.msg)
			}
			if (decoded.OK == nil) != (tc.msg.OK == nil) ||
				(decoded.OK != nil && *decoded.OK != *tc.msg.OK) {
				t.Fatalf("decoded OK = %v, want %v", decoded.OK, tc.msg.OK)
			}
			switch tc.msg.Type {
			case TypeReady:
				if got, ok := decoded.Payload.(*Ready); !ok || got.PID != 1234 ||
					got.UDPEndpoint == nil || got.UDPEndpoint.Host != "127.0.0.1" || got.UDPEndpoint.Port != 20001 {
					t.Fatalf("decoded ready = %#v", decoded.Payload)
				}
			case TypePing:
				if tc.msg.OK == nil {
					if _, ok := decoded.Payload.(*Ping); !ok {
						t.Fatalf("decoded ping payload = %#v", decoded.Payload)
					}
				} else if got, ok := decoded.Result.(*PingResult); !ok || got.PID != 1234 {
					t.Fatalf("decoded ping result = %#v", decoded.Result)
				}
			case TypeShutdown:
				if tc.msg.OK == nil {
					got, ok := decoded.Payload.(*Shutdown)
					if !ok || got.Reason != "done" {
						t.Fatalf("decoded shutdown payload = %#v", decoded.Payload)
					}
				} else if got, ok := decoded.Result.(*ShutdownResult); !ok || got.State != ShutdownStateStopped {
					t.Fatalf("decoded shutdown result = %#v", decoded.Result)
				}
			case TypeInstanceCreate:
				if tc.msg.OK == nil {
					if _, ok := decoded.Payload.(*InstanceCreate); !ok {
						t.Fatalf("decoded instance.create payload = %#v", decoded.Payload)
					}
				} else if got, ok := decoded.Result.(*InstanceInfo); !ok ||
					got.Name != "Gain" || got.Inputs != 2 || got.Outputs != 2 ||
					got.SampleRate != 48000 || got.FramesPerPacket != 128 ||
					got.State != InstanceStateCreated {
					t.Fatalf("decoded instance.create result = %#v", decoded.Result)
				}
			case TypeInstanceDestroy:
				if tc.msg.OK == nil {
					if _, ok := decoded.Payload.(*InstanceDestroy); !ok {
						t.Fatalf("decoded instance.destroy payload = %#v", decoded.Payload)
					}
				} else if got, ok := decoded.Result.(*InstanceDestroyed); !ok || got.State != InstanceStateStopped {
					t.Fatalf("decoded instance.destroy result = %#v", decoded.Result)
				}
			case TypeStreamOpen:
				if tc.msg.OK == nil {
					got, ok := decoded.Payload.(*StreamOpen)
					if !ok || got.StreamID != 7 || got.Media != "audio" || got.Channels != 2 || got.SampleRate != 48000 || got.FramesPerPacket != 128 {
						t.Fatalf("decoded stream.open payload = %#v", decoded.Payload)
					}
				} else if got, ok := decoded.Result.(*StreamOpenResult); !ok || got.StreamID != 7 ||
					got.State != StreamStateCreated || got.UDPEndpoint == nil || got.UDPEndpoint.Port != 20000 {
					t.Fatalf("decoded stream.open result = %#v", decoded.Result)
				}
			case TypeStreamStart:
				if tc.msg.OK == nil {
					if got, ok := decoded.Payload.(*StreamStart); !ok || got.StreamID != 7 {
						t.Fatalf("decoded stream.start payload = %#v", decoded.Payload)
					}
				} else if got, ok := decoded.Result.(*StreamStartResult); !ok || got.StreamID != 7 || got.State != StreamStateStarted {
					t.Fatalf("decoded stream.start result = %#v", decoded.Result)
				}
			case TypeStreamClose:
				if tc.msg.OK == nil {
					if got, ok := decoded.Payload.(*StreamClose); !ok || got.StreamID != 7 || got.Reason != "done" {
						t.Fatalf("decoded stream.close payload = %#v", decoded.Payload)
					}
				} else if got, ok := decoded.Result.(*StreamCloseResult); !ok || got.StreamID != 7 || got.State != StreamStateStopped {
					t.Fatalf("decoded stream.close result = %#v", decoded.Result)
				}
			case TypeError:
				if decoded.Error == nil || decoded.Error.Code != proto.ErrorCodeInvalidMessage {
					t.Fatalf("decoded error = %#v", decoded.Error)
				}
			}
		})
	}
}

func TestDecodeValidation(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		code proto.ErrorCode
	}{
		{name: "empty", raw: "", code: proto.ErrorCodeInvalidMessage},
		{name: "array", raw: "[]", code: proto.ErrorCodeInvalidMessage},
		{name: "invalid json", raw: "{", code: proto.ErrorCodeInvalidMessage},
		{name: "multiple values", raw: `{"v":1,"type":"ping","id":"1","payload":{}} {}`, code: proto.ErrorCodeInvalidMessage},
		{name: "missing version", raw: `{"type":"ping","id":"1","payload":{}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "unsupported version", raw: `{"v":2,"type":"ping","id":"1","payload":{}}`, code: proto.ErrorCodeUnsupportedVersion},
		{name: "fractional version", raw: `{"v":1.0,"type":"ping","id":"1","payload":{}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "missing type", raw: `{"v":1,"id":"1","payload":{}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "unknown type", raw: `{"v":1,"type":"future","id":"1","payload":{}}`, code: proto.ErrorCodeUnsupportedMessage},
		{name: "missing id", raw: `{"v":1,"type":"ping","payload":{}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "blank id", raw: `{"v":1,"type":"ping","id":"  ","payload":{}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "missing payload", raw: `{"v":1,"type":"ping","id":"1"}`, code: proto.ErrorCodeInvalidMessage},
		{name: "null payload", raw: `{"v":1,"type":"ping","id":"1","payload":null}`, code: proto.ErrorCodeInvalidMessage},
		{name: "array payload", raw: `{"v":1,"type":"ping","id":"1","payload":[]}`, code: proto.ErrorCodeInvalidMessage},
		{name: "null replyTo", raw: `{"v":1,"type":"ping","id":"1","replyTo":null,"payload":{}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "null ok", raw: `{"v":1,"type":"ping","id":"1","ok":null,"replyTo":"0","result":{"pid":1}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "request replyTo", raw: `{"v":1,"type":"ping","id":"1","replyTo":"0","payload":{}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "request result", raw: `{"v":1,"type":"ping","id":"1","result":{"pid":1}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "request error", raw: `{"v":1,"type":"ping","id":"1","error":{"code":"invalid_message","message":"x"}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "ready missing pid", raw: `{"v":1,"type":"ready","id":"1","payload":{"udpEndpoint":{"host":"127.0.0.1","port":20000}}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "ready zero pid", raw: `{"v":1,"type":"ready","id":"1","payload":{"pid":0,"udpEndpoint":{"host":"127.0.0.1","port":20000}}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "ready negative pid", raw: `{"v":1,"type":"ready","id":"1","payload":{"pid":-1,"udpEndpoint":{"host":"127.0.0.1","port":20000}}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "ready string pid", raw: `{"v":1,"type":"ready","id":"1","payload":{"pid":"1","udpEndpoint":{"host":"127.0.0.1","port":20000}}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "ready missing endpoint", raw: `{"v":1,"type":"ready","id":"1","payload":{"pid":1}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "ready zero endpoint port", raw: `{"v":1,"type":"ready","id":"1","payload":{"pid":1,"udpEndpoint":{"host":"127.0.0.1","port":0}}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "ready blank endpoint host", raw: `{"v":1,"type":"ready","id":"1","payload":{"pid":1,"udpEndpoint":{"host":" ","port":20000}}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "stream open missing stream id", raw: `{"v":1,"type":"stream.open","id":"1","payload":{}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "stream open bad media", raw: `{"v":1,"type":"stream.open","id":"1","payload":{"streamId":1,"media":"midi"}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "stream start zero stream id", raw: `{"v":1,"type":"stream.start","id":"1","payload":{"streamId":0}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "stream close missing stream id", raw: `{"v":1,"type":"stream.close","id":"1","payload":{}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "stream open result wrong state", raw: `{"v":1,"type":"stream.open","id":"2","replyTo":"1","ok":true,"result":{"streamId":1,"state":"started","udpEndpoint":{"host":"127.0.0.1","port":20000}}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "stream open result missing endpoint", raw: `{"v":1,"type":"stream.open","id":"2","replyTo":"1","ok":true,"result":{"streamId":1,"state":"created"}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "stream start result wrong state", raw: `{"v":1,"type":"stream.start","id":"2","replyTo":"1","ok":true,"result":{"streamId":1,"state":"created"}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "stream close result wrong state", raw: `{"v":1,"type":"stream.close","id":"2","replyTo":"1","ok":true,"result":{"streamId":1,"state":"started"}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "response missing replyTo", raw: `{"v":1,"type":"ping","id":"2","ok":true,"result":{"pid":1}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "response blank replyTo", raw: `{"v":1,"type":"ping","id":"2","replyTo":" ","ok":true,"result":{"pid":1}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "response payload", raw: `{"v":1,"type":"ping","id":"2","replyTo":"1","ok":true,"payload":{},"result":{"pid":1}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "success missing result", raw: `{"v":1,"type":"ping","id":"2","replyTo":"1","ok":true}`, code: proto.ErrorCodeInvalidMessage},
		{name: "success null result", raw: `{"v":1,"type":"ping","id":"2","replyTo":"1","ok":true,"result":null}`, code: proto.ErrorCodeInvalidMessage},
		{name: "success with error", raw: `{"v":1,"type":"ping","id":"2","replyTo":"1","ok":true,"result":{"pid":1},"error":{"code":"invalid_message","message":"x"}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "failure missing error", raw: `{"v":1,"type":"ping","id":"2","replyTo":"1","ok":false}`, code: proto.ErrorCodeInvalidMessage},
		{name: "failure with result", raw: `{"v":1,"type":"ping","id":"2","replyTo":"1","ok":false,"result":{"pid":1},"error":{"code":"invalid_message","message":"x"}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "ping zero pid result", raw: `{"v":1,"type":"ping","id":"2","replyTo":"1","ok":true,"result":{"pid":0}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "shutdown wrong state", raw: `{"v":1,"type":"shutdown","id":"2","replyTo":"1","ok":true,"result":{"state":"running"}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "instance create null payload", raw: `{"v":1,"type":"instance.create","id":"1","payload":null}`, code: proto.ErrorCodeInvalidMessage},
		{name: "instance create array payload", raw: `{"v":1,"type":"instance.create","id":"1","payload":[]}`, code: proto.ErrorCodeInvalidMessage},
		{name: "instance create missing result", raw: `{"v":1,"type":"instance.create","id":"2","replyTo":"1","ok":true}`, code: proto.ErrorCodeInvalidMessage},
		{name: "instance create negative channels", raw: `{"v":1,"type":"instance.create","id":"2","replyTo":"1","ok":true,"result":{"inputs":-1,"outputs":2,"sampleRate":48000,"framesPerPacket":128,"state":"created"}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "instance create zero sample rate", raw: `{"v":1,"type":"instance.create","id":"2","replyTo":"1","ok":true,"result":{"inputs":2,"outputs":2,"sampleRate":0,"framesPerPacket":128,"state":"created"}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "instance create zero frames", raw: `{"v":1,"type":"instance.create","id":"2","replyTo":"1","ok":true,"result":{"inputs":2,"outputs":2,"sampleRate":48000,"framesPerPacket":0,"state":"created"}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "instance create wrong state", raw: `{"v":1,"type":"instance.create","id":"2","replyTo":"1","ok":true,"result":{"inputs":2,"outputs":2,"sampleRate":48000,"framesPerPacket":128,"state":"stopped"}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "instance destroy null payload", raw: `{"v":1,"type":"instance.destroy","id":"1","payload":null}`, code: proto.ErrorCodeInvalidMessage},
		{name: "instance destroy wrong state", raw: `{"v":1,"type":"instance.destroy","id":"2","replyTo":"1","ok":true,"result":{"state":"created"}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "ready success response", raw: `{"v":1,"type":"ready","id":"2","replyTo":"1","ok":true,"result":{"pid":1}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "error ok true", raw: `{"v":1,"type":"error","id":"2","replyTo":"1","ok":true,"error":{"code":"invalid_message","message":"x"}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "error missing ok", raw: `{"v":1,"type":"error","id":"2","error":{"code":"invalid_message","message":"x"}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "error missing error", raw: `{"v":1,"type":"error","id":"2","ok":false}`, code: proto.ErrorCodeInvalidMessage},
		{name: "error payload", raw: `{"v":1,"type":"error","id":"2","ok":false,"payload":{},"error":{"code":"invalid_message","message":"x"}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "unknown error code", raw: `{"v":1,"type":"error","id":"2","ok":false,"error":{"code":"made_up","message":"x"}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "empty error message", raw: `{"v":1,"type":"error","id":"2","ok":false,"error":{"code":"invalid_message","message":" "}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "error null object", raw: `{"v":1,"type":"error","id":"2","ok":false,"error":null}`, code: proto.ErrorCodeInvalidMessage},
		{name: "error non object", raw: `{"v":1,"type":"error","id":"2","ok":false,"error":"x"}`, code: proto.ErrorCodeInvalidMessage},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg, err := Decode([]byte(tt.raw))
			if err == nil {
				t.Fatalf("Decode(%q) = %+v, want error", tt.raw, msg)
			}
			if msg != nil {
				t.Fatalf("Decode(%q) returned non-nil message %+v", tt.raw, msg)
			}
			perr, ok := proto.AsError(err)
			if !ok {
				t.Fatalf("Decode(%q) error %v is not *proto.Error", tt.raw, err)
			}
			if perr.Code != tt.code {
				t.Fatalf("Decode(%q) code = %s, want %s (%v)", tt.raw, perr.Code, tt.code, err)
			}
		})
	}
}

func TestDecodeIgnoresUnknownFields(t *testing.T) {
	raw := `{"v":1,"type":"ready","id":"r1","payload":{"pid":42,"udpEndpoint":{"host":"127.0.0.1","port":20000},"future":true},"extra":{"x":1}}`
	msg, err := Decode([]byte(raw))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	ready, ok := msg.Payload.(*Ready)
	if !ok || ready.PID != 42 {
		t.Fatalf("ready payload = %#v", msg.Payload)
	}
	data, err := Encode(msg)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if strings.Contains(string(data), "future") || strings.Contains(string(data), "extra") {
		t.Fatalf("re-encoded message kept unknown fields: %s", data)
	}
}

func TestConstructorsAndValidationErrors(t *testing.T) {
	if _, err := Encode(nil); err == nil {
		t.Fatal("Encode(nil) succeeded")
	}
	if _, err := NewRequest("", TypePing, &Ping{}); err == nil {
		t.Fatal("NewRequest with empty id succeeded")
	}
	if _, err := NewRequest("1", "unknown", &Ping{}); err == nil {
		t.Fatal("NewRequest with unknown type succeeded")
	}
	if _, err := NewRequest("1", TypePing, &Ready{PID: 1}); err == nil {
		t.Fatal("NewRequest with wrong payload type succeeded")
	}
	if _, err := NewRequest("1", TypeError, &Ping{}); err == nil {
		t.Fatal("NewRequest with error type succeeded")
	}
	if _, err := NewRequest("1", TypePing, Ping{}); err != nil {
		t.Fatalf("NewRequest with value payload: %v", err)
	}
	if _, err := NewRequest("1", TypeInstanceCreate, &Ping{}); err == nil {
		t.Fatal("NewRequest with wrong instance.create payload succeeded")
	}
	if _, err := NewRequest("1", TypeInstanceDestroy, &Ping{}); err == nil {
		t.Fatal("NewRequest with wrong instance.destroy payload succeeded")
	}
	if _, err := NewRequest("1", TypeStreamOpen, &Ping{}); err == nil {
		t.Fatal("NewRequest with wrong stream.open payload succeeded")
	}
	if _, err := NewRequest("1", TypeStreamStart, &Ping{}); err == nil {
		t.Fatal("NewRequest with wrong stream.start payload succeeded")
	}
	if _, err := NewRequest("1", TypeStreamClose, &Ping{}); err == nil {
		t.Fatal("NewRequest with wrong stream.close payload succeeded")
	}
	if _, err := NewSuccessResponse(nil, "2", &PingResult{PID: 1}); err == nil {
		t.Fatal("NewSuccessResponse(nil) succeeded")
	}
	resp := mustSuccess(t, mustRequest(t, "1", TypePing, &Ping{}), "2", &PingResult{PID: 1})
	if _, err := NewSuccessResponse(resp, "3", &PingResult{PID: 1}); err == nil {
		t.Fatal("NewSuccessResponse with response request succeeded")
	}
	if _, err := NewErrorResponse(nil, "2", &proto.Error{Code: proto.ErrorCodeInvalidMessage, Message: "x"}); err == nil {
		t.Fatal("NewErrorResponse(nil) succeeded")
	}
	if _, err := NewErrorResponse(resp, "2", &proto.Error{Code: proto.ErrorCodeInvalidMessage, Message: "x"}); err == nil {
		t.Fatal("NewErrorResponse with response request succeeded")
	}
	if _, err := NewErrorNotification("2", nil); err == nil {
		t.Fatal("NewErrorNotification with nil error succeeded")
	}

	ok := true
	bad := []*Message{
		nil,
		{Version: 0, Type: TypePing, ID: "1", Payload: &Ping{}},
		{Version: 2, Type: TypePing, ID: "1", Payload: &Ping{}},
		{Version: 1, Type: "unknown", ID: "1", Payload: &Ping{}},
		{Version: 1, Type: TypePing, ID: "", Payload: &Ping{}},
		{Version: 1, Type: TypePing, ID: "1"},
		{Version: 1, Type: TypeError, ID: "1", OK: &ok},
		{Version: 1, Type: TypePing, ID: "1", OK: &ok, ReplyTo: "0", Result: &PingResult{PID: 1}, Error: &proto.Error{Code: proto.ErrorCodeInvalidMessage, Message: "x"}},
	}
	for i, msg := range bad {
		if _, err := Encode(msg); err == nil {
			t.Errorf("Encode(bad[%d]) succeeded", i)
		}
	}
}

func TestFrameReaderWriter(t *testing.T) {
	var buf bytes.Buffer
	w := NewFrameWriter(&buf, 64)
	if err := w.WriteFrame([]byte(`{"a":1}`)); err != nil {
		t.Fatalf("WriteFrame: %v", err)
	}
	if err := w.WriteFrame([]byte(`{"b":2}`)); err != nil {
		t.Fatalf("WriteFrame: %v", err)
	}
	r := NewFrameReader(bytes.NewReader(buf.Bytes()), 64)
	for _, want := range []string{`{"a":1}`, `{"b":2}`} {
		got, err := r.ReadFrame()
		if err != nil {
			t.Fatalf("ReadFrame: %v", err)
		}
		if string(got) != want {
			t.Fatalf("ReadFrame = %q, want %q", got, want)
		}
	}
	if _, err := r.ReadFrame(); !errors.Is(err, io.EOF) {
		t.Fatalf("final ReadFrame error = %v, want EOF", err)
	}

	// CRLF input is accepted and CR is stripped.
	r = NewFrameReader(strings.NewReader("{\"a\":1}\r\n\n"), 64)
	if got, err := r.ReadFrame(); err != nil || string(got) != `{"a":1}` {
		t.Fatalf("CRLF ReadFrame = %q, %v", got, err)
	}
	if got, err := r.ReadFrame(); err != nil || len(got) != 0 {
		t.Fatalf("empty line ReadFrame = %q, %v", got, err)
	}

	// The frame limit counts bytes before LF, including a CR before LF.
	r = NewFrameReader(strings.NewReader("12345\r\n"), 5)
	if _, err := r.ReadFrame(); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("CRLF at limit ReadFrame = %v, want ErrFrameTooLarge", err)
	}
	r = NewFrameReader(strings.NewReader("12345\r\n"), 6)
	if got, err := r.ReadFrame(); err != nil || string(got) != "12345" {
		t.Fatalf("CRLF within limit ReadFrame = %q, %v", got, err)
	}

	// Writer rejects oversized or multi-line frames without writing.
	buf.Reset()
	w = NewFrameWriter(&buf, 4)
	if err := w.WriteFrame([]byte("12345")); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("oversized WriteFrame = %v", err)
	}
	if err := w.WriteFrame([]byte("1\n2")); !errors.Is(err, ErrInvalidFrame) {
		t.Fatalf("newline WriteFrame = %v", err)
	}
	if err := w.WriteFrame([]byte("1\r2")); !errors.Is(err, ErrInvalidFrame) {
		t.Fatalf("CR WriteFrame = %v", err)
	}
	if buf.Len() != 0 {
		t.Fatalf("rejected frames wrote %q", buf.String())
	}

	// Reader discards the rest of an oversized line and recovers on next frame.
	r = NewFrameReader(strings.NewReader("123456789\nok\n"), 4)
	if _, err := r.ReadFrame(); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("oversized ReadFrame = %v", err)
	}
	if got, err := r.ReadFrame(); err != nil || string(got) != "ok" {
		t.Fatalf("recovery ReadFrame = %q, %v", got, err)
	}

	// Oversized line containing newline in the same chunk.
	r = NewFrameReader(strings.NewReader("123456789\nok\n"), 4)
	if _, err := r.ReadFrame(); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("oversized newline ReadFrame = %v", err)
	}
	if got, err := r.ReadFrame(); err != nil || string(got) != "ok" {
		t.Fatalf("recovery2 ReadFrame = %q, %v", got, err)
	}

	// Truncated partial line reports a distinct error.
	r = NewFrameReader(strings.NewReader("partial"), 64)
	if _, err := r.ReadFrame(); !errors.Is(err, ErrTruncatedFrame) {
		t.Fatalf("truncated ReadFrame = %v", err)
	}
}

func TestFrameWriterConcurrentWrites(t *testing.T) {
	var buf bytes.Buffer
	w := NewFrameWriter(&buf, 1024)
	const writers = 16
	const perWriter = 20
	var wg sync.WaitGroup
	wg.Add(writers)
	for i := 0; i < writers; i++ {
		go func(i int) {
			defer wg.Done()
			for j := 0; j < perWriter; j++ {
				_ = w.WriteFrame([]byte(`{"concurrent":true,"data":"payload"}`))
			}
		}(i)
	}
	wg.Wait()
	r := NewFrameReader(bytes.NewReader(buf.Bytes()), 1024)
	count := 0
	for {
		frame, err := r.ReadFrame()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("ReadFrame: %v", err)
		}
		if string(frame) != `{"concurrent":true,"data":"payload"}` {
			t.Fatalf("interleaved frame %q", frame)
		}
		count++
	}
	if count != writers*perWriter {
		t.Fatalf("frame count = %d, want %d", count, writers*perWriter)
	}
}

func intPtr(v int) *int { return &v }

func uint16Ptr(v uint16) *uint16 { return &v }

func TestLocalIPCPWN003MessageRoundTrip(t *testing.T) {
	createReq := mustRequest(t, "create-pwn", TypeInstanceCreate, &InstanceCreate{
		Plugin:          &PluginSelection{Format: PluginFormatCLAP, Path: "/plugins/gain.clap", ID: "jp.nyarla.gain"},
		SampleRate:      48000,
		FramesPerPacket: 128,
	})
	info := &InstanceInfo{
		Name:            "Gain",
		Inputs:          2,
		Outputs:         2,
		Format:          PluginFormatCLAP,
		PluginID:        "jp.nyarla.gain",
		Vendor:          "nyarla",
		MidiIn:          1,
		MidiOut:         1,
		LatencySamples:  intPtr(0),
		TailSamples:     intPtr(-1),
		SampleFormats:   []string{"float32", "float64"},
		SampleRate:      48000,
		FramesPerPacket: 128,
		State:           InstanceStateCreated,
		UDPEndpoint:     &UDPEndpoint{Host: "127.0.0.1", Port: 20001},
	}
	openReq := mustRequest(t, "open-pwn", TypeStreamOpen, &StreamOpen{
		StreamID:        9,
		Media:           MediaAudio,
		AudioIn:         uint16Ptr(1),
		AudioOut:        uint16Ptr(2),
		SampleRate:      48000,
		FramesPerPacket: 64,
		SendEndpoint:    &UDPEndpoint{Host: "127.0.0.1", Port: 20100},
		ReceiveEndpoint: &UDPEndpoint{Host: "127.0.0.1", Port: 20001},
	})
	midiReq := mustRequest(t, "open-midi", TypeStreamOpen, &StreamOpen{
		StreamID:        10,
		Media:           MediaMIDI,
		SampleRate:      48000,
		FramesPerPacket: 128,
	})
	paramListReq := mustRequest(t, "param-list", TypeParamList, &ParamList{})
	paramGetReq := mustRequest(t, "param-get", TypeParamGet, &ParamGet{Index: intPtr(0), ParameterID: "id:1"})
	paramSetReq := mustRequest(t, "param-set", TypeParamSet, &ParamSet{ParameterID: "id:1", Value: 0.35})
	paramInfo := ParamInfo{
		Index:        0,
		ParameterID:  "id:1",
		Name:         "Gain",
		ShortName:    "Gain",
		Module:       "main",
		Unit:         "dB",
		Value:        0.35,
		Display:      "-6.0 dB",
		DefaultValue: 0.5,
		StepCount:    0,
		Automatable:  true,
		ReadOnly:     false,
	}
	paramValue := &ParamValue{Index: 0, ParameterID: "id:1", Value: 0.35, Display: "-6.0 dB"}
	event := mustRequest(t, "evt-1", TypeEventParamChanged, &EventParamChanged{
		ParameterID: "id:1",
		Value:       0.25,
		Index:       intPtr(0),
		Display:     "-10.0 dB",
	})
	cases := []*Message{
		createReq,
		mustSuccess(t, createReq, "create-pwn-resp", info),
		openReq,
		mustSuccess(t, openReq, "open-pwn-resp", &StreamOpenResult{StreamID: 9, State: StreamStateCreated, UDPEndpoint: &UDPEndpoint{Host: "127.0.0.1", Port: 20001}}),
		midiReq,
		mustRequest(t, "start-pwn", TypeStreamStart, &StreamStart{StreamID: 9}),
		mustSuccess(t, mustRequest(t, "start-pwn", TypeStreamStart, &StreamStart{StreamID: 9}), "start-pwn-resp", &StreamStartResult{StreamID: 9, State: StreamStateStarted, StartSamplePos: 4096}),
		paramListReq,
		mustSuccess(t, paramListReq, "param-list-resp", &ParamListResult{Parameters: []ParamInfo{paramInfo}}),
		paramGetReq,
		mustSuccess(t, paramGetReq, "param-get-resp", paramValue),
		paramSetReq,
		mustSuccess(t, paramSetReq, "param-set-resp", paramValue),
		event,
	}
	for _, msg := range cases {
		data, err := Encode(msg)
		if err != nil {
			t.Fatalf("Encode(%s): %v", msg.Type, err)
		}
		if _, err := Decode(data); err != nil {
			t.Fatalf("Decode(%s %s): %v\n%s", msg.Type, msg.ID, err, data)
		}
	}

	// Verify decoded values and list result.
	data, err := Encode(cases[len(cases)-1])
	if err != nil {
		t.Fatalf("Encode event: %v", err)
	}
	decoded, err := Decode(data)
	if err != nil {
		t.Fatalf("Decode event: %v", err)
	}
	gotEvent, ok := decoded.Payload.(*EventParamChanged)
	if !ok || gotEvent.ParameterID != "id:1" || gotEvent.Value != 0.25 ||
		gotEvent.Index == nil || *gotEvent.Index != 0 || gotEvent.Display != "-10.0 dB" {
		t.Fatalf("decoded event = %#v", decoded.Payload)
	}
	listResp := mustSuccess(t, paramListReq, "param-list-resp2", &ParamListResult{Parameters: []ParamInfo{paramInfo}})
	listData, err := Encode(listResp)
	if err != nil {
		t.Fatalf("Encode list response: %v", err)
	}
	decodedList, err := Decode(listData)
	if err != nil {
		t.Fatalf("Decode list response: %v", err)
	}
	gotList, ok := decodedList.Result.(*ParamListResult)
	if !ok || len(gotList.Parameters) != 1 || gotList.Parameters[0].ParameterID != "id:1" {
		t.Fatalf("decoded list = %#v", decodedList.Result)
	}
}

func TestLocalIPCPWN003ValidationErrors(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		code proto.ErrorCode
	}{
		{name: "instance plugin null", raw: `{"v":1,"type":"instance.create","id":"1","payload":{"plugin":null}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "instance plugin partial format only", raw: `{"v":1,"type":"instance.create","id":"1","payload":{"plugin":{"format":"clap"}}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "instance plugin partial id only", raw: `{"v":1,"type":"instance.create","id":"1","payload":{"plugin":{"id":"x"}}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "instance plugin bad format", raw: `{"v":1,"type":"instance.create","id":"1","payload":{"plugin":{"format":"au","path":"/p"}}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "instance plugin vst2 id", raw: `{"v":1,"type":"instance.create","id":"1","payload":{"plugin":{"format":"vst2","path":"/p","id":"x"}}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "instance plugin path NUL", raw: `{"v":1,"type":"instance.create","id":"1","payload":{"plugin":{"format":"clap","path":"/p\u0000"}}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "instance negative sample rate", raw: `{"v":1,"type":"instance.create","id":"1","payload":{"sampleRate":-1}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "instance info negative midi in", raw: `{"v":1,"type":"instance.create","id":"2","replyTo":"1","ok":true,"result":{"name":"G","inputs":2,"outputs":2,"midiIn":-1,"midiOut":0,"sampleRate":48000,"framesPerPacket":128,"state":"created"}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "instance info bad format", raw: `{"v":1,"type":"instance.create","id":"2","replyTo":"1","ok":true,"result":{"name":"G","inputs":2,"outputs":2,"format":"au","sampleRate":48000,"framesPerPacket":128,"state":"created"}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "instance info vst2 plugin id", raw: `{"v":1,"type":"instance.create","id":"2","replyTo":"1","ok":true,"result":{"name":"G","inputs":2,"outputs":2,"format":"vst2","pluginId":"x","sampleRate":48000,"framesPerPacket":128,"state":"created"}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "instance info negative latency", raw: `{"v":1,"type":"instance.create","id":"2","replyTo":"1","ok":true,"result":{"name":"G","inputs":2,"outputs":2,"latencySamples":-1,"sampleRate":48000,"framesPerPacket":128,"state":"created"}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "instance info tail below -1", raw: `{"v":1,"type":"instance.create","id":"2","replyTo":"1","ok":true,"result":{"name":"G","inputs":2,"outputs":2,"tailSamples":-2,"sampleRate":48000,"framesPerPacket":128,"state":"created"}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "instance info unknown sample format", raw: `{"v":1,"type":"instance.create","id":"2","replyTo":"1","ok":true,"result":{"name":"G","inputs":2,"outputs":2,"sampleFormats":["int16"],"sampleRate":48000,"framesPerPacket":128,"state":"created"}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "instance info duplicate sample format", raw: `{"v":1,"type":"instance.create","id":"2","replyTo":"1","ok":true,"result":{"name":"G","inputs":2,"outputs":2,"sampleFormats":["float32","float32"],"sampleRate":48000,"framesPerPacket":128,"state":"created"}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "instance info sample formats missing float32", raw: `{"v":1,"type":"instance.create","id":"2","replyTo":"1","ok":true,"result":{"name":"G","inputs":2,"outputs":2,"sampleFormats":["float64"],"sampleRate":48000,"framesPerPacket":128,"state":"created"}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "stream open audioIn only", raw: `{"v":1,"type":"stream.open","id":"1","payload":{"streamId":1,"audioIn":1}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "stream open audio both zero", raw: `{"v":1,"type":"stream.open","id":"1","payload":{"streamId":1,"audioIn":0,"audioOut":0}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "stream open audio channels mismatch", raw: `{"v":1,"type":"stream.open","id":"1","payload":{"streamId":1,"channels":2,"audioIn":1,"audioOut":2}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "stream open audioIn null", raw: `{"v":1,"type":"stream.open","id":"1","payload":{"streamId":1,"audioIn":null,"audioOut":2}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "stream open midi channels", raw: `{"v":1,"type":"stream.open","id":"1","payload":{"streamId":1,"media":"midi","channels":2,"sampleRate":48000,"framesPerPacket":128}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "stream open midi missing sample rate", raw: `{"v":1,"type":"stream.open","id":"1","payload":{"streamId":1,"media":"midi","framesPerPacket":128}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "stream open midi missing frames", raw: `{"v":1,"type":"stream.open","id":"1","payload":{"streamId":1,"media":"midi","sampleRate":48000}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "stream open bad media", raw: `{"v":1,"type":"stream.open","id":"1","payload":{"streamId":1,"media":"video","sampleRate":48000,"framesPerPacket":128}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "stream open invalid send endpoint", raw: `{"v":1,"type":"stream.open","id":"1","payload":{"streamId":1,"sendEndpoint":{"host":"","port":1}}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "stream open MTU audio", raw: `{"v":1,"type":"stream.open","id":"1","payload":{"streamId":1,"audioIn":2,"audioOut":2,"framesPerPacket":65535}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "param list missing parameters", raw: `{"v":1,"type":"param.list","id":"2","replyTo":"1","ok":true,"result":{}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "param list null parameters", raw: `{"v":1,"type":"param.list","id":"2","replyTo":"1","ok":true,"result":{"parameters":null}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "param list unsorted", raw: `{"v":1,"type":"param.list","id":"2","replyTo":"1","ok":true,"result":{"parameters":[{"index":1,"parameterId":"id:2","value":0.5,"defaultValue":0.5},{"index":0,"parameterId":"id:1","value":0.5,"defaultValue":0.5}]}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "param list duplicate", raw: `{"v":1,"type":"param.list","id":"2","replyTo":"1","ok":true,"result":{"parameters":[{"index":0,"parameterId":"id:1","value":0.5,"defaultValue":0.5},{"index":0,"parameterId":"id:2","value":0.5,"defaultValue":0.5}]}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "param info missing index", raw: `{"v":1,"type":"param.list","id":"2","replyTo":"1","ok":true,"result":{"parameters":[{"parameterId":"id:1","value":0.5,"defaultValue":0.5}]}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "param info missing value", raw: `{"v":1,"type":"param.list","id":"2","replyTo":"1","ok":true,"result":{"parameters":[{"index":0,"parameterId":"id:1","defaultValue":0.5}]}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "param info missing default", raw: `{"v":1,"type":"param.list","id":"2","replyTo":"1","ok":true,"result":{"parameters":[{"index":0,"parameterId":"id:1","value":0.5}]}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "param info bad id syntax", raw: `{"v":1,"type":"param.list","id":"2","replyTo":"1","ok":true,"result":{"parameters":[{"index":0,"parameterId":"gain","value":0.5,"defaultValue":0.5}]}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "param info negative step", raw: `{"v":1,"type":"param.list","id":"2","replyTo":"1","ok":true,"result":{"parameters":[{"index":0,"parameterId":"id:1","value":0.5,"defaultValue":0.5,"stepCount":-1}]}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "param get missing selector", raw: `{"v":1,"type":"param.get","id":"1","payload":{}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "param get negative index", raw: `{"v":1,"type":"param.get","id":"1","payload":{"index":-1}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "param get bad id syntax", raw: `{"v":1,"type":"param.get","id":"1","payload":{"parameterId":"gain"}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "param get null index", raw: `{"v":1,"type":"param.get","id":"1","payload":{"index":null,"parameterId":"id:1"}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "param set missing selector", raw: `{"v":1,"type":"param.set","id":"1","payload":{"value":0.5}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "param set missing value", raw: `{"v":1,"type":"param.set","id":"1","payload":{"parameterId":"id:1"}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "param set null value", raw: `{"v":1,"type":"param.set","id":"1","payload":{"parameterId":"id:1","value":null}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "param set string value", raw: `{"v":1,"type":"param.set","id":"1","payload":{"parameterId":"id:1","value":"0.5"}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "param set value out of range", raw: `{"v":1,"type":"param.set","id":"1","payload":{"parameterId":"id:1","value":1.5}}`, code: proto.ErrorCodeInvalidParameterValue},
		{name: "param set value overflow", raw: `{"v":1,"type":"param.set","id":"1","payload":{"parameterId":"id:1","value":1e309}}`, code: proto.ErrorCodeInvalidParameterValue},
		{name: "param set negative index", raw: `{"v":1,"type":"param.set","id":"1","payload":{"index":-1,"value":0.5}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "param set null index", raw: `{"v":1,"type":"param.set","id":"1","payload":{"index":null,"parameterId":"id:1","value":0.5}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "param value missing index", raw: `{"v":1,"type":"param.get","id":"2","replyTo":"1","ok":true,"result":{"parameterId":"id:1","value":0.5}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "param value missing value", raw: `{"v":1,"type":"param.get","id":"2","replyTo":"1","ok":true,"result":{"index":0,"parameterId":"id:1"}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "param value bad id", raw: `{"v":1,"type":"param.get","id":"2","replyTo":"1","ok":true,"result":{"index":0,"parameterId":"gain","value":0.5}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "param value out of range", raw: `{"v":1,"type":"param.get","id":"2","replyTo":"1","ok":true,"result":{"index":0,"parameterId":"id:1","value":1.1}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "event missing parameter id", raw: `{"v":1,"type":"event.param_changed","id":"e1","payload":{"value":0.5}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "event bad parameter id", raw: `{"v":1,"type":"event.param_changed","id":"e1","payload":{"parameterId":"gain","value":0.5}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "event missing value", raw: `{"v":1,"type":"event.param_changed","id":"e1","payload":{"parameterId":"id:1"}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "event null value", raw: `{"v":1,"type":"event.param_changed","id":"e1","payload":{"parameterId":"id:1","value":null}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "event value out of range", raw: `{"v":1,"type":"event.param_changed","id":"e1","payload":{"parameterId":"id:1","value":1.5}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "event negative index", raw: `{"v":1,"type":"event.param_changed","id":"e1","payload":{"parameterId":"id:1","value":0.5,"index":-1}}`, code: proto.ErrorCodeInvalidMessage},
		{name: "event null index", raw: `{"v":1,"type":"event.param_changed","id":"e1","payload":{"parameterId":"id:1","value":0.5,"index":null}}`, code: proto.ErrorCodeInvalidMessage},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg, err := Decode([]byte(tt.raw))
			if err == nil {
				t.Fatalf("Decode(%s) = %+v, want error", tt.raw, msg)
			}
			perr, ok := proto.AsError(err)
			if !ok {
				t.Fatalf("Decode(%s) error %v is not *proto.Error", tt.raw, err)
			}
			if perr.Code != tt.code {
				t.Fatalf("Decode(%s) code = %s, want %s (%v)", tt.raw, perr.Code, tt.code, err)
			}
		})
	}
}

func TestLocalIPCPWN003BackwardCompatibleDefaults(t *testing.T) {
	// Empty instance.create and legacy audio stream.open payloads stay valid.
	create := mustRequest(t, "create", TypeInstanceCreate, &InstanceCreate{})
	data, err := Encode(create)
	if err != nil {
		t.Fatalf("Encode empty create: %v", err)
	}
	if strings.Contains(string(data), "plugin") {
		t.Fatalf("empty create encoded plugin field: %s", data)
	}
	for _, raw := range []string{
		`{"v":1,"type":"stream.open","id":"1","payload":{"streamId":7}}`,
		`{"v":1,"type":"stream.open","id":"1","payload":{"streamId":7,"media":"audio","channels":2,"sampleRate":48000,"framesPerPacket":128}}`,
		`{"v":1,"type":"stream.open","id":"1","payload":{"streamId":7,"audioIn":1,"audioOut":2,"sampleRate":48000,"framesPerPacket":64}}`,
		`{"v":1,"type":"stream.open","id":"1","payload":{"streamId":7,"audioIn":1,"audioOut":0,"sampleRate":48000,"framesPerPacket":64}}`,
		`{"v":1,"type":"stream.open","id":"1","payload":{"streamId":7,"media":"midi","sampleRate":48000,"framesPerPacket":128}}`,
	} {
		if _, err := Decode([]byte(raw)); err != nil {
			t.Fatalf("Decode(%s): %v", raw, err)
		}
	}
}

func TestLocalIPCPWN003RejectsExplicitNullFields(t *testing.T) {
	tests := []struct {
		name string
		raw  string
	}{
		{name: "instance sampleRate", raw: `{"v":1,"type":"instance.create","id":"1","payload":{"sampleRate":null}}`},
		{name: "instance framesPerPacket", raw: `{"v":1,"type":"instance.create","id":"1","payload":{"framesPerPacket":null}}`},
		{name: "instance plugin format", raw: `{"v":1,"type":"instance.create","id":"1","payload":{"plugin":{"format":null,"path":"/p"}}}`},
		{name: "instance plugin path", raw: `{"v":1,"type":"instance.create","id":"1","payload":{"plugin":{"format":"clap","path":null}}}`},
		{name: "instance plugin id", raw: `{"v":1,"type":"instance.create","id":"1","payload":{"plugin":{"format":"clap","path":"/p","id":null}}}`},
		{name: "instance info name", raw: `{"v":1,"type":"instance.create","id":"2","replyTo":"1","ok":true,"result":{"name":null,"inputs":2,"outputs":2,"sampleRate":48000,"framesPerPacket":128,"state":"created"}}`},
		{name: "instance info format", raw: `{"v":1,"type":"instance.create","id":"2","replyTo":"1","ok":true,"result":{"name":"G","inputs":2,"outputs":2,"format":null,"sampleRate":48000,"framesPerPacket":128,"state":"created"}}`},
		{name: "instance info midiIn", raw: `{"v":1,"type":"instance.create","id":"2","replyTo":"1","ok":true,"result":{"name":"G","inputs":2,"outputs":2,"midiIn":null,"sampleRate":48000,"framesPerPacket":128,"state":"created"}}`},
		{name: "instance info sampleFormats", raw: `{"v":1,"type":"instance.create","id":"2","replyTo":"1","ok":true,"result":{"name":"G","inputs":2,"outputs":2,"sampleFormats":null,"sampleRate":48000,"framesPerPacket":128,"state":"created"}}`},
		{name: "instance info udpEndpoint", raw: `{"v":1,"type":"instance.create","id":"2","replyTo":"1","ok":true,"result":{"name":"G","inputs":2,"outputs":2,"udpEndpoint":null,"sampleRate":48000,"framesPerPacket":128,"state":"created"}}`},
		{name: "stream media", raw: `{"v":1,"type":"stream.open","id":"1","payload":{"streamId":1,"media":null}}`},
		{name: "stream channels", raw: `{"v":1,"type":"stream.open","id":"1","payload":{"streamId":1,"channels":null}}`},
		{name: "stream sampleRate", raw: `{"v":1,"type":"stream.open","id":"1","payload":{"streamId":1,"sampleRate":null}}`},
		{name: "stream framesPerPacket", raw: `{"v":1,"type":"stream.open","id":"1","payload":{"streamId":1,"framesPerPacket":null}}`},
		{name: "stream sendEndpoint", raw: `{"v":1,"type":"stream.open","id":"1","payload":{"streamId":1,"sendEndpoint":null}}`},
		{name: "stream receiveEndpoint", raw: `{"v":1,"type":"stream.open","id":"1","payload":{"streamId":1,"receiveEndpoint":null}}`},
		{name: "stream endpoint host", raw: `{"v":1,"type":"stream.open","id":"1","payload":{"streamId":1,"sendEndpoint":{"host":null,"port":1}}}`},
		{name: "param get parameterId", raw: `{"v":1,"type":"param.get","id":"1","payload":{"index":0,"parameterId":null}}`},
		{name: "param set parameterId", raw: `{"v":1,"type":"param.set","id":"1","payload":{"index":0,"parameterId":null,"value":0.5}}`},
		{name: "param info name", raw: `{"v":1,"type":"param.list","id":"2","replyTo":"1","ok":true,"result":{"parameters":[{"index":0,"parameterId":"id:1","name":null,"value":0.5,"defaultValue":0.5}]}}`},
		{name: "param info shortName", raw: `{"v":1,"type":"param.list","id":"2","replyTo":"1","ok":true,"result":{"parameters":[{"index":0,"parameterId":"id:1","shortName":null,"value":0.5,"defaultValue":0.5}]}}`},
		{name: "param info module", raw: `{"v":1,"type":"param.list","id":"2","replyTo":"1","ok":true,"result":{"parameters":[{"index":0,"parameterId":"id:1","module":null,"value":0.5,"defaultValue":0.5}]}}`},
		{name: "param info unit", raw: `{"v":1,"type":"param.list","id":"2","replyTo":"1","ok":true,"result":{"parameters":[{"index":0,"parameterId":"id:1","unit":null,"value":0.5,"defaultValue":0.5}]}}`},
		{name: "param info display", raw: `{"v":1,"type":"param.list","id":"2","replyTo":"1","ok":true,"result":{"parameters":[{"index":0,"parameterId":"id:1","display":null,"value":0.5,"defaultValue":0.5}]}}`},
		{name: "param info stepCount", raw: `{"v":1,"type":"param.list","id":"2","replyTo":"1","ok":true,"result":{"parameters":[{"index":0,"parameterId":"id:1","stepCount":null,"value":0.5,"defaultValue":0.5}]}}`},
		{name: "param info automatable", raw: `{"v":1,"type":"param.list","id":"2","replyTo":"1","ok":true,"result":{"parameters":[{"index":0,"parameterId":"id:1","automatable":null,"value":0.5,"defaultValue":0.5}]}}`},
		{name: "param info readOnly", raw: `{"v":1,"type":"param.list","id":"2","replyTo":"1","ok":true,"result":{"parameters":[{"index":0,"parameterId":"id:1","readOnly":null,"value":0.5,"defaultValue":0.5}]}}`},
		{name: "param value display", raw: `{"v":1,"type":"param.get","id":"2","replyTo":"1","ok":true,"result":{"index":0,"parameterId":"id:1","value":0.5,"display":null}}`},
		{name: "event display", raw: `{"v":1,"type":"event.param_changed","id":"e1","payload":{"parameterId":"id:1","value":0.5,"display":null}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg, err := Decode([]byte(tt.raw))
			if err == nil {
				t.Fatalf("Decode(%s) = %+v, want error", tt.raw, msg)
			}
			perr, ok := proto.AsError(err)
			if !ok || perr.Code != proto.ErrorCodeInvalidMessage {
				t.Fatalf("Decode(%s) error = %v, want invalid_message", tt.raw, err)
			}
		})
	}
	// latencySamples and tailSamples explicitly accept null as unknown.
	if _, err := Decode([]byte(`{"v":1,"type":"instance.create","id":"2","replyTo":"1","ok":true,"result":{"name":"G","inputs":2,"outputs":2,"latencySamples":null,"tailSamples":null,"sampleRate":48000,"framesPerPacket":128,"state":"created"}}`)); err != nil {
		t.Fatalf("nullable latency/tail rejected: %v", err)
	}
}

func TestPWN303ProtocolEventStreamState(t *testing.T) {
	event := mustRequest(t, "evt-stream-1", TypeEventStreamState, &EventStreamState{
		StreamID: 9,
		State:    StreamStateFailed,
		Error:    &proto.Error{Code: proto.ErrorCodePluginLoadFailed, Message: "process failed"},
	})
	data, err := Encode(event)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	decoded, err := Decode(data)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	got, ok := decoded.Payload.(*EventStreamState)
	if !ok || got == nil || got.StreamID != 9 || got.State != StreamStateFailed ||
		got.Error == nil || got.Error.Code != proto.ErrorCodePluginLoadFailed {
		t.Fatalf("decoded event = %#v", decoded.Payload)
	}
	if !TypeEventStreamState.IsEvent() {
		t.Fatal("event.stream_state is not classified as an event")
	}
	invalid := []*EventStreamState{
		{State: StreamStateFailed},
		{StreamID: 1, State: "started"},
		{StreamID: 1, State: StreamStateFailed, Error: &proto.Error{Code: "bogus", Message: "x"}},
	}
	for _, payload := range invalid {
		if _, err := NewNotification("evt-bad", TypeEventStreamState, payload); err == nil {
			t.Fatalf("invalid event.stream_state accepted: %+v", payload)
		}
	}
}
