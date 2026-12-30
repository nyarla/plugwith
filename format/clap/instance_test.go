package clap

import (
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nyarla/plugwith/host"
	core "github.com/nyarla/plugwith/lib/clap"
)

func TestOpenInfo(t *testing.T) {
	t.Parallel()
	path := fixtureModule(t, "gain")
	inst, err := Open(path, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	abs, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	info := inst.Info
	if info.Path != abs {
		t.Errorf("Path = %q, want %q", info.Path, abs)
	}
	if info.FileName != "gain.clap" {
		t.Errorf("FileName = %q", info.FileName)
	}
	if info.Format != Format {
		t.Errorf("Format = %q", info.Format)
	}
	if info.PluginName != "Gain" || info.Vendor != "nyarla" || info.Version != "1.2.3" {
		t.Errorf("identity = %+v", info)
	}
	if info.ProductName != "" {
		t.Errorf("ProductName = %q, want empty", info.ProductName)
	}
	if info.Kind != host.KindEffect {
		t.Errorf("Kind = %q", info.Kind)
	}
	if info.Inputs == nil || *info.Inputs != 2 {
		t.Errorf("Inputs = %v", info.Inputs)
	}
	if info.Outputs == nil || *info.Outputs != 2 {
		t.Errorf("Outputs = %v", info.Outputs)
	}
	if info.MIDIInputChannels == nil || *info.MIDIInputChannels != 1 {
		t.Errorf("MIDIInputChannels = %v", info.MIDIInputChannels)
	}
	if info.MIDIOutputChannels == nil || *info.MIDIOutputChannels != 1 {
		t.Errorf("MIDIOutputChannels = %v", info.MIDIOutputChannels)
	}
	if info.NumParams == nil || *info.NumParams != 10 {
		t.Errorf("NumParams = %v", info.NumParams)
	}
	if info.NumPrograms != nil {
		t.Errorf("NumPrograms = %v, want nil", *info.NumPrograms)
	}
	if !info.HasEditor {
		t.Error("HasEditor = false")
	}
	if info.Details.ID != "jp.nyarla.plugwith.gain" || info.Details.CLAPVersion != "1.2.10" {
		t.Errorf("Details = %+v", info.Details)
	}
}

func TestOpenAudioAndNotePorts(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	inputs, outputs := inst.AudioInputs(), inst.AudioOutputs()
	if len(inputs) != 1 || len(outputs) != 1 {
		t.Fatalf("audio ports = %d/%d", len(inputs), len(outputs))
	}
	if inputs[0].ID != 1 || inputs[0].Name != "Input" || inputs[0].ChannelCount != 2 {
		t.Errorf("input port = %+v", inputs[0])
	}
	if inputs[0].PortType != core.PortStereo || !inputs[0].IsMain() || !inputs[0].Supports64Bit() {
		t.Errorf("input flags/type = %+v", inputs[0])
	}
	if outputs[0].ID != 100 || outputs[0].Name != "Output" || outputs[0].ChannelCount != 2 {
		t.Errorf("output port = %+v", outputs[0])
	}
	if inputs[0].CanProcessInPlace() || outputs[0].CanProcessInPlace() {
		t.Error("fixture unexpectedly advertises in-place processing")
	}

	noteIn, noteOut := inst.NoteInputs(), inst.NoteOutputs()
	if len(noteIn) != 1 || len(noteOut) != 1 {
		t.Fatalf("note ports = %d/%d", len(noteIn), len(noteOut))
	}
	if noteIn[0].ID != 10 || noteIn[0].Name != "Note In" {
		t.Errorf("note input = %+v", noteIn[0])
	}
	if noteOut[0].ID != 11 || noteOut[0].Name != "Note Out" {
		t.Errorf("note output = %+v", noteOut[0])
	}
	if !noteIn[0].SupportsDialect(NoteDialectCLAP) ||
		!noteIn[0].SupportsDialect(NoteDialectMIDI) ||
		!noteIn[0].SupportsDialect(NoteDialectMIDIMPE) ||
		!noteIn[0].SupportsDialect(NoteDialectMIDI2) {
		t.Errorf("dialects = %#x", noteIn[0].SupportedDialects)
	}
	if noteIn[0].PreferredDialect != NoteDialectMIDI {
		t.Errorf("preferred dialect = %#x", noteIn[0].PreferredDialect)
	}
}

func TestOpenMultiPort(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain-multi"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	inputs, outputs := inst.AudioInputs(), inst.AudioOutputs()
	if len(inputs) != 2 || len(outputs) != 2 {
		t.Fatalf("audio ports = %d/%d", len(inputs), len(outputs))
	}
	if inputs[0].ChannelCount != 2 || inputs[1].ChannelCount != 1 {
		t.Errorf("input channels = %d/%d", inputs[0].ChannelCount, inputs[1].ChannelCount)
	}
	if outputs[0].ChannelCount != 2 || outputs[1].ChannelCount != 1 {
		t.Errorf("output channels = %d/%d", outputs[0].ChannelCount, outputs[1].ChannelCount)
	}
	if inst.Info.Inputs == nil || *inst.Info.Inputs != 3 {
		t.Errorf("Info.Inputs = %v", inst.Info.Inputs)
	}
	if inst.Info.Outputs == nil || *inst.Info.Outputs != 3 {
		t.Errorf("Info.Outputs = %v", inst.Info.Outputs)
	}
}

func TestOpenRelativePath(t *testing.T) {
	t.Parallel()
	path := fixtureModule(t, "gain")
	cwd, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(cwd, path)
	if err != nil {
		t.Fatal(err)
	}
	inst, err := Open(rel, OpenOptions{})
	if err != nil {
		t.Fatalf("Open(%q): %v", rel, err)
	}
	defer inst.Close()
	abs, err := filepath.Abs(rel)
	if err != nil {
		t.Fatal(err)
	}
	if inst.Info.Path != abs {
		t.Errorf("Path = %q, want %q", inst.Info.Path, abs)
	}
	if inst.Info.FileName != "gain.clap" {
		t.Errorf("FileName = %q", inst.Info.FileName)
	}
}

func TestOpenBundledSelection(t *testing.T) {
	t.Parallel()
	path := fixtureModule(t, "gain-bundled")

	byIndex, err := Open(path, OpenOptions{})
	if err != nil {
		t.Fatalf("Open default: %v", err)
	}
	if byIndex.Info.PluginName != "Gain" {
		t.Errorf("default plugin = %q, want Gain (index 0)", byIndex.Info.PluginName)
	}
	_ = byIndex.Close()

	second, err := Open(path, OpenOptions{PluginIndex: 1})
	if err != nil {
		t.Fatalf("Open index 1: %v", err)
	}
	if second.Info.PluginName != "Synth" || second.Info.Kind != host.KindInstrument {
		t.Errorf("index 1 = %q (%q)", second.Info.PluginName, second.Info.Kind)
	}
	_ = second.Close()

	byID, err := Open(path, OpenOptions{PluginID: "jp.nyarla.plugwith.synth"})
	if err != nil {
		t.Fatalf("Open by ID: %v", err)
	}
	if byID.Info.PluginName != "Synth" {
		t.Errorf("plugin = %q", byID.Info.PluginName)
	}
	_ = byID.Close()

	// PluginID wins over PluginIndex, as it did before the migration.
	preferredID, err := Open(path, OpenOptions{
		PluginID:    "jp.nyarla.plugwith.synth",
		PluginIndex: 99,
	})
	if err != nil {
		t.Fatalf("Open by ID with index: %v", err)
	}
	if preferredID.Info.PluginName != "Synth" {
		t.Errorf("plugin = %q", preferredID.Info.PluginName)
	}
	_ = preferredID.Close()

	if _, err := Open(path, OpenOptions{PluginIndex: 2}); err == nil {
		t.Error("Open accepted an out-of-range plugin index")
	}
	if _, err := Open(path, OpenOptions{PluginIndex: -1}); err == nil {
		t.Error("Open accepted a negative plugin index")
	}
	_, err = Open(path, OpenOptions{PluginID: "not.there"})
	if err == nil {
		t.Fatal("Open accepted an unknown plugin ID")
	}
	if !errors.Is(err, core.ErrPluginNotFound) {
		t.Errorf("unknown ID error = %v, want ErrPluginNotFound", err)
	}
}

func TestOpenIndexUsesUsableDescriptors(t *testing.T) {
	t.Parallel()
	path := fixtureModule(t, "gain-bundled-broken")
	// Index 0 is the only usable descriptor. The broken raw factory entry
	// does not occupy an index.
	first, err := Open(path, OpenOptions{PluginIndex: 0})
	if err != nil {
		t.Fatalf("Open index 0: %v", err)
	}
	if first.Info.PluginName != "Gain" {
		t.Errorf("plugin = %q", first.Info.PluginName)
	}
	_ = first.Close()
	if _, err := Open(path, OpenOptions{PluginIndex: 1}); err == nil {
		t.Fatal("Open accepted the broken second descriptor")
	}
	if _, err := Open(path, OpenOptions{PluginID: "jp.nyarla.plugwith.broken"}); err == nil {
		t.Fatal("Open accepted the broken plugin ID")
	}
}

func TestOpenErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		path string
		kind error
	}{
		{name: "missing", path: filepath.Join(t.TempDir(), "missing.clap")},
		{name: "text", path: writeTextFile(t, "not a plugin"), kind: core.ErrNotCLAP},
		{name: "directory", path: t.TempDir(), kind: core.ErrNotCLAP},
		{name: "no entry", path: fixtureModule(t, "noentry"), kind: core.ErrNotCLAP},
		{name: "no factory", path: fixtureModule(t, "badfactory"), kind: core.ErrNotCLAP},
		{name: "bad entry init", path: fixtureModule(t, "gain-badentry")},
		{name: "bad plugin init", path: fixtureModule(t, "gain-badinit")},
		{name: "null create", path: fixtureModule(t, "nullcreate"), kind: core.ErrPluginNotFound},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			inst, err := Open(test.path, OpenOptions{})
			if err == nil {
				_ = inst.Close()
				t.Fatal("Open succeeded")
			}
			if test.kind != nil && !errors.Is(err, test.kind) {
				t.Errorf("error = %v, want %v", err, test.kind)
			}
		})
	}
}

