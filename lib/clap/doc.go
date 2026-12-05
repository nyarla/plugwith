// Package clap is plugwith's host-side CLAP (CLever Audio Plugin) library.
//
// It owns the C bridge to the CLAP C ABI and exposes a small, testable Go API
// for loading .clap shared libraries, enumerating their plugins, creating
// instances, processing audio and MIDI/CLAP events, reading and writing
// parameters and state, and embedding a plugin editor through X11.
//
// The package is deliberately independent of the rest of plugwith. It does not
// import format/clap, runtime/pluginhost, host or any other project package,
// and it vendors the CLAP headers it needs under include/ (MIT, see
// include/clap/LICENSE). format/clap is a compatibility adapter over this
// package: it owns no cgo code or CLAP C sources of its own.
//
// The host extensions implemented here are clap.audio-ports, clap.note-ports,
// clap.params, clap.state, clap.gui, clap.latency, clap.tail,
// clap.timer-support, clap.thread-check and clap.log. Optional extensions such
// as clap.audio-ports-config, clap.audio-ports-activation, clap.render,
// clap.surround, clap.ambisonic and clap.remote-controls are not exposed.
//
// # Threading
//
// CLAP divides callbacks into main-thread and audio-thread calls. The
// specification requires a plugin instance to see the same OS thread for its
// main-thread calls throughout its lifetime, and only one audio thread at a
// time. This package serializes its C calls with a mutex, but it cannot make a
// Go goroutine stay on one OS thread. A host should call runtime.LockOSThread
// before Open when it can, and keep Open, Activate, Deactivate, GUI calls and
// Close on that thread. Process, StartProcessing, StopProcessing and Reset
// belong on the audio thread; EnterAudioThread marks the calling OS thread so
// clap.thread-check reports the truth.
//
// # Lifetime
//
// Module is a loaded .clap library and a snapshot of its descriptors. An
// Instance opened through a Module shares the module's initialized clap_entry
// and takes its own reference to it, so closing a Module never invalidates an
// Instance; the entry is deinitialized only after the module and every
// instance have been closed. Instance and Module Close are idempotent, and
// methods after Close return ErrClosed or zero values.
//
// # Platform
//
// Loading, preflight and the X11 editor are implemented on Linux, and the
// package requires cgo because CLAP is accessed through C function pointer
// tables. It does not build with CGO_ENABLED=0; on other platforms Open
// returns ErrUnsupported, but a cgo-enabled cross build is still required to
// compile the package.
//
// # Tests
//
// The integration tests compile native CLAP fixtures with the system C
// compiler. They are skipped by -short and on non-Linux systems, so a normal
// test run (not -short) is required to exercise loading, processing, params,
// state, GUI and timer integration.
package clap
