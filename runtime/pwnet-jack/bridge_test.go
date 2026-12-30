package pwnetjack

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nyarla/plugwith/logging"
	"github.com/nyarla/plugwith/network/audio"
	"github.com/nyarla/plugwith/network/ctl"
	"github.com/nyarla/plugwith/network/proto"
)

type fakeBackend struct {
	mu sync.Mutex

	audioInChannels  int
	audioOutChannels int
	framesPerPacket  int

	audioHistory [][]float32
	audioOutCh   [][]float32

	midiWritten []ctl.MIDIEvent
	midiQueue   []ctl.MIDIEvent

	audioCursor uint64
	midiCursor  uint64

	echoAudio bool
	echoMIDI  bool
	transform func(in []float32, inCh, frames, outCh int, out []float32)

	writeAudioErr       error
	readAudioErr        error
	writeAudioMaxFrames int
	writeMIDIErr        error
	readMIDIErr         error

	blockWriteAudio   chan struct{}
	writeAudioStarted chan struct{}

	audioStats ctl.AudioStreamStats
	midiStats  ctl.MIDIStreamStats
}

func newFakeBackend(audioIn, audioOut int, frames int) *fakeBackend {
	b := &fakeBackend{
		audioInChannels:  audioIn,
		audioOutChannels: audioOut,
		framesPerPacket:  frames,
		audioHistory:     make([][]float32, audioIn),
		audioOutCh:       make([][]float32, audioOut),
	}
	for i := range b.audioOutCh {
		b.audioOutCh[i] = make([]float32, 0, frames*64)
	}
	return b
}

func (b *fakeBackend) WriteAudio(samples []float32) (int, error) {
	b.mu.Lock()
	block := b.blockWriteAudio
	started := b.writeAudioStarted
	b.mu.Unlock()
	if block != nil {
		if started != nil {
			select {
			case started <- struct{}{}:
			default:
			}
		}
		<-block
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.writeAudioErr != nil {
		return 0, b.writeAudioErr
	}
	inCh := b.audioInChannels
	if inCh <= 0 {
		return 0, nil
	}
	if len(samples)%inCh != 0 {
		return 0, errors.New("fake backend: samples not multiple of input channels")
	}
	frames := len(samples) / inCh
	accepted := frames
	if b.writeAudioMaxFrames > 0 && accepted > b.writeAudioMaxFrames {
		accepted = b.writeAudioMaxFrames
	}
	for ch := 0; ch < inCh; ch++ {
		start := ch * frames
		b.audioHistory[ch] = append(b.audioHistory[ch], samples[start:start+accepted]...)
	}
	if b.echoAudio && b.audioOutChannels > 0 && accepted > 0 {
		outCh := b.audioOutChannels
		var out []float32
		if b.transform != nil {
			out = make([]float32, outCh*frames)
			b.transform(samples, inCh, frames, outCh, out)
		} else if inCh == outCh {
			out = append([]float32(nil), samples[:outCh*frames]...)
		} else {
			out = make([]float32, outCh*frames)
			for ch := 0; ch < outCh && ch < inCh; ch++ {
				copy(out[ch*frames:(ch+1)*frames], samples[ch*frames:(ch+1)*frames])
			}
		}
		for ch := 0; ch < outCh; ch++ {
			b.audioOutCh[ch] = append(b.audioOutCh[ch], out[ch*frames:ch*frames+accepted]...)
		}
	}
	return accepted, nil
}

func (b *fakeBackend) ReadAudio(dst []float32) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.readAudioErr != nil {
		return 0, b.readAudioErr
	}
	outCh := b.audioOutChannels
	if outCh <= 0 || len(dst) < outCh {
		return 0, nil
	}
	frames := len(dst) / outCh
	if frames <= 0 {
		return 0, nil
	}
	avail := frames
	for ch := 0; ch < outCh; ch++ {
		if len(b.audioOutCh[ch]) < avail {
			avail = len(b.audioOutCh[ch])
		}
	}
	for ch := 0; ch < outCh; ch++ {
		start := ch * frames
		copy(dst[start:start+avail], b.audioOutCh[ch][:avail])
		if avail < frames {
			clear(dst[start+avail : start+frames])
		}
		b.audioOutCh[ch] = b.audioOutCh[ch][avail:]
	}
	return avail, nil
}

func (b *fakeBackend) WriteMIDI(events []ctl.MIDIEvent) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.writeMIDIErr != nil {
		return 0, b.writeMIDIErr
	}
	for _, ev := range events {
		copied := ctl.MIDIEvent{
			SamplePos:   ev.SamplePos,
			FrameOffset: ev.FrameOffset,
			Data:        append([]byte(nil), ev.Data...),
		}
		b.midiWritten = append(b.midiWritten, copied)
		if b.echoMIDI {
			b.midiQueue = append(b.midiQueue, ctl.MIDIEvent{
				SamplePos:   ev.SamplePos,
				FrameOffset: ev.FrameOffset,
				Data:        append([]byte(nil), ev.Data...),
			})
		}
	}
	return len(events), nil
}

