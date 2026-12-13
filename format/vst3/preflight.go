package vst3

import core "github.com/nyarla/plugwith/lib/vst3"

// ModulePath returns the absolute path of the shared library that backs the
// VST3 bundle at path. A VST3 plugin is a directory (Foo.vst3) containing
// Contents/<machine>-linux/Foo.so; passing the shared library directly is
// accepted as well.
//
// The result is delegated to lib/vst3 so the loader sees one canonical path
// for a module regardless of how the caller spelled it.
func ModulePath(path string) (string, error) {
	return core.ModulePath(path)
}

// LooksLikeVST3 reports whether path appears to be a VST3 plugin. It is a
// boolean helper for callers that do not need the reason. format.Detect is the
// canonical detector used by the CLI, JACK and the wrappers.
func LooksLikeVST3(path string) bool {
	return core.LooksLikeVST3(path)
}

// Preflight checks that path is something lib/vst3 can load. The check runs
// before dlopen so that an obvious mismatch is reported clearly and the
// loader is never asked to resolve a file that is not a VST3 plugin.
func Preflight(path string) error {
	return core.Preflight(path)
}
