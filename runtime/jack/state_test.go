package jack

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestJACKStateRoundTrip(t *testing.T) {
	t.Parallel()
	parts := []jackStatePart{
		{Name: "component", Data: []byte("component-state")},
		{Name: "controller", Data: []byte("controller-state")},
	}
	data, err := encodeJACKState("VST3", parts)
	if err != nil {
		t.Fatalf("encodeJACKState: %v", err)
	}
	got, err := decodeJACKState(data, "VST3")
	if err != nil {
		t.Fatalf("decodeJACKState: %v", err)
	}
	if len(got) != len(parts) {
		t.Fatalf("decoded %d parts, want %d", len(got), len(parts))
	}
	for i := range parts {
		if got[i].Name != parts[i].Name || !bytes.Equal(got[i].Data, parts[i].Data) {
			t.Errorf("part %d = %+v, want %+v", i, got[i], parts[i])
		}
	}
}

func TestJACKStateRejectsInvalidInput(t *testing.T) {
	t.Parallel()
	valid, err := encodeJACKState("VST3", []jackStatePart{{Name: "component", Data: []byte("x")}})
	if err != nil {
		t.Fatalf("encodeJACKState: %v", err)
	}
	withVersion := func(version uint16) []byte {
		data := append([]byte(nil), valid...)
		binary.LittleEndian.PutUint16(data[len(jackStateMagic):], version)
		return data
	}
	withMagic := func(magic byte) []byte {
		data := append([]byte(nil), valid...)
		data[0] = magic
		return data
	}
	duplicate, err := encodeJACKState("VST3", []jackStatePart{
		{Name: "component", Data: []byte("a")},
		{Name: "component", Data: []byte("b")},
	})
	if err != nil {
		t.Fatalf("encode duplicate: %v", err)
	}
	tests := []struct {
		name   string
		data   []byte
		format string
		want   string
	}{
		{"empty", nil, "VST3", "too short"},
		{"magic", withMagic('X'), "VST3", "magic"},
		{"version", withVersion(99), "VST3", "version"},
		{"format", valid, "CLAP", "format"},
		{"trailing", append(append([]byte(nil), valid...), 0), "VST3", "trailing"},
		{"duplicate", duplicate, "VST3", "duplicate"},
		{"too many parts", appendJACKStatePartCount(valid, maxJACKStateParts+1), "VST3", "too many"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := decodeJACKState(test.data, test.format)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("decodeJACKState error = %v, want %q", err, test.want)
			}
		})
	}
}

func appendJACKStatePartCount(data []byte, count uint32) []byte {
	out := append([]byte(nil), data...)
	// magic + version + format length + "VST3"
	offset := len(jackStateMagic) + 2 + 4 + len("VST3")
	binary.LittleEndian.PutUint32(out[offset:], count)
	return out
}

func TestJACKStateRejectsOversizedParts(t *testing.T) {
	t.Parallel()
	if _, err := encodeJACKState("VST3", []jackStatePart{
		{Name: strings.Repeat("x", maxJACKStateName+1), Data: nil},
	}); err == nil {
		t.Fatal("encodeJACKState accepted an oversized part name")
	}
	if _, err := encodeJACKState(strings.Repeat("x", maxJACKStateFormat+1), nil); err == nil {
		t.Fatal("encodeJACKState accepted an oversized format")
	}
	if _, err := encodeJACKState("VST3", make([]jackStatePart, maxJACKStateParts+1)); err == nil {
		t.Fatal("encodeJACKState accepted too many parts")
	}
}

