package vst2

import (
	"errors"
	"fmt"
)

// ErrUnsupported is returned on platforms where loading is not implemented.
var ErrUnsupported = errors.New("vst2: operation is not supported on this platform")

// ErrPluginsOpen is returned by VST.Close while plugin instances created by the
// VST are still open. The library stays loaded so that the instances remain
// usable; close them and call Close again.
var ErrPluginsOpen = errors.New("vst2: plugin instances are still open")

// LoadError describes a failure while opening a VST2 shared library. The
// message comes from dlerror(3) or from the loader itself. LoadError is a
// value, so callers can inspect it with errors.As.
type LoadError struct {
	// Path is the absolute path that was passed to the loader.
	Path string
	// Op is "stat", "dlopen", "dlsym" or "dlclose".
	Op string
	// Message is the loader error text. It may be empty.
	Message string
}

func (e *LoadError) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Message == "" {
		return fmt.Sprintf("vst2: %s %s failed", e.Op, e.Path)
	}
	return fmt.Sprintf("vst2: %s %s: %s", e.Op, e.Path, e.Message)
}