func TestOpenDebug(t *testing.T) {
	t.Parallel()
	var lines []string
	inst, err := Open(uniqueFixtureModule(t, "gain"), OpenOptions{Debug: func(line string) {
		lines = append(lines, line)
	}})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	joined := strings.Join(lines, "\n")
	for _, want := range []string{"loaded CLAP library", "clap factory", "clap ports"} {
		if !strings.Contains(joined, want) {
			t.Errorf("debug output does not contain %q:\n%s", want, joined)
		}
	}
}

func TestOpenDefaultsAndActivate(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	if got := inst.SampleRate(); got != defaultOpenSampleRate {
		t.Errorf("SampleRate after Open = %v, want %v", got, defaultOpenSampleRate)
	}
	if err := inst.Activate(0, 0, 0); err != nil {
		t.Fatalf("Activate with defaults: %v", err)
	}
	if got := inst.SampleRate(); got != defaultOpenSampleRate {
		t.Errorf("SampleRate = %v", got)
	}
	if err := inst.Activate(48000, 1, 64); err == nil {
		t.Fatal("Activate succeeded while already active")
	}
	inst.Deactivate()
	if err := inst.Activate(48000, 1, 64); err != nil {
		t.Fatalf("reactivate: %v", err)
	}
	if got := inst.SampleRate(); got != 48000 {
		t.Errorf("SampleRate = %v", got)
	}
}