func TestJACKStateFileRoundTrip(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "state.bin")
	parts := []jackStatePart{{Name: "state", Data: []byte("clap-state")}}
	if err := writeJACKState(path, "CLAP", parts); err != nil {
		t.Fatalf("writeJACKState: %v", err)
	}
	got, err := readJACKState(path, "CLAP")
	if err != nil {
		t.Fatalf("readJACKState: %v", err)
	}
	if len(got) != 1 || got[0].Name != "state" || string(got[0].Data) != "clap-state" {
		t.Errorf("readJACKState = %+v", got)
	}
	if _, err := readJACKState(path, "VST3"); err == nil {
		t.Fatal("readJACKState accepted a state for another format")
	}
	if err := os.WriteFile(path, []byte("not a state"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readJACKState(path, "CLAP"); err == nil {
		t.Fatal("readJACKState accepted malformed data")
	}
}

func TestJACKStateHelpersRejectNilInstances(t *testing.T) {
	t.Parallel()
	if _, err := vst2StateParts(nil); err == nil {
		t.Error("vst2StateParts(nil) returned no error")
	}
	if err := applyVST2State(nil, nil); err == nil {
		t.Error("applyVST2State(nil) returned no error")
	}
	if _, err := vst3StateParts(nil); err == nil {
		t.Error("vst3StateParts(nil) returned no error")
	}
	if err := applyVST3State(nil, nil); err == nil {
		t.Error("applyVST3State(nil) returned no error")
	}
	if _, err := clapStateParts(nil); err == nil {
		t.Error("clapStateParts(nil) returned no error")
	}
	if err := applyCLAPState(nil, nil); err == nil {
		t.Error("applyCLAPState(nil) returned no error")
	}
}

func TestJACKStatePartLookup(t *testing.T) {
	t.Parallel()
	parts := []jackStatePart{{Name: "a", Data: []byte("1")}, {Name: "b", Data: []byte("2")}}
	if data, ok := statePart(parts, "b"); !ok || string(data) != "2" {
		t.Errorf("statePart(b) = %q/%v", data, ok)
	}
	if _, ok := statePart(parts, "missing"); ok {
		t.Error("statePart found a missing part")
	}
}

func TestJACKStateEmptyParts(t *testing.T) {
	t.Parallel()
	data, err := encodeJACKState("VST3", nil)
	if err != nil {
		t.Fatalf("encodeJACKState: %v", err)
	}
	parts, err := decodeJACKState(data, "VST3")
	if err != nil {
		t.Fatalf("decodeJACKState: %v", err)
	}
	if len(parts) != 0 {
		t.Errorf("decoded %d parts, want none", len(parts))
	}
}

func TestJACKStateDeclaredLengthExceedsData(t *testing.T) {
	t.Parallel()
	data, err := encodeJACKState("VST3", []jackStatePart{{Name: "component", Data: []byte("x")}})
	if err != nil {
		t.Fatalf("encodeJACKState: %v", err)
	}
	// magic + version + format length + "VST3" + part count + name length +
	// name
	offset := len(jackStateMagic) + 2 + 4 + len("VST3") + 4 + 4 + len("component")
	binary.LittleEndian.PutUint32(data[offset:], 100)
	if _, err := decodeJACKState(data, "VST3"); err == nil {
		t.Fatal("decodeJACKState accepted a length larger than the remaining data")
	}
}

func FuzzJACKStateDecode(f *testing.F) {
	valid, _ := encodeJACKState("VST3", []jackStatePart{
		{Name: "component", Data: []byte("component")},
		{Name: "controller", Data: []byte("controller")},
	})
	f.Add(valid)
	f.Add([]byte("PWJACKS"))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		parts, err := decodeJACKState(data, "VST3")
		if err != nil {
			return
		}
		if len(parts) > maxJACKStateParts {
			t.Fatalf("decoded %d parts, limit %d", len(parts), maxJACKStateParts)
		}
		total := 0
		seen := make(map[string]bool, len(parts))
		for _, part := range parts {
			if part.Name == "" || len(part.Name) > maxJACKStateName || seen[part.Name] {
				t.Fatalf("invalid decoded part name %q", part.Name)
			}
			seen[part.Name] = true
			total += len(part.Data)
		}
		if total > maxJACKState {
			t.Fatalf("decoded state exceeds size limit: %d", total)
		}
	})
}
