//go:build !linux

package vst2

import "unsafe"

// Open is not implemented outside Linux yet. Keeping the same signature lets
// the package and its tests compile on other platforms.
func Open(path string) (*VST, error) {
	return nil, &LoadError{Path: path, Op: "dlopen", Message: ErrUnsupported.Error()}
}

func closePluginLibrary(handle unsafe.Pointer) error { return nil }
