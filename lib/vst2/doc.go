// Package vst2 is plugwith's host-side VST2 bridge.
//
// The package deliberately keeps pipelined.dev/audio/vst2 as its vocabulary:
// buffers, events, host callbacks, time information, parameter properties,
// speaker arrangements and the opcode constants are type aliases or
// forwarding functions for the upstream names. Code that already uses those
// types can mix both packages without conversions.
//
// The loader and the plugin bridge are implemented here because the upstream
// host API cannot be used unchanged for a long-running process:
//
//   - The upstream Linux loader frees the pointer returned by dlerror(3).
//     When dlopen or dlsym fails this can corrupt the heap and abort the host.
//     Open in this package copies the error string without freeing it, rejects
//     directories, and closes a successfully loaded handle when the entry
//     point cannot be found.
//   - Upstream Plugin.Close removes the host callback with the wrong map key,
//     leaking one entry per load. This package uses the same *CPlugin key for
//     registration and removal.
//   - Upstream does not expose the AEffect header. Effect and EffectHeader
//     validate the Go mirror against the C layout at startup and expose input
//     and output counts, unique ID, version and the raw fields.
//   - Calls check for a closed plugin and NULL function pointers. Panics in a
//     Go host callback are recovered at the cgo boundary and reported as 0.
//   - Plugins and modules have idempotent Close methods, and calls after Close
//     are ignored instead of dereferencing a freed AEffect. VST.Close refuses
//     to unload the library while plugin instances are open (ErrPluginsOpen),
//     and ProcessFloat/ProcessDouble clamp the block size to the smaller of
//     the input and output buffers.
//
// The C shim keeps pipelined.dev/audio/vst2's naming style (CPlugin,
// HostCallback, loadPluginHostBridge, dispatchHostBridge, ...). The exported
// bridge symbols carry a plugwith prefix because the upstream package is
// imported into the same process and its C object files define the unprefixed
// names.
//
// Loading is currently implemented on Linux. Other platforms compile but Open
// returns ErrUnsupported. The package does not include the VST2 SDK; the
// vendored include/vst.h is the one shipped with pipelined.dev/audio/vst2 and
// retains its MIT license (see LICENSE.pipelined).
//
// A Plugin serializes calls with a mutex. The host callback runs synchronously
// inside the plugin call, so it must not call back into the same Plugin. Audio
// and editor code should still follow the plugin's own threading rules.
package vst2
