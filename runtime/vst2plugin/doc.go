// Package vst2plugin implements the plugin side of the VST2 ABI on top of the
// plugwith format packages. The shared library built from cmd/plugwith-vst2
// can be loaded by any VST2 host and hosts one VST2, VST3 or CLAP plugin
// inside it.
//
// The inner plugin is loaded and driven by runtime/pluginhost, which is shared
// with the VST3 wrapper.
package vst2plugin
