package clap

import "errors"

var (
	// ErrUnsupported is returned when a CLAP operation is not available on
	// the current platform or is not implemented by the plugin.
	ErrUnsupported = errors.New("clap: unsupported operation")
	// ErrNotCLAP is returned when a path does not look like a CLAP library.
	ErrNotCLAP = errors.New("clap: not a CLAP library")
	// ErrClosed is returned when a method is called on a closed Module or
	// Instance.
	ErrClosed = errors.New("clap: closed")
	// ErrMultiplePlugins is returned when Open is called without a plugin ID
	// for a library that exposes more than one plugin.
	ErrMultiplePlugins = errors.New("clap: library exposes multiple plugins")
	// ErrPluginNotFound is returned when the requested plugin ID does not
	// exist in the library.
	ErrPluginNotFound = errors.New("clap: plugin not found")
	// ErrAlreadyActive is returned when Activate is called twice.
	ErrAlreadyActive = errors.New("clap: instance is already activated")
	// ErrNotActivated is returned when processing is attempted before
	// Activate.
	ErrNotActivated = errors.New("clap: instance is not activated")
	// ErrUnsupportedSampleFormat is returned when the plugin's audio ports do
	// not allow the requested 32-bit or 64-bit sample format.
	ErrUnsupportedSampleFormat = errors.New("clap: unsupported sample format")
	// ErrProcessFailed is returned when clap_plugin.process reports
	// CLAP_PROCESS_ERROR.
	ErrProcessFailed = errors.New("clap: processing failed")
)

// Error is a CLAP operation error. Path and Op are empty when the error was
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
	prefix := "clap"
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

// IsUnsupported reports whether err is ErrUnsupported or wraps it.
func IsUnsupported(err error) bool { return errors.Is(err, ErrUnsupported) }
