package vst2

import (
	"strings"
	"testing"
)

func TestLoadError(t *testing.T) {
	t.Parallel()
	var nilErr *LoadError
	if got := nilErr.Error(); got != "<nil>" {
		t.Errorf("nil LoadError = %q", got)
	}
	err := &LoadError{Path: "/tmp/plugin.so", Op: "dlopen"}
	if got := err.Error(); !strings.Contains(got, "dlopen") || !strings.Contains(got, "/tmp/plugin.so") {
		t.Errorf("LoadError without message = %q", got)
	}
	err.Message = "cannot open shared object file"
	if got := err.Error(); !strings.Contains(got, err.Message) {
		t.Errorf("LoadError with message = %q", got)
	}
}

func TestNilPluginMethods(t *testing.T) {
	t.Parallel()
	var p *Plugin
	if got := p.Dispatch(PlugOpen, 0, 0, nil, 0); got != 0 {
		t.Errorf("nil Dispatch = %d", got)
	}
	p.Close()
	p.Start()
	p.Resume()
	p.Suspend()
	p.SetBufferSize(64)
	p.SetSampleRate(48000)
	p.SetSpeakerArrangement(nil, nil)
	p.ProcessFloat(FloatBuffer{}, FloatBuffer{})
	p.ProcessDouble(DoubleBuffer{}, DoubleBuffer{})
	p.SetParamValue(0, 1)
	p.SetCurrentProgramName("x")
	p.SetProgram(1)
	p.SetProgramData([]byte("x"))
	p.SetBankData([]byte("x"))
	p.SetBypass(true)
	if got := p.ParamValue(0); got != 0 {
		t.Errorf("nil ParamValue = %v", got)
	}
	if got := p.ParamName(0); got != "" {
		t.Errorf("nil ParamName = %q", got)
	}
	if got := p.ParamValueName(0); got != "" {
		t.Errorf("nil ParamValueName = %q", got)
	}
	if got := p.ParamUnitName(0); got != "" {
		t.Errorf("nil ParamUnitName = %q", got)
	}
	if _, ok := p.ParamProperties(0); ok {
		t.Error("nil ParamProperties returned true")
	}
	if _, ok := p.InputProperties(0); ok {
		t.Error("nil InputProperties returned true")
	}
	if _, ok := p.OutputProperties(0); ok {
		t.Error("nil OutputProperties returned true")
	}
	if got := p.CurrentProgramName(); got != "" {
		t.Errorf("nil CurrentProgramName = %q", got)
	}
	if got := p.ProgramName(0); got != "" {
		t.Errorf("nil ProgramName = %q", got)
	}
	if got := p.Program(); got != 0 {
		t.Errorf("nil Program = %d", got)
	}
	if got := p.GetProgramData(); got != nil {
		t.Errorf("nil GetProgramData = %v", got)
	}
	if got := p.GetBankData(); got != nil {
		t.Errorf("nil GetBankData = %v", got)
	}
	if got := p.PluginName(); got != "" {
		t.Errorf("nil PluginName = %q", got)
	}
	if got := p.VendorString(); got != "" {
		t.Errorf("nil VendorString = %q", got)
	}
	if got := p.ProductString(); got != "" {
		t.Errorf("nil ProductString = %q", got)
	}
	if got := p.VendorVersion(); got != 0 {
		t.Errorf("nil VendorVersion = %d", got)
	}
	if got := p.VSTVersion(); got != 0 {
		t.Errorf("nil VSTVersion = %d", got)
	}
	if got := p.Category(); got != PluginCategoryUnknown {
		t.Errorf("nil Category = %v", got)
	}
	if got := p.TailSize(); got != 0 {
		t.Errorf("nil TailSize = %d", got)
	}
	if got := p.MIDIInputChannels(); got != 0 {
		t.Errorf("nil MIDIInputChannels = %d", got)
	}
	if got := p.MIDIOutputChannels(); got != 0 {
		t.Errorf("nil MIDIOutputChannels = %d", got)
	}
	if got := p.CanDo(PluginCanBypass); got != 0 {
		t.Errorf("nil CanDo = %d", got)
	}
	if _, ok := p.EditorRect(); ok {
		t.Error("nil EditorRect returned true")
	}
	if got := p.Flags(); got != 0 {
		t.Errorf("nil Flags = %d", got)
	}
	if got := p.NumParams(); got != 0 {
		t.Errorf("nil NumParams = %d", got)
	}
	if got := p.NumPrograms(); got != 0 {
		t.Errorf("nil NumPrograms = %d", got)
	}
	if got := p.CanProcessFloat32(); got {
		t.Error("nil CanProcessFloat32 = true")
	}
	if got := p.CanProcessFloat64(); got {
		t.Error("nil CanProcessFloat64 = true")
	}
}

func TestNoopHostCallback(t *testing.T) {
	t.Parallel()
	callback := NoopHostCallback()
	if callback == nil {
		t.Fatal("NoopHostCallback returned nil")
	}
}
