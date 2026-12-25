package pluginhost

import (
	"strings"
	"testing"
	"unsafe"

	"github.com/nyarla/plugwith/lib/vst2"
)

func TestVST2HostedEditorOpenFailure(t *testing.T) {
	path := buildVST2HostedFixture(t)
	t.Setenv("PW_TEST_OVERRIDE", "1")
	t.Setenv("PW_TEST_REJECT_EDIT", "1")

	hosted, err := openVST2Hosted(path, OpenOptions{SampleRate: 48000, BlockSize: 64})
	if err != nil {
		t.Fatalf("openVST2Hosted: %v", err)
	}
	defer hosted.Close()

	err = hosted.OpenEditor(0)
	if err == nil || !strings.Contains(err.Error(), "effEditOpen") {
		t.Fatalf("OpenEditor error = %v, want an effEditOpen failure", err)
	}
}

func TestVST2HostedSetChunkFailure(t *testing.T) {
	path := buildVST2HostedFixture(t)
	t.Setenv("PW_TEST_OVERRIDE", "1")
	t.Setenv("PW_TEST_REJECT_SET_CHUNK", "1")

	hosted, err := openVST2Hosted(path, OpenOptions{SampleRate: 48000, BlockSize: 64})
	if err != nil {
		t.Fatalf("openVST2Hosted: %v", err)
	}
	defer hosted.Close()

	err = hosted.SetChunk([]byte("BANK-DATA"), false)
	if err == nil || !strings.Contains(err.Error(), "did not retain") {
		t.Fatalf("SetChunk error = %v, want a refusal", err)
	}
}

func TestVST2HostedSetChunkWithoutChunkSupport(t *testing.T) {
	path := buildVST2HostedFixture(t)
	t.Setenv("PW_TEST_OVERRIDE", "1")
	t.Setenv("PW_TEST_NO_CHUNKS", "1")

	hosted, err := openVST2Hosted(path, OpenOptions{SampleRate: 48000, BlockSize: 64})
	if err != nil {
		t.Fatalf("openVST2Hosted: %v", err)
	}
	defer hosted.Close()

	err = hosted.SetChunk([]byte("BANK-DATA"), false)
	if err == nil || !strings.Contains(err.Error(), "does not support") {
		t.Fatalf("SetChunk error = %v, want an unsupported-chunk error", err)
	}
}

func TestVST2HostedParamDisplayAtValue(t *testing.T) {
	t.Parallel()
	path := buildVST2HostedFixture(t)
	hosted, err := openVST2Hosted(path, OpenOptions{SampleRate: 48000, BlockSize: 64})
	if err != nil {
		t.Fatalf("openVST2Hosted: %v", err)
	}
	defer hosted.Close()

	hosted.SetParamValue(0, 0.4)
	if got := hosted.ParamDisplayAt(0, 0.25); got != "0.25" {
		t.Errorf("ParamDisplayAt(0, 0.25) = %q, want 0.25", got)
	}
	if got := hosted.ParamValue(0); got != 0.4 {
		t.Fatalf("ParamValue after ParamDisplayAt = %v, want the restored 0.4", got)
	}
	if got := hosted.ParamDisplayAt(-1, 0.25); got != "" {
		t.Errorf("ParamDisplayAt(-1) = %q, want empty", got)
	}
}

func TestVST2HostedTimeInfoCapability(t *testing.T) {
	t.Parallel()
	path := buildVST2HostedFixture(t)
	name := append([]byte("sendVstTimeInfo"), 0)

	without, err := openVST2Hosted(path, OpenOptions{SampleRate: 48000, BlockSize: 64})
	if err != nil {
		t.Fatalf("openVST2Hosted (no time info): %v", err)
	}
	defer without.Close()
	callback := without.inst.Host().Callback()
	if got := callback(vst2.HostCanDo, 0, 0, unsafe.Pointer(&name[0]), 0); got != 0 {
		t.Errorf("sendVstTimeInfo without a source = %d, want 0", got)
	}
	if got := callback(vst2.HostGetTime, 0, 0, nil, 0); got != 0 {
		t.Errorf("HostGetTime without a source = %d, want 0", got)
	}

	with, err := openVST2Hosted(path, OpenOptions{
		SampleRate: 48000,
		BlockSize:  64,
		Callbacks:  Callbacks{TimeInfoAvailable: true},
	})
	if err != nil {
		t.Fatalf("openVST2Hosted (time info): %v", err)
	}
	defer with.Close()
	with.SetTimeInfo(&vst2.TimeInfo{Tempo: 120, Flags: vst2.TempoValid})
	callback = with.inst.Host().Callback()
	if got := callback(vst2.HostCanDo, 0, 0, unsafe.Pointer(&name[0]), 0); got != 1 {
		t.Errorf("sendVstTimeInfo with a source = %d, want 1", got)
	}
	if got := callback(vst2.HostGetTime, 0, 0, nil, 0); got == 0 {
		t.Error("HostGetTime with a source returned nil")
	}
	with.SetTimeInfo(nil)
	if got := callback(vst2.HostGetTime, 0, 0, nil, 0); got != 0 {
		t.Errorf("HostGetTime after clearing the transport = %d, want 0", got)
	}
}

func TestVST2HostedSetCallbacksUpdatesTimeInfoCapability(t *testing.T) {
	t.Parallel()
	path := buildVST2HostedFixture(t)
	name := append([]byte("sendVstTimeInfo"), 0)

	hosted, err := openVST2Hosted(path, OpenOptions{SampleRate: 48000, BlockSize: 64})
	if err != nil {
		t.Fatalf("openVST2Hosted: %v", err)
	}
	defer hosted.Close()
	callback := hosted.inst.Host().Callback()
	if got := callback(vst2.HostCanDo, 0, 0, unsafe.Pointer(&name[0]), 0); got != 0 {
		t.Fatalf("sendVstTimeInfo before SetCallbacks = %d, want 0", got)
	}

	hosted.SetCallbacks(Callbacks{TimeInfoAvailable: true})
	hosted.SetTimeInfo(&vst2.TimeInfo{Tempo: 120, Flags: vst2.TempoValid})
	if got := callback(vst2.HostCanDo, 0, 0, unsafe.Pointer(&name[0]), 0); got != 1 {
		t.Errorf("sendVstTimeInfo after enabling callbacks = %d, want 1", got)
	}
	if got := callback(vst2.HostGetTime, 0, 0, nil, 0); got == 0 {
		t.Error("HostGetTime after enabling callbacks returned nil")
	}

	hosted.SetCallbacks(Callbacks{})
	if got := callback(vst2.HostCanDo, 0, 0, unsafe.Pointer(&name[0]), 0); got != 0 {
		t.Errorf("sendVstTimeInfo after disabling callbacks = %d, want 0", got)
	}
	if got := callback(vst2.HostGetTime, 0, 0, nil, 0); got != 0 {
		t.Errorf("HostGetTime after disabling callbacks = %d, want 0", got)
	}
}
