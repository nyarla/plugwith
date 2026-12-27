package jack

import (
	"bytes"
	"runtime"
	"strconv"
	"strings"
	"testing"

	vst3host "github.com/nyarla/plugwith/format/vst3"
	"github.com/nyarla/plugwith/internal/vst3fixture"
	"github.com/nyarla/plugwith/logging"
)

// openJACKVST3GainInstance builds the parameter-capable VST3 fixture. The
// restart tests need a controller with four parameters, including the
// trigger that requests restartComponent; the minimal fixture used by the
// reactivation tests has only two.
func openJACKVST3GainInstance(t *testing.T) *vst3host.Instance {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping native plugin build in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native fixture is not available on %s", runtime.GOOS)
	}
	if _, err := vst3fixture.Compiler(); err != nil {
		t.Skipf("C++ compiler not available: %v", err)
	}
	out, err := vst3fixture.BuildVariant("gain")
	if err != nil {
		t.Fatalf("failed to build the VST3 fixture: %v", err)
	}
	inst, err := vst3host.Open(copyFixtureForTest(t, out), vst3host.OpenOptions{KeepModuleLoaded: true})
	if err != nil {
		t.Fatalf("vst3host.Open: %v", err)
	}
	t.Cleanup(func() { _ = inst.Close() })
	if err := inst.Activate(44100, defaultMaxBlock, false); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	return inst
}

func TestClassifyVST3Restart(t *testing.T) {
	t.Parallel()
	flags := vst3host.RestartReloadComponent | vst3host.RestartIOChanged |
		vst3host.RestartParamValuesChanged | vst3host.RestartLatencyChanged |
		vst3host.RestartMIDICCAssignmentChanged | vst3host.RestartRoutingInfoChanged
	got := classifyVST3Restart(flags)
	if !got.ReloadComponent || !got.IOChanged || !got.ParamValuesChanged ||
		!got.LatencyChanged || !got.MIDICCChanged || !got.RoutingChanged {
		t.Fatalf("classifyVST3Restart(%#x) = %+v", flags, got)
	}
	if !got.needsInfoRefresh() {
		t.Error("reload / IO / routing must refresh the cached info")
	}
	if !got.needsPortsRefresh() {
		t.Error("reload / IO / routing must rebuild the JACK ports")
	}
	if !got.needsParamRefresh() {
		t.Error("reload / parameter values must refresh the parameter cache")
	}

	latency := classifyVST3Restart(vst3host.RestartLatencyChanged)
	if latency.needsInfoRefresh() || latency.needsPortsRefresh() || latency.needsParamRefresh() {
		t.Errorf("latency-only restart requests too much work: %+v", latency)
	}

	params := classifyVST3Restart(vst3host.RestartParamTitlesChanged)
	if params.needsInfoRefresh() || params.needsPortsRefresh() {
		t.Errorf("parameter title restart requests a reactivation: %+v", params)
	}
	if !params.needsParamRefresh() {
		t.Error("parameter title restart did not refresh the parameter cache")
	}

	midi := classifyVST3Restart(vst3host.RestartMIDICCAssignmentChanged)
	if !midi.MIDICCChanged || midi.needsInfoRefresh() || midi.needsPortsRefresh() {
		t.Errorf("MIDI CC restart = %+v, want only IMidiMapping", midi)
	}

	paramIDMap := classifyVST3Restart(vst3host.RestartParamIDMappingChanged)
	if !paramIDMap.ParamIDMapChanged || !paramIDMap.needsParamRefresh() {
		t.Errorf("parameter ID mapping restart = %+v, want a parameter cache refresh", paramIDMap)
	}
	if paramIDMap.needsInfoRefresh() || paramIDMap.needsPortsRefresh() {
		t.Errorf("parameter ID mapping restart requested a reactivation: %+v", paramIDMap)
	}

	individual := []struct {
		name   string
		flag   int32
		info   bool
		ports  bool
		params bool
	}{
		{"NoteExpression", vst3host.RestartNoteExpressionChanged, false, false, true},
		{"IOTitles", vst3host.RestartIOTitlesChanged, true, false, false},
		{"Prefetchable", vst3host.RestartPrefetchableSupportChanged, true, false, false},
		{"Routing", vst3host.RestartRoutingInfoChanged, true, true, false},
		{"Keyswitch", vst3host.RestartKeyswitchChanged, false, false, true},
	}
	for _, test := range individual {
		handling := classifyVST3Restart(test.flag)
		if handling.needsInfoRefresh() != test.info ||
			handling.needsPortsRefresh() != test.ports ||
			handling.needsParamRefresh() != test.params {
			t.Errorf("%s restart = %+v, want info=%v ports=%v params=%v",
				test.name, handling, test.info, test.ports, test.params)
		}
	}
}

func TestVST3RuntimeLatencyRestart(t *testing.T) {
	t.Setenv("PW_VST3_FIXTURE_RESTART_FLAGS", strconv.Itoa(int(vst3host.RestartLatencyChanged)))
	inst := openJACKVST3GainInstance(t)
	r := newJACKVST3TestRuntime(t, inst)
	if inst.Info.LatencySamples == nil || *inst.Info.LatencySamples != 7 {
		t.Fatalf("initial latency = %+v, want 7", inst.Info.LatencySamples)
	}
	t.Setenv("PW_VST3_FIXTURE_LATENCY", "99")
	if !inst.SetParameterValue(2, 1) {
		t.Fatal("SetParameterValue(2) = false")
	}
	r.service()
	if inst.Info.LatencySamples == nil || *inst.Info.LatencySamples != 99 {
		t.Errorf("latency after kLatencyChanged = %+v, want 99", inst.Info.LatencySamples)
	}
	if !inst.IsActive() {
		t.Error("a latency-only restart deactivated the plugin")
	}
}