func TestOpenNoParams(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain-noparams"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	if inst.Info.NumParams == nil || *inst.Info.NumParams != 0 {
		t.Errorf("NumParams = %v", inst.Info.NumParams)
	}
	if count := inst.ParameterCount(); count != 0 {
		t.Errorf("ParameterCount = %d", count)
	}
	if _, ok := inst.ParameterInfo(0); ok {
		t.Error("ParameterInfo succeeded without clap.params")
	}
	if value, ok := inst.ParameterValue(1); ok || value != 0 {
		t.Errorf("ParameterValue = %v (%v)", value, ok)
	}
	if text := inst.ParameterText(1, 0); text != "" {
		t.Errorf("ParameterText = %q", text)
	}
}

func TestOpenNoGUI(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain-nogui"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	if inst.Info.HasEditor {
		t.Error("Info.HasEditor = true")
	}
	if inst.HasGUI() {
		t.Error("HasGUI = true")
	}
	if err := inst.CreateGUI(GUIApiX11, false); err == nil {
		t.Error("CreateGUI succeeded without clap.gui")
	}
}

func TestOpenNoAudio(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain-noaudio"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	if inst.Info.Inputs == nil || *inst.Info.Inputs != 0 {
		t.Errorf("Inputs = %v", inst.Info.Inputs)
	}
	if len(inst.AudioInputs()) != 0 || len(inst.AudioOutputs()) != 0 {
		t.Errorf("audio ports = %d/%d", len(inst.AudioInputs()), len(inst.AudioOutputs()))
	}
	if err := inst.Activate(48000, 1, 64); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	if _, err := inst.Process(ProcessFrame{Frames: 16}); err != nil {
		t.Fatalf("Process without audio: %v", err)
	}
}

