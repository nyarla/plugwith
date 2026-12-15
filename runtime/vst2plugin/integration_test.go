package vst2plugin_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unsafe"

	vst2host "github.com/nyarla/plugwith/format/vst2"
	"github.com/nyarla/plugwith/internal/wrapperconfig"
	"github.com/nyarla/plugwith/internal/wrapperstate"
	"github.com/nyarla/plugwith/lib/vst2"
	"pipelined.dev/signal"
)

func buildVST3InnerForVST2Wrapper(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping native plugin build in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native fixtures are not available on %s", runtime.GOOS)
	}
	cxx, err := exec.LookPath("g++")
	if err != nil {
		t.Skipf("C++ compiler not available: %v", err)
	}
	out := filepath.Join(t.TempDir(), "inner.vst3")
	cmd := exec.Command(cxx,
		"-std=c++17", "-shared", "-fPIC",
		"-I", filepath.Join("..", "..", "lib", "vst3", "include"),
		"-o", out,
		filepath.Join("..", "..", "lib", "vst3", "testdata", "gain.cpp"),
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("failed to build the VST3 fixture: %v\n%s", err, output)
	}
	return out
}

func clearVST2WrapperEnvironment(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"PLUGWITH_VST2_PLUGIN",
		"PLUGWITH_VST2_PLUGIN_ID",
		"PLUGWITH_VST2_CONFIG",
		"PLUGWITH_VST2_NAME",
		"PLUGWITH_VST2_VENDOR",
		"PLUGWITH_VST2_PRODUCT",
	} {
		t.Setenv(key, "")
	}
}

func writeWrapperSidecar(t *testing.T, wrapper, inner string) {
	t.Helper()
	if err := os.WriteFile(wrapper+".conf", []byte("plugin = "+inner+"\n"), 0o644); err != nil {
		t.Fatalf("write wrapper sidecar: %v", err)
	}
}

func openVST2Wrapper(t *testing.T, wrapper string, configure func(*vst2host.Host)) (*vst2host.Instance, *vst2.Plugin) {
	t.Helper()
	opts := vst2host.Options{SampleRate: signal.Frequency(48000), BufferSize: 64}
	if configure != nil {
		opts.ConfigureHost = configure
	}
	inst, err := vst2host.Open(wrapper, opts)
	if err != nil {
		t.Fatalf("open VST2 wrapper: %v", err)
	}
	plugin := inst.Plugin()
	if plugin == nil {
		inst.Close()
		t.Fatal("wrapper returned a nil VST2 plugin")
	}
	return inst, plugin
}

