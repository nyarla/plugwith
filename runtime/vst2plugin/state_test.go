package vst2plugin

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"strings"
	"testing"
)

func TestWrapperStateRoundTrip(t *testing.T) {
	t.Parallel()
	want := wrapperState{
		Config: config{
			Plugin:   "/usr/lib/vst/example.so",
			PluginID: "example-id",
			Name:     "Example",
			Vendor:   "vendor",
			Product:  "product",
		},
		HasInner:   true,
		InnerChunk: []byte{1, 2, 3, 4},
		Params: []stateParam{
			{ID: 10, Index: 0, Value: 0.25},
			{ID: 0, Index: 1, Value: 1},
		},
	}
	data := encodeWrapperState(want)
	got, err := decodeWrapperState(data)
	if err != nil {
		t.Fatalf("decodeWrapperState: %v", err)
	}
	if got.Config != want.Config {
		t.Errorf("config = %+v, want %+v", got.Config, want.Config)
	}
	if !got.HasInner || !bytes.Equal(got.InnerChunk, want.InnerChunk) {
		t.Errorf("inner = %v (%v), want %v (%v)", got.InnerChunk, got.HasInner, want.InnerChunk, want.HasInner)
	}
	if len(got.Params) != len(want.Params) {
		t.Fatalf("params = %d, want %d", len(got.Params), len(want.Params))
	}
	for i := range want.Params {
		if got.Params[i] != want.Params[i] {
			t.Errorf("param %d = %+v, want %+v", i, got.Params[i], want.Params[i])
		}
	}
}

func TestWrapperStateHasInnerFollowsTheChunk(t *testing.T) {
	t.Parallel()
	// HasInner used to be written from a flag even when no chunk was saved.
	// The current format derives it from the stored chunk (X-16).
	data := encodeWrapperState(wrapperState{HasInner: true})
	got, err := decodeWrapperState(data)
	if err != nil {
		t.Fatalf("decodeWrapperState: %v", err)
	}
	if got.HasInner || len(got.InnerChunk) != 0 {
		t.Errorf("HasInner = %v with %d chunk bytes, want false/0", got.HasInner, len(got.InnerChunk))
	}
}

func TestWrapperStateRejectsChecksumMismatch(t *testing.T) {
	t.Parallel()
	data := encodeWrapperState(wrapperState{
		Config:     config{Plugin: "/usr/lib/vst/example.so"},
		InnerChunk: []byte{1, 2, 3, 4},
	})
	data[len(data)-1] ^= 0xFF
	_, err := decodeWrapperState(data)
	if err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("decodeWrapperState error = %v, want a checksum error", err)
	}
}

func TestWrapperStateRejectsTrailingBytes(t *testing.T) {
	t.Parallel()
	data := encodeWrapperState(wrapperState{Config: config{Plugin: "/usr/lib/vst/example.so"}})
	_, err := decodeWrapperState(append(data, 0))
	if err == nil || !strings.Contains(err.Error(), "length") {
		t.Fatalf("decodeWrapperState error = %v, want a length error", err)
	}
}

func TestWrapperStateSkipsUnknownFields(t *testing.T) {
	t.Parallel()
	want := wrapperState{
		Config:     config{Plugin: "/usr/lib/vst/example.so", Name: "Example"},
		InnerChunk: []byte{5, 6},
		Params:     []stateParam{{ID: 7, Index: 0, Value: 0.5}},
	}
	payload := bytes.NewBuffer(encodeStatePayload(want))
	writeStateField(payload, 0x7FFF, []byte("future field"))
	data := encodeStateEnvelopeForTest(payload.Bytes())

	got, err := decodeWrapperState(data)
	if err != nil {
		t.Fatalf("decodeWrapperState: %v", err)
	}
	if got.Config != want.Config || !bytes.Equal(got.InnerChunk, want.InnerChunk) {
		t.Errorf("decoded state = %+v / %v, want %+v / %v", got.Config, got.InnerChunk, want.Config, want.InnerChunk)
	}
	if len(got.Params) != 1 || got.Params[0] != want.Params[0] {
		t.Errorf("params = %+v, want %+v", got.Params, want.Params)
	}
}

func TestWrapperStateReadsLegacyFormat(t *testing.T) {
	t.Parallel()
	want := wrapperState{
		Config: config{
			Plugin:   "/usr/lib/vst/example.so",
			PluginID: "example-id",
			Name:     "Example",
			Vendor:   "vendor",
			Product:  "product",
		},
		InnerChunk: []byte{1, 2, 3},
		Params: []stateParam{
			{ID: 10, Index: 0, Value: 0.25},
			{ID: 0, Index: 1, Value: 1},
		},
	}
	got, err := decodeWrapperState(legacyStateDataForTest(want))
	if err != nil {
		t.Fatalf("decodeWrapperState: %v", err)
	}
	if got.Config != want.Config {
		t.Errorf("config = %+v, want %+v", got.Config, want.Config)
	}
	if !got.HasInner || !bytes.Equal(got.InnerChunk, want.InnerChunk) {
		t.Errorf("inner = %v (%v), want %v (true)", got.InnerChunk, got.HasInner, want.InnerChunk)
	}
	if len(got.Params) != len(want.Params) {
		t.Fatalf("params = %d, want %d", len(got.Params), len(want.Params))
	}
	for i := range want.Params {
		if got.Params[i] != want.Params[i] {
			t.Errorf("param %d = %+v, want %+v", i, got.Params[i], want.Params[i])
		}
	}
}

