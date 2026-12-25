package pluginhost

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
)

func TestVST2StateEnvelopeRoundTrip(t *testing.T) {
	t.Parallel()
	want := hostedVST2State{
		Bank:    []byte{1, 2, 3},
		Program: []byte{4, 5},
	}
	data, err := encodeVST2State(want)
	if err != nil {
		t.Fatalf("encodeVST2State: %v", err)
	}
	got, err := decodeVST2State(data)
	if err != nil {
		t.Fatalf("decodeVST2State: %v", err)
	}
	if !bytes.Equal(got.Bank, want.Bank) || !bytes.Equal(got.Program, want.Program) {
		t.Errorf("decoded = %v/%v, want %v/%v", got.Bank, got.Program, want.Bank, want.Program)
	}

	empty, err := encodeVST2State(hostedVST2State{})
	if err != nil {
		t.Fatalf("encode empty: %v", err)
	}
	got, err = decodeVST2State(empty)
	if err != nil {
		t.Fatalf("decode empty: %v", err)
	}
	if got.Bank == nil || got.Program == nil {
		t.Errorf("empty state halves = %#v/%#v, want non-nil empty slices", got.Bank, got.Program)
	}
}

func TestVST3StateEnvelopeRoundTrip(t *testing.T) {
	t.Parallel()
	want := hostedVST3State{
		Component:  []byte("component"),
		Controller: []byte("controller"),
	}
	data, err := encodeVST3State(want)
	if err != nil {
		t.Fatalf("encodeVST3State: %v", err)
	}
	got, err := decodeVST3State(data)
	if err != nil {
		t.Fatalf("decodeVST3State: %v", err)
	}
	if !bytes.Equal(got.Component, want.Component) || !bytes.Equal(got.Controller, want.Controller) {
		t.Errorf("decoded = %q/%q, want %q/%q", got.Component, got.Controller, want.Component, want.Controller)
	}

	// An empty controller half is meaningful and must survive the round trip.
	componentOnly, err := encodeVST3State(hostedVST3State{Component: []byte("component")})
	if err != nil {
		t.Fatalf("encode component-only: %v", err)
	}
	got, err = decodeVST3State(componentOnly)
	if err != nil {
		t.Fatalf("decode component-only: %v", err)
	}
	if string(got.Component) != "component" || len(got.Controller) != 0 {
		t.Errorf("component-only state = %q/%q", got.Component, got.Controller)
	}
}

func TestHostedStateDecodersRejectBadInput(t *testing.T) {
	t.Parallel()
	validVST2, err := encodeVST2State(hostedVST2State{Bank: []byte("b")})
	if err != nil {
		t.Fatal(err)
	}
	validVST3, err := encodeVST3State(hostedVST3State{Component: []byte("c")})
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name   string
		data   []byte
		decode func([]byte) error
		want   string
	}{
		{"vst2 nil", nil, func(data []byte) error { _, err := decodeVST2State(data); return err }, "too short"},
		{"vst2 short", []byte("PW"), func(data []byte) error { _, err := decodeVST2State(data); return err }, "too short"},
		{"vst2 magic", append([]byte("XXXXXXXX"), make([]byte, 12)...), func(data []byte) error { _, err := decodeVST2State(data); return err }, "magic"},
		{"vst2 trailing", append(append([]byte(nil), validVST2...), 0), func(data []byte) error { _, err := decodeVST2State(data); return err }, "trailing"},
		{"vst3 nil", nil, func(data []byte) error { _, err := decodeVST3State(data); return err }, "too short"},
		{"vst3 magic", append([]byte("XXXXXXXX"), make([]byte, 12)...), func(data []byte) error { _, err := decodeVST3State(data); return err }, "magic"},
		{"vst3 trailing", append(append([]byte(nil), validVST3...), 0), func(data []byte) error { _, err := decodeVST3State(data); return err }, "trailing"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := test.decode(test.data)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want %q", err, test.want)
			}
		})
	}

	t.Run("unsupported version", func(t *testing.T) {
		data := append([]byte(nil), validVST2...)
		binary.LittleEndian.PutUint16(data[len(vst2StateMagic):], hostedStateVersion+1)
		if _, err := decodeVST2State(data); err == nil || !strings.Contains(err.Error(), "unsupported") {
			t.Fatalf("error = %v, want unsupported version", err)
		}
	})
	t.Run("declared half exceeds the remaining data", func(t *testing.T) {
		data := append([]byte(nil), validVST3...)
		// Both halves start after magic (8), version (2) and the first
		// length (4). Make the first half claim more bytes than exist.
		binary.LittleEndian.PutUint32(data[len(vst3StateMagic)+2:], 1<<20)
		if _, err := decodeVST3State(data); err == nil || !strings.Contains(err.Error(), "exceeds") {
			t.Fatalf("error = %v, want a length error", err)
		}
	})
	t.Run("declared half exceeds the size limit", func(t *testing.T) {
		data := append([]byte(nil), validVST2...)
		binary.LittleEndian.PutUint32(data[len(vst2StateMagic)+2:], maxHostedStateSize+1)
		if _, err := decodeVST2State(data); err == nil || !strings.Contains(err.Error(), "too large") {
			t.Fatalf("error = %v, want a size error", err)
		}
	})
	t.Run("encode rejects oversized halves", func(t *testing.T) {
		if _, err := encodeVST3State(hostedVST3State{Component: make([]byte, maxHostedStateSize+1)}); err == nil {
			t.Fatal("encodeVST3State accepted an oversized component")
		}
		if _, err := encodeVST2State(hostedVST2State{Program: make([]byte, maxHostedStateSize+1)}); err == nil {
			t.Fatal("encodeVST2State accepted an oversized program")
		}
	})
}

func FuzzHostedStateDecoders(f *testing.F) {
	vst2, _ := encodeVST2State(hostedVST2State{Bank: []byte("bank"), Program: []byte("program")})
	vst3, _ := encodeVST3State(hostedVST3State{Component: []byte("component"), Controller: []byte("controller")})
	f.Add(vst2)
	f.Add(vst3)
	f.Add([]byte("PW"))
	f.Add([]byte("not a state"))
	f.Fuzz(func(t *testing.T, data []byte) {
		// Neither decoder may panic on untrusted host state. A successful
		// decode must also be bounded by the documented size limit.
		if state, err := decodeVST2State(data); err == nil {
			if len(state.Bank) > maxHostedStateSize || len(state.Program) > maxHostedStateSize {
				t.Fatalf("decoded VST2 state exceeds the limit: %d/%d", len(state.Bank), len(state.Program))
			}
		}
		if state, err := decodeVST3State(data); err == nil {
			if len(state.Component) > maxHostedStateSize || len(state.Controller) > maxHostedStateSize {
				t.Fatalf("decoded VST3 state exceeds the limit: %d/%d", len(state.Component), len(state.Controller))
			}
		}
	})
}
