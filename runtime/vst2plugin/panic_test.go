package vst2plugin

import (
	"bytes"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"testing"

	"github.com/nyarla/plugwith/runtime/pluginhost"
)

// panicHosted implements only the Hosted methods used by the exports under
// test. Every method panics so a missing recovery shows up as a failed test
// instead of a process abort. Close is safe because the test cleanup may
// release the plugin.
type panicHosted struct {
	pluginhost.Hosted
	method string
}

func (h *panicHosted) fail(name string) {
	panic(fmt.Sprintf("%s failed in %s", name, h.method))
}

func (h *panicHosted) NumParams() int { h.fail("NumParams"); return 0 }
func (h *panicHosted) Program() int   { h.fail("Program"); return 0 }

func (h *panicHosted) ParamValue(int) float32 { h.fail("ParamValue"); return 0 }
func (h *panicHosted) SetParamValue(int, float32) {
	h.fail("SetParamValue")
}

func (h *panicHosted) ProcessFloat(int, [][]float32, [][]float32, []pluginhost.MIDIEvent) ([]pluginhost.MIDIEvent, error) {
	h.fail("ProcessFloat")
	return nil, nil
}

func (h *panicHosted) ProcessDouble(int, [][]float64, [][]float64, []pluginhost.MIDIEvent) ([]pluginhost.MIDIEvent, error) {
	h.fail("ProcessDouble")
	return nil, nil
}

func (h *panicHosted) Close() error { return nil }

func newPanicPlugin(t *testing.T, method string) (*Plugin, *bytes.Buffer) {
	t.Helper()
	logs := &bytes.Buffer{}
	plugin := &Plugin{
		logger: log.New(logs, "", 0),
		host:   &panicHosted{method: method},
	}
	t.Cleanup(func() {
		if !plugin.mu.TryLock() {
			t.Errorf("plugin mutex is still locked after a recovered panic")
		} else {
			plugin.mu.Unlock()
		}
	})
	return plugin, logs
}

func assertPanicReport(t *testing.T, logs *bytes.Buffer, export, detail string) {
	t.Helper()
	text := logs.String()
	if !strings.Contains(text, "panic in "+export+":") {
		t.Fatalf("report = %q, want the %s export name", text, export)
	}
	if !strings.Contains(text, detail) {
		t.Fatalf("report = %q, want %q", text, detail)
	}
	if !strings.Contains(text, "goroutine ") {
		t.Fatalf("report = %q, want a stack trace", text)
	}
}

func TestDispatchExportRecoversPanic(t *testing.T) {
	t.Parallel()
	plugin, logs := newPanicPlugin(t, "Program")
	if got := dispatchWithRecovery(plugin, opGetProgram, 0, 0, nil, 0); got != 0 {
		t.Fatalf("dispatchWithRecovery = %d, want 0", got)
	}
	assertPanicReport(t, logs, "goVST2Dispatch", "Program failed")
}

func TestDispatchExportReturnsOrdinaryResult(t *testing.T) {
	t.Parallel()
	plugin := &Plugin{logger: log.New(&bytes.Buffer{}, "", 0), host: pluginhost.NewNull("null")}
	if got := dispatchWithRecovery(plugin, opGetVstVersion, 0, 0, nil, 0); got != 2400 {
		t.Fatalf("dispatchWithRecovery = %d, want 2400", got)
	}
}

func TestSetParameterExportRecoversPanic(t *testing.T) {
	t.Parallel()
	plugin, logs := newPanicPlugin(t, "NumParams")
	setParameterWithRecovery(plugin, 0, 0.5)
	assertPanicReport(t, logs, "goVST2SetParameter", "NumParams failed")
}

func TestGetParameterExportRecoversPanic(t *testing.T) {
	t.Parallel()
	plugin, logs := newPanicPlugin(t, "NumParams")
	if got := getParameterWithRecovery(plugin, 0); got != 0 {
		t.Fatalf("getParameterWithRecovery = %v, want 0", got)
	}
	assertPanicReport(t, logs, "goVST2GetParameter", "NumParams failed")
}

func TestProcessFloatExportRecoversPanic(t *testing.T) {
	t.Parallel()
	plugin, logs := newPanicPlugin(t, "ProcessFloat")
	plugin.active = true
	plugin.inputs = 2
	plugin.outputs = 2
	processFloatWithRecovery(plugin, nil, nil, 64)
	assertPanicReport(t, logs, "goVST2ProcessFloat", "ProcessFloat failed")
}

func TestProcessDoubleExportRecoversPanic(t *testing.T) {
	t.Parallel()
	plugin, logs := newPanicPlugin(t, "ProcessDouble")
	plugin.active = true
	plugin.inputs = 2
	plugin.outputs = 2
	processDoubleWithRecovery(plugin, nil, nil, 64)
	assertPanicReport(t, logs, "goVST2ProcessDouble", "ProcessDouble failed")
}

func TestRepeatedPanicDoesNotAbortWrapper(t *testing.T) {
	t.Parallel()
	plugin, logs := newPanicPlugin(t, "NumParams")
	for i := 0; i < 3; i++ {
		if got := getParameterWithRecovery(plugin, 0); got != 0 {
			t.Fatalf("call %d = %v, want 0", i, got)
		}
	}
	// Every panic carries its own stack trace, so reportError does not
	// deduplicate it. All three calls must still return normally with a full
	// report instead of letting the panic cross the cgo boundary.
	if got := strings.Count(logs.String(), "panic in goVST2GetParameter:"); got != 3 {
		t.Fatalf("panic reports = %d, want 3\n%s", got, logs.String())
	}
	if !strings.Contains(logs.String(), "goroutine ") {
		t.Fatalf("report = %q, want a stack trace", logs.String())
	}
}

func TestLookupPluginRejectsNil(t *testing.T) {
	t.Parallel()
	if plugin := lookupPlugin(nil); plugin != nil {
		t.Fatalf("lookupPlugin(nil) = %v, want nil", plugin)
	}
}

func TestDispatchExportRecoversNilPlugin(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldStderr := os.Stderr
	os.Stderr = writer
	defer func() { os.Stderr = oldStderr }()

	if got := dispatchWithRecovery(nil, opGetProgram, 0, 0, nil, 0); got != 0 {
		t.Fatalf("dispatchWithRecovery(nil) = %d, want 0", got)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "panic in goVST2Dispatch:") {
		t.Fatalf("stderr = %q, want the nil plugin panic report", data)
	}
}

func TestPluginPanicReportFallsBackToStderr(t *testing.T) {
	// A plugin whose logger was never initialized must still report instead
	// of panicking inside the recovery path.
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldStderr := os.Stderr
	os.Stderr = writer
	defer func() { os.Stderr = oldStderr }()

	plugin := &Plugin{host: &panicHosted{method: "Program"}}
	if got := dispatchWithRecovery(plugin, opGetProgram, 0, 0, nil, 0); got != 0 {
		t.Fatalf("dispatchWithRecovery = %d, want 0", got)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "panic in goVST2Dispatch:") {
		t.Fatalf("stderr = %q, want the panic report", data)
	}
}
