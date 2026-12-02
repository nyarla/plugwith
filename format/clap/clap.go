// Package clap implements the host side of the CLAP (CLever Audio Plugin)
// interface.
//
// The package loads .clap shared libraries, enumerates and inspects the
// plugins they provide, and runs one plugin instance for audio processing.
// Parameters, state, latency and GUI support are intentionally out of scope
// for now.
//
// The CLAP headers are vendored under include/clap at the repository root
// (MIT, see include/clap/LICENSE) and reached through a small set of C shims
// in shim.h and shim.c. CLAP has no linkable library, so the only runtime
// dependency is libdl.
package clap

/*
#cgo CFLAGS: -I${SRCDIR}/../../include
#cgo LDFLAGS: -ldl

#include "shim.h"
*/
import "C"
