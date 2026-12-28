package proto

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
)

func mustRequest(t *testing.T, id string, typ MessageType, sessionID string, payload any) *Message {
	t.Helper()
	msg, err := NewRequest(id, typ, sessionID, payload)
	if err != nil {
		t.Fatalf("NewRequest(%s): %v", typ, err)
	}
	return msg
}

func mustSuccess(t *testing.T, req *Message, id string, result any) *Message {
	t.Helper()
	msg, err := NewSuccessResponse(req, id, result)
	if err != nil {
		t.Fatalf("NewSuccessResponse(%s): %v", req.Type, err)
	}
	return msg
}

func mustErrorResponse(t *testing.T, req *Message, id string, perr *Error) *Message {
	t.Helper()
	msg, err := NewErrorResponse(req, id, perr)
	if err != nil {
		t.Fatalf("NewErrorResponse: %v", err)
	}
	return msg
}

func mustEvent(t *testing.T, id string, typ MessageType, sessionID string, payload any) *Message {
	t.Helper()
	msg, err := NewEvent(id, typ, sessionID, payload)
	if err != nil {
		t.Fatalf("NewEvent(%s): %v", typ, err)
	}
	return msg
}

func assertProtoError(t *testing.T, err error, code ErrorCode) *Error {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error %q, got nil", code)
	}
	var perr *Error
	if !errors.As(err, &perr) {
		t.Fatalf("error is not *proto.Error: %T (%v)", err, err)
	}
	if perr.Code != code {
		t.Fatalf("error code = %q, want %q (%v)", perr.Code, code, perr)
	}
	if strings.TrimSpace(perr.Message) == "" {
		t.Fatalf("error message is empty: %#v", perr)
	}
	if got, ok := AsError(err); !ok || got != perr {
		t.Fatalf("AsError = (%v, %v), want (%v, true)", got, ok, perr)
	}
	return perr
}

func TestRoundTripAllMessages(t *testing.T) {
	sessionID := "s-1"
	hello := mustRequest(t, "req-hello", TypeHello, "", &Hello{
		Role:         RoleAgent,
		Name:         "agent-1",
		Capabilities: []string{"clap"},
		UDPEndpoint:  &UDPEndpoint{Host: "127.0.0.1", Port: 19000},
		Catalog: []CatalogEntry{{
			ID:     "gain",
			Format: FormatCLAP,
			Name:   "Gain",
			Path:   "/tmp/gain.clap",
		}},
	})
	heartbeat := mustRequest(t, "req-heartbeat", TypeHeartbeat, "", &Heartbeat{
		NodeID:        "node-1",
		ActiveStreams: 1,
		Load:          0.25,
	})
	sessionCreate := mustRequest(t, "req-session-create", TypeSessionCreate, "", &SessionCreate{
		SampleRate: 48000,
		Name:       "poc",
	})
	sessionClose := mustRequest(t, "req-session-close", TypeSessionClose, sessionID, &SessionClose{
		Reason: "done",
	})
	instanceCreate := mustRequest(t, "req-instance-create", TypeInstanceCreate, sessionID, &InstanceCreate{
		Plugin: PluginSelection{Format: FormatCLAP, ID: "gain"},
		Target: &InstanceTarget{Environment: &Environment{
			ID:      "linux-native",
			OS:      "linux",
			Arch:    "amd64",
			Runtime: "native",
		}},
		SampleRate: 48000,
		Channels:   AudioPorts{AudioIn: 2, AudioOut: 2, MidiIn: 1, MidiOut: 0},
	})
	instanceDestroy := mustRequest(t, "req-instance-destroy", TypeInstanceDestroy, sessionID, &InstanceDestroy{
		InstanceID: "inst-1",
	})
	connectionCreate := mustRequest(t, "req-connection-create", TypeConnectionCreate, sessionID, &ConnectionCreate{
		Source:          EndpointRef{NodeID: "ctl-1", Port: "audio_out"},
		Destination:     EndpointRef{InstanceID: "inst-1", Port: "audio_in"},
		Channels:        2,
		SampleRate:      48000,
		FramesPerPacket: 128,
	})
	connectionRemove := mustRequest(t, "req-connection-remove", TypeConnectionRemove, sessionID, &ConnectionRemove{
		ConnectionID: "conn-1",
	})
	streamOpen := mustRequest(t, "req-stream-open", TypeStreamOpen, sessionID, &StreamOpen{
		StreamID:        42,
		Media:           MediaAudio,
		Channels:        2,
		SampleRate:      48000,
		FramesPerPacket: 128,
		SendEndpoint:    &UDPEndpoint{Host: "127.0.0.1", Port: 19001},
		ReceiveEndpoint: &UDPEndpoint{Host: "127.0.0.1", Port: 19002},
	})
	streamStart := mustRequest(t, "req-stream-start", TypeStreamStart, sessionID, &StreamStart{StreamID: 42})
	streamClose := mustRequest(t, "req-stream-close", TypeStreamClose, sessionID, &StreamClose{
		StreamID: 42,
		Reason:   "stop",
	})
	instanceErrorReq := mustRequest(t, "req-instance-error", TypeInstanceCreate, sessionID, &InstanceCreate{
		Plugin: PluginSelection{Format: FormatCLAP, ID: "gain"},
	})

	cases := []struct {
		name string
		msg  *Message
	}{
		{name: "hello", msg: hello},
		{name: "welcome", msg: mustSuccess(t, hello, "res-hello", &Welcome{
			NodeID:       "node-1",
			DaemonID:     "daemon-1",
			Capabilities: []string{"clap"},
		})},
		{name: "heartbeat", msg: heartbeat},
		{name: "heartbeat.ack", msg: mustSuccess(t, heartbeat, "res-heartbeat", &HeartbeatAck{ActiveStreams: 1})},
		{name: "session.create", msg: sessionCreate},
		{name: "session.created", msg: mustSuccess(t, sessionCreate, "res-session-create", &SessionCreated{
			SessionID: sessionID,
			State:     SessionConfiguring,
		})},
		{name: "session.close", msg: sessionClose},
		{name: "session.closed", msg: mustSuccess(t, sessionClose, "res-session-close", &SessionClosed{
			SessionID: sessionID,
			State:     SessionStopped,
		})},
		{name: "instance.create", msg: instanceCreate},
		{name: "instance.info", msg: mustSuccess(t, instanceCreate, "res-instance-create", &InstanceInfo{
			InstanceID:  "inst-1",
			NodeID:      "node-1",
			Environment: &Environment{ID: "linux-native", OS: "linux", Arch: "amd64", Runtime: "native"},
			UDPEndpoint: &UDPEndpoint{Host: "127.0.0.1", Port: 19003},
			Ports:       AudioPorts{AudioIn: 2, AudioOut: 2},
			State:       InstanceStarted,
		})},
		{name: "instance.destroy", msg: instanceDestroy},
		{name: "instance.destroyed", msg: mustSuccess(t, instanceDestroy, "res-instance-destroy", &InstanceDestroyed{
			InstanceID: "inst-1",
			State:      InstanceStopped,
		})},
		{name: "connection.create", msg: connectionCreate},
		{name: "connection.info", msg: mustSuccess(t, connectionCreate, "res-connection-create", &ConnectionInfo{
			ConnectionID: "conn-1",
			StreamID:     42,
			State:        StreamCreated,
		})},
		{name: "connection.remove", msg: connectionRemove},
		{name: "connection.removed", msg: mustSuccess(t, connectionRemove, "res-connection-remove", &ConnectionRemoved{
			ConnectionID: "conn-1",
		})},
		{name: "stream.open", msg: streamOpen},
		{name: "stream.opened", msg: mustSuccess(t, streamOpen, "res-stream-open", &StreamOpenResult{
			StreamID: 42,
			State:    StreamCreated,
		})},
		{name: "stream.start", msg: streamStart},
		{name: "stream.started", msg: mustSuccess(t, streamStart, "res-stream-start", &StreamStartResult{
			StreamID: 42,
			State:    StreamStarted,
		})},
		{name: "stream.close", msg: streamClose},
		{name: "stream.closed", msg: mustSuccess(t, streamClose, "res-stream-close", &StreamCloseResult{
			StreamID: 42,
			State:    StreamStopped,
		})},
		{name: "error response", msg: mustErrorResponse(t, instanceErrorReq, "res-instance-error", &Error{
			Code:    ErrorCodePluginNotFound,
			Message: "plugin not found",
		})},
		{name: "error notification", msg: mustErrorResponse(t, nil, "err-1", &Error{
			Code:    ErrorCodeTimeout,
			Message: "operation timed out",
		})},
		{name: "event.instance_lost", msg: mustEvent(t, "evt-instance", TypeEventInstanceLost, sessionID, &EventInstanceLost{
			InstanceID: "inst-1",
			Code:       ErrorCodePluginLoadFailed,
			Message:    "plugin host exited",
		})},
		{name: "event.stream_state", msg: mustEvent(t, "evt-stream", TypeEventStreamState, sessionID, &EventStreamState{
			StreamID:        42,
			State:           StreamFailed,
			Error:           &Error{Code: ErrorCodeUDPUnreachable, Message: "no packets"},
			PacketsReceived: 10,
			PacketsLost:     2,
		})},
		{name: "event.param_changed", msg: mustEvent(t, "evt-param", TypeEventParamChanged, sessionID, &EventParamChanged{
			InstanceID:  "inst-1",
			ParameterID: "gain",
			Value:       0.5,
		})},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data, err := Encode(tc.msg)
			if err != nil {
				t.Fatalf("Encode: %v", err)
			}
			if !json.Valid(data) {
				t.Fatalf("Encode returned invalid JSON: %s", data)
			}
			decoded, err := Decode(data)
			if err != nil {
				t.Fatalf("Decode: %v\njson: %s", err, data)
			}
			if !reflect.DeepEqual(decoded, tc.msg) {
				t.Fatalf("round-trip mismatch:\n got: %#v\nwant: %#v\njson: %s", decoded, tc.msg, data)
			}
			// The standard json.Unmarshal path must use the same validation.
			var viaJSON Message
			if err := json.Unmarshal(data, &viaJSON); err != nil {
				t.Fatalf("json.Unmarshal: %v", err)
			}
			if !reflect.DeepEqual(&viaJSON, tc.msg) {
				t.Fatalf("json.Unmarshal mismatch:\n got: %#v\nwant: %#v", &viaJSON, tc.msg)
			}
			encoded, err := json.Marshal(tc.msg)
			if err != nil {
				t.Fatalf("json.Marshal: %v", err)
			}
			if !bytes.Equal(encoded, data) {
				t.Fatalf("re-encoded JSON differs:\n got: %s\nwant: %s", encoded, data)
			}
		})
	}
}

