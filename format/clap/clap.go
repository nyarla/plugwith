// Package clap implements the host side of the CLAP (CLever Audio Plugin)
// interface.
//
// The package currently inspects plugins: it loads a .clap shared library,
// initializes its entry point and enumerates the plugins the library
// provides. Audio processing, parameters and GUI support are intentionally
// out of scope for now.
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
