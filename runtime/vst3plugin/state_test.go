package vst3plugin

import (
	"bytes"
	"testing"
)

func TestWrapperStateRoundTrip(t *testing.T) {
	want := wrapperState{
		Config: config{
			Plugin:   "/usr/lib/vst3/example.vst3",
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

func TestWrapperStateRejectsGarbage(t *testing.T) {
	for _, data := range [][]byte{
		nil,
		[]byte("short"),
		append(append([]byte{}, stateMagic[:]...), 2, 0),
	} {
		if _, err := decodeWrapperState(data); err == nil {
			t.Errorf("decodeWrapperState(%v) returned no error", data)
		}
	}
}
