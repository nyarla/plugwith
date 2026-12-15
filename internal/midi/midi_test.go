package midi

import "testing"

func TestMessageLength(t *testing.T) {
	cases := []struct {
		status byte
		want   int
	}{
		{0x80, 3}, {0x90, 3}, {0xA0, 3}, {0xB0, 3}, {0xE0, 3},
		{0xC0, 2}, {0xCF, 2}, {0xD0, 2}, {0xDF, 2},
		{0xF0, 0}, {0xF1, 2}, {0xF2, 3}, {0xF3, 2},
		{0xF4, 0}, {0xF5, 0}, {0xF6, 1}, {0xF7, 1},
		{0xF8, 1}, {0xFA, 1}, {0xFB, 1}, {0xFC, 1},
		{0xFE, 1}, {0xFF, 1}, {0x00, 0}, {0x7F, 0},
	}
	for _, tc := range cases {
		if got := MessageLength(tc.status); got != tc.want {
			t.Errorf("MessageLength(%#02x) = %d, want %d", tc.status, got, tc.want)
		}
	}
}

func TestClampData(t *testing.T) {
	if got := ClampData([]byte{0x90, 60}); len(got) != 2 || got[0] != 0x90 {
		t.Errorf("ClampData short = %v", got)
	}
	if got := ClampData([]byte{0x90, 60, 100, 1}); len(got) != 3 {
		t.Errorf("ClampData long = %v", got)
	}
	if got := ClampData([]byte{0xC0, 1, 2}); len(got) != 2 {
		t.Errorf("ClampData program change = %v", got)
	}
	for _, data := range [][]byte{nil, {}, {0xF0, 1}, {0x00, 1}} {
		if got := ClampData(data); got != nil {
			t.Errorf("ClampData(%v) = %v, want nil", data, got)
		}
	}
}

func TestIsSysEx(t *testing.T) {
	if !IsSysEx([]byte{0xF0, 1, 2, 0xF7}) {
		t.Error("IsSysEx rejected a SysEx message")
	}
	for _, data := range [][]byte{nil, {}, {0x90, 60, 1}} {
		if IsSysEx(data) {
			t.Errorf("IsSysEx(%v) = true", data)
		}
	}
}

func FuzzMIDIMessage(f *testing.F) {
	f.Add(uint8(0x90), []byte{0x90, 60, 100})
	f.Add(uint8(0xC0), []byte{0xC0, 7, 99})
	f.Add(uint8(0xF0), []byte{0xF0, 1, 2, 0xF7})
	f.Add(uint8(0xF2), []byte{0xF2, 1})
	f.Add(uint8(0x00), []byte{})
	f.Fuzz(func(t *testing.T, status uint8, data []byte) {
		if length := MessageLength(status); length < 0 || length > 3 {
			t.Fatalf("MessageLength(%#x) = %d, want 0..3", status, length)
		}
		clamped := ClampData(data)
		if len(data) == 0 {
			if clamped != nil {
				t.Fatalf("ClampData(empty) = %v, want nil", clamped)
			}
			return
		}
		length := MessageLength(data[0])
		if length == 0 {
			if clamped != nil {
				t.Fatalf("ClampData(%v) = %v, want nil", data, clamped)
			}
			return
		}
		want := min(length, len(data))
		if len(clamped) != want {
			t.Fatalf("ClampData(%v) length = %d, want %d", data, len(clamped), want)
		}
		if clamped[0] != data[0] {
			t.Fatalf("ClampData changed the status byte: %v", clamped)
		}
	})
}
