package pluginhost

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/nyarla/plugwith/lib/vst2"
)

// Private dispatcher opcodes exposed by lib/vst2/testdata/plugin.c.
const (
	testOpEventCount     = 0x7009
	testOpEventType      = 0x700a
	testOpEventDelta     = 0x700b
	testOpEventData      = 0x700d
	testOpChunkIndex     = 0x7011
	testOpEditorOpen     = 0x7017
	testOpInputPropCall  = 0x7019
	testOpOutputPropCall = 0x701a
)

func buildVST2HostedFixture(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping native plugin build in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native fixture is not available on %s", runtime.GOOS)
	}
	cc := os.Getenv("CC")
	if cc == "" {
		cc = "cc"
	}
	ccPath, err := exec.LookPath(cc)
	if err != nil {
		t.Skipf("C compiler not available: %v", err)
	}
	out := filepath.Join(t.TempDir(), "plugin"+vst2.FileExtension)
	cmd := exec.Command(ccPath, "-shared", "-fPIC",
		"-I", filepath.Join("..", "..", "lib", "vst2", "include"),
		"-o", out,
		filepath.Join("..", "..", "lib", "vst2", "testdata", "plugin.c"))
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("failed to build fixture: %v\n%s", err, b)
	}
	return out
}

func TestOpenVST2HostedMetadata(t *testing.T) {
	path := buildVST2HostedFixture(t)
	hosted, err := openVST2Hosted(path, OpenOptions{SampleRate: 48000, BlockSize: 64})
	if err != nil {
		t.Fatalf("openVST2Hosted: %v", err)
	}
	defer hosted.Close()

	if got := hosted.Describe(); got.Name != "Shim Test" ||
		got.Vendor != "plugwith" ||
		got.Product != "lib/vst2 fixture" ||
		got.Version != 1234 ||
		got.UniqueID != 0x74736574 ||
		got.Category != int32(vst2.PluginCategoryEffect) ||
		got.Inputs != 2 || got.Outputs != 2 || got.IsInstrument {
		t.Fatalf("Describe = %+v", got)
	}
	if got := hosted.NumParams(); got != 2 {
		t.Fatalf("NumParams = %d, want 2", got)
	}
	if got := hosted.NumPrograms(); got != 2 {
		t.Fatalf("NumPrograms = %d, want 2", got)
	}
	if !hosted.CanReceiveMIDI() || !hosted.CanSendMIDI() {
		t.Errorf("MIDI support = receive:%v send:%v", hosted.CanReceiveMIDI(), hosted.CanSendMIDI())
	}
	if !hosted.SupportsDouble() {
		t.Error("SupportsDouble = false")
	}
	if hosted.HasEditor() {
		t.Error("HasEditor = true, want false because the fixture does not set the editor flag")
	}
}

func TestVST2HostedParameters(t *testing.T) {
	path := buildVST2HostedFixture(t)
	hosted, err := openVST2Hosted(path, OpenOptions{SampleRate: 48000, BlockSize: 64})
	if err != nil {
		t.Fatalf("openVST2Hosted: %v", err)
	}
	defer hosted.Close()

	info := hosted.ParamInfo(0)
	if info.Name != "Gain" || info.Unit != "dB" || info.Value != 0.5 ||
		!info.IntegerRange || info.MinInteger != 0 || info.MaxInteger != 100 ||
		!info.FloatSteps || info.Step != 0.01 || info.LargeStep != 0.1 {
		t.Errorf("ParamInfo(0) = %+v", info)
	}
	if got := hosted.ParamName(0); got != "Gain" {
		t.Errorf("ParamName(0) = %q", got)
	}
	if got := hosted.ParamLabel(0); got != "dB" {
		t.Errorf("ParamLabel(0) = %q", got)
	}
	if got := hosted.ParamDisplay(0); got != "0.50" {
		t.Errorf("ParamDisplay(0) = %q", got)
	}
	if !hosted.CanAutomate(0) {
		t.Error("CanAutomate(0) = false")
	}
	if hosted.CanAutomate(1) {
		t.Error("CanAutomate(1) = true")
	}

	if got := hosted.ParamValue(0); got != 0.5 {
		t.Errorf("ParamValue(0) = %v", got)
	}
	hosted.SetParamValue(0, 0.25)
	if got := hosted.ParamValue(0); got != 0.25 {
		t.Errorf("ParamValue(0) after set = %v", got)
	}
	hosted.SetParamValue(0, -1)
	if got := hosted.ParamValue(0); got != 0 {
		t.Errorf("ParamValue(0) after negative clamp = %v", got)
	}
	hosted.SetParamValue(0, 2)
	if got := hosted.ParamValue(0); got != 1 {
		t.Errorf("ParamValue(0) after positive clamp = %v", got)
	}

	second := hosted.ParamInfo(1)
	if !second.Switch || second.Short != "Mode" || second.StepCount != 1 {
		t.Errorf("ParamInfo(1) = %+v", second)
	}
}

