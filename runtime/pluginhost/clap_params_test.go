package pluginhost

import "testing"

// TestCLAPHostedParamModuleIsNotAUnit checks that the clap_param_info module
// is kept as a separate grouping label instead of being reported as the VST2
// parameter unit (CL-07).
func TestCLAPHostedParamModuleIsNotAUnit(t *testing.T) {
	fixture := openCLAPGUIFixture(t)
	host := fixture.host

	count := host.NumParams()
	if count == 0 {
		t.Fatal("fixture has no parameters")
	}
	info := host.ParamInfo(0)
	if info.Unit != "" {
		t.Errorf("ParamInfo(0).Unit = %q, want an empty unit", info.Unit)
	}
	if info.Module != "Main" {
		t.Errorf("ParamInfo(0).Module = %q, want the fixture module %q", info.Module, "Main")
	}
	if label := host.ParamLabel(0); label != "" {
		t.Errorf("ParamLabel(0) = %q, want an empty unit label", label)
	}
	// The parameter name and display must still come from the plugin.
	if name := host.ParamName(0); name != "Gain" {
		t.Errorf("ParamName(0) = %q, want %q", name, "Gain")
	}
	if display := host.ParamDisplay(0); display == "" {
		t.Error("ParamDisplay(0) is empty")
	}
}
