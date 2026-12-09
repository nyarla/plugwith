package panicguard

import (
	"reflect"
	"strings"
	"testing"
)

type testStruct struct{ A int }

func TestValueReturnsResultWithoutPanic(t *testing.T) {
	called := false
	got := Value("export", func(string) { t.Fatal("unexpected report") }, func() int {
		called = true
		return 42
	})
	if !called {
		t.Fatal("Value did not call the function")
	}
	if got != 42 {
		t.Fatalf("Value = %d, want 42", got)
	}
}

func TestValueRecoversPanicAndReturnsZeroValue(t *testing.T) {
	tests := []struct {
		name string
		call func(Report) any
		want any
	}{
		{
			name: "int",
			call: func(report Report) any {
				return Value("export", report, func() int { panic("int panic") })
			},
			want: 0,
		},
		{
			name: "int32",
			call: func(report Report) any {
				return Value("export", report, func() int32 { panic("int32 panic") })
			},
			want: int32(0),
		},
		{
			name: "float64",
			call: func(report Report) any {
				return Value("export", report, func() float64 { panic("float panic") })
			},
			want: float64(0),
		},
		{
			name: "bool",
			call: func(report Report) any {
				return Value("export", report, func() bool { panic("bool panic") })
			},
			want: false,
		},
		{
			name: "string",
			call: func(report Report) any {
				return Value("export", report, func() string { panic("string panic") })
			},
			want: "",
		},
		{
			name: "pointer",
			call: func(report Report) any {
				return Value("export", report, func() *int { panic("pointer panic") })
			},
			want: (*int)(nil),
		},
		{
			name: "struct",
			call: func(report Report) any {
				return Value("export", report, func() testStruct { panic("struct panic") })
			},
			want: testStruct{},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var messages []string
			got := test.call(func(message string) { messages = append(messages, message) })
			if !reflect.DeepEqual(got, test.want) {
				t.Fatalf("Value = %#v, want %#v", got, test.want)
			}
			if len(messages) != 1 {
				t.Fatalf("reports = %d, want 1", len(messages))
			}
			if !strings.Contains(messages[0], "panic in export:") {
				t.Errorf("report = %q, want the export name", messages[0])
			}
			if !strings.Contains(messages[0], "goroutine ") {
				t.Errorf("report = %q, want a stack trace", messages[0])
			}
		})
	}
}

func TestValueReportsThePanicValue(t *testing.T) {
	var message string
	Value("goVST3ParamCount", func(got string) { message = got }, func() int {
		panic("inner plugin exploded")
	})
	if !strings.Contains(message, "inner plugin exploded") {
		t.Fatalf("report = %q, want the panic value", message)
	}
	if !strings.Contains(message, "goVST3ParamCount") {
		t.Fatalf("report = %q, want the export name", message)
	}
}

func TestValueRecoversErrorPanic(t *testing.T) {
	var message string
	Value("export", func(got string) { message = got }, func() int {
		panic(errTest("wrapped failure"))
	})
	if !strings.Contains(message, "wrapped failure") {
		t.Fatalf("report = %q, want the error text", message)
	}
}

func TestValueRecoversNilPanic(t *testing.T) {
	// Since Go 1.21 panic(nil) is reported as *runtime.PanicNilError, so the
	// deferred recover still sees a non-nil value.
	var message string
	got := Value("export", func(got string) { message = got }, func() int {
		panic(nil)
	})
	if got != 0 {
		t.Fatalf("Value = %d, want 0", got)
	}
	if message == "" {
		t.Fatal("panic(nil) was not reported")
	}
}

func TestVoidRecoversPanic(t *testing.T) {
	var message string
	calledAfter := false
	Void("goVST2SetParameter", func(got string) { message = got }, func() {
		defer func() { calledAfter = true }()
		panic("void panic")
	})
	if !calledAfter {
		t.Fatal("deferred code inside the callback did not run")
	}
	if !strings.Contains(message, "panic in goVST2SetParameter:") {
		t.Fatalf("report = %q", message)
	}
	if !strings.Contains(message, "void panic") {
		t.Fatalf("report = %q, want the panic value", message)
	}
}

func TestVoidReturnsNormallyWithoutPanic(t *testing.T) {
	called := false
	Void("export", func(string) { t.Fatal("unexpected report") }, func() { called = true })
	if !called {
		t.Fatal("Void did not call the function")
	}
}

func TestNilReportDoesNotPanic(t *testing.T) {
	if got := Value[int]("export", nil, func() int { panic("ignored") }); got != 0 {
		t.Fatalf("Value = %d, want 0", got)
	}
	Void("export", nil, func() { panic("ignored") })
}

func TestReportPanicDoesNotEscape(t *testing.T) {
	got := Value("export", func(string) { panic("logger failure") }, func() int {
		panic("callback failure")
	})
	if got != 0 {
		t.Fatalf("Value = %d, want 0", got)
	}
	Void("export", func(string) { panic("logger failure") }, func() {
		panic("callback failure")
	})
}

func TestRecoveredPanicDoesNotRunOuterDeferredCodeTwice(t *testing.T) {
	count := 0
	func() {
		defer func() { count++ }()
		Value("export", func(string) {}, func() int {
			defer func() { count++ }()
			panic("boom")
		})
	}()
	if count != 2 {
		t.Fatalf("deferred calls = %d, want 2", count)
	}
}

type errTest string

func (e errTest) Error() string { return string(e) }
