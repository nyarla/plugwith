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
		Role:         RoleExec,
		Name:         "exec-1",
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
		Source:          EndpointRef{NodeID: "client-1", Port: "audio_out"},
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
			CentralID:    "central-1",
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
			Message:    "worker exited",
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
		`{"v":1,"type":"hello","id":"1","payload":{"role":"client"}} {}`,
		`{"v":"1","type":"hello","id":"1","payload":{"role":"client"}}`,
		`{"v":1,"type":123,"id":"1","payload":{"role":"client"}}`,
		`{"v":1,"type":"hello","id":123,"payload":{"role":"client"}}`,
		`{"v":1,"type":"hello","id":"1","payload":{"role":"client"},"ok":"yes"}`,
		`{"v":1,"type":"hello","id":"1","payload":{"role":"client"},"error":"oops"}`,
		`{"v":1,"type":"hello","id":"1","payload":[]}`,
		`{"v":1,"type":"hello","id":"1","payload":null}`,
		`{"v":1,"type":"session.create","id":"1","payload":{"sampleRate":48000},"ok":true,"replyTo":"r","result":[]}`,
		`{"v":1,"type":"session.create","id":"1","payload":{"sampleRate":48000},"ok":true,"replyTo":"r","result":null}`,
		`{"v":1,"type":"hello","id":"1","payload":{"role":"client"},"ok":null}`,
		`{"v":1,"type":"hello","id":"1","payload":{"role":"client"},"replyTo":null}`,
		`{"v":1,"type":"hello","id":"1","payload":{"role":"client"},"error":null}`,
		`{"v":1,"type":"hello","id":"1","payload":"client"}`,
	}
	for _, input := range cases {
		t.Run(input, func(t *testing.T) {
			_, err := Decode([]byte(input))
			assertProtoError(t, err, ErrorCodeInvalidMessage)
		})
	}
}

func TestDecodeVersionAndUnknownType(t *testing.T) {
	_, err := Decode([]byte(`{"type":"hello","id":"1","payload":{"role":"client"}}`))
	assertProtoError(t, err, ErrorCodeInvalidMessage)

	for _, version := range []string{"0", "2", "-1"} {
		t.Run("v="+version, func(t *testing.T) {
			input := `{"v":` + version + `,"type":"hello","id":"1","payload":{"role":"client"}}`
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
			input: `{"v":1,"type":"hello","payload":{"role":"client"}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "blank id",
			input: `{"v":1,"type":"hello","id":"  ","payload":{"role":"client"}}`,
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
			input: `{"v":1,"type":"hello","id":"1","payload":{"role":"central"}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "hello endpoint missing host",
			input: `{"v":1,"type":"hello","id":"1","payload":{"role":"client","udpEndpoint":{"port":1234}}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "hello endpoint zero port",
			input: `{"v":1,"type":"hello","id":"1","payload":{"role":"client","udpEndpoint":{"host":"127.0.0.1","port":0}}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "hello endpoint port overflow",
			input: `{"v":1,"type":"hello","id":"1","payload":{"role":"client","udpEndpoint":{"host":"127.0.0.1","port":70000}}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "hello endpoint negative port",
			input: `{"v":1,"type":"hello","id":"1","payload":{"role":"client","udpEndpoint":{"host":"127.0.0.1","port":-1}}}`,
			want:  ErrorCodeInvalidMessage,
		},
		{
			name:  "hello invalid catalog entry",
			input: `{"v":1,"type":"hello","id":"1","payload":{"role":"exec","catalog":[{"format":"clap"}]}}`,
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
			input: `{"v":1,"type":"connection.create","id":"1","sessionId":"s-1","payload":{"source":{"port":"out"},"destination":{"nodeId":"client-1"}}}`,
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
	hello, err := NewRequest("req-1", TypeHello, "", &Hello{Role: RoleClient})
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
	if _, err := NewEvent("evt-1", TypeHello, "", &Hello{Role: RoleClient}); err == nil {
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
	if err := msg.UnmarshalJSON([]byte(`{"v":1,"type":"hello","id":"1","payload":{"role":"client"}}`)); err == nil {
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
		`{"v":1,"type":"hello","id":"1","payload":{"role":"client"}}`,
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
