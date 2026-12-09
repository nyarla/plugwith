// Package panicguard converts a panic raised by code called through a cgo
// export into an ordinary error result. A Go panic must never unwind into C:
// when it reaches the cgo boundary the Go runtime terminates the host
// process.
//
// The package is deliberately small. Callers place one Value or Void call at
// the top of every //export function and keep the rest of the callback free of
// recovery logic.
package panicguard

import (
	"fmt"
	"runtime/debug"
)

// Report records one recovered panic. Implementations should write to a log
// and must not assume that any lock held by the panicking code is usable.
type Report func(message string)

// Value runs fn and returns its result. If fn panics, Value reports the panic
// with a stack trace and returns the zero value of T.
//
// The zero value is the error result for a cgo export: 0 for numeric and
// boolean results, nil for pointers and strings, and false for bool.
func Value[T any](name string, report Report, fn func() T) (result T) {
	// completed distinguishes a normal return from a recovered panic without
	// relying on the value returned by recover. GODEBUG=panicnil=1 makes
	// recover return nil for panic(nil), but the cgo boundary still must not
	// see that panic and the event must still be reported.
	completed := false
	defer func() {
		if completed {
			return
		}
		recovered := recover()
		notify(report, name, recovered)
		var zero T
		result = zero
	}()
	result = fn()
	completed = true
	return result
}

// Void runs fn and discards a panic after reporting it. It is used by cgo
// exports that have no return value.
func Void(name string, report Report, fn func()) {
	completed := false
	defer func() {
		if completed {
			return
		}
		recovered := recover()
		notify(report, name, recovered)
	}()
	fn()
	completed = true
}

// notify formats and delivers the panic report. Reporting is best effort: a
// broken logger must not turn a recovered panic back into one that escapes the
// cgo boundary.
func notify(report Report, name string, recovered any) {
	if report == nil {
		return
	}
	message := fmt.Sprintf("panic in %s: %v\n%s", name, recovered, debug.Stack())
	defer func() {
		_ = recover()
	}()
	report(message)
}