func TestWrapperStateRejectsTruncatedField(t *testing.T) {
	t.Parallel()
	payload := []byte{
		1, 0, 0, 0, // stateFieldPlugin, reserved
		10, 0, 0, 0, // claimed length
		'x', // only one byte follows
	}
	_, err := decodeWrapperState(encodeStateEnvelopeForTest(payload))
	if err == nil || !strings.Contains(err.Error(), "truncated") {
		t.Fatalf("decodeWrapperState error = %v, want a truncated field error", err)
	}
}

func TestWrapperStateRejectsInvalidParameterField(t *testing.T) {
	t.Parallel()
	var record bytes.Buffer
	writeStateField(&record, stateParamFieldID, []byte{1, 2})
	var params bytes.Buffer
	writeStateField(&params, stateParamRecord, record.Bytes())
	var payload bytes.Buffer
	writeStateField(&payload, stateFieldParams, params.Bytes())
	_, err := decodeWrapperState(encodeStateEnvelopeForTest(payload.Bytes()))
	if err == nil || !strings.Contains(err.Error(), "invalid parameter id field") {
		t.Fatalf("decodeWrapperState error = %v, want an invalid parameter field error", err)
	}
}

func TestWrapperStateRejectsOversizedPayload(t *testing.T) {
	t.Parallel()
	data := make([]byte, stateHeaderSize)
	copy(data, stateMagic[:])
	binary.LittleEndian.PutUint16(data[len(stateMagic):], stateVersion)
	binary.LittleEndian.PutUint32(data[len(stateMagic)+4:], uint32(maxStatePayload)+1)
	_, err := decodeWrapperState(data)
	if err == nil || !strings.Contains(err.Error(), "payload") {
		t.Fatalf("decodeWrapperState error = %v, want a payload size error", err)
	}
}

func TestWrapperStateRejectsTooManyParameters(t *testing.T) {
	t.Parallel()
	var params bytes.Buffer
	for index := 0; index <= maxStateParams; index++ {
		writeStateField(&params, stateParamRecord, nil)
	}
	var payload bytes.Buffer
	writeStateField(&payload, stateFieldParams, params.Bytes())
	_, err := decodeWrapperState(encodeStateEnvelopeForTest(payload.Bytes()))
	if err == nil || !strings.Contains(err.Error(), "too many parameters") {
		t.Fatalf("decodeWrapperState error = %v, want a parameter count error", err)
	}
}

func TestWrapperStateLegacyHasInnerNeedsAChunk(t *testing.T) {
	t.Parallel()
	got, err := decodeWrapperState(legacyStateDataForTest(wrapperState{HasInner: true}))
	if err != nil {
		t.Fatalf("decodeWrapperState: %v", err)
	}
	if got.HasInner || len(got.InnerChunk) != 0 {
		t.Errorf("HasInner = %v with %d chunk bytes, want false/0", got.HasInner, len(got.InnerChunk))
	}
}

func TestWrapperStateRejectsGarbage(t *testing.T) {
	t.Parallel()
	for _, data := range [][]byte{
		nil,
		[]byte("short"),
		append(append([]byte{}, stateMagic[:]...), 2, 0),
		append(append([]byte{}, stateMagic[:]...), 3, 0),
	} {
		if _, err := decodeWrapperState(data); err == nil {
			t.Errorf("decodeWrapperState(%v) returned no error", data)
		}
	}
}

func encodeStateEnvelopeForTest(payload []byte) []byte {
	var buf bytes.Buffer
	buf.Write(stateMagic[:])
	_ = binary.Write(&buf, binary.LittleEndian, stateVersion)
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(payload)))
	_ = binary.Write(&buf, binary.LittleEndian, crc32.ChecksumIEEE(payload))
	buf.Write(payload)
	return buf.Bytes()
}

func legacyStateDataForTest(state wrapperState) []byte {
	var buf bytes.Buffer
	buf.Write(stateMagic[:])
	_ = binary.Write(&buf, binary.LittleEndian, stateVersionLegacy)
	flags := uint16(0)
	if state.HasInner || len(state.InnerChunk) > 0 {
		flags |= stateFlagInnerChunk
	}
	_ = binary.Write(&buf, binary.LittleEndian, flags)
	writeLegacyString(&buf, state.Config.Plugin)
	writeLegacyString(&buf, state.Config.PluginID)
	writeLegacyString(&buf, state.Config.Name)
	writeLegacyString(&buf, state.Config.Vendor)
	writeLegacyString(&buf, state.Config.Product)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(state.InnerChunk)))
	buf.Write(state.InnerChunk)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(state.Params)))
	for _, param := range state.Params {
		_ = binary.Write(&buf, binary.LittleEndian, param.ID)
		_ = binary.Write(&buf, binary.LittleEndian, param.Index)
		_ = binary.Write(&buf, binary.LittleEndian, param.Value)
	}
	return buf.Bytes()
}

func writeLegacyString(buf *bytes.Buffer, value string) {
	_ = binary.Write(buf, binary.LittleEndian, uint32(len(value)))
	buf.WriteString(value)
}
