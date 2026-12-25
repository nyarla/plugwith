package vst2

import (
	"strings"
	"testing"
	"unsafe"

	"github.com/nyarla/plugwith/internal/ascii"
)

func TestCopyASCII(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		size int
		in   string
		want string
	}{
		{8, "Gain", "Gain\x00\x00\x00\x00"},
		{8, "123456789", "1234567\x00"},
		{8, "a\xffb", "ab\x00\x00\x00\x00\x00\x00"},
		{1, "abc", "\x00"},
		{0, "abc", ""},
	} {
		buf := make([]byte, tc.size)
		ascii.Copy(buf, tc.in)
		if got := string(buf); got != tc.want {
			t.Errorf("copyASCII(size=%d, %q) = %q, want %q", tc.size, tc.in, got, tc.want)
		}
	}
}

func TestASCIIString(t *testing.T) {
	t.Parallel()
	var a8 ascii8
	copy(a8[:], "Mode\x00xxx")
	if got := a8.String(); got != "Mode" {
		t.Errorf("ascii8 = %q", got)
	}
	var a24 ascii24
	copy(a24[:], "Init\x00garbage")
	if got := a24.String(); got != "Init" {
		t.Errorf("ascii24 = %q", got)
	}
	var a32 ascii32
	copy(a32[:], "Plugin\x00garbage")
	if got := a32.String(); got != "Plugin" {
		t.Errorf("ascii32 = %q", got)
	}
	var a64 ascii64
	copy(a64[:], "Vendor\x00garbage")
	if got := a64.String(); got != "Vendor" {
		t.Errorf("ascii64 = %q", got)
	}
}

func TestCString(t *testing.T) {
	t.Parallel()
	buf := append([]byte("sendVstMidiEvent"), 0, 'x')
	if got := cString(&buf[0]); got != "sendVstMidiEvent" {
		t.Errorf("cString = %q", got)
	}
	if got := cString(nil); got != "" {
		t.Errorf("cString(nil) = %q", got)
	}
	long := bytesOf('a', 2048)
	if got := cString(&long[0]); len(got) != 1024 || strings.Trim(got, "a") != "" {
		t.Errorf("cString without terminator = %d bytes", len(got))
	}
}

func bytesOf(b byte, n int) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = b
	}
	return out
}

func TestASCIIBuffersAreFixedSize(t *testing.T) {
	t.Parallel()
	if got := unsafe.Sizeof(ascii8{}); got != 8 {
		t.Errorf("ascii8 size = %d", got)
	}
	if got := unsafe.Sizeof(ascii24{}); got != 24 {
		t.Errorf("ascii24 size = %d", got)
	}
	if got := unsafe.Sizeof(ascii32{}); got != 32 {
		t.Errorf("ascii32 size = %d", got)
	}
	if got := unsafe.Sizeof(ascii64{}); got != 64 {
		t.Errorf("ascii64 size = %d", got)
	}
}
