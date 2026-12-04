package vst2

import (
	"testing"
	"unsafe"
)

func TestEffectLayoutAvailable(t *testing.T) {
	if !EffectAvailable() {
		t.Fatal("Effect layout does not match the C shim")
	}
	if effectFields.size <= 0 {
		t.Fatalf("C effect size = %d", effectFields.size)
	}
	if got := int(unsafe.Sizeof(Effect{})); got != effectFields.size {
		t.Fatalf("Go effect size = %d, C size = %d", got, effectFields.size)
	}
	for i, offset := range effectFields.offsets {
		if offset >= uintptr(effectFields.size) {
			t.Errorf("field %d offset %d is outside the struct (%d)", i, offset, effectFields.size)
		}
	}
}

func TestEffectHeaderAndLivePointer(t *testing.T) {
	_, p := openFixture(t)
	p.Start()

	header, ok := p.EffectHeader()
	if !ok {
		t.Fatal("EffectHeader returned false")
	}
	if header.Magic != EffectMagic {
		t.Errorf("Magic = %#x, want %#x", header.Magic, EffectMagic)
	}
	if header.NumInputs != 2 || header.NumOutputs != 2 || header.NumParams != 2 || header.NumPrograms != 2 {
		t.Errorf("header counts = %d/%d/%d/%d", header.NumInputs, header.NumOutputs, header.NumParams, header.NumPrograms)
	}
	if header.UniqueID != 0x74736574 || header.Version != 1000 {
		t.Errorf("header id/version = %#x/%d", header.UniqueID, header.Version)
	}
	if PluginFlag(header.Flags)&PluginFloatProcessing == 0 || PluginFlag(header.Flags)&PluginDoubleProcessing == 0 {
		t.Errorf("header flags = %#x", header.Flags)
	}
	if header.Object == nil {
		t.Error("header.Object = nil")
	}

	live := p.Effect()
	if live == nil {
		t.Fatal("Effect returned nil")
	}
	if live != (*Effect)(unsafe.Pointer(p.p)) {
		t.Errorf("Effect returned %p, want the live AEffect", live)
	}
	var marker byte
	live.User = unsafe.Pointer(&marker)
	header, ok = p.EffectHeader()
	if !ok {
		t.Fatal("EffectHeader after write returned false")
	}
	if header.User != unsafe.Pointer(&marker) {
		t.Errorf("User = %p, want %p", header.User, &marker)
	}
	live.User = nil
}

func TestEffectAccessorsAfterClose(t *testing.T) {
	var nilPlugin *Plugin
	if nilPlugin.Effect() != nil {
		t.Error("nil Plugin.Effect returned non-nil")
	}
	if _, ok := nilPlugin.EffectHeader(); ok {
		t.Error("nil Plugin.EffectHeader returned true")
	}
	if nilPlugin.NumInputs() != 0 || nilPlugin.NumOutputs() != 0 || nilPlugin.UniqueID() != 0 || nilPlugin.Version() != 0 {
		t.Error("nil Plugin accessors returned non-zero values")
	}

	_, p := openFixture(t)
	p.Close()
	if p.Effect() != nil {
		t.Error("closed Plugin.Effect returned non-nil")
	}
	if _, ok := p.EffectHeader(); ok {
		t.Error("closed Plugin.EffectHeader returned true")
	}
	if got := p.NumInputs(); got != 0 {
		t.Errorf("closed NumInputs = %d, want 0", got)
	}
	if got := p.NumOutputs(); got != 0 {
		t.Errorf("closed NumOutputs = %d, want 0", got)
	}
	if got := p.UniqueID(); got != 0 {
		t.Errorf("closed UniqueID = %d, want 0", got)
	}
	if got := p.Version(); got != 0 {
		t.Errorf("closed Version = %d, want 0", got)
	}
}

func TestPluginNegativeCountsAreClamped(t *testing.T) {
	_, p := openFixture(t)
	e := p.Effect()
	if e == nil {
		t.Fatal("Effect returned nil")
	}
	numParams, numPrograms := e.NumParams, e.NumPrograms
	numInputs, numOutputs := e.NumInputs, e.NumOutputs
	defer func() {
		e.NumParams, e.NumPrograms = numParams, numPrograms
		e.NumInputs, e.NumOutputs = numInputs, numOutputs
	}()
	e.NumParams, e.NumPrograms = -1, -2
	e.NumInputs, e.NumOutputs = -3, -4

	if got := p.NumParams(); got != 0 {
		t.Errorf("NumParams with negative header = %d, want 0", got)
	}
	if got := p.NumPrograms(); got != 0 {
		t.Errorf("NumPrograms with negative header = %d, want 0", got)
	}
	if got := p.NumInputs(); got != 0 {
		t.Errorf("NumInputs with negative header = %d, want 0", got)
	}
	if got := p.NumOutputs(); got != 0 {
		t.Errorf("NumOutputs with negative header = %d, want 0", got)
	}
	p.ProcessFloat(NewFloatBuffer(0, 0), NewFloatBuffer(0, 0))
	p.ParamValue(0)
	p.SetParamValue(0, 1)
}