func TestCloseIsIdempotent(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := inst.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := inst.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if err := inst.Activate(48000, 1, 64); err == nil {
		t.Error("Activate succeeded after Close")
	}
	if err := inst.StartProcessing(); err == nil {
		t.Error("StartProcessing succeeded after Close")
	}
	if inst.IsProcessing() {
		t.Error("IsProcessing = true after Close")
	}
	if inst.ParameterCount() != 0 {
		t.Error("ParameterCount != 0 after Close")
	}
	if _, ok := inst.ParameterInfo(0); ok {
		t.Error("ParameterInfo succeeded after Close")
	}
	if _, ok := inst.ParameterValue(1); ok {
		t.Error("ParameterValue succeeded after Close")
	}
	if inst.ParameterText(1, 0) != "" {
		t.Error("ParameterText succeeded after Close")
	}
	if inst.HasGUI() {
		t.Error("HasGUI = true after Close")
	}
	if _, _, ok := inst.GUISize(); ok {
		t.Error("GUISize succeeded after Close")
	}
	if requests := inst.TakeRequests(); !requests.Empty() {
		t.Errorf("TakeRequests = %+v after Close", requests)
	}
	if requests := inst.TakeGUIRequests(); requests != (GUIRequests{}) {
		t.Errorf("TakeGUIRequests = %+v after Close", requests)
	}
	if inst.AudioInputs() != nil || inst.AudioOutputs() != nil {
		t.Error("AudioInputs/AudioOutputs returned data after Close")
	}
	inst.Deactivate()
	inst.StopProcessing()
	inst.Reset()
	inst.OnMainThread()
	inst.FireTimers()
	inst.DestroyGUI()
	inst.QueueParameter(1, 1)
	if inst.Info == nil || inst.Info.PluginName != "Gain" {
		t.Error("Info was discarded by Close")
	}
}

