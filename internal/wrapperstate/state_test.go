package wrapperstate

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"strings"
	"testing"

	"github.com/nyarla/plugwith/internal/wrapperconfig"
)

func TestCodecRoundTrip(t *testing.T) {
	for _, codec := range []Codec{VST2, VST3} {
		want := State{
			Config: wrapperconfig.Config{
				Plugin:   "/usr/lib/plugin.so",
				PluginID: "id",
				Name:     "Example",
				Vendor:   "vendor",
				Product:  "product",
			},
			HasInner:   true,
			InnerChunk: []byte{1, 2, 3, 4},
			Params: []Param{
				{ID: 10, Index: 0, Value: 0.25},
				{ID: 0, Index: 1, Value: 1},
			},
		}
		data := codec.Encode(want)
		got, err := codec.Decode(data)
		if err != nil {
			t.Fatalf("%s Decode: %v", codec.Label, err)
		}
		if got.Config != want.Config || !got.HasInner || !bytes.Equal(got.InnerChunk, want.InnerChunk) {
			t.Errorf("%s state = %+v / %v", codec.Label, got, got.InnerChunk)
		}
		if len(got.Params) != len(want.Params) {
			t.Fatalf("%s params = %d, want %d", codec.Label, len(got.Params), len(want.Params))
		}
		for i := range want.Params {
			if got.Params[i] != want.Params[i] {
				t.Errorf("%s param %d = %+v, want %+v", codec.Label, i, got.Params[i], want.Params[i])
			}
		}
	}
}

func TestCodecRejectsCrossFormatMagic(t *testing.T) {
	data := VST2.Encode(State{Config: wrapperconfig.Config{Plugin: "/a.so"}})
	if _, err := VST3.Decode(data); err == nil || !strings.Contains(err.Error(), "magic") {
		t.Fatalf("VST3.Decode(VST2) error = %v", err)
	}
}

func TestCodecRejectsCorruption(t *testing.T) {
	data := VST2.Encode(State{
		Config:     wrapperconfig.Config{Plugin: "/a.so"},
		InnerChunk: []byte{1, 2, 3},
	})
	badChecksum := append([]byte(nil), data...)
	badChecksum[len(badChecksum)-1] ^= 0xff
	if _, err := VST2.Decode(badChecksum); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Errorf("checksum error = %v", err)
	}
	if _, err := VST2.Decode(append(data, 0)); err == nil || !strings.Contains(err.Error(), "length") {
		t.Errorf("trailing byte error = %v", err)
	}
	for _, bad := range [][]byte{nil, []byte("short"), append(append([]byte{}, VST2Magic[:]...), 2, 0)} {
		if _, err := VST2.Decode(bad); err == nil {
			t.Errorf("Decode(%v) returned no error", bad)
		}
	}
}

func TestCodecSkipsUnknownFields(t *testing.T) {
	want := State{
		Config:     wrapperconfig.Config{Plugin: "/a.so", Name: "Example"},
		InnerChunk: []byte{5, 6},
		Params:     []Param{{ID: 7, Index: 0, Value: 0.5}},
	}
	var payload bytes.Buffer
	payload.Write(VST3.EncodePayload(want))
	WriteField(&payload, 0x7fff, []byte("future"))
	data := envelopeForTest(VST3Magic, payload.Bytes())
	got, err := VST3.Decode(data)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if got.Config != want.Config || !bytes.Equal(got.InnerChunk, want.InnerChunk) || len(got.Params) != 1 {
		t.Errorf("decoded = %+v", got)
	}
}

func TestCodecRejectsInvalidFields(t *testing.T) {
	var record bytes.Buffer
	WriteField(&record, ParamFieldID, []byte{1, 2})
	var params bytes.Buffer
	WriteField(&params, ParamRecord, record.Bytes())
	var payload bytes.Buffer
	WriteField(&payload, FieldParams, params.Bytes())
	if _, err := VST2.Decode(envelopeForTest(VST2Magic, payload.Bytes())); err == nil {
		t.Error("Decode accepted an invalid parameter field")
	}

	truncated := []byte{1, 0, 0, 0, 10, 0, 0, 0, 'x'}
	if _, err := VST2.Decode(envelopeForTest(VST2Magic, truncated)); err == nil || !strings.Contains(err.Error(), "truncated") {
		t.Errorf("truncated field error = %v", err)
	}
}