func TestVST3RuntimeIOChangedRebuildsPlan(t *testing.T) {
	t.Setenv("PW_VST3_FIXTURE_RESTART_FLAGS", strconv.Itoa(int(vst3host.RestartIOChanged)))
	inst := openJACKVST3GainInstance(t)
	r := newJACKVST3TestRuntime(t, inst)
	t.Setenv("PW_VST3_FIXTURE_IO_CHANNELS", "1")
	if !inst.SetParameterValue(2, 1) {
		t.Fatal("SetParameterValue(2) = false")
	}
	r.service()
	if r.inChannels != 1 || r.outChannels != 1 {
		t.Errorf("runtime channels = %d/%d, want 1/1", r.inChannels, r.outChannels)
	}
	if r.plan.audioIn != 1 || r.plan.audioOut != 1 {
		t.Errorf("port plan = %+v, want 1 in / 1 out", r.plan)
	}
	if inst.AudioInputs() != 1 || inst.AudioOutputs() != 1 {
		t.Errorf("plugin I/O = %d/%d, want 1/1", inst.AudioInputs(), inst.AudioOutputs())
	}
	if !inst.IsActive() {
		t.Error("plugin is not active after the IO restart")
	}
	if r.fatal.load() != nil {
		t.Errorf("IO restart recorded a fatal error: %v", r.fatal.load())
	}
}

func TestVST3RuntimeMIDICCRestartKeepsProcessing(t *testing.T) {
	t.Setenv("PW_VST3_FIXTURE_RESTART_FLAGS", strconv.Itoa(int(vst3host.RestartMIDICCAssignmentChanged)))
	inst := openJACKVST3GainInstance(t)
	r := newJACKVST3TestRuntime(t, inst)
	if !inst.SetParameterValue(2, 1) {
		t.Fatal("SetParameterValue(2) = false")
	}
	r.service()
	if !inst.IsActive() {
		t.Error("MIDI CC restart deactivated the plugin")
	}
	if r.fatal.load() != nil {
		t.Errorf("MIDI CC restart recorded a fatal error: %v", r.fatal.load())
	}
}

func TestVST3RuntimeRestartActivationFailureIsFatal(t *testing.T) {
	t.Setenv("PW_VST3_FIXTURE_RESTART_FLAGS", strconv.Itoa(int(vst3host.RestartIOChanged)))
	inst := openJACKVST3GainInstance(t)
	r := newJACKVST3TestRuntime(t, inst)
	t.Setenv("PW_VST3_FIXTURE_IO_CHANNELS", "1")
	t.Setenv("PW_VST3_FIXTURE_FAIL_SETACTIVE", "1")
	if !inst.SetParameterValue(2, 1) {
		t.Fatal("SetParameterValue(2) = false")
	}
	r.service()
	if err := r.fatal.load(); err == nil {
		t.Fatal("restart activation failure was not recorded as fatal")
	} else if !strings.Contains(err.Error(), "cannot reactivate the VST3 plugin after a restart") {
		t.Errorf("fatal error = %v, want a restart reactivation failure", err)
	}
	if !r.failed.Load() {
		t.Error("process callback would still call the inactive plugin")
	}
	select {
	case <-r.done:
	default:
		t.Error("run loop was not woken after a failed restart activation")
	}
	if inst.IsActive() {
		t.Error("plugin is still active after a failed restart activation")
	}
}

func TestVST3RuntimeServiceHandlesNilLogger(t *testing.T) {
	t.Parallel()
	inst := openJACKVST3GainInstance(t)
	r := newJACKVST3TestRuntime(t, inst)
	r.logger = nil
	r.service()
	if !inst.IsActive() {
		t.Error("plugin is not active after a service call with a nil logger")
	}
}

func TestVST3RuntimeIOChangedLogsAtInfo(t *testing.T) {
	t.Setenv("PW_VST3_FIXTURE_RESTART_FLAGS", strconv.Itoa(int(vst3host.RestartIOChanged)))
	inst := openJACKVST3GainInstance(t)
	r := newJACKVST3TestRuntime(t, inst)
	var output bytes.Buffer
	r.logger = newJACKTestLogger(t, logging.LevelInfo, &output)
	t.Setenv("PW_VST3_FIXTURE_IO_CHANNELS", "1")
	if !inst.SetParameterValue(2, 1) {
		t.Fatal("SetParameterValue(2) = false")
	}
	r.service()
	got := output.String()
	for _, want := range []string{
		"[INFO] VST3 plugin requested a restart",
		"[INFO] JACK ports rebuilt:",
		"[INFO] reconfigured the VST3 plugin after a restart request",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("VST3 restart log = %q, missing %q", got, want)
		}
	}
	if strings.Contains(got, "[DEBUG]") {
		t.Errorf("info logger emitted debug entries: %q", got)
	}
}