func TestNilInstance(t *testing.T) {
	t.Parallel()
	var inst *Instance
	if err := inst.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	if inst.AudioInputs() != nil || inst.AudioOutputs() != nil ||
		inst.NoteInputs() != nil || inst.NoteOutputs() != nil {
		t.Error("port method returned data on a nil receiver")
	}
	if inst.SampleRate() != 0 {
		t.Error("SampleRate != 0")
	}
	if err := inst.Activate(48000, 1, 64); err == nil {
		t.Error("Activate succeeded")
	}
	inst.Deactivate()
	if inst.IsProcessing() {
		t.Error("IsProcessing = true")
	}
	if err := inst.StartProcessing(); err == nil {
		t.Error("StartProcessing succeeded")
	}
	inst.StopProcessing()
	inst.Reset()
	if _, err := inst.Process(ProcessFrame{}); err == nil {
		t.Error("Process succeeded")
	}
	inst.OnMainThread()
	inst.FireTimers()
	if requests := inst.TakeRequests(); !requests.Empty() {
		t.Errorf("TakeRequests = %+v", requests)
	}
	inst.QueueParameter(1, 1)
	leave := inst.EnterAudioThread()
	leave()
	if inst.ParameterCount() != 0 {
		t.Error("ParameterCount != 0")
	}
	if _, ok := inst.ParameterInfo(0); ok {
		t.Error("ParameterInfo succeeded")
	}
	if _, ok := inst.ParameterValue(1); ok {
		t.Error("ParameterValue succeeded")
	}
	if inst.ParameterText(1, 0) != "" {
		t.Error("ParameterText != empty")
	}
	if inst.HasGUI() {
		t.Error("HasGUI = true")
	}
	if _, _, ok := inst.GUIPreferredAPI(); ok {
		t.Error("GUIPreferredAPI succeeded")
	}
	if inst.GUISupported(GUIApiX11, false) {
		t.Error("GUISupported = true")
	}
	if err := inst.CreateGUI(GUIApiX11, false); err == nil {
		t.Error("CreateGUI succeeded")
	}
	inst.DestroyGUI()
	if inst.SetGUIScale(1) {
		t.Error("SetGUIScale = true")
	}
	if _, _, ok := inst.GUISize(); ok {
		t.Error("GUISize succeeded")
	}
	if inst.CanResizeGUI() {
		t.Error("CanResizeGUI = true")
	}
	if _, _, ok := inst.AdjustGUISize(10, 10); ok {
		t.Error("AdjustGUISize succeeded")
	}
	if err := inst.SetGUISize(10, 10); err == nil {
		t.Error("SetGUISize succeeded")
	}
	if err := inst.SetGUIParent(GUIApiX11, 1); err == nil {
		t.Error("SetGUIParent succeeded")
	}
	if err := inst.SetGUITransient(GUIApiX11, 1); err == nil {
		t.Error("SetGUITransient succeeded")
	}
	inst.SuggestGUITitle("title")
	if err := inst.ShowGUI(); err == nil {
		t.Error("ShowGUI succeeded")
	}
	if err := inst.HideGUI(); err == nil {
		t.Error("HideGUI succeeded")
	}
	if requests := inst.TakeGUIRequests(); requests != (GUIRequests{}) {
		t.Errorf("TakeGUIRequests = %+v", requests)
	}
}

func TestTimersAndMainThread(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	inst.TakeRequests()

	inst.OnMainThread()
	if value, ok := inst.ParameterValue(10); !ok || value != 1 {
		t.Errorf("main thread calls = %v (%v)", value, ok)
	}

	time.Sleep(25 * time.Millisecond)
	inst.FireTimers()
	if value, ok := inst.ParameterValue(5); !ok || value <= 0 {
		t.Errorf("timer ticks = %v (%v)", value, ok)
	}
	requests := inst.TakeRequests()
	if !requests.Callback {
		t.Errorf("timer did not request a host callback: %+v", requests)
	}
}

func TestEnterAudioThread(t *testing.T) {
	t.Parallel()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	inst, err := Open(fixtureModule(t, "gain"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	if err := inst.Activate(48000, 1, 64); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	inst.TakeRequests()

	leave := inst.EnterAudioThread()
	_, err = inst.Process(ProcessFrame{
		Frames:  16,
		Inputs:  makeChannels(2, 16),
		Outputs: makeChannels(2, 16),
	})
	leave()
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	flags, ok := inst.ParameterValue(6)
	if !ok {
		t.Fatal("cannot read host flags")
	}
	const audioThreadBit = 1 << 2
	if int(flags)&audioThreadBit == 0 {
		t.Errorf("clap.thread-check did not see the audio thread: %#x", int(flags))
	}
}

func makeChannels(channels, frames int) [][]float32 {
	out := make([][]float32, channels)
	for channel := range out {
		out[channel] = make([]float32, frames)
	}
	return out
}

func TestActivateUsesOpenOptionsDefaults(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain"), OpenOptions{SampleRate: 48000, MinFrames: 32, MaxFrames: 128})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	if err := inst.Activate(0, 0, 0); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	if got := inst.SampleRate(); got != 48000 {
		t.Errorf("SampleRate = %v, want the OpenOptions value 48000", got)
	}
}