func TestEnvelopeJSONFields(t *testing.T) {
	req, err := NewRequest("req-1", TypeSessionCreate, "", &SessionCreate{SampleRate: 48000})
	if err != nil {
		t.Fatal(err)
	}
	data, err := Encode(req)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"v", "type", "id", "payload"} {
		if _, ok := raw[key]; !ok {
			t.Errorf("request JSON missing %q: %s", key, data)
		}
	}
	for _, key := range []string{"replyTo", "sessionId", "ok", "result", "error"} {
		if _, ok := raw[key]; ok {
			t.Errorf("request JSON unexpectedly has %q: %s", key, data)
		}
	}

	resp, err := NewSuccessResponse(req, "res-1", &SessionCreated{SessionID: "s-1"})
	if err != nil {
		t.Fatal(err)
	}
	data, err = Encode(resp)
	if err != nil {
		t.Fatal(err)
	}
	raw = nil
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"v", "type", "id", "replyTo", "ok", "result"} {
		if _, ok := raw[key]; !ok {
			t.Errorf("response JSON missing %q: %s", key, data)
		}
	}
	if _, ok := raw["v"].(float64); !ok || raw["v"].(float64) != 1 {
		t.Errorf("v = %#v, want 1", raw["v"])
	}
	if okValue, ok := raw["ok"].(bool); !ok || !okValue {
		t.Errorf("ok = %#v, want true", raw["ok"])
	}
	if _, ok := raw["payload"]; ok {
		t.Errorf("response JSON unexpectedly has payload: %s", data)
	}

	errResp, err := NewErrorResponse(req, "res-2", &Error{Code: ErrorCodeTimeout, Message: "timed out"})
	if err != nil {
		t.Fatal(err)
	}
	data, err = Encode(errResp)
	if err != nil {
		t.Fatal(err)
	}
	raw = nil
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["error"]; !ok {
		t.Errorf("error response missing error: %s", data)
	}
	if okValue, ok := raw["ok"].(bool); !ok || okValue {
		t.Errorf("ok = %#v, want false", raw["ok"])
	}
	if _, ok := raw["result"]; ok {
		t.Errorf("error response unexpectedly has result: %s", data)
	}

	evt, err := NewEvent("evt-1", TypeEventInstanceLost, "s-1", &EventInstanceLost{InstanceID: "inst-1"})
	if err != nil {
		t.Fatal(err)
	}
	data, err = Encode(evt)
	if err != nil {
		t.Fatal(err)
	}
	raw = nil
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"v", "type", "id", "sessionId", "payload"} {
		if _, ok := raw[key]; !ok {
			t.Errorf("event JSON missing %q: %s", key, data)
		}
	}
	if _, ok := raw["ok"]; ok {
		t.Errorf("event JSON unexpectedly has ok: %s", data)
	}
}

func TestUnknownFieldsIgnored(t *testing.T) {
	input := `{
		"v": 1,
		"type": "session.create",
		"id": "req-1",
		"futureEnvelopeField": {"anything": true},
		"payload": {
			"sampleRate": 48000,
			"futurePayloadField": "ignored"
		}
	}`
	msg, err := Decode([]byte(input))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	payload, ok := msg.Payload.(*SessionCreate)
	if !ok {
		t.Fatalf("payload type = %T, want *SessionCreate", msg.Payload)
	}
	if payload.SampleRate != 48000 {
		t.Fatalf("sampleRate = %d, want 48000", payload.SampleRate)
	}
	data, err := Encode(msg)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["futureEnvelopeField"]; ok {
		t.Fatalf("unknown envelope field survived re-encode: %s", data)
	}
	rawPayload := raw["payload"].(map[string]any)
	if _, ok := rawPayload["futurePayloadField"]; ok {
		t.Fatalf("unknown payload field survived re-encode: %s", data)
	}

	// Unknown fields inside results and errors are ignored as well.
	response := `{
		"v": 1,
		"type": "welcome",
		"id": "res-1",
		"replyTo": "req-1",
		"ok": true,
		"result": {"nodeId": "node-1", "unknownResultField": 123}
	}`
	if _, err := Decode([]byte(response)); err != nil {
		t.Fatalf("Decode response with unknown result field: %v", err)
	}
	errorMessage := `{
		"v": 1,
		"type": "session.create",
		"id": "res-2",
		"replyTo": "req-1",
		"ok": false,
		"error": {"code": "timeout", "message": "slow", "unknownErrorField": true}
	}`
	if _, err := Decode([]byte(errorMessage)); err != nil {
		t.Fatalf("Decode response with unknown error field: %v", err)
	}
}

func TestDecodeInvalidJSON(t *testing.T) {
	cases := []string{
		"",
		"   \n\t",
		"{",
		"[]",
		"null",
		`"text"`,
		"1",
		`{"v":1,"type":"hello","id":"1","payload":{"role":"ctl"}} {}`,
		`{"v":"1","type":"hello","id":"1","payload":{"role":"ctl"}}`,
		`{"v":1,"type":123,"id":"1","payload":{"role":"ctl"}}`,
		`{"v":1,"type":"hello","id":123,"payload":{"role":"ctl"}}`,
		`{"v":1,"type":"hello","id":"1","payload":{"role":"ctl"},"ok":"yes"}`,
		`{"v":1,"type":"hello","id":"1","payload":{"role":"ctl"},"error":"oops"}`,
		`{"v":1,"type":"hello","id":"1","payload":[]}`,
		`{"v":1,"type":"hello","id":"1","payload":null}`,
		`{"v":1,"type":"session.create","id":"1","payload":{"sampleRate":48000},"ok":true,"replyTo":"r","result":[]}`,
		`{"v":1,"type":"session.create","id":"1","payload":{"sampleRate":48000},"ok":true,"replyTo":"r","result":null}`,
		`{"v":1,"type":"hello","id":"1","payload":{"role":"ctl"},"ok":null}`,
		`{"v":1,"type":"hello","id":"1","payload":{"role":"ctl"},"replyTo":null}`,
		`{"v":1,"type":"hello","id":"1","payload":{"role":"ctl"},"error":null}`,
		`{"v":1,"type":"hello","id":"1","payload":"ctl"}`,
	}
	for _, input := range cases {
		t.Run(input, func(t *testing.T) {
			_, err := Decode([]byte(input))
			assertProtoError(t, err, ErrorCodeInvalidMessage)
		})
	}
}

func TestDecodeVersionAndUnknownType(t *testing.T) {
	_, err := Decode([]byte(`{"type":"hello","id":"1","payload":{"role":"ctl"}}`))
	assertProtoError(t, err, ErrorCodeInvalidMessage)

	for _, version := range []string{"0", "2", "-1"} {
		t.Run("v="+version, func(t *testing.T) {
			input := `{"v":` + version + `,"type":"hello","id":"1","payload":{"role":"ctl"}}`
			_, err := Decode([]byte(input))
			assertProtoError(t, err, ErrorCodeUnsupportedVersion)
		})
	}

	_, err = Decode([]byte(`{"v":1,"type":"unknown.message","id":"1","payload":{}}`))
	assertProtoError(t, err, ErrorCodeUnsupportedMessage)

	_, err = Decode([]byte(`{"v":1,"type":"","id":"1","payload":{}}`))
	assertProtoError(t, err, ErrorCodeInvalidMessage)

	_, err = Decode([]byte(`{"v":1,"id":"1","payload":{}}`))
	assertProtoError(t, err, ErrorCodeInvalidMessage)
}

