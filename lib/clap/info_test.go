package clap

import (
	"strings"
	"testing"
)

func TestAudioPortHelpers(t *testing.T) {
	t.Parallel()
	port := AudioPort{
		ID:           7,
		Name:         "Main In",
		ChannelCount: 2,
		PortType:     PortStereo,
		Flags:        AudioPortIsMain | AudioPortSupports64Bits | AudioPortPrefers64Bits | AudioPortRequiresCommonSampleSize,
		InPlacePair:  AudioPortInvalidID,
	}
	if !port.IsMain() || !port.Supports64Bit() || !port.Prefers64Bit() || !port.RequiresCommonSampleSize() {
		t.Fatalf("port flags = %#x", port.Flags)
	}
	if port.CanProcessInPlace() {
		t.Fatal("invalid in-place pair was reported as usable")
	}
	port.InPlacePair = 8
	if !port.CanProcessInPlace() {
		t.Fatal("valid in-place pair was not reported")
	}
	text := port.String()
	if !strings.Contains(text, "Main In") || !strings.Contains(text, "2 channels") {
		t.Fatalf("AudioPort.String = %q", text)
	}
	if got := (AudioPort{ChannelCount: 1}).String(); !strings.Contains(got, "1 channel") {
		t.Fatalf("mono description = %q", got)
	}
	if got := (AudioPort{ChannelCount: 0}).String(); !strings.Contains(got, "0 channels") {
		t.Fatalf("zero-channel description = %q", got)
	}
}

func TestNotePortHelpers(t *testing.T) {
	t.Parallel()
	port := NotePort{
		ID:                3,
		Name:              "Notes",
		SupportedDialects: NoteDialectCLAP | NoteDialectMIDI | NoteDialectMIDIMPE | NoteDialectMIDI2,
		PreferredDialect:  NoteDialectCLAP,
	}
	for _, dialect := range []uint32{NoteDialectCLAP, NoteDialectMIDI, NoteDialectMIDIMPE, NoteDialectMIDI2} {
		if !port.SupportsDialect(dialect) {
			t.Errorf("SupportsDialect(%#x) = false", dialect)
		}
	}
	if port.SupportsDialect(1 << 20) {
		t.Error("unknown dialect was accepted")
	}
	text := port.String()
	for _, want := range []string{"Notes", "clap", "midi", "midi-mpe", "midi2"} {
		if !strings.Contains(text, want) {
			t.Errorf("NotePort.String = %q, missing %q", text, want)
		}
	}
	if got := (NotePort{}).String(); !strings.Contains(got, "none") {
		t.Errorf("empty NotePort.String = %q", got)
	}
}

func TestInfoHelpers(t *testing.T) {
	t.Parallel()
	info := Info{Kind: KindInstrument}
	if !info.IsInstrument() {
		t.Fatal("IsInstrument = false")
	}
	info.Kind = KindEffect
	if info.IsInstrument() {
		t.Fatal("IsInstrument = true for an effect")
	}
	if got := FileNameOf("/tmp/plugins/gain.clap"); got != "gain.clap" {
		t.Fatalf("FileNameOf = %q", got)
	}
	original := Info{
		Features:    []string{"instrument"},
		AudioInputs: []AudioPort{{ID: 1}},
		Parameters:  []Parameter{{ID: 1}},
	}
	copied := copyInfo(original)
	copied.Features[0] = "changed"
	copied.AudioInputs[0].ID = 2
	copied.Parameters[0].ID = 2
	if original.Features[0] != "instrument" || original.AudioInputs[0].ID != 1 || original.Parameters[0].ID != 1 {
		t.Fatal("copyInfo shared slices with the original")
	}
}

func TestInstanceMetadataAndPorts(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{})
	if inst.CLAPVersion().String() != "1.2.10" {
		t.Fatalf("CLAPVersion = %s", inst.CLAPVersion())
	}
	if !inst.SupportsFloat() {
		t.Fatal("SupportsFloat = false")
	}
	if got := inst.AudioOutputs(); len(got) != 1 || got[0].Name != "Output" {
		t.Fatalf("AudioOutputs = %+v", got)
	}
	if got := inst.NoteOutputs(); len(got) != 1 || got[0].Name != "Note Out" {
		t.Fatalf("NoteOutputs = %+v", got)
	}
	if got := inst.ModulePath(); got == "" {
		t.Fatal("ModulePath is empty")
	}
	inputs := inst.AudioInputs()
	inputs[0].Name = "mutated"
	if inst.AudioInputs()[0].Name == "mutated" {
		t.Fatal("AudioInputs returned a shared slice")
	}
	_ = inst.Close()
	if inst.SupportsFloat() {
		t.Fatal("closed instance implements float processing")
	}
	if inst.AudioOutputs() != nil || inst.NoteOutputs() != nil {
		t.Fatal("closed instance returned output ports")
	}
}

func TestParameterFlagHelpers(t *testing.T) {
	t.Parallel()
	param := Parameter{Flags: ParamIsPeriodic | ParamIsModulatable | ParamRequiresProcess | ParamIsBypass}
	if !param.Periodic() || !param.Modulatable() || !param.RequiresProcess() || !param.IsBypass() {
		t.Fatalf("parameter helpers = %+v", param)
	}
	names := param.FlagNames()
	for _, want := range []string{"periodic", "bypass", "modulatable", "requires-process"} {
		found := false
		for _, name := range names {
			if name == want {
				found = true
			}
		}
		if !found {
			t.Errorf("FlagNames = %v, missing %q", names, want)
		}
	}
}
