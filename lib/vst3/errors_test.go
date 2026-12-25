package vst3

import (
	"errors"
	"strings"
	"testing"
)

func TestErrorFormatting(t *testing.T) {
	t.Parallel()
	cases := []struct {
		err  *Error
		want string
	}{
		{&Error{}, "vst3"},
		{&Error{Op: "open"}, "vst3 open"},
		{&Error{Path: "/x.vst3", Op: "open"}, "vst3: /x.vst3 open"},
		{&Error{Path: "/x.vst3", Op: "open", Message: "boom"}, "vst3: /x.vst3 open: boom"},
		{&Error{Message: "boom"}, "vst3: boom"},
	}
	for _, tc := range cases {
		if got := tc.err.Error(); got != tc.want {
			t.Errorf("Error() = %q, want %q", got, tc.want)
		}
	}
	var nilError *Error
	if nilError.Error() != "<nil>" {
		t.Errorf("nil Error() = %q", nilError.Error())
	}
}

func TestErrorUnwrap(t *testing.T) {
	t.Parallel()
	err := &Error{Message: "closed", Kind: ErrClosed}
	if !errors.Is(err, ErrClosed) {
		t.Error("errors.Is did not find the sentinel")
	}
	if nilError := (*Error)(nil); nilError.Unwrap() != nil {
		t.Error("nil Error.Unwrap is not nil")
	}
}

func TestWithPath(t *testing.T) {
	t.Parallel()
	if withPath(nil, "path", "op") != nil {
		t.Error("withPath(nil) is not nil")
	}
	err := withPath(&Error{Message: "boom"}, "/x.vst3", "open")
	var target *Error
	if !errors.As(err, &target) {
		t.Fatalf("withPath error type = %T", err)
	}
	if target.Path != "/x.vst3" || target.Op != "open" || target.Message != "boom" {
		t.Errorf("withPath = %+v", target)
	}
	// Existing fields are not overwritten.
	err = withPath(&Error{Path: "/y", Op: "load", Message: "boom"}, "/x", "open")
	if !errors.As(err, &target) || target.Path != "/y" || target.Op != "load" {
		t.Errorf("withPath overwrote fields: %+v", target)
	}
}

func TestSentinelText(t *testing.T) {
	t.Parallel()
	for _, sentinel := range []error{
		ErrUnsupported, ErrNotVST3, ErrClosed, ErrMultipleClasses,
		ErrClassNotFound, ErrNotActivated,
	} {
		if !strings.HasPrefix(sentinel.Error(), "vst3: ") {
			t.Errorf("sentinel %q lacks the vst3 prefix", sentinel)
		}
	}
}
