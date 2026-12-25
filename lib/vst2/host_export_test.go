package vst2

import (
	"testing"
	"unsafe"
)

func TestCallbackRegistry(t *testing.T) {
	before := callbackCount()
	var a, b, c byte
	cb := func(HostOpcode, int32, int64, unsafe.Pointer, float32) int64 { return 7 }
	registerCallback(unsafe.Pointer(&a), cb)
	registerCallback(unsafe.Pointer(&b), cb)
	if got := callbackCount(); got != before+2 {
		t.Fatalf("callback count = %d, want %d", got, before+2)
	}
	unregisterCallback(unsafe.Pointer(&a))
	unregisterCallback(unsafe.Pointer(&a))
	if got := callbackCount(); got != before+1 {
		t.Fatalf("callback count after unregister = %d, want %d", got, before+1)
	}
	unregisterCallback(unsafe.Pointer(&c))
	if got := callbackCount(); got != before+1 {
		t.Fatalf("unregister unknown changed count to %d", got)
	}
	unregisterCallback(unsafe.Pointer(&b))
	if got := callbackCount(); got != before {
		t.Fatalf("callback count at end = %d, want %d", got, before)
	}
}

func TestPluginCallbacksArePerInstance(t *testing.T) {
	v, err := Open(fixture(t, testFixtures.plugin))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	before := callbackCount()

	p1 := v.Plugin(func(HostOpcode, int32, int64, unsafe.Pointer, float32) int64 {
		return 1111
	})
	p2 := v.Plugin(func(HostOpcode, int32, int64, unsafe.Pointer, float32) int64 {
		return 2222
	})
	if p1 == nil || p2 == nil {
		t.Fatal("VST.Plugin returned nil")
	}
	if got := callbackCount(); got != before+2 {
		t.Fatalf("callback count = %d, want %d", got, before+2)
	}
	p1.Start()
	p2.Start()
	if got := p1.Dispatch(testOpHostSampleRate, 0, 0, nil, 0); got != 1111 {
		t.Errorf("p1 host sample rate = %d, want 1111", got)
	}
	if got := p2.Dispatch(testOpHostSampleRate, 0, 0, nil, 0); got != 2222 {
		t.Errorf("p2 host sample rate = %d, want 2222", got)
	}

	p1.Close()
	if got := callbackCount(); got != before+1 {
		t.Fatalf("callback count after p1.Close = %d, want %d", got, before+1)
	}
	if got := p2.Dispatch(testOpHostSampleRate, 0, 0, nil, 0); got != 2222 {
		t.Errorf("p2 after p1.Close = %d, want 2222", got)
	}
	p2.Close()
	if got := callbackCount(); got != before {
		t.Fatalf("callback count after p2.Close = %d, want %d", got, before)
	}
}

func TestRepeatedOpenCloseDoesNotLeakCallbacks(t *testing.T) {
	before := callbackCount()
	for i := 0; i < 20; i++ {
		v, err := Open(fixture(t, testFixtures.plugin))
		if err != nil {
			t.Fatalf("iteration %d Open: %v", i, err)
		}
		p := v.Plugin(func(HostOpcode, int32, int64, unsafe.Pointer, float32) int64 { return 0 })
		if p == nil {
			t.Fatalf("iteration %d Plugin returned nil", i)
		}
		p.Start()
		p.Close()
		if err := v.Close(); err != nil {
			t.Fatalf("iteration %d VST.Close: %v", i, err)
		}
		if got := callbackCount(); got != before {
			t.Fatalf("iteration %d callback count = %d, want %d", i, got, before)
		}
	}
}

func TestNilCallbackIsRejected(t *testing.T) {
	t.Parallel()
	v, err := Open(fixture(t, testFixtures.plugin))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if p := v.Plugin(nil); p != nil {
		p.Close()
		t.Fatal("VST.Plugin accepted a nil callback")
	}
}

func TestNilVSTPlugin(t *testing.T) {
	t.Parallel()
	var v *VST
	if p := v.Plugin(func(HostOpcode, int32, int64, unsafe.Pointer, float32) int64 { return 0 }); p != nil {
		p.Close()
		t.Fatal("nil VST returned a plugin")
	}
	if got := v.Path(); got != "" {
		t.Fatalf("nil VST.Path = %q", got)
	}
	if err := v.Close(); err != nil {
		t.Fatalf("nil VST.Close = %v", err)
	}
}