func TestDecodeMissingRequiredFields(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  ErrorCode
	}{
		{
			name:  "missing id",
			input: `{"v":1,"type":"hello","payload":{"role":"ctl"}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "blank id",
			input: `{"v":1,"type":"hello","id":"  ","payload":{"role":"ctl"}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "missing payload",
			input: `{"v":1,"type":"hello","id":"1"}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "hello missing role",
			input: `{"v":1,"type":"hello","id":"1","payload":{}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "hello invalid role",
			input: `{"v":1,"type":"hello","id":"1","payload":{"role":"bogus"}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "hello endpoint missing host",
			input: `{"v":1,"type":"hello","id":"1","payload":{"role":"ctl","udpEndpoint":{"port":1234}}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "hello endpoint zero port",
			input: `{"v":1,"type":"hello","id":"1","payload":{"role":"ctl","udpEndpoint":{"host":"127.0.0.1","port":0}}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "hello endpoint port overflow",
			input: `{"v":1,"type":"hello","id":"1","payload":{"role":"ctl","udpEndpoint":{"host":"127.0.0.1","port":70000}}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "hello endpoint negative port",
			input: `{"v":1,"type":"hello","id":"1","payload":{"role":"ctl","udpEndpoint":{"host":"127.0.0.1","port":-1}}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "hello invalid catalog entry",
			input: `{"v":1,"type":"hello","id":"1","payload":{"role":"agent","catalog":[{"format":"clap"}]}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "heartbeat negative streams",
			input: `{"v":1,"type":"heartbeat","id":"1","payload":{"activeStreams":-1}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "session.create missing sampleRate",
			input: `{"v":1,"type":"session.create","id":"1","payload":{}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "session.create negative sampleRate",
			input: `{"v":1,"type":"session.create","id":"1","payload":{"sampleRate":-1}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "session.create sampleRate overflow",
			input: `{"v":1,"type":"session.create","id":"1","payload":{"sampleRate":4294967296}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "session.close missing sessionId",
			input: `{"v":1,"type":"session.close","id":"1","payload":{}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "instance.create missing plugin",
			input: `{"v":1,"type":"instance.create","id":"1","sessionId":"s-1","payload":{}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "instance.create plugin without id or path",
			input: `{"v":1,"type":"instance.create","id":"1","sessionId":"s-1","payload":{"plugin":{"format":"clap"}}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "instance.create plugin invalid format",
			input: `{"v":1,"type":"instance.create","id":"1","sessionId":"s-1","payload":{"plugin":{"format":"au","id":"gain"}}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "instance.create negative channels",
			input: `{"v":1,"type":"instance.create","id":"1","sessionId":"s-1","payload":{"plugin":{"format":"clap","id":"gain"},"channels":{"audioIn":-1}}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "instance.create invalid target environment",
			input: `{"v":1,"type":"instance.create","id":"1","sessionId":"s-1","payload":{"plugin":{"format":"clap","id":"gain"},"target":{"environment":{}}}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "instance.destroy missing sessionId",
			input: `{"v":1,"type":"instance.destroy","id":"1","payload":{"instanceId":"inst-1"}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "instance.destroy missing instanceId",
			input: `{"v":1,"type":"instance.destroy","id":"1","sessionId":"s-1","payload":{}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "connection.create missing endpoints",
			input: `{"v":1,"type":"connection.create","id":"1","sessionId":"s-1","payload":{}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "connection.create endpoint without node or instance",
			input: `{"v":1,"type":"connection.create","id":"1","sessionId":"s-1","payload":{"source":{"port":"out"},"destination":{"nodeId":"ctl-1"}}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "connection.remove missing connectionId",
			input: `{"v":1,"type":"connection.remove","id":"1","sessionId":"s-1","payload":{}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "stream.open zero streamId",
			input: `{"v":1,"type":"stream.open","id":"1","sessionId":"s-1","payload":{"streamId":0,"media":"audio","channels":2,"sampleRate":48000,"framesPerPacket":128}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "stream.open invalid media",
			input: `{"v":1,"type":"stream.open","id":"1","sessionId":"s-1","payload":{"streamId":1,"media":"video","channels":2,"sampleRate":48000,"framesPerPacket":128}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "stream.open audio zero channels",
			input: `{"v":1,"type":"stream.open","id":"1","sessionId":"s-1","payload":{"streamId":1,"media":"audio","sampleRate":48000,"framesPerPacket":128}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "stream.open zero sampleRate",
			input: `{"v":1,"type":"stream.open","id":"1","sessionId":"s-1","payload":{"streamId":1,"media":"audio","channels":2,"framesPerPacket":128}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "stream.open zero framesPerPacket",
			input: `{"v":1,"type":"stream.open","id":"1","sessionId":"s-1","payload":{"streamId":1,"media":"audio","channels":2,"sampleRate":48000}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "stream.start zero streamId",
			input: `{"v":1,"type":"stream.start","id":"1","sessionId":"s-1","payload":{}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "stream.close zero streamId",
			input: `{"v":1,"type":"stream.close","id":"1","sessionId":"s-1","payload":{}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "event.instance_lost missing instanceId",
			input: `{"v":1,"type":"event.instance_lost","id":"1","sessionId":"s-1","payload":{}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "event.instance_lost invalid code",
			input: `{"v":1,"type":"event.instance_lost","id":"1","sessionId":"s-1","payload":{"instanceId":"inst-1","code":"nope"}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "event missing sessionId",
			input: `{"v":1,"type":"event.instance_lost","id":"1","payload":{"instanceId":"inst-1"}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "event.stream_state invalid state",
			input: `{"v":1,"type":"event.stream_state","id":"1","sessionId":"s-1","payload":{"streamId":1,"state":"broken"}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "event.param_changed missing parameterId",
			input: `{"v":1,"type":"event.param_changed","id":"1","sessionId":"s-1","payload":{"instanceId":"inst-1","value":0.5}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "welcome request is invalid",
			input: `{"v":1,"type":"welcome","id":"1","payload":{"nodeId":"node-1"}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "heartbeat.ack request is invalid",
			input: `{"v":1,"type":"heartbeat.ack","id":"1","payload":{}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "response missing replyTo",
			input: `{"v":1,"type":"session.create","id":"2","ok":true,"result":{"sessionId":"s-1"}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "response ok true missing result",
			input: `{"v":1,"type":"session.create","id":"2","replyTo":"1","ok":true}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "response ok true error conflict",
			input: `{"v":1,"type":"session.create","id":"2","replyTo":"1","ok":true,"result":{"sessionId":"s-1"},"error":{"code":"timeout","message":"x"}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "response ok false missing error",
			input: `{"v":1,"type":"session.create","id":"2","replyTo":"1","ok":false}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "response ok false with result",
			input: `{"v":1,"type":"session.create","id":"2","replyTo":"1","ok":false,"result":{"sessionId":"s-1"},"error":{"code":"timeout","message":"x"}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "response includes payload",
			input: `{"v":1,"type":"session.create","id":"2","replyTo":"1","ok":true,"payload":{},"result":{"sessionId":"s-1"}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "request includes replyTo",
			input: `{"v":1,"type":"session.create","id":"1","replyTo":"0","payload":{"sampleRate":48000}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "request includes result",
			input: `{"v":1,"type":"session.create","id":"1","payload":{"sampleRate":48000},"result":{}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "request includes error",
			input: `{"v":1,"type":"session.create","id":"1","payload":{"sampleRate":48000},"error":{"code":"timeout","message":"x"}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "response unsupported success type",
			input: `{"v":1,"type":"hello","id":"2","replyTo":"1","ok":true,"result":{}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "response result wrong type",
			input: `{"v":1,"type":"welcome","id":"2","replyTo":"1","ok":true,"result":{"activeStreams":1}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "welcome missing nodeId",
			input: `{"v":1,"type":"welcome","id":"2","replyTo":"1","ok":true,"result":{}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "session.create result missing sessionId",
			input: `{"v":1,"type":"session.create","id":"2","replyTo":"1","ok":true,"result":{"state":"configuring"}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "connection.create result missing connectionId",
			input: `{"v":1,"type":"connection.create","id":"2","replyTo":"1","sessionId":"s-1","ok":true,"result":{"streamId":42}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "connection.create result zero streamId",
			input: `{"v":1,"type":"connection.create","id":"2","replyTo":"1","sessionId":"s-1","ok":true,"result":{"connectionId":"conn-1"}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "response session scoped missing sessionId",
			input: `{"v":1,"type":"stream.start","id":"2","replyTo":"1","ok":true,"result":{"streamId":42}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "error message missing ok",
			input: `{"v":1,"type":"error","id":"1","error":{"code":"timeout","message":"x"}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "error message with ok true",
			input: `{"v":1,"type":"error","id":"1","ok":true,"error":{"code":"timeout","message":"x"}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "error message missing error body",
			input: `{"v":1,"type":"error","id":"1","ok":false}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "error response missing code",
			input: `{"v":1,"type":"session.create","id":"2","replyTo":"1","ok":false,"error":{"message":"x"}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "error response unknown code",
			input: `{"v":1,"type":"session.create","id":"2","replyTo":"1","ok":false,"error":{"code":"bogus","message":"x"}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "error response missing message",
			input: `{"v":1,"type":"session.create","id":"2","replyTo":"1","ok":false,"error":{"code":"timeout"}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "error response includes payload",
			input: `{"v":1,"type":"session.create","id":"2","replyTo":"1","ok":false,"payload":{},"error":{"code":"timeout","message":"x"}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "result invalid state",
			input: `{"v":1,"type":"session.close","id":"2","replyTo":"1","sessionId":"s-1","ok":true,"result":{"state":"weird"}}`,
			want:  ErrorCodeInvalidMessage,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Decode([]byte(tc.input))
			assertProtoError(t, err, tc.want)
		})
	}
}

func TestConstructorsAndTypeMismatch(t *testing.T) {
	hello, err := NewRequest("req-1", TypeHello, "", &Hello{Role: RoleCtl})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewRequest("req-2", TypeHello, "", &Heartbeat{}); err == nil {
		t.Fatal("NewRequest accepted mismatched payload type")
	} else {
		assertProtoError(t, err, ErrorCodeInvalidMessage)
	}
	if _, err := NewSuccessResponse(hello, "res-1", &HeartbeatAck{}); err == nil {
		t.Fatal("NewSuccessResponse accepted mismatched result type")
	} else {
		assertProtoError(t, err, ErrorCodeInvalidMessage)
	}
	if _, err := NewSuccessResponse(nil, "res-1", &Welcome{NodeID: "n"}); err == nil {
		t.Fatal("NewSuccessResponse accepted nil request")
	} else {
		assertProtoError(t, err, ErrorCodeInvalidMessage)
	}
	welcomeResponse, err := NewSuccessResponse(hello, "res-1", &Welcome{NodeID: "node-1"})
	if err != nil {
		t.Fatalf("NewSuccessResponse hello: %v", err)
	}
	if welcomeResponse.Type != TypeWelcome {
		t.Fatalf("welcome response type = %q, want %q", welcomeResponse.Type, TypeWelcome)
	}
	heartbeat, err := NewRequest("req-hb", TypeHeartbeat, "", &Heartbeat{})
	if err != nil {
		t.Fatal(err)
	}
	ack, err := NewSuccessResponse(heartbeat, "res-hb", &HeartbeatAck{})
	if err != nil {
		t.Fatalf("NewSuccessResponse heartbeat: %v", err)
	}
	if ack.Type != TypeHeartbeatAck {
		t.Fatalf("heartbeat ack type = %q, want %q", ack.Type, TypeHeartbeatAck)
	}
	if _, err := NewEvent("evt-1", TypeHello, "", &Hello{Role: RoleCtl}); err == nil {
		t.Fatal("NewEvent accepted non-event type")
	} else {
		assertProtoError(t, err, ErrorCodeInvalidMessage)
	}
	if _, err := NewEvent("evt-1", TypeEventInstanceLost, "s-1", &EventInstanceLost{}); err == nil {
		t.Fatal("NewEvent accepted invalid payload")
	} else {
		assertProtoError(t, err, ErrorCodeInvalidMessage)
	}
	if _, err := NewErrorResponse(hello, "res-1", nil); err == nil {
		t.Fatal("NewErrorResponse accepted nil error")
	} else {
		assertProtoError(t, err, ErrorCodeInvalidMessage)
	}
	if _, err := NewErrorResponse(nil, "err-1", &Error{Code: ErrorCodeTimeout, Message: "slow"}); err != nil {
		t.Fatalf("NewErrorResponse nil request: %v", err)
	}

	// Wrong payload/result passed to Message.Validate or Encode must fail cleanly.
	bad := &Message{
		Version: ProtocolVersion,
		Type:    TypeHello,
		ID:      "req-1",
		Payload: &Heartbeat{},
	}
	if err := bad.Validate(); err == nil {
		t.Fatal("Validate accepted mismatched payload")
	} else {
		assertProtoError(t, err, ErrorCodeInvalidMessage)
	}
	if _, err := Encode(bad); err == nil {
		t.Fatal("Encode accepted mismatched payload")
	} else {
		assertProtoError(t, err, ErrorCodeInvalidMessage)
	}
	if _, err := Encode(nil); err == nil {
		t.Fatal("Encode(nil) returned nil error")
	} else {
		assertProtoError(t, err, ErrorCodeInvalidMessage)
	}

	badNonFinite := &Message{
		Version:   ProtocolVersion,
		Type:      TypeEventParamChanged,
		ID:        "evt-1",
		SessionID: "s-1",
		Payload: &EventParamChanged{
			InstanceID:  "inst-1",
			ParameterID: "gain",
			Value:       math.NaN(),
		},
	}
	if err := badNonFinite.Validate(); err == nil {
		t.Fatal("Validate accepted NaN parameter value")
	} else {
		assertProtoError(t, err, ErrorCodeInvalidMessage)
	}

	var nilMessage *Message
	if err := nilMessage.Validate(); err == nil {
		t.Fatal("nil Message.Validate returned nil")
	} else {
		assertProtoError(t, err, ErrorCodeInvalidMessage)
	}
}

func TestUint64BoundaryRoundTrip(t *testing.T) {
	const maxUint64 = ^uint64(0)
	req, err := NewRequest("req-max", TypeStreamStart, "s-1", &StreamStart{StreamID: maxUint64})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := NewSuccessResponse(req, "res-max", &StreamStartResult{StreamID: maxUint64, State: StreamStarted})
	if err != nil {
		t.Fatal(err)
	}
	for _, msg := range []*Message{req, resp} {
		data, err := Encode(msg)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := Decode(data)
		if err != nil {
			t.Fatalf("Decode: %v", err)
		}
		if !reflect.DeepEqual(decoded, msg) {
			t.Fatalf("round-trip mismatch: got %#v want %#v", decoded, msg)
		}
	}
}

func TestNilMessageJSONMethods(t *testing.T) {
	var msg *Message
	if err := msg.UnmarshalJSON([]byte(`{"v":1,"type":"hello","id":"1","payload":{"role":"ctl"}}`)); err == nil {
		t.Fatal("nil Message.UnmarshalJSON returned nil")
	} else {
		assertProtoError(t, err, ErrorCodeInvalidMessage)
	}
	if _, err := msg.MarshalJSON(); err == nil {
		t.Fatal("nil Message.MarshalJSON returned nil")
	} else {
		assertProtoError(t, err, ErrorCodeInvalidMessage)
	}
}

func TestInvalidMessageConvertsToStructuredErrorResponse(t *testing.T) {
	req, err := NewRequest("req-1", TypeSessionCreate, "", &SessionCreate{SampleRate: 48000})
	if err != nil {
		t.Fatal(err)
	}
	_, decodeErr := Decode([]byte(`{"v":1,"type":`))
	perr := assertProtoError(t, decodeErr, ErrorCodeInvalidMessage)

	resp, err := NewErrorResponse(req, "res-1", perr)
	if err != nil {
		t.Fatalf("NewErrorResponse: %v", err)
	}
	data, err := Encode(resp)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	decoded, err := Decode(data)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if decoded.ReplyTo != req.ID || decoded.OK == nil || *decoded.OK {
		t.Fatalf("unexpected error response envelope: %#v", decoded)
	}
	if decoded.Error == nil || decoded.Error.Code != ErrorCodeInvalidMessage {
		t.Fatalf("error = %#v, want invalid_message", decoded.Error)
	}
}

func TestTypeHelpers(t *testing.T) {
	types := AllMessageTypes()
	if len(types) == 0 {
		t.Fatal("AllMessageTypes is empty")
	}
	seen := make(map[MessageType]bool, len(types))
	for _, typ := range types {
		if seen[typ] {
			t.Errorf("duplicate message type %q", typ)
		}
		seen[typ] = true
		if !typ.Valid() {
			t.Errorf("AllMessageTypes included invalid type %q", typ)
		}
	}
	if MessageType("nope").Valid() {
		t.Error("unknown message type reported valid")
	}
	if !TypeEventInstanceLost.IsEvent() || !TypeEventStreamState.IsEvent() || !TypeEventParamChanged.IsEvent() {
		t.Error("event type not reported as event")
	}
	if TypeHello.IsEvent() || TypeSessionCreate.IsEvent() {
		t.Error("non-event reported as event")
	}

	// Copy returned by AllMessageTypes must not alias internal state.
	types[0] = "mutated"
	if AllMessageTypes()[0] == "mutated" {
		t.Error("AllMessageTypes returned aliased slice")
	}

	for _, code := range []ErrorCode{
		ErrorCodeInvalidMessage,
		ErrorCodeUnsupportedVersion,
		ErrorCodeUnsupportedMessage,
		ErrorCodeTimeout,
		ErrorCodePluginNotFound,
		ErrorCodePluginLoadFailed,
	} {
		if !code.Valid() {
			t.Errorf("known error code %q reported invalid", code)
		}
	}
	if ErrorCode("unknown_code").Valid() {
		t.Error("unknown error code reported valid")
	}
	if (&Error{Code: ErrorCodeTimeout, Message: "x"}).Error() != "timeout: x" {
		t.Error("unexpected Error() string")
	}
	var nilErr *Error
	if nilErr.Error() != "" {
		t.Error("nil Error() string is not empty")
	}
	if _, ok := AsError(nil); ok {
		t.Error("AsError(nil) returned ok")
	}
	if _, ok := AsError(errors.New("plain")); ok {
		t.Error("AsError(plain) returned ok")
	}
}

func FuzzDecode(f *testing.F) {
	seeds := []string{
		`{"v":1,"type":"hello","id":"1","payload":{"role":"ctl"}}`,
		`{"v":1,"type":"session.create","id":"1","payload":{"sampleRate":48000}}`,
		`{"v":1,"type":"session.create","id":"2","replyTo":"1","ok":true,"result":{"sessionId":"s-1"}}`,
		`{"v":1,"type":"session.create","id":"2","replyTo":"1","ok":false,"error":{"code":"timeout","message":"x"}}`,
		`{"v":1,"type":"event.stream_state","id":"3","sessionId":"s-1","payload":{"streamId":1,"state":"started"}}`,
		`{"v":2,"type":"hello","id":"1","payload":{}}`,
		`{"v":1,"type":"unknown","id":"1","payload":{}}`,
		`null`,
		`{`,
	}
	for _, seed := range seeds {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		msg, err := Decode(data)
		if err != nil {
			perr, ok := AsError(err)
			if !ok || perr == nil {
				t.Fatalf("error is not *Error: %T (%v)", err, err)
			}
			if perr.Code == "" || strings.TrimSpace(perr.Message) == "" {
				t.Fatalf("incomplete structured error: %#v", perr)
			}
			return
		}
		if msg == nil {
			t.Fatal("Decode returned nil message and nil error")
		}
		if err := msg.Validate(); err != nil {
			t.Fatalf("Decoded message failed Validate: %v", err)
		}
		encoded, err := Encode(msg)
		if err != nil {
			t.Fatalf("Encode(decoded): %v", err)
		}
		if _, err := Decode(encoded); err != nil {
			t.Fatalf("Decode(Encode(decoded)): %v", err)
		}
	})
}

func intPtr(v int) *int          { return &v }
func uint16Ptr(v uint16) *uint16 { return &v }

func TestPWN002RoundTripNewMessages(t *testing.T) {
	sessionID := "s-1"
	paramList := mustRequest(t, "req-param-list", TypeParamList, sessionID, &ParamList{InstanceID: "inst-1"})
	paramGet := mustRequest(t, "req-param-get", TypeParamGet, sessionID, &ParamGet{
		InstanceID:  "inst-1",
		ParameterID: "id:1",
	})
	paramGetIndexZero := mustRequest(t, "req-param-get-zero", TypeParamGet, sessionID, &ParamGet{
		InstanceID: "inst-1",
		Index:      intPtr(0),
	})
	paramSet := mustRequest(t, "req-param-set", TypeParamSet, sessionID, &ParamSet{
		InstanceID:  "inst-1",
		Index:       intPtr(0),
		ParameterID: "id:1",
		Value:       0.35,
	})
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
	paramListResult := &ParamListResult{
		InstanceID: "inst-1",
		Parameters: []ParamInfo{paramInfo, {
			Index:        1,
			ParameterID:  "id:2",
			Name:         "Bypass",
			Value:        0,
			DefaultValue: 0,
			StepCount:    1,
			ReadOnly:     true,
		}},
	}
	paramValue := &ParamValue{
		InstanceID:  "inst-1",
		Index:       0,
		ParameterID: "id:1",
		Value:       0.35,
		Display:     "-6.0 dB",
	}
	instanceInfo := &InstanceInfo{
		InstanceID:      "inst-1",
		NodeID:          "node-1",
		UDPEndpoint:     &UDPEndpoint{Host: "127.0.0.1", Port: 19003},
		Ports:           AudioPorts{AudioIn: 2, AudioOut: 1, MidiIn: 1, MidiOut: 1},
		Format:          FormatVST3,
		Name:            "Plugin",
		Vendor:          "Vendor",
		PluginID:        "com.example.plugin",
		LatencySamples:  intPtr(0),
		TailSamples:     intPtr(-1),
		SampleFormats:   []string{"float32", "float64"},
		SampleRate:      48000,
		FramesPerPacket: 128,
		State:           InstanceCreated,
	}
	asymConnection := &ConnectionCreate{
		Source:          EndpointRef{NodeID: "ctl-1"},
		Destination:     EndpointRef{InstanceID: "inst-1"},
		Media:           MediaAudio,
		AudioIn:         uint16Ptr(1),
		AudioOut:        uint16Ptr(2),
		SampleRate:      48000,
		FramesPerPacket: 128,
	}
	asymStream := &StreamOpen{
		StreamID:        7,
		Media:           MediaAudio,
		AudioIn:         uint16Ptr(0),
		AudioOut:        uint16Ptr(2),
		SampleRate:      48000,
		FramesPerPacket: 128,
	}
	midiConnection := &ConnectionCreate{
		Source:          EndpointRef{NodeID: "ctl-1"},
		Destination:     EndpointRef{InstanceID: "inst-1"},
		Media:           MediaMIDI,
		AudioIn:         uint16Ptr(0),
		AudioOut:        uint16Ptr(0),
		SampleRate:      48000,
		FramesPerPacket: 128,
	}
	midiStream := &StreamOpen{
		StreamID:        8,
		Media:           MediaMIDI,
		SampleRate:      48000,
		FramesPerPacket: 64,
	}
	paramChanged := &EventParamChanged{
		InstanceID:  "inst-1",
		ParameterID: "id:1",
		Value:       0.25,
		Index:       intPtr(0),
		Display:     "-12.0 dB",
	}

	cases := []struct {
		name string
		msg  *Message
	}{
		{name: "param.list", msg: paramList},
		{name: "param.list result", msg: mustSuccess(t, paramList, "res-param-list", paramListResult)},
		{name: "param.get", msg: paramGet},
		{name: "param.get index zero", msg: paramGetIndexZero},
		{name: "param.get result", msg: mustSuccess(t, paramGet, "res-param-get", paramValue)},
		{name: "param.set", msg: paramSet},
		{name: "param.set result", msg: mustSuccess(t, paramSet, "res-param-set", paramValue)},
		{name: "instance.info metadata", msg: mustSuccess(t, mustRequest(t, "req-instance", TypeInstanceCreate, sessionID, &InstanceCreate{
			Plugin: PluginSelection{Path: "/plugins/p.vst3", ID: "com.example.plugin"},
		}), "res-instance", instanceInfo)},
		{name: "connection.create asymmetric", msg: mustRequest(t, "req-conn-asym", TypeConnectionCreate, sessionID, asymConnection)},
		{name: "stream.open asymmetric", msg: mustRequest(t, "req-stream-asym", TypeStreamOpen, sessionID, asymStream)},
		{name: "connection.create midi", msg: mustRequest(t, "req-conn-midi", TypeConnectionCreate, sessionID, midiConnection)},
		{name: "stream.open midi", msg: mustRequest(t, "req-stream-midi", TypeStreamOpen, sessionID, midiStream)},
		{name: "stream.started startSamplePos", msg: mustSuccess(t, mustRequest(t, "req-start", TypeStreamStart, sessionID, &StreamStart{StreamID: 8}), "res-start", &StreamStartResult{
			StreamID:       8,
			State:          StreamStarted,
			StartSamplePos: ^uint64(0),
		})},
		{name: "event.param_changed extended", msg: mustEvent(t, "evt-param-2", TypeEventParamChanged, sessionID, paramChanged)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data, err := Encode(tc.msg)
			if err != nil {
				t.Fatalf("Encode: %v", err)
			}
			decoded, err := Decode(data)
			if err != nil {
				t.Fatalf("Decode: %v\njson: %s", err, data)
			}
			if !reflect.DeepEqual(decoded, tc.msg) {
				t.Fatalf("round-trip mismatch:\n got: %#v\nwant: %#v\njson: %s", decoded, tc.msg, data)
			}
		})
	}
}

func TestPWN002ParameterValidation(t *testing.T) {
	reqCases := []struct {
		name  string
		input string
		want  ErrorCode
	}{
		{
			name:  "param.list missing instanceId",
			input: `{"v":1,"type":"param.list","id":"1","sessionId":"s-1","payload":{}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "param.list missing sessionId",
			input: `{"v":1,"type":"param.list","id":"1","payload":{"instanceId":"inst-1"}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "param.get missing selector",
			input: `{"v":1,"type":"param.get","id":"1","sessionId":"s-1","payload":{"instanceId":"inst-1"}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "param.get negative index",
			input: `{"v":1,"type":"param.get","id":"1","sessionId":"s-1","payload":{"instanceId":"inst-1","index":-1}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "param.get invalid parameterId syntax",
			input: `{"v":1,"type":"param.get","id":"1","sessionId":"s-1","payload":{"instanceId":"inst-1","parameterId":"gain"}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "param.get empty parameterId is treated as missing",
			input: `{"v":1,"type":"param.get","id":"1","sessionId":"s-1","payload":{"instanceId":"inst-1","parameterId":""}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "param.set missing value",
			input: `{"v":1,"type":"param.set","id":"1","sessionId":"s-1","payload":{"instanceId":"inst-1","parameterId":"id:1"}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "param.set null value",
			input: `{"v":1,"type":"param.set","id":"1","sessionId":"s-1","payload":{"instanceId":"inst-1","parameterId":"id:1","value":null}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "param.set value out of range low",
			input: `{"v":1,"type":"param.set","id":"1","sessionId":"s-1","payload":{"instanceId":"inst-1","parameterId":"id:1","value":-0.001}}`,
			want:  ErrorCodeInvalidParameterValue,
		},
		{
			name:  "param.set value out of range high",
			input: `{"v":1,"type":"param.set","id":"1","sessionId":"s-1","payload":{"instanceId":"inst-1","parameterId":"id:1","value":1.001}}`,
			want:  ErrorCodeInvalidParameterValue,
		},
		{
			name:  "param.set value wrong type",
			input: `{"v":1,"type":"param.set","id":"1","sessionId":"s-1","payload":{"instanceId":"inst-1","parameterId":"id:1","value":"0.5"}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "param.set value numeric overflow",
			input: `{"v":1,"type":"param.set","id":"1","sessionId":"s-1","payload":{"instanceId":"inst-1","parameterId":"id:1","value":1e309}}`,
			want:  ErrorCodeInvalidParameterValue,
		},
		{
			name:  "param.get leading zero index id",
			input: `{"v":1,"type":"param.get","id":"1","sessionId":"s-1","payload":{"instanceId":"inst-1","parameterId":"index:01"}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "param.get parameterId overflow",
			input: `{"v":1,"type":"param.get","id":"1","sessionId":"s-1","payload":{"instanceId":"inst-1","parameterId":"id:4294967296"}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "param.set missing instanceId",
			input: `{"v":1,"type":"param.set","id":"1","sessionId":"s-1","payload":{"parameterId":"id:1","value":0.5}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "param.set negative index",
			input: `{"v":1,"type":"param.set","id":"1","sessionId":"s-1","payload":{"instanceId":"inst-1","index":-1,"value":0.5}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "param.list result missing parameters",
			input: `{"v":1,"type":"param.list","id":"2","sessionId":"s-1","replyTo":"1","ok":true,"result":{"instanceId":"inst-1"}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "param.list result null parameters",
			input: `{"v":1,"type":"param.list","id":"2","sessionId":"s-1","replyTo":"1","ok":true,"result":{"instanceId":"inst-1","parameters":null}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "param.list result missing instanceId",
			input: `{"v":1,"type":"param.list","id":"2","sessionId":"s-1","replyTo":"1","ok":true,"result":{"parameters":[]}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "param.list result empty parameterId",
			input: `{"v":1,"type":"param.list","id":"2","sessionId":"s-1","replyTo":"1","ok":true,"result":{"instanceId":"inst-1","parameters":[{"index":0,"parameterId":"","name":"G","value":0.5,"defaultValue":0.5,"stepCount":0,"automatable":true,"readOnly":false}]}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "param.list result bad parameterId syntax",
			input: `{"v":1,"type":"param.list","id":"2","sessionId":"s-1","replyTo":"1","ok":true,"result":{"instanceId":"inst-1","parameters":[{"index":0,"parameterId":"gain","value":0.5,"defaultValue":0.5}]}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "param.list result missing value",
			input: `{"v":1,"type":"param.list","id":"2","sessionId":"s-1","replyTo":"1","ok":true,"result":{"instanceId":"inst-1","parameters":[{"index":0,"parameterId":"id:1","defaultValue":0.5}]}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "param.list result missing defaultValue",
			input: `{"v":1,"type":"param.list","id":"2","sessionId":"s-1","replyTo":"1","ok":true,"result":{"instanceId":"inst-1","parameters":[{"index":0,"parameterId":"id:1","value":0.5}]}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "param.list result value out of range",
			input: `{"v":1,"type":"param.list","id":"2","sessionId":"s-1","replyTo":"1","ok":true,"result":{"instanceId":"inst-1","parameters":[{"index":0,"parameterId":"id:1","value":1.5,"defaultValue":0.5}]}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "param.list result negative index",
			input: `{"v":1,"type":"param.list","id":"2","sessionId":"s-1","replyTo":"1","ok":true,"result":{"instanceId":"inst-1","parameters":[{"index":-1,"parameterId":"id:1","value":0.5,"defaultValue":0.5}]}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "param.list result unsorted indexes",
			input: `{"v":1,"type":"param.list","id":"2","sessionId":"s-1","replyTo":"1","ok":true,"result":{"instanceId":"inst-1","parameters":[{"index":1,"parameterId":"id:2","value":0.5,"defaultValue":0.5},{"index":0,"parameterId":"id:1","value":0.5,"defaultValue":0.5}]}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "param.list result duplicate indexes",
			input: `{"v":1,"type":"param.list","id":"2","sessionId":"s-1","replyTo":"1","ok":true,"result":{"instanceId":"inst-1","parameters":[{"index":0,"parameterId":"id:1","value":0.5,"defaultValue":0.5},{"index":0,"parameterId":"id:2","value":0.5,"defaultValue":0.5}]}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "param.list result negative stepCount",
			input: `{"v":1,"type":"param.list","id":"2","sessionId":"s-1","replyTo":"1","ok":true,"result":{"instanceId":"inst-1","parameters":[{"index":0,"parameterId":"id:1","value":0.5,"defaultValue":0.5,"stepCount":-1}]}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "param.get result missing value",
			input: `{"v":1,"type":"param.get","id":"2","sessionId":"s-1","replyTo":"1","ok":true,"result":{"instanceId":"inst-1","index":0,"parameterId":"id:1"}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "param.get result missing index",
			input: `{"v":1,"type":"param.get","id":"2","sessionId":"s-1","replyTo":"1","ok":true,"result":{"instanceId":"inst-1","parameterId":"id:1","value":0.5}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "param.get result negative index",
			input: `{"v":1,"type":"param.get","id":"2","sessionId":"s-1","replyTo":"1","ok":true,"result":{"instanceId":"inst-1","index":-1,"parameterId":"id:1","value":0.5}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "param.get result missing instanceId",
			input: `{"v":1,"type":"param.get","id":"2","sessionId":"s-1","replyTo":"1","ok":true,"result":{"index":0,"parameterId":"id:1","value":0.5}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "param.get result value out of range",
			input: `{"v":1,"type":"param.get","id":"2","sessionId":"s-1","replyTo":"1","ok":true,"result":{"instanceId":"inst-1","index":0,"parameterId":"id:1","value":-0.1}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "param.set result missing value",
			input: `{"v":1,"type":"param.set","id":"2","sessionId":"s-1","replyTo":"1","ok":true,"result":{"instanceId":"inst-1","index":0,"parameterId":"id:1"}}`,
			want:  ErrorCodeInvalidMessage,
		},
	}
	for _, tc := range reqCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Decode([]byte(tc.input))
			assertProtoError(t, err, tc.want)
		})
	}

	// Normalized value boundaries and NaN/Inf checks for programmatic requests.
	for _, value := range []float64{0, 0.5, 1} {
		if _, err := NewRequest("req-ok", TypeParamSet, "s-1", &ParamSet{
			InstanceID:  "inst-1",
			ParameterID: "index:0",
			Value:       value,
		}); err != nil {
			t.Fatalf("NewRequest param.set value %v: %v", value, err)
		}
	}
	for _, value := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), -0.1, 1.1} {
		_, err := NewRequest("req-bad", TypeParamSet, "s-1", &ParamSet{
			InstanceID:  "inst-1",
			ParameterID: "id:1",
			Value:       value,
		})
		assertProtoError(t, err, ErrorCodeInvalidParameterValue)
	}
	// NaN/Inf in response payloads is invalid_message.
	for _, value := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		_, err := NewRequest("req-bad", TypeParamGet, "s-1", &ParamGet{
			InstanceID: "inst-1",
			Index:      intPtr(0),
		})
		if err != nil {
			t.Fatalf("NewRequest param.get: %v", err)
		}
		paramInfo := &ParamInfo{Index: 0, ParameterID: "id:1", Value: value, DefaultValue: 0}
		if err := paramInfo.validate(); err == nil {
			t.Fatal("ParamInfo accepted non-finite value")
		} else {
			assertProtoError(t, err, ErrorCodeInvalidMessage)
		}
		paramValue := &ParamValue{InstanceID: "inst-1", Index: 0, ParameterID: "id:1", Value: value}
		if err := paramValue.validate(); err == nil {
			t.Fatal("ParamValue accepted non-finite value")
		} else {
			assertProtoError(t, err, ErrorCodeInvalidMessage)
		}
	}

	// Empty parameter lists, zero index, and parameterId-only selections are valid.
	emptyList := mustRequest(t, "req-list", TypeParamList, "s-1", &ParamList{InstanceID: "inst-1"})
	if _, err := NewSuccessResponse(emptyList, "res-list", &ParamListResult{
		InstanceID: "inst-1",
		Parameters: []ParamInfo{},
	}); err != nil {
		t.Fatalf("empty param.list result: %v", err)
	}
	if _, err := NewRequest("req-get", TypeParamGet, "s-1", &ParamGet{InstanceID: "inst-1", Index: intPtr(0)}); err != nil {
		t.Fatalf("param.get index 0: %v", err)
	}
	if _, err := NewRequest("req-get", TypeParamGet, "s-1", &ParamGet{InstanceID: "inst-1", ParameterID: "index:12"}); err != nil {
		t.Fatalf("param.get parameterId only: %v", err)
	}
	if _, err := NewRequest("req-get", TypeParamGet, "s-1", &ParamGet{InstanceID: "inst-1", ParameterID: "id:4294967295"}); err != nil {
		t.Fatalf("param.get max uint32 parameterId: %v", err)
	}

	// Unknown fields are ignored in parameter payloads and results.
	raw := `{"v":1,"type":"param.set","id":"1","sessionId":"s-1","payload":{"instanceId":"inst-1","parameterId":"id:1","value":0.5,"future":true}}`
	if _, err := Decode([]byte(raw)); err != nil {
		t.Fatalf("Decode param.set with unknown field: %v", err)
	}
	raw = `{"v":1,"type":"param.get","id":"2","sessionId":"s-1","replyTo":"1","ok":true,"result":{"instanceId":"inst-1","index":0,"parameterId":"id:1","value":0.5,"display":"","future":true}}`
	if _, err := Decode([]byte(raw)); err != nil {
		t.Fatalf("Decode param.get result with unknown field: %v", err)
	}

	// New parameter error codes are accepted in error responses.
	for _, code := range []ErrorCode{ErrorCodeParameterNotFound, ErrorCodeParameterReadOnly, ErrorCodeInvalidParameterValue} {
		if !code.Valid() {
			t.Fatalf("error code %q reported invalid", code)
		}
		req := mustRequest(t, "req-param", TypeParamGet, "s-1", &ParamGet{InstanceID: "inst-1", ParameterID: "id:1"})
		resp := mustErrorResponse(t, req, "res-param", &Error{Code: code, Message: "parameter error"})
		if _, err := Decode(mustEncode(t, resp)); err != nil {
			t.Fatalf("Decode error response for %s: %v", code, err)
		}
	}
}

func mustEncode(t *testing.T, msg *Message) []byte {
	t.Helper()
	data, err := Encode(msg)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	return data
}

func TestPWN002PluginSelectionAndInstanceMetadata(t *testing.T) {
	// Format may be omitted when path or id is present.
	validSelections := []PluginSelection{
		{Path: "/plugins/p.clap"},
		{ID: "com.example.plugin"},
		{Format: FormatCLAP, Path: "/plugins/p.clap"},
		{Format: FormatVST3, Path: "/plugins/p.vst3", ID: "com.example.p"},
		{Format: FormatVST2, Path: "/plugins/p.so"},
	}
	for _, selection := range validSelections {
		if _, err := NewRequest("req", TypeInstanceCreate, "s-1", &InstanceCreate{Plugin: selection}); err != nil {
			t.Fatalf("valid selection %#v rejected: %v", selection, err)
		}
	}
	invalidSelections := []PluginSelection{
		{},
		{Format: FormatCLAP},
		{Path: "   "},
		{ID: "   "},
		{Format: "au", Path: "/p"},
		{Format: FormatVST2, Path: "/p", ID: "id"},
		{Format: FormatCLAP, Path: "/p\x00q"},
	}
	for _, selection := range invalidSelections {
		if _, err := NewRequest("req", TypeInstanceCreate, "s-1", &InstanceCreate{Plugin: selection}); err == nil {
			t.Fatalf("invalid selection %#v accepted", selection)
		} else {
			assertProtoError(t, err, ErrorCodeInvalidMessage)
		}
	}
	if _, err := NewRequest("req", TypeHello, "", &Hello{Role: RoleAgent, Catalog: []CatalogEntry{
		{Format: FormatVST2, ID: "not-allowed", Path: "/p"},
	}}); err == nil {
		t.Fatal("vst2 catalog entry with id accepted")
	} else {
		assertProtoError(t, err, ErrorCodeInvalidMessage)
	}

	// InstanceCreate framesPerPacket boundaries.
	for _, frames := range []uint16{0, 1, 65535} {
		req := &InstanceCreate{Plugin: PluginSelection{Path: "/p"}, FramesPerPacket: frames}
		if _, err := NewRequest("req", TypeInstanceCreate, "s-1", req); err != nil {
			t.Fatalf("instance.create frames %d rejected: %v", frames, err)
		}
	}
	for _, raw := range []string{
		`{"v":1,"type":"instance.create","id":"1","sessionId":"s-1","payload":{"plugin":{"path":"/p"},"framesPerPacket":-1}}`,
		`{"v":1,"type":"instance.create","id":"1","sessionId":"s-1","payload":{"plugin":{"path":"/p"},"framesPerPacket":65536}}`,
	} {
		_, err := Decode([]byte(raw))
		assertProtoError(t, err, ErrorCodeInvalidMessage)
	}

	// Instance metadata validation.
	createReq := mustRequest(t, "req-inst", TypeInstanceCreate, "s-1", &InstanceCreate{Plugin: PluginSelection{Path: "/p"}})
	baseInfo := func() *InstanceInfo {
		return &InstanceInfo{
			InstanceID:      "inst-1",
			Ports:           AudioPorts{AudioIn: 2, AudioOut: 1, MidiIn: 1, MidiOut: 1},
			Format:          FormatVST3,
			Name:            "Plugin",
			Vendor:          "Vendor",
			PluginID:        "com.example.plugin",
			LatencySamples:  intPtr(128),
			TailSamples:     intPtr(-1),
			SampleFormats:   []string{"float32", "float64"},
			SampleRate:      48000,
			FramesPerPacket: 128,
			State:           InstanceCreated,
		}
	}
	if _, err := NewSuccessResponse(createReq, "res-inst", baseInfo()); err != nil {
		t.Fatalf("valid instance info rejected: %v", err)
	}
	infoCases := []struct {
		name   string
		mutate func(*InstanceInfo)
	}{
		{"invalid format", func(i *InstanceInfo) { i.Format = "au" }},
		{"vst2 plugin id", func(i *InstanceInfo) { i.Format = FormatVST2 }},
		{"negative latency", func(i *InstanceInfo) { i.LatencySamples = intPtr(-1) }},
		{"tail below -1", func(i *InstanceInfo) { i.TailSamples = intPtr(-2) }},
		{"duplicate sample format", func(i *InstanceInfo) { i.SampleFormats = []string{"float32", "float32"} }},
		{"unknown sample format", func(i *InstanceInfo) { i.SampleFormats = []string{"float32", "int16"} }},
		{"missing float32", func(i *InstanceInfo) { i.SampleFormats = []string{"float64"} }},
		{"negative ports", func(i *InstanceInfo) { i.Ports.AudioIn = -1 }},
	}
	for _, tc := range infoCases {
		t.Run(tc.name, func(t *testing.T) {
			info := baseInfo()
			tc.mutate(info)
			_, err := NewSuccessResponse(createReq, "res-inst", info)
			assertProtoError(t, err, ErrorCodeInvalidMessage)
		})
	}
	zeroLatency := baseInfo()
	zeroLatency.LatencySamples = intPtr(0)
	zeroLatency.TailSamples = intPtr(0)
	zeroLatency.SampleFormats = []string{"float32"}
	if _, err := NewSuccessResponse(createReq, "res-inst", zeroLatency); err != nil {
		t.Fatalf("zero latency/tail info rejected: %v", err)
	}
	// null latency/tail means unknown and remains valid.
	rawInfo := `{"v":1,"type":"instance.create","id":"2","sessionId":"s-1","replyTo":"1","ok":true,"result":{"instanceId":"inst-1","ports":{"audioIn":1,"audioOut":0},"format":"vst2","name":"P","latencySamples":null,"tailSamples":null,"sampleRate":48000,"framesPerPacket":128}}`
	if _, err := Decode([]byte(rawInfo)); err != nil {
		t.Fatalf("Decode instance info with null latency/tail: %v", err)
	}
	// Old PoC responses without the new metadata fields still decode.
	oldInfo := `{"v":1,"type":"instance.create","id":"2","sessionId":"s-1","replyTo":"1","ok":true,"result":{"instanceId":"inst-1","nodeId":"node-1","ports":{"audioIn":2,"audioOut":2},"state":"created"}}`
	if _, err := Decode([]byte(oldInfo)); err != nil {
		t.Fatalf("Decode legacy instance info: %v", err)
	}
}

func TestPWN002AsymmetricAndMIDIStreams(t *testing.T) {
	// Audio defaults to media=audio when media is omitted.
	legacyConn := `{"v":1,"type":"connection.create","id":"1","sessionId":"s-1","payload":{"source":{"nodeId":"ctl-1"},"destination":{"instanceId":"inst-1"},"channels":2,"sampleRate":48000,"framesPerPacket":128}}`
	if _, err := Decode([]byte(legacyConn)); err != nil {
		t.Fatalf("Decode legacy connection.create: %v", err)
	}
	legacyStream := `{"v":1,"type":"stream.open","id":"1","sessionId":"s-1","payload":{"streamId":1,"channels":2,"sampleRate":48000,"framesPerPacket":128}}`
	msg, err := Decode([]byte(legacyStream))
	if err != nil {
		t.Fatalf("Decode legacy stream.open: %v", err)
	}
	if payload := msg.Payload.(*StreamOpen); payload.Media != "" {
		t.Fatalf("legacy stream media = %q, want empty", payload.Media)
	}

	connValid := []ConnectionCreate{
		{Source: EndpointRef{NodeID: "ctl"}, Destination: EndpointRef{InstanceID: "inst"}, Channels: 2, SampleRate: 48000, FramesPerPacket: 128},
		{Source: EndpointRef{NodeID: "ctl"}, Destination: EndpointRef{InstanceID: "inst"}, AudioIn: uint16Ptr(0), AudioOut: uint16Ptr(2), SampleRate: 48000, FramesPerPacket: 128},
		{Source: EndpointRef{NodeID: "ctl"}, Destination: EndpointRef{InstanceID: "inst"}, AudioIn: uint16Ptr(2), AudioOut: uint16Ptr(0), SampleRate: 48000, FramesPerPacket: 128},
		{Source: EndpointRef{NodeID: "ctl"}, Destination: EndpointRef{InstanceID: "inst"}, AudioIn: uint16Ptr(1), AudioOut: uint16Ptr(2), Channels: 0, SampleRate: 48000, FramesPerPacket: 128},
		{Source: EndpointRef{NodeID: "ctl"}, Destination: EndpointRef{InstanceID: "inst"}, AudioIn: uint16Ptr(2), AudioOut: uint16Ptr(2), Channels: 2, SampleRate: 48000, FramesPerPacket: 146},
		{Source: EndpointRef{NodeID: "ctl"}, Destination: EndpointRef{InstanceID: "inst"}, AudioIn: uint16Ptr(0), AudioOut: uint16Ptr(1), SampleRate: 48000, FramesPerPacket: 292},
		{Source: EndpointRef{NodeID: "ctl"}, Destination: EndpointRef{InstanceID: "inst"}, Channels: 2, SampleRate: 48000},
		{Source: EndpointRef{NodeID: "ctl"}, Destination: EndpointRef{InstanceID: "inst"}, SampleRate: 48000, FramesPerPacket: 292},
		{Source: EndpointRef{NodeID: "ctl"}, Destination: EndpointRef{InstanceID: "inst"}, Media: MediaMIDI, SampleRate: 48000, FramesPerPacket: 128},
		{Source: EndpointRef{NodeID: "ctl"}, Destination: EndpointRef{InstanceID: "inst"}, Media: MediaMIDI, AudioIn: uint16Ptr(0), AudioOut: uint16Ptr(0), SampleRate: 48000, FramesPerPacket: 128},
	}
	for i, payload := range connValid {
		if _, err := NewRequest("req", TypeConnectionCreate, "s-1", &payload); err != nil {
			t.Fatalf("valid connection.create[%d] rejected: %v", i, err)
		}
	}
	connInvalid := []struct {
		name    string
		payload ConnectionCreate
	}{
		{"only audioIn", ConnectionCreate{Source: EndpointRef{NodeID: "ctl"}, Destination: EndpointRef{InstanceID: "inst"}, AudioIn: uint16Ptr(1)}},
		{"only audioOut", ConnectionCreate{Source: EndpointRef{NodeID: "ctl"}, Destination: EndpointRef{InstanceID: "inst"}, AudioOut: uint16Ptr(1)}},
		{"both zero", ConnectionCreate{Source: EndpointRef{NodeID: "ctl"}, Destination: EndpointRef{InstanceID: "inst"}, AudioIn: uint16Ptr(0), AudioOut: uint16Ptr(0)}},
		{"channels mismatch", ConnectionCreate{Source: EndpointRef{NodeID: "ctl"}, Destination: EndpointRef{InstanceID: "inst"}, Channels: 2, AudioIn: uint16Ptr(1), AudioOut: uint16Ptr(2)}},
		{"invalid media", ConnectionCreate{Source: EndpointRef{NodeID: "ctl"}, Destination: EndpointRef{InstanceID: "inst"}, Media: "video", Channels: 2}},
		{"midi channels nonzero", ConnectionCreate{Source: EndpointRef{NodeID: "ctl"}, Destination: EndpointRef{InstanceID: "inst"}, Media: MediaMIDI, Channels: 2, SampleRate: 48000, FramesPerPacket: 128}},
		{"midi audioIn nonzero", ConnectionCreate{Source: EndpointRef{NodeID: "ctl"}, Destination: EndpointRef{InstanceID: "inst"}, Media: MediaMIDI, AudioIn: uint16Ptr(1), SampleRate: 48000, FramesPerPacket: 128}},
		{"midi audioOut nonzero", ConnectionCreate{Source: EndpointRef{NodeID: "ctl"}, Destination: EndpointRef{InstanceID: "inst"}, Media: MediaMIDI, AudioOut: uint16Ptr(1), SampleRate: 48000, FramesPerPacket: 128}},
		{"midi missing sampleRate", ConnectionCreate{Source: EndpointRef{NodeID: "ctl"}, Destination: EndpointRef{InstanceID: "inst"}, Media: MediaMIDI, FramesPerPacket: 128}},
		{"midi missing frames", ConnectionCreate{Source: EndpointRef{NodeID: "ctl"}, Destination: EndpointRef{InstanceID: "inst"}, Media: MediaMIDI, SampleRate: 48000}},
		{"mtu boundary exceeded", ConnectionCreate{Source: EndpointRef{NodeID: "ctl"}, Destination: EndpointRef{InstanceID: "inst"}, Channels: 2, SampleRate: 48000, FramesPerPacket: 147}},
		{"channels mtu exceeded with default frames", ConnectionCreate{Source: EndpointRef{NodeID: "ctl"}, Destination: EndpointRef{InstanceID: "inst"}, Channels: 4, SampleRate: 48000}},
		{"asymmetric mtu exceeded", ConnectionCreate{Source: EndpointRef{NodeID: "ctl"}, Destination: EndpointRef{InstanceID: "inst"}, AudioIn: uint16Ptr(1), AudioOut: uint16Ptr(2), SampleRate: 48000, FramesPerPacket: 147}},
		{"single channel mtu exceeded", ConnectionCreate{Source: EndpointRef{NodeID: "ctl"}, Destination: EndpointRef{InstanceID: "inst"}, AudioIn: uint16Ptr(1), AudioOut: uint16Ptr(1), SampleRate: 48000, FramesPerPacket: 293}},
	}
	for _, tc := range connInvalid {
		t.Run("connection "+tc.name, func(t *testing.T) {
			_, err := NewRequest("req", TypeConnectionCreate, "s-1", &tc.payload)
			assertProtoError(t, err, ErrorCodeInvalidMessage)
		})
	}

	streamValid := []StreamOpen{
		{StreamID: 1, Channels: 2, SampleRate: 48000, FramesPerPacket: 128},
		{StreamID: 1, Media: MediaAudio, Channels: 2, SampleRate: 48000, FramesPerPacket: 128},
		{StreamID: 1, Media: MediaAudio, AudioIn: uint16Ptr(0), AudioOut: uint16Ptr(2), SampleRate: 48000, FramesPerPacket: 128},
		{StreamID: 1, Media: MediaAudio, AudioIn: uint16Ptr(2), AudioOut: uint16Ptr(0), SampleRate: 48000, FramesPerPacket: 128},
		{StreamID: 1, Media: MediaAudio, AudioIn: uint16Ptr(1), AudioOut: uint16Ptr(2), Channels: 0, SampleRate: 48000, FramesPerPacket: 128},
		{StreamID: 1, Media: MediaAudio, AudioIn: uint16Ptr(2), AudioOut: uint16Ptr(2), Channels: 2, SampleRate: 48000, FramesPerPacket: 146},
		{StreamID: 1, Media: MediaMIDI, SampleRate: 48000, FramesPerPacket: 128},
		{StreamID: 1, Media: MediaMIDI, AudioIn: uint16Ptr(0), AudioOut: uint16Ptr(0), SampleRate: 48000, FramesPerPacket: 128},
	}
	for i, payload := range streamValid {
		if _, err := NewRequest("req", TypeStreamOpen, "s-1", &payload); err != nil {
			t.Fatalf("valid stream.open[%d] rejected: %v", i, err)
		}
	}
	streamInvalid := []struct {
		name    string
		payload StreamOpen
	}{
		{"audio no channels", StreamOpen{StreamID: 1, SampleRate: 48000, FramesPerPacket: 128}},
		{"audio zero channels", StreamOpen{StreamID: 1, Media: MediaAudio, SampleRate: 48000, FramesPerPacket: 128}},
		{"only audioIn", StreamOpen{StreamID: 1, AudioIn: uint16Ptr(1), SampleRate: 48000, FramesPerPacket: 128}},
		{"only audioOut", StreamOpen{StreamID: 1, AudioOut: uint16Ptr(1), SampleRate: 48000, FramesPerPacket: 128}},
		{"both zero", StreamOpen{StreamID: 1, AudioIn: uint16Ptr(0), AudioOut: uint16Ptr(0), SampleRate: 48000, FramesPerPacket: 128}},
		{"channels mismatch", StreamOpen{StreamID: 1, Channels: 2, AudioIn: uint16Ptr(1), AudioOut: uint16Ptr(2), SampleRate: 48000, FramesPerPacket: 128}},
		{"invalid media", StreamOpen{StreamID: 1, Media: "video", Channels: 2, SampleRate: 48000, FramesPerPacket: 128}},
		{"midi channels nonzero", StreamOpen{StreamID: 1, Media: MediaMIDI, Channels: 2, SampleRate: 48000, FramesPerPacket: 128}},
		{"midi audioIn nonzero", StreamOpen{StreamID: 1, Media: MediaMIDI, AudioIn: uint16Ptr(1), SampleRate: 48000, FramesPerPacket: 128}},
		{"midi audioOut nonzero", StreamOpen{StreamID: 1, Media: MediaMIDI, AudioOut: uint16Ptr(1), SampleRate: 48000, FramesPerPacket: 128}},
		{"midi missing sampleRate", StreamOpen{StreamID: 1, Media: MediaMIDI, FramesPerPacket: 128}},
		{"midi missing frames", StreamOpen{StreamID: 1, Media: MediaMIDI, SampleRate: 48000}},
		{"mtu exceeded", StreamOpen{StreamID: 1, Channels: 2, SampleRate: 48000, FramesPerPacket: 147}},
		{"asymmetric mtu exceeded", StreamOpen{StreamID: 1, AudioIn: uint16Ptr(1), AudioOut: uint16Ptr(2), SampleRate: 48000, FramesPerPacket: 147}},
		{"single channel mtu exceeded", StreamOpen{StreamID: 1, AudioIn: uint16Ptr(1), AudioOut: uint16Ptr(1), SampleRate: 48000, FramesPerPacket: 293}},
	}
	for _, tc := range streamInvalid {
		t.Run("stream "+tc.name, func(t *testing.T) {
			_, err := NewRequest("req", TypeStreamOpen, "s-1", &tc.payload)
			assertProtoError(t, err, ErrorCodeInvalidMessage)
		})
	}

	// Boundary values for JSON uint16 fields and overflow/negative handling.
	for _, raw := range []string{
		`{"v":1,"type":"stream.open","id":"1","sessionId":"s-1","payload":{"streamId":1,"media":"audio","audioIn":0,"audioOut":2,"sampleRate":48000,"framesPerPacket":128}}`,
		`{"v":1,"type":"stream.open","id":"1","sessionId":"s-1","payload":{"streamId":1,"media":"midi","sampleRate":48000,"framesPerPacket":65535}}`,
		`{"v":1,"type":"instance.create","id":"1","sessionId":"s-1","payload":{"plugin":{"path":"/p"},"channels":{"audioIn":65535,"audioOut":0}}}`,
	} {
		if _, err := Decode([]byte(raw)); err != nil {
			t.Fatalf("Decode boundary stream payload: %v\n%s", err, raw)
		}
	}
	for _, raw := range []string{
		`{"v":1,"type":"stream.open","id":"1","sessionId":"s-1","payload":{"streamId":1,"media":"audio","audioIn":-1,"sampleRate":48000,"framesPerPacket":128}}`,
		`{"v":1,"type":"stream.open","id":"1","sessionId":"s-1","payload":{"streamId":1,"media":"audio","audioOut":65536,"sampleRate":48000,"framesPerPacket":128}}`,
		`{"v":1,"type":"connection.create","id":"1","sessionId":"s-1","payload":{"source":{"nodeId":"ctl"},"destination":{"instanceId":"inst"},"audioIn":-1,"sampleRate":48000,"framesPerPacket":128}}`,
		`{"v":1,"type":"stream.open","id":"1","sessionId":"s-1","payload":{"streamId":1,"media":"audio","audioIn":65535,"audioOut":0,"sampleRate":48000,"framesPerPacket":1}}`,
	} {
		_, err := Decode([]byte(raw))
		assertProtoError(t, err, ErrorCodeInvalidMessage)
	}

	// MTU boundary for asymmetric channels: only the nonzero directions count.
	if _, err := NewRequest("req", TypeStreamOpen, "s-1", &StreamOpen{
		StreamID:        1,
		Media:           MediaAudio,
		AudioIn:         uint16Ptr(0),
		AudioOut:        uint16Ptr(1),
		SampleRate:      48000,
		FramesPerPacket: 292,
	}); err != nil {
		t.Fatalf("MTU boundary valid stream rejected: %v", err)
	}
	if _, err := NewRequest("req", TypeStreamOpen, "s-1", &StreamOpen{
		StreamID:        1,
		Media:           MediaAudio,
		AudioIn:         uint16Ptr(0),
		AudioOut:        uint16Ptr(1),
		SampleRate:      48000,
		FramesPerPacket: 293,
	}); err == nil {
		t.Fatal("MTU boundary invalid stream accepted")
	} else {
		assertProtoError(t, err, ErrorCodeInvalidMessage)
	}
}

func TestPWN002EventParamChangedExtensions(t *testing.T) {
	for _, raw := range []string{
		`{"v":1,"type":"event.param_changed","id":"evt-1","sessionId":"s-1","payload":{"instanceId":"inst-1","parameterId":"id:1"}}`,
		`{"v":1,"type":"event.param_changed","id":"evt-1","sessionId":"s-1","payload":{"instanceId":"inst-1","parameterId":"id:1","value":null}}`,
		`{"v":1,"type":"event.param_changed","id":"evt-1","sessionId":"s-1","payload":{"instanceId":"inst-1","parameterId":"id:1","value":"0.5"}}`,
	} {
		_, err := Decode([]byte(raw))
		assertProtoError(t, err, ErrorCodeInvalidMessage)
	}
	// Legacy event without index/display remains valid.
	legacy := mustEvent(t, "evt-1", TypeEventParamChanged, "s-1", &EventParamChanged{
		InstanceID:  "inst-1",
		ParameterID: "gain",
		Value:       0.5,
	})
	if _, err := Decode(mustEncode(t, legacy)); err != nil {
		t.Fatalf("Decode legacy param_changed: %v", err)
	}
	extended := mustEvent(t, "evt-2", TypeEventParamChanged, "s-1", &EventParamChanged{
		InstanceID:  "inst-1",
		ParameterID: "id:1",
		Value:       1,
		Index:       intPtr(0),
		Display:     "0 dB",
	})
	if _, err := Decode(mustEncode(t, extended)); err != nil {
		t.Fatalf("Decode extended param_changed: %v", err)
	}
	for _, payload := range []*EventParamChanged{
		{InstanceID: "inst-1", ParameterID: "id:1", Value: -0.1},
		{InstanceID: "inst-1", ParameterID: "id:1", Value: 1.1},
		{InstanceID: "inst-1", ParameterID: "id:1", Value: 0.5, Index: intPtr(-1)},
		{InstanceID: "inst-1", ParameterID: "id:1", Value: math.NaN()},
	} {
		if _, err := NewEvent("evt", TypeEventParamChanged, "s-1", payload); err == nil {
			t.Fatalf("invalid param_changed payload accepted: %#v", payload)
		} else {
			assertProtoError(t, err, ErrorCodeInvalidMessage)
		}
	}
	// Optional index 0 must survive round-trip distinctly from an omitted index.
	decoded, err := Decode(mustEncode(t, extended))
	if err != nil {
		t.Fatal(err)
	}
	evt := decoded.Payload.(*EventParamChanged)
	if evt.Index == nil || *evt.Index != 0 || evt.Display != "0 dB" {
		t.Fatalf("decoded event = %#v", evt)
	}
}
