package vst3

import "errors"

var (
	// ErrUnsupported is returned when a VST3 operation is not available on
	// the current platform.
	ErrUnsupported = errors.New("vst3: unsupported platform")
	// ErrNotVST3 is returned when a path does not look like a VST3 module.
	ErrNotVST3 = errors.New("vst3: not a VST3 module")
	// ErrClosed is returned when a method is called on a closed Module or
	// Instance.
	ErrClosed = errors.New("vst3: closed")
	// ErrMultipleClasses is returned when Open is called without a class ID
	// for a module that exposes more than one audio module class.
	ErrMultipleClasses = errors.New("vst3: module exposes multiple audio module classes")
	// ErrClassNotFound is returned when a requested audio module class does
	// not exist in the module.
	ErrClassNotFound = errors.New("vst3: audio module class not found")
	// ErrNotActivated is returned when processing is attempted before
	// Activate.
	ErrNotActivated = errors.New("vst3: instance is not activated")
)

// Error is a VST3 operation error. Path and Op are empty when the error was
// produced by the plugin or the shim rather than a specific file operation.
// Message contains the human-readable detail. Unwrap returns the sentinel
// error when one applies.
type Error struct {
	Path    string
	Op      string
	Message string
	Kind    error
}

// Error implements error.
func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	prefix := "vst3"
	if e.Path != "" {
		prefix += ": " + e.Path
	}
	if e.Op != "" {
		prefix += " " + e.Op
	}
	if e.Message == "" {
		return prefix
	}
	return prefix + ": " + e.Message
}

// Unwrap returns the sentinel error that classifies this error.
func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Kind
}

// withPath returns a copy of err with Path and, when empty, Op filled in. The
// original *Error is copied so wrapped sentinel values stay independent.
func withPath(err error, path, op string) error {
	if err == nil {
		return nil
	}
	var target *Error
	if errors.As(err, &target) {
		copy := *target
		if copy.Path == "" {
			copy.Path = path
		}
		if copy.Op == "" {
			copy.Op = op
		}
		return &copy
	}
	return &Error{Path: path, Op: op, Message: err.Error(), Kind: err}
}
