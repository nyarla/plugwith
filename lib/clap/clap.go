package clap

/*
#cgo CFLAGS: -I${SRCDIR}/include
#cgo LDFLAGS: -ldl

#include <stdlib.h>

#include "shim.h"
*/
import "C"

import (
	"fmt"
	"unsafe"
)

// Format is the format name used by callers and JSON output.
const Format = "CLAP"

// EntrySymbol is the dynamic symbol every CLAP shared library exports.
const EntrySymbol = "clap_entry"

// Version is a CLAP API/ABI version.
type Version struct {
	Major    uint32 `json:"major"`
	Minor    uint32 `json:"minor"`
	Revision uint32 `json:"revision"`
}

// String implements fmt.Stringer.
func (v Version) String() string {
	return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Revision)
}

// IsCompatible reports whether the version is compatible with this host.
// Versions 0.x.y were used while the API was unstable; everything from 1.0
// onwards is compatible (see clap_version_is_compatible in clap/version.h).
func (v Version) IsCompatible() bool { return v.Major >= 1 }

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

// cBool converts a C bool to a Go bool.
func cBool(value C.bool) bool { return bool(value) }
