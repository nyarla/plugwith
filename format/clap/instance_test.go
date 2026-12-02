package clap

import (
	"math"
	"path/filepath"
	"testing"
	"time"
)

func TestOpenScansPorts(t *testing.T) {
	path := buildSource(t, filepath.Join("testdata", "gain.c"))

	inst, err := Open(path, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	if inst.Info.PluginName != "Gain" {
		t.Errorf("PluginName = %q", inst.Info.PluginName)
	}
	if inst.Info.Details.ID != "jp.nyarla.plugwith.gain" {
		t.Errorf("ID = %q", inst.Info.Details.ID)
	}
	inputs := inst.AudioInputs()
	outputs := inst.AudioOutputs()
	if len(inputs) != 1 || len(outputs) != 1 {
		t.Fatalf("ports = %d in / %d out, want 1 / 1", len(inputs), len(outputs))
	}
	if inputs[0].ChannelCount != 2 || outputs[0].ChannelCount != 2 {
		t.Errorf("channel counts = %d / %d", inputs[0].ChannelCount, outputs[0].ChannelCount)
	}
	if inputs[0].Name != "Input" || outputs[0].PortType != "stereo" {
		t.Errorf("port info = %+v / %+v", inputs[0], outputs[0])
	}
	if inst.Info.Inputs == nil || *inst.Info.Inputs != 2 {
		t.Errorf("Info.Inputs = %v", inst.Info.Inputs)
	}
	if len(inst.NoteInputs()) != 0 || len(inst.NoteOutputs()) != 0 {
		t.Errorf("note ports = %d / %d", len(inst.NoteInputs()), len(inst.NoteOutputs()))
	}
}

func TestOpenRejectsUnknownID(t *testing.T) {
	path := buildSource(t, filepath.Join("testdata", "gain.c"))
	if _, err := Open(path, OpenOptions{PluginID: "not.there"}); err == nil {
		t.Fatal("Open accepted an unknown plugin id")
	}
}

func TestProcessCopiesAudio(t *testing.T) {
	path := buildSource(t, filepath.Join("testdata", "gain.c"))

	inst, err := Open(path, OpenOptions{SampleRate: 48000, MinFrames: 1, MaxFrames: 512})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	if err := inst.Activate(48000, 1, 512); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	if err := inst.StartProcessing(); err != nil {
		t.Fatalf("StartProcessing: %v", err)
	}

	const frames = 128
	inL := make([]float32, frames)
	inR := make([]float32, frames)
	outL := make([]float32, frames)
	outR := make([]float32, frames)
	for i := 0; i < frames; i++ {
		inL[i] = float32(i) / frames
		inR[i] = -float32(i) / frames
	}

	result, err := inst.Process(ProcessFrame{
		Frames:  frames,
		Inputs:  [][]float32{inL, inR},
		Outputs: [][]float32{outL, outR},
		Events: []MIDIEvent{
			{Frame: 10, Data: []byte{0x90, 60, 100}},
			{Frame: 20, Data: []byte{0x80, 60, 0}},
			{Frame: 30, Data: []byte{0xF0, 0x7D, 0x01, 0xF7}},
		},
	})
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if result.Status != 1 {
		t.Errorf("Status = %d, want CLAP_PROCESS_CONTINUE", result.Status)
	}
	for i := 0; i < frames; i++ {
		if math.Abs(float64(outL[i]-inL[i])) > 1e-6 {
			t.Fatalf("outL[%d] = %v, want %v", i, outL[i], inL[i])
		}
		if math.Abs(float64(outR[i]-inR[i])) > 1e-6 {
			t.Fatalf("outR[%d] = %v, want %v", i, outR[i], inR[i])
		}
	}
	if len(result.Events) != 3 {
		t.Fatalf("events = %v, want 3", result.Events)
	}
	if result.Events[0].Frame != 10 || result.Events[1].Frame != 20 || result.Events[2].Frame != 30 {
		t.Errorf("event frames = %d / %d / %d",
			result.Events[0].Frame, result.Events[1].Frame, result.Events[2].Frame)
	}
	if string(result.Events[0].Data) != string([]byte{0x90, 60, 100}) {
		t.Errorf("event data = %v", result.Events[0].Data)
	}
	if string(result.Events[2].Data) != string([]byte{0xF0, 0x7D, 0x01, 0xF7}) {
		t.Errorf("sysex data = %v", result.Events[2].Data)
	}
}

func TestProcessStartsProcessing(t *testing.T) {
	path := buildSource(t, filepath.Join("testdata", "gain.c"))

	inst, err := Open(path, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	if err := inst.Activate(48000, 1, 8); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	// Do not call StartProcessing: the first audio-thread process cycle must
	// do it, matching the CLAP start_processing thread requirement.
	in := make([]float32, 1)
	out := make([][]float32, 2)
	out[0] = make([]float32, 1)
	out[1] = make([]float32, 1)
	if _, err := inst.Process(ProcessFrame{
		Frames:  1,
		Inputs:  [][]float32{in, in},
		Outputs: out,
	}); err != nil {
		t.Fatalf("Process: %v", err)
	}
	if !inst.IsProcessing() {
		t.Fatal("Process did not start plugin processing")
	}
}

func TestProcessSplitsLargeBlocks(t *testing.T) {
	path := buildSource(t, filepath.Join("testdata", "gain.c"))

	inst, err := Open(path, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	// Activate with a small maximum so the process call has to be split.
	if err := inst.Activate(44100, 1, 64); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	if err := inst.StartProcessing(); err != nil {
		t.Fatalf("StartProcessing: %v", err)
	}

	const frames = 200
	makeChannels := func(value float32) [][]float32 {
		channels := make([][]float32, 2)
		for ch := range channels {
			channels[ch] = make([]float32, frames)
			for i := range channels[ch] {
				channels[ch][i] = value
			}
		}
		return channels
	}
	in := makeChannels(0.25)
	out := makeChannels(0)

	result, err := inst.Process(ProcessFrame{
		Frames:  frames,
		Inputs:  in,
		Outputs: out,
		Events:  []MIDIEvent{{Frame: 100, Data: []byte{0xB0, 7, 64}}},
	})
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	for ch := 0; ch < 2; ch++ {
		for i, sample := range out[ch] {
			if sample != 0.25 {
				t.Fatalf("out[%d][%d] = %v", ch, i, sample)
			}
		}
	}
	if result.Status != 1 {
		t.Errorf("Status = %d", result.Status)
	}
	if len(result.Events) != 1 || result.Events[0].Frame != 100 {
		t.Errorf("events = %+v", result.Events)
	}
	if inst.steadyTime != frames {
		t.Errorf("steadyTime = %d, want %d", inst.steadyTime, frames)
	}
}

func TestProcessRequiresProcessingState(t *testing.T) {
	path := buildSource(t, filepath.Join("testdata", "gain.c"))

	inst, err := Open(path, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	out := make([]float32, 8)
	_, err = inst.Process(ProcessFrame{
		Frames:  8,
		Inputs:  [][]float32{out, out},
		Outputs: [][]float32{out, out},
	})
	if err == nil {
		t.Fatal("Process succeeded before Activate")
	}
}

func TestHostCallbackRequest(t *testing.T) {
	path := buildSource(t, filepath.Join("testdata", "gain.c"))

	inst, err := Open(path, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	if requests := inst.TakeRequests(); requests != (Requests{}) {
		t.Errorf("requests = %+v, want none", requests)
	}
}

func TestOpenScansNotePorts(t *testing.T) {
	path := buildSource(t, filepath.Join("testdata", "gain.c"), "-DPLUGWITH_NOTE_PORTS")

	inst, err := Open(path, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	inputs := inst.NoteInputs()
	outputs := inst.NoteOutputs()
	if len(inputs) != 1 || len(outputs) != 1 {
		t.Fatalf("note ports = %d in / %d out, want 1 / 1", len(inputs), len(outputs))
	}
	if inputs[0].SupportedDialects&NoteDialectMIDI == 0 {
		t.Errorf("SupportedDialects = %#x", inputs[0].SupportedDialects)
	}
	if inputs[0].PreferredDialect != NoteDialectMIDI {
		t.Errorf("PreferredDialect = %#x", inputs[0].PreferredDialect)
	}
	if inputs[0].Name != "Note In" || outputs[0].Name != "Note Out" {
		t.Errorf("names = %q / %q", inputs[0].Name, outputs[0].Name)
	}
}

func TestGUIHostRequests(t *testing.T) {
	path := buildSource(t, filepath.Join("testdata", "gain.c"), "-DPLUGWITH_GUI")

	inst, err := Open(path, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	if !inst.HasGUI() || !inst.Info.HasEditor {
		t.Fatal("plugin GUI was not detected")
	}
	if !inst.GUISupported(GUIApiX11, false) {
		t.Fatal("plugin does not support the embedded X11 GUI")
	}
	if inst.GUISupported("wayland", false) {
		t.Fatal("plugin unexpectedly supports Wayland")
	}
	if err := inst.CreateGUI(GUIApiX11, false); err != nil {
		t.Fatalf("CreateGUI: %v", err)
	}
	defer inst.DestroyGUI()

	if width, height, ok := inst.GUISize(); !ok || width != 320 || height != 240 {
		t.Errorf("GUISize = %d x %d, %v", width, height, ok)
	}
	if !inst.CanResizeGUI() {
		t.Error("CanResizeGUI = false")
	}
	if width, height, ok := inst.AdjustGUISize(50, 50); !ok || width != 100 || height != 80 {
		t.Errorf("AdjustGUISize = %d x %d, %v", width, height, ok)
	}
	if err := inst.SetGUIParent(GUIApiX11, 0x1234); err != nil {
		t.Errorf("SetGUIParent: %v", err)
	}
	if err := inst.SetGUISize(640, 480); err != nil {
		t.Errorf("SetGUISize: %v", err)
	}
	if err := inst.ShowGUI(); err != nil {
		t.Fatalf("ShowGUI: %v", err)
	}

	requests := inst.TakeGUIRequests()
	if !requests.Resize || requests.Width != 640 || requests.Height != 480 {
		t.Errorf("GUI requests = %+v, want resize to 640x480", requests)
	}
	if requests = inst.TakeGUIRequests(); requests != (GUIRequests{}) {
		t.Errorf("requests were not cleared: %+v", requests)
	}
	if err := inst.HideGUI(); err != nil {
		t.Errorf("HideGUI: %v", err)
	}
}

func TestHostTimerSupport(t *testing.T) {
	path := buildSource(t, filepath.Join("testdata", "gain.c"), "-DPLUGWITH_TIMER")

	inst, err := Open(path, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	// The fixture registers a timer in init and writes the number of
	// on_timer calls into the first output sample.
	time.Sleep(20 * time.Millisecond)
	inst.FireTimers()
	inst.FireTimers()

	if err := inst.Activate(48000, 1, 8); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	if err := inst.StartProcessing(); err != nil {
		t.Fatalf("StartProcessing: %v", err)
	}

	in := make([]float32, 1)
	out := make([][]float32, 2)
	out[0] = make([]float32, 1)
	out[1] = make([]float32, 1)
	if _, err := inst.Process(ProcessFrame{
		Frames:  1,
		Inputs:  [][]float32{in, in},
		Outputs: out,
	}); err != nil {
		t.Fatalf("Process: %v", err)
	}
	if out[0][0] <= 0 {
		t.Fatal("plugin timer callback was not delivered")
	}
}