func (b *fakeBackend) ReadMIDI(dst []ctl.MIDIEvent) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.readMIDIErr != nil {
		return 0, b.readMIDIErr
	}
	n := len(b.midiQueue)
	if n > len(dst) {
		n = len(dst)
	}
	for i := 0; i < n; i++ {
		ev := b.midiQueue[i]
		if cap(dst[i].Data) < len(ev.Data) {
			dst[i].Data = make([]byte, len(ev.Data))
		} else {
			dst[i].Data = dst[i].Data[:len(ev.Data)]
		}
		copy(dst[i].Data, ev.Data)
		dst[i].SamplePos = ev.SamplePos
		dst[i].FrameOffset = ev.FrameOffset
	}
	b.midiQueue = b.midiQueue[n:]
	return n, nil
}

func (b *fakeBackend) AudioSendSamplePos() (uint64, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.audioCursor, true
}

func (b *fakeBackend) MIDISendSamplePos() (uint64, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.midiCursor, true
}

func (b *fakeBackend) AudioStreamStats() ctl.AudioStreamStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.audioStats
}

func (b *fakeBackend) MIDIStreamStats() ctl.MIDIStreamStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.midiStats
}

func (b *fakeBackend) queueAudioOutput(samples []float32, channels int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	frames := len(samples) / channels
	for ch := 0; ch < channels && ch < len(b.audioOutCh); ch++ {
		b.audioOutCh[ch] = append(b.audioOutCh[ch], samples[ch*frames:(ch+1)*frames]...)
	}
}

func (b *fakeBackend) queueMIDIOutput(samplePos uint64, data []byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.midiQueue = append(b.midiQueue, ctl.MIDIEvent{
		SamplePos: samplePos,
		Data:      append([]byte(nil), data...),
	})
}

func (b *fakeBackend) history(ch int) []float32 {
	b.mu.Lock()
	defer b.mu.Unlock()
	if ch < 0 || ch >= len(b.audioHistory) {
		return nil
	}
	return append([]float32(nil), b.audioHistory[ch]...)
}

func (b *fakeBackend) writtenMIDI() []ctl.MIDIEvent {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]ctl.MIDIEvent, len(b.midiWritten))
	for i, ev := range b.midiWritten {
		out[i] = ctl.MIDIEvent{
			SamplePos:   ev.SamplePos,
			FrameOffset: ev.FrameOffset,
			Data:        append([]byte(nil), ev.Data...),
		}
	}
	return out
}

type bridgeTestEnv struct {
	bridge  *bridge
	jack    *fakeJack
	backend *fakeBackend
	ports   jackPorts
}

func newBridgeTestEnv(t *testing.T, cfg bridgeConfig, backend *fakeBackend, bufferSize uint32) *bridgeTestEnv {
	t.Helper()
	if cfg.sampleRate == 0 {
		cfg.sampleRate = 48000
	}
	if cfg.framesPerPacket == 0 {
		cfg.framesPerPacket = 128
	}
	rec := &recorder{}
	fake := newFakeJack(rec, cfg.sampleRate)
	if bufferSize > 0 {
		fake.bufferSize = bufferSize
	}
	plan := portPlan{
		audioIn:  cfg.audioIn,
		audioOut: cfg.audioOut,
		midiIn:   cfg.midiIn,
		midiOut:  cfg.midiOut,
	}
	ports, err := registerJackPorts(fake, plan)
	if err != nil {
		t.Fatalf("registerJackPorts: %v", err)
	}
	cfg.ports = ports
	b, err := newBridge(fake, backend, cfg)
	if err != nil {
		t.Fatalf("newBridge: %v", err)
	}
	if err := fake.SetCallbacks(b.Callbacks()); err != nil {
		t.Fatalf("SetCallbacks: %v", err)
	}
	if err := fake.Activate(); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	env := &bridgeTestEnv{bridge: b, jack: fake, backend: backend, ports: ports}
	t.Cleanup(func() { b.Stop() })
	return env
}

func pollBridge(b *bridge, times int) {
	for i := 0; i < times; i++ {
		b.pollNetworkOnce()
	}
}