func TestVST2HostedPrograms(t *testing.T) {
	path := buildVST2HostedFixture(t)
	hosted, err := openVST2Hosted(path, OpenOptions{SampleRate: 48000, BlockSize: 64})
	if err != nil {
		t.Fatalf("openVST2Hosted: %v", err)
	}
	defer hosted.Close()

	if got := hosted.Program(); got != 0 {
		t.Errorf("Program = %d, want 0", got)
	}
	if got := hosted.CurrentProgramName(); got != "Init" {
		t.Errorf("CurrentProgramName = %q", got)
	}
	if got := hosted.ProgramName(0); got != "Init" {
		t.Errorf("ProgramName(0) = %q", got)
	}
	if got := hosted.ProgramName(1); got != "Loud" {
		t.Errorf("ProgramName(1) = %q", got)
	}
	if got := hosted.ProgramName(9); got != "" {
		t.Errorf("ProgramName(9) = %q, want empty", got)
	}

	hosted.SetProgram(1)
	if got := hosted.Program(); got != 1 {
		t.Errorf("Program after SetProgram = %d", got)
	}
	if got := hosted.CurrentProgramName(); got != "Loud" {
		t.Errorf("CurrentProgramName after SetProgram = %q", got)
	}

	hosted.SetCurrentProgramName("Renamed")
	if got := hosted.CurrentProgramName(); got != "Renamed" {
		t.Errorf("CurrentProgramName after rename = %q", got)
	}
}

func TestVST2HostedChunks(t *testing.T) {
	path := buildVST2HostedFixture(t)
	hosted, err := openVST2Hosted(path, OpenOptions{SampleRate: 48000, BlockSize: 64})
	if err != nil {
		t.Fatalf("openVST2Hosted: %v", err)
	}
	defer hosted.Close()

	if got := string(hosted.GetChunk(false)); got != "initial" {
		t.Errorf("initial bank chunk = %q", got)
	}
	if err := hosted.SetChunk([]byte("BANK-DATA"), false); err != nil {
		t.Fatalf("SetChunk(bank): %v", err)
	}
	if got := string(hosted.GetChunk(false)); got != "BANK-DATA" {
		t.Errorf("bank chunk = %q", got)
	}
	if got := hosted.plugin().Dispatch(testOpChunkIndex, 0, 0, nil, 0); got != 0 {
		t.Errorf("bank chunk index = %d, want 0", got)
	}

	if err := hosted.SetChunk([]byte("PROGRAM-DATA"), true); err != nil {
		t.Fatalf("SetChunk(program): %v", err)
	}
	if got := string(hosted.GetChunk(true)); got != "PROGRAM-DATA" {
		t.Errorf("program chunk = %q", got)
	}
	if got := hosted.plugin().Dispatch(testOpChunkIndex, 0, 0, nil, 0); got != 1 {
		t.Errorf("program chunk index = %d, want 1", got)
	}

	if err := hosted.SetChunk(nil, false); err != nil {
		t.Fatalf("SetChunk(nil): %v", err)
	}
	if got := hosted.GetChunk(false); got != nil {
		t.Errorf("chunk after empty set = %q, want nil", got)
	}
}

func TestVST2HostedEditorAndPins(t *testing.T) {
	path := buildVST2HostedFixture(t)
	hosted, err := openVST2Hosted(path, OpenOptions{SampleRate: 48000, BlockSize: 64})
	if err != nil {
		t.Fatalf("openVST2Hosted: %v", err)
	}
	defer hosted.Close()

	width, height, ok := hosted.EditorRect()
	if !ok || width != 320 || height != 240 {
		t.Errorf("EditorRect = %d x %d, %v; want 320 x 240, true", width, height, ok)
	}
	if err := hosted.OpenEditor(0); err != nil {
		t.Errorf("OpenEditor: %v", err)
	}
	hosted.EditorIdle()
	hosted.CloseEditor()
	if got := hosted.plugin().Dispatch(testOpEditorOpen, 0, 0, nil, 0); got != 1 {
		t.Errorf("editor open calls = %d, want 1", got)
	}
	if hosted.EditorCanResize() {
		t.Error("EditorCanResize = true")
	}
	if _, _, ok := hosted.CheckEditorSize(0, 10); ok {
		t.Error("CheckEditorSize accepted a zero width")
	}
	if err := hosted.SetEditorSize(320, 240); err != nil {
		t.Errorf("SetEditorSize: %v", err)
	}
	if err := hosted.SetEditorSize(0, 240); err == nil {
		t.Error("SetEditorSize accepted a zero width")
	}

	// The fixture exposes two input and two output pins. This exercises the
	// lib/vst2 pin accessors through the migrated host adapter.
	plugin := hosted.plugin()
	if props, ok := plugin.InputProperties(0); !ok {
		t.Error("InputProperties(0) returned false")
	} else if string(props.Label[:len("Input 1")]) != "Input 1" {
		t.Errorf("input label = %q", string(props.Label[:]))
	}
	if _, ok := plugin.OutputProperties(1); !ok {
		t.Error("OutputProperties(1) returned false")
	}
	if got := plugin.Dispatch(testOpInputPropCall, 0, 0, nil, 0); got != 1 {
		t.Errorf("input property calls = %d, want 1", got)
	}
	if got := plugin.Dispatch(testOpOutputPropCall, 0, 0, nil, 0); got != 1 {
		t.Errorf("output property calls = %d, want 1", got)
	}
}

