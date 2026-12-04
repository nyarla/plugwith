package vst3

/*
#cgo CXXFLAGS: -std=c++17 -I${SRCDIR}/include
#cgo LDFLAGS: -lstdc++ -ldl

#include <stdlib.h>

#include "shim.h"
*/
import "C"

import (
	"unsafe"
)

// Format is the format name used by callers and JSON output.
const Format = "VST3"

// SampleFormat selects the sample type passed to ProcessFloat or
// ProcessDouble during activation.
type SampleFormat int

const (
	// SampleFloat32 is the VST3 kSample32 mode (float32).
	SampleFloat32 SampleFormat = 0
	// SampleFloat64 is the VST3 kSample64 mode (float64).
	SampleFloat64 SampleFormat = 1
)

// MediaType identifies an audio or event bus.
type MediaType int

const (
	MediaAudio MediaType = 0
	MediaEvent MediaType = 1
)

// String returns a stable name for the media type.
func (m MediaType) String() string {
	switch m {
	case MediaAudio:
		return "audio"
	case MediaEvent:
		return "event"
	default:
		return "unknown"
	}
}

// BusDirection identifies an input or output bus.
type BusDirection int

const (
	BusInput  BusDirection = 0
	BusOutput BusDirection = 1
)

// String returns a stable name for the bus direction.
func (d BusDirection) String() string {
	switch d {
	case BusInput:
		return "input"
	case BusOutput:
		return "output"
	default:
		return "unknown"
	}
}

// Bus describes one audio or event bus of an instance.
type Bus struct {
	MediaType MediaType
	Direction BusDirection
	// Index is the index within the media type and direction, matching the
	// index passed to IComponent::getBusInfo by the plugin.
	Index    int
	Channels int
	Name     string
}

// String returns a compact human-readable description.
func (b Bus) String() string {
	name := b.Name
	if name == "" {
		name = "-"
	}
	return b.MediaType.String() + " " + b.Direction.String() + " " + name
}

// cString returns a C string that must be freed with C.free.
func cString(value string) *C.char {
	return C.CString(value)
}

// freeC releases memory returned by the C bridge. It tolerates nil.
func freeC(ptr unsafe.Pointer) {
	if ptr != nil {
		C.free(ptr)
	}
}

// takeCString copies a malloc'd C string and frees it.
func takeCString(ptr *C.char) string {
	if ptr == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(ptr))
	return C.GoString(ptr)
}

// takeCStringError converts a malloc'd error string into an error. The caller
// supplies the fallback message used when the shim did not set one.
func takeCStringError(ptr *C.char, fallback string) error {
	message := takeCString(ptr)
	if message == "" {
		message = fallback
	}
	return &Error{Message: message}
}
