package pluginhost

import (
	"runtime"
	"testing"
)

func TestVST3HostedFlattensBuses(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	host, err := newVST3Hosted(buildVST3MultiBusFixture(t), "", OpenOptions{
		SampleRate: 48000,
		BlockSize:  64,
	})
	if err != nil {
		t.Fatalf("newVST3Hosted: %v", err)
	}
	defer host.Close()

	desc := host.Describe()
	// The fixture exposes main 2ch + aux 1ch audio inputs and 2ch audio
	// outputs across several buses. Hosted has no bus vocabulary, so the
	// wrapper sees only the flattened totals.
	if desc.Inputs != 3 || desc.Outputs != 2 {
		t.Errorf("flattened I/O = %d/%d, want 3/2", desc.Inputs, desc.Outputs)
	}
	if !host.CanReceiveMIDI() || !host.CanSendMIDI() {
		t.Errorf("flattened MIDI = receive:%v send:%v, want both", host.CanReceiveMIDI(), host.CanSendMIDI())
	}
}