func TestCodecRejectsOversizedPayloadAndParams(t *testing.T) {
	data := make([]byte, HeaderSize)
	copy(data, VST2Magic[:])
	binary.LittleEndian.PutUint16(data[8:], Version)
	binary.LittleEndian.PutUint32(data[12:], uint32(MaxPayload)+1)
	if _, err := VST2.Decode(data); err == nil || !strings.Contains(err.Error(), "payload") {
		t.Errorf("oversized payload error = %v", err)
	}

	var params bytes.Buffer
	for index := 0; index <= MaxParams; index++ {
		WriteField(&params, ParamRecord, nil)
	}
	var payload bytes.Buffer
	WriteField(&payload, FieldParams, params.Bytes())
	if _, err := VST2.Decode(envelopeForTest(VST2Magic, payload.Bytes())); err == nil || !strings.Contains(err.Error(), "too many parameters") {
		t.Errorf("too many parameters error = %v", err)
	}
}

func TestCodecReadsLegacyState(t *testing.T) {
	var buf bytes.Buffer
	buf.Write(VST2Magic[:])
	_ = binary.Write(&buf, binary.LittleEndian, VersionLegacy)
	_ = binary.Write(&buf, binary.LittleEndian, FlagInnerChunk)
	for _, value := range []string{"/a.so", "id", "name", "vendor", "product"} {
		_ = binary.Write(&buf, binary.LittleEndian, uint32(len(value)))
		buf.WriteString(value)
	}
	_ = binary.Write(&buf, binary.LittleEndian, uint32(2))
	buf.Write([]byte{1, 2})
	_ = binary.Write(&buf, binary.LittleEndian, uint32(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(9))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0))
	buf.Write([]byte{0, 0, 0, 0})

	got, err := VST2.Decode(buf.Bytes())
	if err != nil {
		t.Fatalf("Decode legacy: %v", err)
	}
	if got.Config.Plugin != "/a.so" || !got.HasInner || !bytes.Equal(got.InnerChunk, []byte{1, 2}) || len(got.Params) != 1 {
		t.Errorf("legacy state = %+v", got)
	}
	if got.HasInner != (len(got.InnerChunk) > 0) {
		t.Error("HasInner does not follow the chunk")
	}
}

func envelopeForTest(magic [8]byte, payload []byte) []byte {
	var buf bytes.Buffer
	buf.Write(magic[:])
	_ = binary.Write(&buf, binary.LittleEndian, Version)
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(payload)))
	_ = binary.Write(&buf, binary.LittleEndian, crc32.ChecksumIEEE(payload))
	buf.Write(payload)
	return buf.Bytes()
}

func FuzzCodecDecode(f *testing.F) {
	for _, codec := range []Codec{VST2, VST3} {
		f.Add(codec.Encode(State{
			Config:     wrapperconfig.Config{Plugin: "/plugin.so", PluginID: "id", Name: "Example"},
			InnerChunk: []byte{1, 2, 3},
			Params:     []Param{{ID: 1, Index: 0, Value: 0.5}},
		}))
	}
	f.Add([]byte("short"))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		for _, codec := range []Codec{VST2, VST3} {
			state, err := codec.Decode(data)
			if err != nil {
				continue
			}
			if len(state.InnerChunk) > MaxChunk || len(state.Params) > MaxParams {
				t.Fatalf("decoded %s state exceeds limits: chunk=%d params=%d",
					codec.Label, len(state.InnerChunk), len(state.Params))
			}
			if state.HasInner != (len(state.InnerChunk) > 0) {
				t.Fatalf("%s HasInner = %v with %d chunk bytes", codec.Label, state.HasInner, len(state.InnerChunk))
			}
		}
	})
}