func TestVST2WrapperStateMultipleInstancesAndEditor(t *testing.T) {
	inner := buildVST3InnerForVST2Wrapper(t)
	wrapper := buildVST2Wrapper(t)
	writeWrapperSidecar(t, wrapper, inner)
	clearVST2WrapperEnvironment(t)

	first, pluginA := openVST2Wrapper(t, wrapper, nil)
	defer first.Close()
	second, pluginB := openVST2Wrapper(t, wrapper, nil)
	defer second.Close()

	if got := pluginA.NumParams(); got != 4 {
		t.Fatalf("NumParams = %d, want 4", got)
	}
	if got := pluginA.ParamValue(0); got != 0.5 {
		t.Fatalf("initial parameter 0 = %v, want 0.5", got)
	}
	pluginA.SetParamValue(0, 0.25)
	if got := pluginA.ParamValue(0); got != 0.25 {
		t.Errorf("first instance parameter 0 = %v, want 0.25", got)
	}
	if got := pluginB.ParamValue(0); got != 0.5 {
		t.Errorf("second instance parameter 0 = %v, want the independent default 0.5", got)
	}

	saved := pluginA.GetBankData()
	if len(saved) == 0 {
		t.Fatal("GetBankData returned no wrapper state")
	}
	state, err := wrapperstate.VST2.Decode(saved)
	if err != nil {
		t.Fatalf("decode VST2 wrapper state: %v", err)
	}
	if state.Config.Plugin != inner {
		t.Errorf("state plugin = %q, want %q", state.Config.Plugin, inner)
	}
	if len(pluginA.GetProgramData()) == 0 {
		t.Fatal("GetProgramData returned no wrapper state")
	}
	if got := pluginA.GetBankData(); len(got) == 0 {
		t.Fatal("GetBankData returned no state after reading both chunks")
	}

	pluginA.SetParamValue(0, 0.75)
	if got := pluginA.ParamValue(0); got != 0.75 {
		t.Fatalf("parameter after change = %v, want 0.75", got)
	}
	pluginA.SetBankData(saved)
	if got := pluginA.ParamValue(0); got != 0.25 {
		t.Errorf("parameter after state restore = %v, want 0.25", got)
	}
	if got := pluginB.ParamValue(0); got != 0.5 {
		t.Errorf("second instance changed during the first instance restore: %v", got)
	}

	if pluginA.Flags()&vst2.PluginHasEditor == 0 {
		t.Error("wrapper does not expose the inner VST3 editor")
	}
	if rect, ok := pluginA.EditorRect(); !ok || rect.Right <= rect.Left || rect.Bottom <= rect.Top {
		t.Errorf("EditorRect = %+v (%v), want a usable rectangle", rect, ok)
	}
	if got := pluginA.Dispatch(vst2.PlugEditOpen, 0, 0, nil, 0); got != 0 {
		t.Errorf("effEditOpen with a nil parent = %d, want failure", got)
	}
}

func TestVST2WrapperRejectsStateAfterLoadFailure(t *testing.T) {
	wrapper := buildVST2Wrapper(t)
	missing := filepath.Join(t.TempDir(), "missing.so")
	writeWrapperSidecar(t, wrapper, missing)
	clearVST2WrapperEnvironment(t)

	inst, plugin := openVST2Wrapper(t, wrapper, nil)
	defer inst.Close()
	name := make([]byte, 64)
	if got := plugin.Dispatch(vst2.PlugGetPluginName, 0, 0, unsafe.Pointer(&name[0]), 0); got != 1 {
		t.Fatalf("effGetEffectName = %d, want 1", got)
	}
	if got := cStringBytes(name); !strings.Contains(got, "load failed") {
		t.Fatalf("wrapper name = %q, want the load-failed pass-through", got)
	}

	state := wrapperstate.VST2.Encode(wrapperstate.State{
		Config: wrapperconfig.Config{
			Plugin:  missing,
			Name:    "Restored",
			Vendor:  "Restored Vendor",
			Product: "Restored Product",
		},
		InnerChunk: []byte{1, 2, 3},
		Params:     []wrapperstate.Param{{Index: 0, Value: 0.9}},
	})
	plugin.SetBankData(state)

	if got := plugin.NumParams(); got != 0 {
		t.Errorf("NumParams after rejected restore = %d, want 0", got)
	}
	if got := plugin.GetBankData(); len(got) == 0 {
		t.Fatal("GetBankData after load failure returned no state")
	} else if decoded, err := wrapperstate.VST2.Decode(got); err != nil {
		t.Fatalf("decode state after load failure: %v", err)
	} else if decoded.Config.Name != "" || decoded.Config.Vendor != "" || decoded.Config.Product != "" {
		t.Errorf("rejected state changed the display metadata: %+v", decoded.Config)
	}
	if got := plugin.Dispatch(vst2.PlugGetPluginName, 0, 0, unsafe.Pointer(&name[0]), 0); got != 1 {
		t.Fatalf("effGetEffectName after restore = %d, want 1", got)
	}
	if got := cStringBytes(name); !strings.Contains(got, "load failed") {
		t.Errorf("wrapper name after rejected restore = %q, want the load-failed pass-through", got)
	}
}

func buildTimeInfoVST2Fixture(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping native plugin build in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native fixtures are not available on %s", runtime.GOOS)
	}
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skipf("C compiler not available: %v", err)
	}
	out := filepath.Join(t.TempDir(), "time_info.so")
	cmd := exec.Command(cc,
		"-shared", "-fPIC",
		"-o", out,
		filepath.Join("testdata", "time_info.c"),
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("failed to build the time-info VST2 fixture: %v\n%s", err, output)
	}
	return out
}

