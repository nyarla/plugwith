// Package clap implements the host side of the CLAP (CLever Audio Plugin)
// interface on top of the project-local github.com/nyarla/plugwith/lib/clap
// library.
//
// The package loads .clap shared libraries, enumerates and inspects the
// plugins they provide, and runs one plugin instance for audio processing.
// The clap.gui extension is exposed through the GUI methods of Instance, but
// the host does not create a window: gui/x11 does that. The host also provides
// clap.timer-support, which JUCE and DPF use to drive their GUI event loops,
// and clap.thread-check.
//
// The package is a compatibility adapter. lib/clap owns the C bridge, the
// vendored CLAP headers, module loading, instance lifetime, event conversion,
// parameters and the GUI calls. This package keeps the public API and JSON
// field names that runtime/jack, runtime/pluginhost, runtime/standalone,
// gui/x11 and the CLI already use, and converts between that vocabulary and
// lib/clap. It contains no cgo code and no C sources of its own.
package clap

import (
	core "github.com/nyarla/plugwith/lib/clap"
)

// Format is the name used for CLAP plugins in reports.
const Format = core.Format
