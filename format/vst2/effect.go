package vst2

import (
	"encoding/binary"
	"unsafe"

	"pipelined.dev/audio/vst2"
)

// effectHeader mirrors the leading part of the VST2 AEffect structure (see
// include/vst.h in the SDK). The audio/vst2 package does not expose the
// AEffect fields of a loaded plugin, so the host has to read them itself.
// Only the fields needed for inspection are declared; the struct is a
// prefix of the real one, so the field offsets match.
type effectHeader struct {
	Magic        int32
	Dispatcher   uintptr
	Process      uintptr
	SetParameter uintptr
	GetParameter uintptr
	NumPrograms  int32
	NumParams    int32
	NumInputs    int32
	NumOutputs   int32
	Flags        int32
	Reserved1    int64
	Reserved2    int64
	InitialDelay int32
	RealQuality  int32
	OffQuality   int32
	IORatio      float32
	Object       uintptr
	User         uintptr
	UniqueID     int32
	Version      int32
}

// readEffectHeader returns the AEffect header of an instantiated plugin. The
// second result is false when the layout can not be trusted, in which case the
// header must be ignored.
func readEffectHeader(p *vst2.Plugin) (*effectHeader, bool) {
	// Pointer and int64 alignment of the mirror struct only matches the C
	// AEffect on 64 bit platforms.
	if unsafe.Sizeof(uintptr(0)) != unsafe.Sizeof(int64(0)) {
		return nil, false
	}
	if p == nil {
		return nil, false
	}
	// vst2.Plugin has a single field: the *C.CPlugin returned by the
	// plugin entry point.
	cp := *(*unsafe.Pointer)(unsafe.Pointer(p))
	if cp == nil {
		return nil, false
	}
	h := (*effectHeader)(cp)
	if h.Magic != vst2.EffectMagic {
		return nil, false
	}
	return h, true
}

// uniqueIDString formats a VST2 unique ID the way most hosts display it:
// four characters followed by the raw hexadecimal value.
func uniqueIDString(id int32) string {
	var raw [4]byte
	binary.BigEndian.PutUint32(raw[:], uint32(id))
	for i, c := range raw {
		if c < 32 || c > 126 {
			raw[i] = '?'
		}
	}
	return string(raw[:])
}
