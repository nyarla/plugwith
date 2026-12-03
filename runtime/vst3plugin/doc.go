// Package vst3plugin implements the plugin side of the VST3 ABI on top of the
// plugwith format packages. The shared library built from cmd/plugwith-vst3
// can be loaded by any VST3 host and hosts one VST2, VST3 or CLAP plugin
// inside it.
//
// The VST3 interfaces are C++ classes, so shim.cpp owns the exported factory,
// component, audio processor, edit controller and editor view. It calls into
// this package through the numeric bridge ids in bridge.go. The inner plugin
// itself is loaded and driven by runtime/pluginhost, which is shared with the
// VST2 wrapper.
package vst3plugin