func processVST2Block(t *testing.T, plugin *vst2.Plugin) [][]float32 {
	t.Helper()
	in := vst2.NewFloatBuffer(2, 64)
	defer in.Free()
	out := vst2.NewFloatBuffer(2, 64)
	defer out.Free()
	for channel := 0; channel < 2; channel++ {
		ch := in.Channel(channel)
		for frame := range ch {
			ch[frame] = 1
		}
		clear(out.Channel(channel))
	}
	plugin.ProcessFloat(in, out)
	result := make([][]float32, 2)
	for channel := 0; channel < 2; channel++ {
		ch := out.Channel(channel)
		result[channel] = append([]float32(nil), ch...)
	}
	return result
}

func TestVST2WrapperTimeInfoFollowsOuterHost(t *testing.T) {
	inner := buildVST3InnerForVST2Wrapper(t)
	wrapper := buildVST2Wrapper(t)
	writeWrapperSidecar(t, wrapper, inner)
	clearVST2WrapperEnvironment(t)

	withInfo, pluginWith := openVST2Wrapper(t, wrapper, func(h *vst2host.Host) {
		h.TimeInfo = &vst2.TimeInfo{Tempo: 120, Flags: vst2.TempoValid}
	})
	defer withInfo.Close()
	if got := pluginWith.CanDo("receiveVstTimeInfo"); got != vst2.YesCanDo {
		t.Errorf("receiveVstTimeInfo with an outer time-info host = %d, want yes", got)
	}

	withoutInfo, pluginWithout := openVST2Wrapper(t, wrapper, nil)
	defer withoutInfo.Close()
	if got := pluginWithout.CanDo("receiveVstTimeInfo"); got == vst2.YesCanDo {
		t.Errorf("receiveVstTimeInfo without an outer time-info host = %d, want not yes", got)
	}
}

func TestVST2WrapperForwardsTimeInfoToInnerVST2(t *testing.T) {
	inner := buildTimeInfoVST2Fixture(t)
	wrapper := buildVST2Wrapper(t)
	writeWrapperSidecar(t, wrapper, inner)
	clearVST2WrapperEnvironment(t)

	withInfo, pluginWith := openVST2Wrapper(t, wrapper, func(h *vst2host.Host) {
		h.TimeInfo = &vst2.TimeInfo{Tempo: 120, Flags: vst2.TempoValid}
	})
	defer withInfo.Close()
	if got := pluginWith.CanDo("receiveVstTimeInfo"); got != vst2.YesCanDo {
		t.Fatalf("receiveVstTimeInfo with an outer time-info host = %d, want yes", got)
	}
	pluginWith.Resume()
	defer pluginWith.Suspend()
	out := processVST2Block(t, pluginWith)
	for channel := range out {
		for frame, sample := range out[channel] {
			if sample != 1 {
				t.Fatalf("output[%d][%d] = %v, want passthrough when inner VST2 sees time info", channel, frame, sample)
			}
		}
	}

	withoutInfo, pluginWithout := openVST2Wrapper(t, wrapper, nil)
	defer withoutInfo.Close()
	if got := pluginWithout.CanDo("receiveVstTimeInfo"); got == vst2.YesCanDo {
		t.Fatalf("receiveVstTimeInfo without an outer time-info host = %d, want not yes", got)
	}
	pluginWithout.Resume()
	defer pluginWithout.Suspend()
	out = processVST2Block(t, pluginWithout)
	for channel := range out {
		for frame, sample := range out[channel] {
			if sample != 0 {
				t.Fatalf("output[%d][%d] = %v, want silence when inner VST2 has no time info", channel, frame, sample)
			}
		}
	}
}

func cStringBytes(data []byte) string {
	for index, value := range data {
		if value == 0 {
			return string(data[:index])
		}
	}
	return string(data)
}
