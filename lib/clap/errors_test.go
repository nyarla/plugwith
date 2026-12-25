package clap

import (
	"errors"
	"fmt"
	"testing"
)

func TestErrorUnwrapAndString(t *testing.T) {
	t.Parallel()
	err := &Error{Path: "/tmp/a.clap", Op: "open", Message: "failed", Kind: ErrNotCLAP}
	if !errors.Is(err, ErrNotCLAP) {
		t.Fatal("errors.Is did not match the sentinel")
	}
	if got := err.Error(); got != "clap: /tmp/a.clap open: failed" {
		t.Fatalf("Error() = %q", got)
	}
	if got := (*Error)(nil).Error(); got != "<nil>" {
		t.Fatalf("nil Error() = %q", got)
	}
}

func TestWithPath(t *testing.T) {
	t.Parallel()
	base := &Error{Message: "boom", Kind: ErrClosed}
	err := withPath(base, "/tmp/a.clap", "open")
	var target *Error
	if !errors.As(err, &target) {
		t.Fatal("withPath did not return *Error")
	}
	if target.Path != "/tmp/a.clap" || target.Op != "open" || target.Kind != ErrClosed {
		t.Fatalf("withPath = %+v", target)
	}
	if base.Path != "" || base.Op != "" {
		t.Fatal("withPath mutated the original error")
	}
	plain := fmt.Errorf("plain")
	err = withPath(plain, "/tmp/b.clap", "load")
	if !errors.As(err, &target) || target.Path != "/tmp/b.clap" || target.Op != "load" {
		t.Fatalf("withPath(plain) = %+v", err)
	}
	if !errors.Is(err, plain) {
		t.Fatal("withPath(plain) lost the original error")
	}
	if withPath(nil, "x", "y") != nil {
		t.Fatal("withPath(nil) returned an error")
	}
}

func TestIsUnsupported(t *testing.T) {
	t.Parallel()
	if !IsUnsupported(&Error{Kind: ErrUnsupported}) {
		t.Fatal("IsUnsupported missed a wrapped sentinel")
	}
	if IsUnsupported(errors.New("other")) {
		t.Fatal("IsUnsupported accepted an unrelated error")
	}
}