func containsSubsequence(haystack, needle []float32) bool {
	if len(needle) == 0 || len(haystack) < len(needle) {
		return false
	}
	for start := 0; start+len(needle) <= len(haystack); start++ {
		match := true
		for i := range needle {
			if haystack[start+i] != needle[i] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func TestPWN402AudioBridgeRoundTripAndBufferSizeRelation(t *testing.T) {
	for _, tc := range []struct {
		name        string
		bufferSize  uint32
		frames      uint16
		inputCycles int
	}{
		{name: "JACK larger than packet", bufferSize: 256, frames: 128, inputCycles: 6},
		{name: "JACK smaller than packet", bufferSize: 64, frames: 128, inputCycles: 18},
		{name: "JACK equal to packet", bufferSize: 128, frames: 128, inputCycles: 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend := newFakeBackend(2, 2, int(tc.frames))
			backend.echoAudio = true
			env := newBridgeTestEnv(t, bridgeConfig{
				framesPerPacket: tc.frames,
				audioIn:         2,
				audioOut:        2,
				ringPackets:     16,
			}, backend, tc.bufferSize)
			env.bridge.arm(0, 0)

			in1 := env.jack.audioBuffers["audio_in_1"]
			in2 := env.jack.audioBuffers["audio_in_2"]
			out1 := env.jack.audioBuffers["audio_out_1"]
			out2 := env.jack.audioBuffers["audio_out_2"]
			var input1, input2 []float32
			var output1, output2 []float32
			frames := int(tc.bufferSize)
			cycle := 0
			for c := 0; c < tc.inputCycles; c++ {
				for i := 0; i < frames; i++ {
					v1 := float32(cycle*frames + i + 1)
					v2 := -v1
					in1[i] = v1
					in2[i] = v2
					input1 = append(input1, v1)
					input2 = append(input2, v2)
				}
				cycle++
				env.jack.process(tc.bufferSize)
				output1 = append(output1, out1[:frames]...)
				output2 = append(output2, out2[:frames]...)
				pollBridge(env.bridge, 4)
			}
			// Feed and drain extra zero cycles so the last packet returns.
			for j := 0; j < 12; j++ {
				clear(in1[:frames])
				clear(in2[:frames])
				env.jack.process(tc.bufferSize)
				output1 = append(output1, out1[:frames]...)
				output2 = append(output2, out2[:frames]...)
				pollBridge(env.bridge, 4)
			}
			if !containsSubsequence(output1, input1) {
				t.Fatalf("output channel 1 does not contain the input waveform (in=%d out=%d stats=%s)",
					len(input1), len(output1), env.bridge.Stats().String())
			}
			wantNeg := make([]float32, len(input2))
			for i, v := range input2 {
				wantNeg[i] = v
			}
			if !containsSubsequence(output2, wantNeg) {
				t.Fatalf("output channel 2 does not contain the input waveform (in=%d out=%d)",
					len(input2), len(output2))
			}
			stats := env.bridge.Stats()
			if stats.AudioInFrames == 0 || stats.AudioOutFrames == 0 || stats.AudioNetworkSent == 0 {
				t.Fatalf("audio bridge did not move frames: %s", stats.String())
			}
			if stats.AudioInputDropped != 0 || stats.AudioOutputDropped != 0 {
				t.Fatalf("unexpected audio ring drops: %s", stats.String())
			}
			if len(backend.history(0)) == 0 {
				t.Fatal("backend did not receive audio input")
			}
		})
	}
}

func TestPWN402AsymmetricAndZeroChannelBridges(t *testing.T) {
	t.Run("1 in 2 out", func(t *testing.T) {
		backend := newFakeBackend(1, 2, 128)
		backend.echoAudio = true
		backend.transform = func(in []float32, inCh, frames, outCh int, out []float32) {
			copy(out[:frames], in[:frames])
			copy(out[frames:2*frames], in[:frames])
		}
		env := newBridgeTestEnv(t, bridgeConfig{framesPerPacket: 128, audioIn: 1, audioOut: 2}, backend, 128)
		env.bridge.arm(0, 0)
		in := env.jack.audioBuffers["audio_in_1"]
		for i := range in {
			in[i] = float32(i + 1)
		}
		env.jack.process(128)
		pollBridge(env.bridge, 4)
		out1 := env.jack.audioBuffers["audio_out_1"]
		out2 := env.jack.audioBuffers["audio_out_2"]
		env.jack.process(128)
		if out1[3] != 4 || out2[3] != 4 {
			t.Fatalf("asymmetric output = (%v, %v), want 4/4", out1[3], out2[3])
		}
	})

	t.Run("2 in 1 out", func(t *testing.T) {
		backend := newFakeBackend(2, 1, 128)
		backend.echoAudio = true
		backend.transform = func(in []float32, inCh, frames, outCh int, out []float32) {
			for i := 0; i < frames; i++ {
				out[i] = in[i] + in[frames+i]
			}
		}
		env := newBridgeTestEnv(t, bridgeConfig{framesPerPacket: 128, audioIn: 2, audioOut: 1}, backend, 64)
		env.bridge.arm(0, 0)
		in1 := env.jack.audioBuffers["audio_in_1"]
		in2 := env.jack.audioBuffers["audio_in_2"]
		for i := 0; i < 64; i++ {
			in1[i] = float32(i)
			in2[i] = 10
		}
		env.jack.process(64)
		env.jack.process(64)
		in1[0] = 100
		in2[0] = 1
		env.jack.process(64)
		pollBridge(env.bridge, 4)
		out := env.jack.audioBuffers["audio_out_1"]
		env.jack.process(64)
		if out[0] != 10 {
			t.Fatalf("2 in/1 out output[0] = %v, want mixed input 10", out[0])
		}
		if len(backend.history(0)) == 0 || len(backend.history(1)) == 0 {
			t.Fatal("2 in/1 out backend did not receive both input channels")
		}
	})

	t.Run("0 in 2 out generator", func(t *testing.T) {
		backend := newFakeBackend(0, 2, 128)
		constVal := make([]float32, 2*256)
		for i := 0; i < 256; i++ {
			constVal[i] = 0.25
			constVal[256+i] = -0.5
		}
		backend.queueAudioOutput(constVal, 2)
		env := newBridgeTestEnv(t, bridgeConfig{framesPerPacket: 128, audioIn: 0, audioOut: 2}, backend, 128)
		env.bridge.arm(0, 0)
		pollBridge(env.bridge, 4)
		out1 := env.jack.audioBuffers["audio_out_1"]
		out2 := env.jack.audioBuffers["audio_out_2"]
		env.jack.process(128)
		if out1[7] != 0.25 || out2[7] != -0.5 {
			t.Fatalf("generator output = (%v, %v), want (0.25, -0.5)", out1[7], out2[7])
		}
	})

	t.Run("2 in 0 out sink", func(t *testing.T) {
		backend := newFakeBackend(2, 0, 128)
		env := newBridgeTestEnv(t, bridgeConfig{framesPerPacket: 128, audioIn: 2, audioOut: 0}, backend, 128)
		env.bridge.arm(0, 0)
		in1 := env.jack.audioBuffers["audio_in_1"]
		in2 := env.jack.audioBuffers["audio_in_2"]
		for i := range in1 {
			in1[i] = float32(i)
			in2[i] = float32(-i)
		}
		env.jack.process(128)
		pollBridge(env.bridge, 4)
		if got := backend.history(0); len(got) != 128 || got[5] != 5 {
			t.Fatalf("sink backend history[0] = len %d, want 128 with value 5", len(got))
		}
		if got := backend.history(1); len(got) != 128 || got[5] != -5 {
			t.Fatalf("sink backend history[1] = len %d, want 128 with value -5", len(got))
		}
	})
}

func TestPWN402MIDIBridgeTimelineAndClock(t *testing.T) {
	backend := newFakeBackend(1, 1, 128)
	backend.echoAudio = true
	backend.echoMIDI = true
	env := newBridgeTestEnv(t, bridgeConfig{
		framesPerPacket: 128,
		audioIn:         1,
		audioOut:        1,
		midiIn:          true,
		midiOut:         true,
	}, backend, 128)
	env.bridge.arm(0, 0)
	const lead = 2 * 128

	in := env.jack.audioBuffers["audio_in_1"]
	out := env.jack.audioBuffers["audio_out_1"]
	clear(in)
	in[10] = 1
	env.jack.queueMIDIIn(10, []byte{0x90, 60, 100})
	env.jack.process(128)
	pollBridge(env.bridge, 10)

	audioInput := backend.history(0)
	if len(audioInput) < lead+11 || audioInput[lead+10] != 1 {
		t.Fatalf("audio input at pipeline offset %d = %v, history len=%d", lead+10,
			audioInputAt(audioInput, lead+10), len(audioInput))
	}
	writtenMIDI := backend.writtenMIDI()
	if len(writtenMIDI) != 1 {
		t.Fatalf("backend MIDI events = %+v, want 1", writtenMIDI)
	}
	wantPos := uint64(lead + 10)
	if writtenMIDI[0].SamplePos != wantPos || !bytes.Equal(writtenMIDI[0].Data, []byte{0x90, 60, 100}) {
		t.Fatalf("MIDI input event = %+v, want samplePos %d", writtenMIDI[0], wantPos)
	}

	// The echoed event is scheduled at its stream sample position, which is
	// one lead-time after the JACK input cycle, at the same frame offset.
	env.jack.process(128) // cycle start 128: target 266 is still in the future
	if outEvents := env.jack.takeMIDIOut(); len(outEvents) != 0 {
		t.Fatalf("unexpected MIDI output before target cycle: %+v", outEvents)
	}
	clear(in)
	env.jack.process(128) // cycle start 256: target 266 -> offset 10
	got := env.jack.takeMIDIOut()
	if len(got) != 1 {
		t.Fatalf("MIDI output events at target cycle = %+v, want 1", got)
	}
	if got[0].Port != "midi_out" || got[0].Frame != 10 ||
		!bytes.Equal(got[0].Data, []byte{0x90, 60, 100}) {
		t.Fatalf("MIDI output event = %+v, want port midi_out frame 10 note on", got[0])
	}
	clear(out)
}

func audioInputAt(samples []float32, index int) float32 {
	if index < 0 || index >= len(samples) {
		return -1
	}
	return samples[index]
}

func TestPWN402MIDIOnlyPluginAndMIDIOutputOnly(t *testing.T) {
	t.Run("MIDI only advances clock and round trips", func(t *testing.T) {
		backend := newFakeBackend(0, 0, 128)
		backend.echoMIDI = true
		env := newBridgeTestEnv(t, bridgeConfig{
			framesPerPacket: 128,
			midiIn:          true,
			midiOut:         true,
		}, backend, 128)
		env.bridge.arm(0, 0)
		env.jack.queueMIDIIn(5, []byte{0xB0, 7, 64})
		env.jack.process(128)
		pollBridge(env.bridge, 5)
		written := backend.writtenMIDI()
		if len(written) != 1 || written[0].SamplePos != 256+5 {
			t.Fatalf("MIDI-only input = %+v, want samplePos %d", written, 256+5)
		}
		env.jack.process(128)
		if events := env.jack.takeMIDIOut(); len(events) != 0 {
			t.Fatalf("MIDI-only output too early: %+v", events)
		}
		env.jack.process(128)
		events := env.jack.takeMIDIOut()
		if len(events) != 1 || events[0].Frame != 5 || !bytes.Equal(events[0].Data, []byte{0xB0, 7, 64}) {
			t.Fatalf("MIDI-only output = %+v, want frame 5 CC", events)
		}
	})

	t.Run("MIDI output only", func(t *testing.T) {
		backend := newFakeBackend(0, 0, 128)
		env := newBridgeTestEnv(t, bridgeConfig{
			framesPerPacket: 128,
			midiOut:         true,
		}, backend, 128)
		env.bridge.arm(0, 0)
		backend.queueMIDIOutput(128+3, []byte{0x90, 64, 1})
		pollBridge(env.bridge, 3)
		env.jack.process(128)
		if events := env.jack.takeMIDIOut(); len(events) != 0 {
			t.Fatalf("MIDI output-only event too early: %+v", events)
		}
		env.jack.process(128)
		events := env.jack.takeMIDIOut()
		if len(events) != 1 || events[0].Frame != 3 || !bytes.Equal(events[0].Data, []byte{0x90, 64, 1}) {
			t.Fatalf("MIDI output-only event = %+v, want frame 3", events)
		}
	})
}

func TestPWN402RingsOverflowDropOldestAndMIDISizeLimits(t *testing.T) {
	t.Run("audio ring drops oldest on overflow", func(t *testing.T) {
		ring := newAudioRing(1, 4, 3)
		src := make([]float32, 24)
		for i := range src {
			src[i] = float32(i)
		}
		ring.pushFlat(src, 24, 24)
		old, newDrops := ring.droppedFrames()
		if old != 12 || newDrops != 0 {
			t.Fatalf("audio ring drops = old %d new %d, want 12/0", old, newDrops)
		}
		dst := make([]float32, 12)
		if n := ring.readFlat(dst, 12, 0, 12); n != 12 {
			t.Fatalf("audio ring read %d frames, want 12", n)
		}
		for i, want := range []float32{12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23} {
			if dst[i] != want {
				t.Fatalf("audio ring retained[%d] = %v, want %v", i, dst[i], want)
			}
		}
	})

	t.Run("MIDI ring drops oldest on overflow", func(t *testing.T) {
		ring := newMIDIEventRing(3, 8)
		for i := byte(0); i < 6; i++ {
			if !ring.push(uint64(i), []byte{0x90, i, 1}) {
				t.Fatalf("push %d failed", i)
			}
		}
		old, newDrops := ring.droppedEvents()
		if old != 3 || newDrops != 0 {
			t.Fatalf("MIDI ring drops = old %d new %d, want 3/0", old, newDrops)
		}
		for want := uint64(3); want < 6; want++ {
			slot := ring.next()
			if slot == nil {
				t.Fatalf("missing retained MIDI event %d", want)
			}
			if slot.samplePos != want || slot.data[1] != byte(want) {
				t.Fatalf("retained MIDI event %d = pos %d data %v", want, slot.samplePos, slot.data[:slot.dataLen])
			}
			ring.consume()
		}
		if ring.next() != nil {
			t.Fatal("unexpected extra MIDI event")
		}
	})

	t.Run("oversize JACK MIDI event is dropped and counted", func(t *testing.T) {
		backend := newFakeBackend(0, 0, 128)
		backend.echoMIDI = true
		var logBuf bytes.Buffer
		logger, err := logging.New(logging.Config{Level: logging.LevelDebug, Output: &logBuf})
		if err != nil {
			t.Fatalf("logging.New: %v", err)
		}
		defer logger.Close()
		env := newBridgeTestEnv(t, bridgeConfig{
			framesPerPacket: 128,
			midiIn:          true,
			midiOut:         true,
			maxMIDIEvent:    8,
			logger:          logger,
		}, backend, 128)
		env.bridge.arm(0, 0)
		env.jack.queueMIDIIn(1, []byte{0xF0, 1, 2, 3, 4, 5, 6, 7, 8, 0xF7})
		env.jack.process(128)
		pollBridge(env.bridge, 4)
		stats := env.bridge.Stats()
		if stats.MIDIInputTooLarge != 1 {
			t.Fatalf("MIDIInputTooLarge = %d, want 1 (%s)", stats.MIDIInputTooLarge, stats.String())
		}
		if len(backend.writtenMIDI()) != 0 {
			t.Fatalf("oversize MIDI event reached backend: %+v", backend.writtenMIDI())
		}
		if !strings.Contains(logBuf.String(), "exceeds stream payload limit") {
			t.Fatalf("oversize MIDI warning was not logged: %q", logBuf.String())
		}

		// An event within the limit passes through.
		env.jack.queueMIDIIn(2, []byte{0xF0, 1, 2, 0xF7})
		env.jack.process(128)
		pollBridge(env.bridge, 4)
		written := backend.writtenMIDI()
		if len(written) != 1 || !bytes.Equal(written[0].Data, []byte{0xF0, 1, 2, 0xF7}) {
			t.Fatalf("in-limit SysEx = %+v, want pass-through", written)
		}
	})

	t.Run("oversize received MIDI event is not written to JACK", func(t *testing.T) {
		backend := newFakeBackend(0, 0, 128)
		env := newBridgeTestEnv(t, bridgeConfig{
			framesPerPacket: 128,
			midiOut:         true,
			maxMIDIEvent:    4,
		}, backend, 128)
		env.bridge.arm(0, 0)
		backend.queueMIDIOutput(128, []byte{0xF0, 1, 2, 3, 4, 0xF7})
		pollBridge(env.bridge, 4)
		env.jack.process(128)
		if events := env.jack.takeMIDIOut(); len(events) != 0 {
			t.Fatalf("oversize received MIDI output = %+v, want dropped", events)
		}
		stats := env.bridge.Stats()
		if stats.MIDIOutputTooLarge != 1 {
			t.Fatalf("MIDIOutputTooLarge = %d, want 1", stats.MIDIOutputTooLarge)
		}
	})
}

func TestPWN402CallbacksAndLifecycle(t *testing.T) {
	backend := newFakeBackend(1, 1, 128)
	backend.echoAudio = true
	env := newBridgeTestEnv(t, bridgeConfig{
		framesPerPacket: 128,
		audioIn:         1,
		audioOut:        1,
		midiIn:          true,
		midiOut:         true,
		pollInterval:    time.Millisecond,
	}, backend, 128)
	env.bridge.arm(0, 0)

	env.jack.triggerXRun()
	env.jack.triggerXRun()
	if got := env.bridge.Stats().XRuns; got != 2 {
		t.Fatalf("XRuns = %d, want 2", got)
	}
	if code := env.jack.triggerBufferSize(512); code != 0 {
		t.Fatalf("buffer size callback returned %d", code)
	}
	if got := env.bridge.bufferSize.Load(); got != 512 {
		t.Fatalf("buffer size = %d, want 512", got)
	}
	if code := env.jack.triggerSampleRate(48000); code != 0 {
		t.Fatalf("same sample rate callback returned %d", code)
	}
	select {
	case err := <-env.bridge.Failures():
		t.Fatalf("unexpected failure for same sample rate: %v", err)
	default:
	}
	if code := env.jack.triggerSampleRate(44100); code == 0 {
		t.Fatal("sample rate change callback returned success")
	}
	select {
	case err := <-env.bridge.Failures():
		if !errors.Is(err, errJACKSampleRateChanged) {
			t.Fatalf("failure = %v, want errJACKSampleRateChanged", err)
		}
	default:
		t.Fatal("sample rate change did not report failure")
	}

	// The process callback must not touch the network or allocate. Blocking
	// the network backend must not delay the callback.
	release := make(chan struct{})
	env.backend.blockWriteAudio = release
	env.backend.writeAudioStarted = make(chan struct{}, 1)
	env.bridge.started.Store(true)
	env.bridge.wg.Add(1)
	go func() {
		defer env.bridge.wg.Done()
		for {
			select {
			case <-env.bridge.stopCh:
				return
			default:
			}
			env.bridge.pollNetworkOnce()
			select {
			case <-env.bridge.stopCh:
				return
			case <-time.After(time.Millisecond):
			}
		}
	}()
	in := env.jack.audioBuffers["audio_in_1"]
	in[0] = 1
	done := make(chan struct{})
	go func() {
		for i := 0; i < 3; i++ {
			env.jack.process(128)
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("process callback blocked while network goroutine was blocked")
	}
	select {
	case <-env.backend.writeAudioStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("network goroutine did not reach backend")
	}
	close(release)
	env.backend.mu.Lock()
	env.backend.blockWriteAudio = nil
	env.backend.mu.Unlock()

	allocEnvBackend := newFakeBackend(1, 1, 128)
	allocEnvBackend.echoAudio = true
	allocEnvBackend.echoMIDI = true
	allocEnv := newBridgeTestEnv(t, bridgeConfig{
		framesPerPacket: 128,
		audioIn:         1,
		audioOut:        1,
		midiIn:          true,
		midiOut:         true,
	}, allocEnvBackend, 128)
	allocEnv.bridge.arm(0, 0)
	allocEnv.jack.audioBuffers["audio_in_1"][3] = 1
	allocEnv.jack.queueMIDIIn(2, []byte{0x90, 60, 1})
	allocEnv.jack.process(128)
	allocs := testing.AllocsPerRun(100, func() {
		allocEnv.jack.process(128)
	})
	if allocs != 0 {
		t.Fatalf("JACK process callback allocated %.2f objects per call, want 0", allocs)
	}

	// Stop must terminate a running network goroutine promptly.
	env.bridge.Start(0, 0)
	stopDone := make(chan struct{})
	go func() {
		env.bridge.Stop()
		close(stopDone)
	}()
	select {
	case <-stopDone:
	case <-time.After(2 * time.Second):
		t.Fatal("bridge Stop did not return")
	}
}

func TestPWN402BackgroundNetworkLifecycle(t *testing.T) {
	backend := newFakeBackend(2, 2, 128)
	backend.echoAudio = true
	env := newBridgeTestEnv(t, bridgeConfig{
		framesPerPacket: 128,
		audioIn:         2,
		audioOut:        2,
		ringPackets:     16,
		pollInterval:    500 * time.Microsecond,
	}, backend, 128)
	env.bridge.Start(0, 0)

	in1 := env.jack.audioBuffers["audio_in_1"]
	in2 := env.jack.audioBuffers["audio_in_2"]
	out1 := env.jack.audioBuffers["audio_out_1"]
	deadline := time.Now().Add(2 * time.Second)
	seen := false
	for i := 0; i < 100 && time.Now().Before(deadline); i++ {
		for j := 0; j < 128; j++ {
			in1[j] = float32(i + 1)
			in2[j] = float32(-(i + 1))
		}
		env.jack.process(128)
		for j := 0; j < 128; j++ {
			if out1[j] != 0 {
				seen = true
				break
			}
		}
		if seen {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !seen {
		t.Fatalf("background bridge did not return audio output: %s", env.bridge.Stats().String())
	}
	env.bridge.Stop()
	if stats := env.bridge.Stats(); stats.AudioInFrames == 0 || stats.AudioOutFrames == 0 {
		t.Fatalf("bridge stats after stop = %s", stats.String())
	}
}

func TestPWN402BridgeConfigValidation(t *testing.T) {
	backend := newFakeBackend(1, 1, 128)
	rec := &recorder{}
	fake := newFakeJack(rec, 48000)
	if _, err := newBridge(nil, backend, bridgeConfig{sampleRate: 48000, framesPerPacket: 128, audioIn: 1, audioOut: 1}); err == nil {
		t.Fatal("newBridge accepted nil JACK")
	}
	if _, err := newBridge(fake, nil, bridgeConfig{sampleRate: 48000, framesPerPacket: 128, audioIn: 1, audioOut: 1}); err == nil {
		t.Fatal("newBridge accepted nil backend")
	}
	if _, err := newBridge(fake, backend, bridgeConfig{sampleRate: 48000, framesPerPacket: 128}); err == nil {
		t.Fatal("newBridge accepted plugin without ports")
	}
	ports, err := registerJackPorts(fake, portPlan{audioIn: 1, audioOut: 1})
	if err != nil {
		t.Fatalf("registerJackPorts: %v", err)
	}
	if _, err := newBridge(fake, backend, bridgeConfig{
		sampleRate:      48000,
		framesPerPacket: 128,
		audioIn:         2,
		audioOut:        1,
		ports:           ports,
	}); err == nil {
		t.Fatal("newBridge accepted port count mismatch")
	}
	_ = audio.MaxPacketSize
}

func TestPWN402MainSampleRateChangeExitsAndCleansUp(t *testing.T) {
	ts := startTestControlServer(t, controlServerOptions{})
	rec := ts.recorder
	fake := newFakeJack(rec, 48000)
	args := jackArgs(t, ts.url)
	var stderr bytes.Buffer
	codeCh := make(chan int, 1)
	go func() {
		codeCh <- runCLIWithOptions(context.Background(), args, testOptions(func(name string) (Jack, error) {
			rec.addJack("jack.open:" + name)
			return fake, nil
		}), &stderr)
	}()
	waitRecorder(t, "connections", func() bool {
		return countType(rec, proto.TypeConnectionCreate) == 2
	})
	if code := fake.triggerSampleRate(44100); code == 0 {
		t.Fatal("sample rate callback accepted a mismatched rate")
	}
	if code := waitRunCode(t, codeCh); code != 1 {
		t.Fatalf("runCLI code = %d, want 1 (stderr %s)", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "JACK sample rate changed") {
		t.Fatalf("stderr = %q, want sample rate change error", stderr.String())
	}
	if countType(rec, proto.TypeConnectionRemove) != 2 ||
		countType(rec, proto.TypeInstanceDestroy) != 1 ||
		countType(rec, proto.TypeSessionClose) != 1 {
		t.Fatalf("cleanup requests = %v", rec.requestTypes(false))
	}
	fake.mu.Lock()
	remaining := len(fake.ports)
	closed := fake.closed
	fake.mu.Unlock()
	if remaining != 0 || !closed {
		t.Fatalf("JACK cleanup left ports=%d closed=%v", remaining, closed)
	}
}

func TestPWN402BridgeStatsLoggingIncludesNetworkLossAndOverflow(t *testing.T) {
	backend := newFakeBackend(1, 1, 4)
	backend.writeAudioMaxFrames = 1
	backend.audioStats = ctl.AudioStreamStats{
		SentPackets:           11,
		ReceivedPackets:       12,
		DroppedPackets:        13,
		LostPackets:           14,
		InputOverflowFrames:   15,
		OutputOverflowFrames:  16,
		OutputUnderflowFrames: 17,
		SendErrors:            18,
	}
	backend.midiStats = ctl.MIDIStreamStats{
		SentPackets:          21,
		ReceivedPackets:      22,
		DroppedPackets:       23,
		LostPackets:          24,
		InputOverflowEvents:  25,
		OutputOverflowEvents: 26,
		QueueOverflowPackets: 27,
		SendErrors:           28,
		SentSysExEvents:      29,
		ReceivedSysExEvents:  30,
	}
	env := newBridgeTestEnv(t, bridgeConfig{
		framesPerPacket: 4,
		audioIn:         1,
		audioOut:        1,
	}, backend, 4)
	env.bridge.arm(0, 0)
	in := env.jack.audioBuffers["audio_in_1"]
	for i := 0; i < 4; i++ {
		in[i] = float32(i + 1)
	}
	env.jack.process(4)
	pollBridge(env.bridge, 2)
	stats := env.bridge.Stats()
	if stats.AudioNetworkDropped != 3 {
		t.Fatalf("AudioNetworkDropped = %d, want 3 (%s)", stats.AudioNetworkDropped, stats.String())
	}
	text := stats.String()
	for _, want := range []string{
		"netDrop=3",
		"audioStream(sent=11 recv=12 drop=13 lost=14 inOverflow=15 outOverflow=16 underflow=17 sendErr=18)",
		"midiStream(sent=21 recv=22 drop=23 lost=24 sendErr=28 sysex=29/30 inOverflow=25 outOverflow=26 queueOverflow=27)",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("bridge stats string missing %q: %s", want, text)
		}
	}
}

func TestPWN402MIDIOutputCallbackDoesNotAllocate(t *testing.T) {
	for _, failWrite := range []bool{false, true} {
		name := "success"
		if failWrite {
			name = "error"
		}
		t.Run(name, func(t *testing.T) {
			backend := newFakeBackend(0, 0, 128)
			env := newBridgeTestEnv(t, bridgeConfig{
				framesPerPacket: 128,
				midiOut:         true,
			}, backend, 128)
			env.bridge.arm(0, 0)
			env.jack.failMIDIWrite = failWrite
			data := []byte{0x90, 60, 100}
			run := func() {
				env.bridge.midiOutput.push(0, data)
				env.jack.process(128)
			}
			allocs := testing.AllocsPerRun(100, run)
			if allocs != 0 {
				t.Fatalf("MIDI output callback allocated %.2f objects per call, want 0", allocs)
			}
			if failWrite {
				if got := env.bridge.Stats().MIDIOutputWriteErrors; got != 101 {
					t.Fatalf("MIDIOutputWriteErrors = %d, want 101", got)
				}
			} else if got := env.bridge.Stats().MIDIOutputEvents; got != 101 {
				t.Fatalf("MIDIOutputEvents = %d, want 101", got)
			}
		})
	}
}
