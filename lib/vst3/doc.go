// Package vst3 is plugwith's host-side VST3 library.
//
// It owns the C++ bridge to the VST3 SDK interfaces and exposes a small,
// testable Go API for loading modules, enumerating audio module classes,
// creating plugin instances, processing audio and MIDI, reading and writing
// parameters and state, and embedding the plugin editor through X11.
//
// The package is deliberately independent of the rest of plugwith. It does
// not import format/vst3, runtime/pluginhost, host or any other project
// package, and it vendors the pure VST3 interface headers it needs under
// include/ (MIT, see include/LICENSE). format/vst3 is a thin adapter over this
// package that only converts Info, Parameter and the processing vocabulary;
// it no longer carries its own C++ shim. runtime/vst3plugin is the plugin-side
// VST3 ABI implementation and remains separate.
//
// # Threading
//
// VST3 components are not thread-safe. Module, Instance and the editor view
// serialize their C calls with a mutex in this package, but a plugin still
// expects initialization, activation, processing, parameter changes and view
// calls to happen on the threads its documentation permits. A host that runs
// audio processing on a realtime thread should keep the main-thread calls
// (Open, Activate, view creation) on its main thread and pass parameters only
// while no Process call is running.
//
// # Lifetime
//
// A Module that was opened with KeepModuleLoaded=false can be closed while
// instances created from it are still alive. The C++ module cache keeps the
// shared library mapped until the last instance is closed. Instance.Close is
// idempotent and all methods after Close return zero values or ErrClosed.
//
// # Platform
//
// Module loading, preflight and the X11 editor are implemented on Linux, and
// the package requires cgo because the VST3 interfaces are C++ classes. It
// does not build with CGO_ENABLED=0; on other platforms Open and later
// operations return ErrUnsupported, but a cgo-enabled cross build is still
// required to compile the package.
package vst3
