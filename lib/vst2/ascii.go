package vst2

import (
	"strings"
	"unsafe"
)

type (
	// ascii8 is the 8 byte ASCII buffer used by the VST2 API.
	ascii8 [8]byte
	// ascii24 is the 24 byte ASCII buffer used by the VST2 API.
	ascii24 [24]byte
	// ascii32 is the 32 byte ASCII buffer used by the VST2 API.
	ascii32 [32]byte
	// ascii64 is the 64 byte ASCII buffer used by the VST2 API.
	ascii64 [64]byte
)

func (s ascii8) String() string  { return trimNull(string(s[:])) }
func (s ascii24) String() string { return trimNull(string(s[:])) }
func (s ascii32) String() string { return trimNull(string(s[:])) }
func (s ascii64) String() string { return trimNull(string(s[:])) }

func trimNull(s string) string {
	if i := strings.IndexByte(s, 0); i >= 0 {
		s = s[:i]
	}
	return strings.TrimRight(s, " ")
}

// copyASCII copies at most len(dst)-1 ASCII bytes and always terminates the
// destination with NUL. Bytes above 127 are ignored, matching the behaviour
// of pipelined.dev/audio/vst2.
func copyASCII(dst []byte, src string) {
	if len(dst) == 0 {
		return
	}
	var read int
	for i := 0; i < len(src) && read < len(dst)-1; i++ {
		if src[i] > 127 {
			continue
		}
		dst[read] = src[i]
		read++
	}
	dst[read] = 0
}

func cString(ptr *byte) string {
	if ptr == nil {
		return ""
	}
	const max = 1024
	p := unsafe.Pointer(ptr)
	for n := 0; n < max; n++ {
		if *(*byte)(unsafe.Add(p, n)) == 0 {
			return string(unsafe.Slice(ptr, n))
		}
	}
	return string(unsafe.Slice(ptr, max))
}