func TestVST2HostedProcessAndEvents(t *testing.T) {
	path := buildVST2HostedFixture(t)
	hosted, err := openVST2Hosted(path, OpenOptions{SampleRate: 48000, BlockSize: 64})
	if err != nil {
		t.Fatalf("openVST2Hosted: %v", err)
	}
	defer hosted.Close()

	hosted.SetSampleRate(48000)
	hosted.SetBlockSize(64)
	hosted.SetParamValue(0, 0.5)
	if err := hosted.Resume(); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	defer hosted.Suspend()

	in := [][]float32{make([]float32, 64), make([]float32, 64)}
	out := [][]float32{make([]float32, 64), make([]float32, 64)}
	for ch := range in {
		for i := range in[ch] {
			in[ch][i] = float32(ch*100 + i)
		}
	}
	if _, err := hosted.ProcessFloat(64, in, out, nil); err != nil {
		t.Fatalf("ProcessFloat: %v", err)
	}
	for ch := range out {
		for i := range out[ch] {
			want := float32(ch*100+i) * 0.5
			if out[ch][i] != want {
				t.Fatalf("float out[%d][%d] = %v, want %v", ch, i, out[ch][i], want)
			}
		}
	}

	doubleIn := [][]float64{make([]float64, 64), make([]float64, 64)}
	doubleOut := [][]float64{make([]float64, 64), make([]float64, 64)}
	for ch := range doubleIn {
		for i := range doubleIn[ch] {
			doubleIn[ch][i] = float64(ch*100 + i)
		}
	}
	if _, err := hosted.ProcessDouble(64, doubleIn, doubleOut, nil); err != nil {
		t.Fatalf("ProcessDouble: %v", err)
	}
	for ch := range doubleOut {
		for i := range doubleOut[ch] {
			want := float64(ch*100+i) * 0.5
			if doubleOut[ch][i] != want {
				t.Fatalf("double out[%d][%d] = %v, want %v", ch, i, doubleOut[ch][i], want)
			}
		}
	}

	// Send one MIDI event through the migrated event bridge. The fixture
	// records the events it receives in its private dispatcher.
	events := []MIDIEvent{{Frame: 3, Data: []byte{0x90, 60, 100}}}
	if _, err := hosted.ProcessFloat(64, in, out, events); err != nil {
		t.Fatalf("ProcessFloat with event: %v", err)
	}
	plugin := hosted.plugin()
	if got := plugin.Dispatch(testOpEventCount, 0, 0, nil, 0); got != 1 {
		t.Errorf("event count = %d, want 1", got)
	}
	if got := plugin.Dispatch(testOpEventType, 0, 0, nil, 0); got != 1 {
		t.Errorf("event type = %d, want 1", got)
	}
	if got := plugin.Dispatch(testOpEventDelta, 0, 0, nil, 0); got != 3 {
		t.Errorf("event delta = %d, want 3", got)
	}
	if got := plugin.Dispatch(testOpEventData, 0, 0, nil, 0); got != 0x643c90 {
		t.Errorf("event data = %#x", got)
	}
}

func TestVST2HostedReceiveEvents(t *testing.T) {
	hosted := &vst2Hosted{}
	midi := &vst2.MIDIEvent{DeltaFrames: 2, Data: [3]byte{0x90, 1, 2}}
	sysex := vst2.SysExData([]byte{0xf0, 0x7d, 0xf7})
	events := vst2.Events(midi, &vst2.SysExMIDIEvent{DeltaFrames: 4, SysExDump: sysex})
	defer events.Free()
	defer sysex.Free()

	hosted.receiveEvents(events)
	got := hosted.takeOutput()
	if len(got) != 2 {
		t.Fatalf("received events = %d, want 2", len(got))
	}
	if got[0].Frame != 2 || len(got[0].Data) != 3 || got[0].Data[0] != 0x90 {
		t.Errorf("MIDI event = %+v", got[0])
	}
	if got[1].Frame != 4 || len(got[1].Data) != 3 || got[1].Data[0] != 0xf0 {
		t.Errorf("SysEx event = %+v", got[1])
	}
	if again := hosted.takeOutput(); again != nil {
		t.Errorf("takeOutput returned %+v on the second call", again)
	}
}

func TestVST2HostedCloseIsIdempotent(t *testing.T) {
	path := buildVST2HostedFixture(t)
	hosted, err := openVST2Hosted(path, OpenOptions{SampleRate: 48000, BlockSize: 64})
	if err != nil {
		t.Fatalf("openVST2Hosted: %v", err)
	}
	if err := hosted.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := hosted.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}
