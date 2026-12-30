package pwnetpluginhost

import (
	"bytes"
	"math"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/nyarla/plugwith/internal/clapfixture"
	"github.com/nyarla/plugwith/internal/vst2fixture"
	"github.com/nyarla/plugwith/internal/vst3fixture"
	"github.com/nyarla/plugwith/network/audio"
	"github.com/nyarla/plugwith/network/fixture"
	"github.com/nyarla/plugwith/network/pluginhost"
)

type fakeStreamClock struct {
	mu     sync.Mutex
	timers []*fakeStreamTimer
	now    time.Time
}

type fakeStreamTimer struct {
	clock    *fakeStreamClock
	ch       chan time.Time
	deadline time.Time
	active   bool
}

func newFakeStreamClock() *fakeStreamClock {
	return &fakeStreamClock{now: time.Unix(1000, 0)}
}

func (c *fakeStreamClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeStreamClock) NewTimer(d time.Duration) streamTimer {
	if d < 0 {
		d = 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &fakeStreamTimer{
		clock:    c,
		ch:       make(chan time.Time, 1),
		deadline: c.now.Add(d),
		active:   true,
	}
	c.timers = append(c.timers, t)
	if d == 0 {
		t.fireLocked(c.now)
	}
	return t
}

func (t *fakeStreamTimer) C() <-chan time.Time {
	return t.ch
}

func (t *fakeStreamTimer) Stop() bool {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	wasActive := t.active
	t.active = false
	return wasActive
}

func (t *fakeStreamTimer) ResetAt(deadline time.Time) bool {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	wasActive := t.active
	select {
	case <-t.ch:
	default:
	}
	t.deadline = deadline
	t.active = true
	if !deadline.After(t.clock.now) {
		t.fireLocked(t.clock.now)
	}
	return wasActive
}

func (t *fakeStreamTimer) fireLocked(now time.Time) {
	t.active = false
	select {
	case t.ch <- now:
	default:
	}
}

func (c *fakeStreamClock) waitForActiveTimer(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		c.mu.Lock()
		active := false
		for _, timer := range c.timers {
			if timer.active {
				active = true
				break
			}
		}
		c.mu.Unlock()
		if active {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for pump timer")
		}
		time.Sleep(time.Millisecond)
	}
}

func (c *fakeStreamClock) advanceToNextTimer(t *testing.T) {
	t.Helper()
	c.waitForActiveTimer(t)
	c.mu.Lock()
	defer c.mu.Unlock()
	var next time.Time
	found := false
	for _, timer := range c.timers {
		if !timer.active {
			continue
		}
		if !found || timer.deadline.Before(next) {
			next = timer.deadline
			found = true
		}
	}
	if !found {
		t.Fatal("no active pump timer")
	}
	if next.After(c.now) {
		c.now = next
	}
	for _, timer := range c.timers {
		if timer.active && !timer.deadline.After(c.now) {
			timer.fireLocked(c.now)
		}
	}
}

type pwn303CapturedPacket struct {
	data []byte
	dst  *net.UDPAddr
}

func pwn303SendHook(ch chan pwn303CapturedPacket) func([]byte, *net.UDPAddr) error {
	return func(data []byte, dst *net.UDPAddr) error {
		copied := append([]byte(nil), data...)
		select {
		case ch <- pwn303CapturedPacket{data: copied, dst: dst}:
		default:
		}
		return nil
	}
}

func pwn303WaitPacket(t *testing.T, ch <-chan pwn303CapturedPacket) pwn303CapturedPacket {
	t.Helper()
	select {
	case packet := <-ch:
		return packet
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for pump output packet")
		return pwn303CapturedPacket{}
	}
}

func pwn303WaitStats(t *testing.T, stream *pluginHostStream, what string, cond func(StreamStats) bool) StreamStats {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		stats := stream.Stats()
		if cond(stats) {
			return stats
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s; stats = %+v", what, stats)
		}
		time.Sleep(time.Millisecond)
	}
}

func pwn303NewState(t *testing.T, path string, frames uint16, clock *fakeStreamClock, hook func([]byte, *net.UDPAddr) error) (*runtimeState, *PluginInstance, *audio.Codec) {
	t.Helper()
	cfg := pluginTestConfig(t, path)
	cfg.Audio.FramesPerPacket = frames
	instance, err := NewPluginInstance(cfg)
	if err != nil {
		t.Fatalf("NewPluginInstance: %v", err)
	}
	audioCfg, err := pluginHostAudioConfig(cfg.Audio)
	if err != nil {
		_ = instance.Close()
		t.Fatalf("pluginHostAudioConfig: %v", err)
	}
	codec, err := audio.NewCodec(audioCfg)
	if err != nil {
		_ = instance.Close()
		t.Fatalf("audio.NewCodec: %v", err)
	}
	state := &runtimeState{
		cfg:            cfg,
		audioCfg:       audioCfg,
		instance:       instance,
		streamClock:    clock,
		streamSendHook: hook,
	}
	t.Cleanup(func() {
		if err := state.closeStream(); err != nil {
			t.Errorf("closeStream: %v", err)
		}
		if err := state.closeSocket(); err != nil {
			t.Errorf("closeSocket: %v", err)
		}
		if err := instance.Close(); err != nil {
			t.Errorf("instance.Close: %v", err)
		}
	})
	return state, instance, codec
}

func TestPWN303ContinuousPumpClockOutputAndSilence(t *testing.T) {
	requireNativeFixture(t)
	path, err := clapfixture.BuildVariant("gain")
	if err != nil {
		t.Fatalf("build CLAP gain fixture: %v", err)
	}
	clock := newFakeStreamClock()
	packets := make(chan pwn303CapturedPacket, 16)
	state, instance, codec := pwn303NewState(t, path, uint16(fixture.FramesPerPacket), clock, pwn303SendHook(packets))
	if _, perr := instance.SetParam(nil, "id:1", 0.35); perr != nil {
		t.Fatalf("SetParam: %v", perr)
	}
	peer := newTestUDPPeer(t)
	peerPort := peer.LocalAddr().(*net.UDPAddr).Port
	const streamID uint64 = 401
	if _, perr := state.openStream(&pluginhost.StreamOpen{
		StreamID:        streamID,
		Media:           pluginhost.MediaAudio,
		Channels:        uint16(fixture.Channels),
		SampleRate:      fixture.SampleRate,
		FramesPerPacket: uint16(fixture.FramesPerPacket),
		SendEndpoint:    &pluginhost.UDPEndpoint{Host: "127.0.0.1", Port: uint16(peerPort)},
	}); perr != nil {
		t.Fatalf("openStream: %v", perr)
	}
	started, perr := state.startStream(streamID)
	if perr != nil {
		t.Fatalf("startStream: %v", perr)
	}
	if started.StartSamplePos != 0 {
		t.Fatalf("first startSamplePos = %d, want 0", started.StartSamplePos)
	}

	input, err := fixture.InputBlock(0)
	if err != nil {
		t.Fatalf("InputBlock: %v", err)
	}
	inputPacket, err := codec.EncodeAudio(audio.AudioPacket{
		StreamID:  streamID,
		Sequence:  0,
		SamplePos: 0,
		Frames:    uint16(fixture.FramesPerPacket),
		Samples:   input,
	})
	if err != nil {
		t.Fatalf("EncodeAudio input: %v", err)
	}
	target := pluginHostUDPAddr(t, state.endpoint)
	if _, err := peer.WriteToUDP(inputPacket, target); err != nil {
		t.Fatalf("write input: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for state.audioStream(streamID).Stats().Accepted < 1 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if got := state.audioStream(streamID).Stats(); got.Accepted != 1 {
		t.Fatalf("input was not accepted before first pump tick: %+v", got)
	}

	clock.advanceToNextTimer(t)
	first := pwn303WaitPacket(t, packets)
	if first.dst == nil || first.dst.Port != peerPort {
		t.Fatalf("first packet destination = %v, want peer port %d", first.dst, peerPort)
	}
	decodedFirst, err := codec.DecodeAudio(first.data, streamID)
	if err != nil {
		t.Fatalf("DecodeAudio first: %v", err)
	}
	if decodedFirst.Sequence != 0 || decodedFirst.SamplePos != 0 ||
		decodedFirst.Frames != uint16(fixture.FramesPerPacket) || decodedFirst.Flags != 0 {
		t.Fatalf("first packet header = %+v", decodedFirst)
	}
	golden, err := fixture.LoadGolden()
	if err != nil {
		t.Fatalf("LoadGolden: %v", err)
	}
	want, err := golden.Block(0)
	if err != nil {
		t.Fatalf("golden.Block(0): %v", err)
	}
	if err := fixture.CompareSamples(decodedFirst.Samples, want); err != nil {
		t.Fatalf("first packet samples do not match golden: %v", err)
	}

	for wantSeq := uint32(1); wantSeq <= 2; wantSeq++ {
		clock.advanceToNextTimer(t)
		captured := pwn303WaitPacket(t, packets)
		packet, err := codec.DecodeAudio(captured.data, streamID)
		if err != nil {
			t.Fatalf("DecodeAudio %d: %v", wantSeq, err)
		}
		wantPos := uint64(wantSeq) * uint64(fixture.FramesPerPacket)
		if packet.Sequence != wantSeq || packet.SamplePos != wantPos ||
			packet.Frames != uint16(fixture.FramesPerPacket) {
			t.Fatalf("silence packet %d header = %+v, want samplePos %d", wantSeq, packet, wantPos)
		}
		if packet.Flags&audio.FlagSilence == 0 || packet.Flags&audio.FlagDiscontinuity == 0 {
			t.Fatalf("silence packet %d flags = %d, want silence/discontinuity", wantSeq, packet.Flags)
		}
		for index, sample := range packet.Samples {
			if sample != 0 {
				t.Fatalf("silence packet %d sample %d = %v, want 0", wantSeq, index, sample)
			}
		}
	}

	stream := state.audioStream(streamID)
	stats := pwn303WaitStats(t, stream, "continuous pump stats", func(stats StreamStats) bool {
		return stats.Processed >= 3 && stats.OutputPackets >= 3 && stats.Lost >= 2 && stats.Accepted >= 1
	})
	if stats.Processed != 3 || stats.OutputPackets != 3 || stats.Lost != 2 ||
		stats.Accepted != 1 || stats.ProcessErrors != 0 || stats.SendErrors != 0 {
		t.Fatalf("stream stats = %+v, want processed=3 output=3 lost=2 accepted=1", stats)
	}
	startClose := time.Now()
	if err := state.closeStream(); err != nil {
		t.Fatalf("closeStream: %v", err)
	}
	if elapsed := time.Since(startClose); elapsed > time.Second {
		t.Fatalf("closeStream took %s with fake clock not advancing", elapsed)
	}
}

func TestPWN303SendErrorsDoNotStopPump(t *testing.T) {
	requireNativeFixture(t)
	path, err := clapfixture.BuildVariant("gain-asym-0in-2out")
	if err != nil {
		t.Fatalf("build generator fixture: %v", err)
	}
	clock := newFakeStreamClock()
	var attempts int32
	var mu sync.Mutex
	captured := make(chan pwn303CapturedPacket, 8)
	hook := func(data []byte, dst *net.UDPAddr) error {
		mu.Lock()
		attempt := attempts
		attempts++
		mu.Unlock()
		if attempt == 0 {
			return &net.OpError{Op: "write", Net: "udp", Err: net.ErrClosed}
		}
		return pwn303SendHook(captured)(data, dst)
	}
	cfg := pluginTestConfig(t, path)
	instance, err := NewPluginInstance(cfg)
	if err != nil {
		t.Fatalf("NewPluginInstance: %v", err)
	}
	audioCfg, err := pluginHostAudioConfig(cfg.Audio)
	if err != nil {
		_ = instance.Close()
		t.Fatalf("pluginHostAudioConfig: %v", err)
	}
	state := &runtimeState{
		cfg:            cfg,
		audioCfg:       audioCfg,
		instance:       instance,
		streamClock:    clock,
		streamSendHook: hook,
	}
	t.Cleanup(func() {
		if err := state.closeStream(); err != nil {
			t.Errorf("closeStream: %v", err)
		}
		if err := state.closeSocket(); err != nil {
			t.Errorf("closeSocket: %v", err)
		}
		if err := instance.Close(); err != nil {
			t.Errorf("instance.Close: %v", err)
		}
	})
	peer := newTestUDPPeer(t)
	peerPort := peer.LocalAddr().(*net.UDPAddr).Port
	in, out := uint16(0), uint16(2)
	const streamID uint64 = 403
	if _, perr := state.openStream(&pluginhost.StreamOpen{
		StreamID:        streamID,
		Media:           pluginhost.MediaAudio,
		AudioIn:         &in,
		AudioOut:        &out,
		SampleRate:      fixture.SampleRate,
		FramesPerPacket: uint16(fixture.FramesPerPacket),
		SendEndpoint:    &pluginhost.UDPEndpoint{Host: "127.0.0.1", Port: uint16(peerPort)},
	}); perr != nil {
		t.Fatalf("openStream: %v", perr)
	}
	if _, perr := state.startStream(streamID); perr != nil {
		t.Fatalf("startStream: %v", perr)
	}
	// First tick fails its UDP write; the next two ticks must keep running.
	clock.advanceToNextTimer(t)
	clock.advanceToNextTimer(t)
	_ = pwn303WaitPacket(t, captured)
	clock.advanceToNextTimer(t)
	_ = pwn303WaitPacket(t, captured)
	stream := state.audioStream(streamID)
	stats := pwn303WaitStats(t, stream, "send error pump stats", func(stats StreamStats) bool {
		return stats.Processed >= 3 && stats.SendErrors >= 1 && stats.OutputPackets >= 2
	})
	if stats.Processed != 3 || stats.SendErrors != 1 || stats.OutputPackets != 2 {
		t.Fatalf("stats after send error = %+v, want processed=3 send-errors=1 output=2", stats)
	}
	mu.Lock()
	gotAttempts := attempts
	mu.Unlock()
	if gotAttempts < 3 {
		t.Fatalf("send attempts = %d, want at least 3", gotAttempts)
	}
}

func TestPWN303PumpBlockSplitAsymmetricAndFloatFormats(t *testing.T) {
	requireNativeFormatFixtures(t)

	type testCase struct {
		name         string
		format       string
		variant      string
		instanceFpp  uint16
		streamFpp    uint16
		in, out      int
		generator    bool
		expectConst  bool
		constValue   float64
		checkChannel bool
	}
	clapPath := func(variant string) string {
		path, err := clapfixture.BuildVariant(variant)
		if err != nil {
			t.Fatalf("build CLAP fixture %q: %v", variant, err)
		}
		return path
	}
	vst3Path := func(variant string) string {
		path, err := vst3fixture.BuildVariant(variant)
		if err != nil {
			t.Fatalf("build VST3 fixture %q: %v", variant, err)
		}
		return path
	}
	vst2Path := func(variant string) string {
		path, err := vst2fixture.BuildVariant(variant)
		if err != nil {
			t.Fatalf("build VST2 fixture %q: %v", variant, err)
		}
		return path
	}
	cases := []testCase{
		{
			name: "clap-split-2in-1out", format: "clap", variant: "gain-asym-2in-1out",
			instanceFpp: 64, streamFpp: 128, in: 2, out: 1, checkChannel: true,
		},
		{
			name: "clap-asymmetric-1in-2out", format: "clap", variant: "gain-asym-1in-2out",
			instanceFpp: 128, streamFpp: 128, in: 1, out: 2, checkChannel: true,
		},
		{
			name: "clap-generator-0in-2out", format: "clap", variant: "gain-asym-0in-2out",
			instanceFpp: 128, streamFpp: 128, in: 0, out: 2, generator: true, expectConst: true, constValue: 0.25,
		},
		{
			name: "clap-zero-output", format: "clap", variant: "gain-asym-2in-0out",
			instanceFpp: 128, streamFpp: 128, in: 2, out: 0,
		},
		{
			name: "clap-float32-only", format: "clap", variant: "gain-no64",
			instanceFpp: 128, streamFpp: 128, in: 2, out: 2, expectConst: true, constValue: 1.0,
		},
		{
			name: "clap-partial-64", format: "clap", variant: "gain-partial64",
			instanceFpp: 64, streamFpp: 128, in: 2, out: 2, expectConst: true, constValue: 1.0,
		},
		{
			name: "vst3-floatonly", format: "vst3", variant: "gain-floatonly",
			instanceFpp: 64, streamFpp: 128, in: 2, out: 2, expectConst: true, constValue: 0.5,
		},
		{
			name: "vst2-split", format: "vst2", variant: "plugin",
			instanceFpp: 64, streamFpp: 128, in: 2, out: 2, expectConst: true, constValue: 0.5,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var path string
			switch tc.format {
			case "clap":
				path = clapPath(tc.variant)
			case "vst3":
				path = vst3Path(tc.variant)
			case "vst2":
				path = vst2Path(tc.variant)
			}
			cfg := pluginTestConfig(t, path)
			cfg.PluginFormat = tc.format
			cfg.Audio.FramesPerPacket = tc.instanceFpp
			instance, err := NewPluginInstance(cfg)
			if err != nil {
				t.Fatalf("NewPluginInstance: %v", err)
			}
			defer func() {
				if err := instance.Close(); err != nil {
					t.Errorf("instance.Close: %v", err)
				}
			}()
			streamCfg := audio.DefaultConfig()
			streamCfg.SampleRate = fixture.SampleRate
			streamCfg.FramesPerPacket = tc.streamFpp
			if tc.in == tc.out {
				streamCfg.Channels = uint16(tc.in)
			} else {
				streamCfg.Channels = 0
				streamCfg.SendChannels = uint16(tc.out)
				streamCfg.ReceiveChannels = uint16(tc.in)
			}
			codec, err := audio.NewCodec(streamCfg)
			if err != nil {
				t.Fatalf("audio.NewCodec: %v", err)
			}
			var decodeCodec *audio.Codec
			if tc.out > 0 {
				decodeCfg := audio.DefaultConfig()
				decodeCfg.SampleRate = fixture.SampleRate
				decodeCfg.FramesPerPacket = tc.streamFpp
				decodeCfg.Channels = uint16(tc.out)
				decodeCodec, err = audio.NewCodec(decodeCfg)
				if err != nil {
					t.Fatalf("audio.NewCodec decode: %v", err)
				}
			}
			packets := make(chan pwn303CapturedPacket, 4)
			sendAddr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 40000}
			stream := newPluginHostStream(pluginHostStreamOptions{
				streamID: 1,
				codec:    codec,
				audioCfg: streamCfg,
				instance: instance,
				sendAddr: sendAddr,
				sendHook: pwn303SendHook(packets),
			})
			stream.buffer.setOrigin(0)
			frames := int(tc.streamFpp)
			for ch := 0; ch < tc.in; ch++ {
				for frame := 0; frame < frames; frame++ {
					stream.inputSamples[ch*frames+frame] = 1.0
				}
			}
			if err := stream.processBlock(0, 0, 0); err != nil {
				t.Fatalf("processBlock: %v", err)
			}
			if tc.out == 0 {
				select {
				case packet := <-packets:
					t.Fatalf("zero-output stream emitted a packet: %d bytes", len(packet.data))
				default:
				}
				return
			}
			captured := pwn303WaitPacket(t, packets)
			packet, err := decodeCodec.DecodeAudio(captured.data, 1)
			if err != nil {
				t.Fatalf("DecodeAudio: %v", err)
			}
			if packet.Sequence != 0 || packet.SamplePos != 0 || packet.Frames != tc.streamFpp ||
				len(packet.Samples) != tc.out*frames {
				t.Fatalf("packet header/samples = %+v, want out=%d frames=%d", packet, tc.out, frames)
			}
			if tc.generator || tc.expectConst {
				want := float32(tc.constValue)
				for index, sample := range packet.Samples {
					if math.Abs(float64(sample-want)) > 1e-5 {
						t.Fatalf("output sample %d = %v, want %v", index, sample, want)
					}
				}
			}
			if tc.checkChannel {
				for frame := 0; frame < frames; frame++ {
					if got := packet.Samples[frame]; got != 1.0 {
						t.Fatalf("output channel 0 frame %d = %v, want 1.0 (split/combine failed)", frame, got)
					}
				}
				if tc.out > tc.in {
					for ch := tc.in; ch < tc.out; ch++ {
						for frame := 0; frame < frames; frame++ {
							if got := packet.Samples[ch*frames+frame]; got != 0 {
								t.Fatalf("extra output channel %d frame %d = %v, want 0", ch, frame, got)
							}
						}
					}
				}
			}
		})
	}
}

func TestPWN303PluginProcessErrorFailsStreamAndEmitsEvent(t *testing.T) {
	requireNativeFixture(t)
	path, err := clapfixture.BuildVariant("gain-process-error-after")
	if err != nil {
		t.Fatalf("build process-error fixture: %v", err)
	}
	clock := newFakeStreamClock()
	packets := make(chan pwn303CapturedPacket, 16)
	cfg := pluginTestConfig(t, path)
	instance, err := NewPluginInstance(cfg)
	if err != nil {
		t.Fatalf("NewPluginInstance: %v", err)
	}
	audioCfg, err := pluginHostAudioConfig(cfg.Audio)
	if err != nil {
		_ = instance.Close()
		t.Fatalf("pluginHostAudioConfig: %v", err)
	}
	var output bytes.Buffer
	state := &runtimeState{
		cfg:            cfg,
		audioCfg:       audioCfg,
		instance:       instance,
		writer:         pluginhost.NewFrameWriter(&output, pluginhost.DefaultMaxFrameBytes),
		eventIDPrefix:  "evt-",
		streamClock:    clock,
		streamSendHook: pwn303SendHook(packets),
	}
	t.Cleanup(func() {
		if err := state.closeStream(); err != nil {
			t.Errorf("closeStream: %v", err)
		}
		if err := state.closeSocket(); err != nil {
			t.Errorf("closeSocket: %v", err)
		}
		if err := instance.Close(); err != nil {
			t.Errorf("instance.Close: %v", err)
		}
	})
	peer := newTestUDPPeer(t)
	peerPort := peer.LocalAddr().(*net.UDPAddr).Port
	const streamID uint64 = 402
	if _, perr := state.openStream(&pluginhost.StreamOpen{
		StreamID:        streamID,
		Media:           pluginhost.MediaAudio,
		Channels:        uint16(fixture.Channels),
		SampleRate:      fixture.SampleRate,
		FramesPerPacket: uint16(fixture.FramesPerPacket),
		SendEndpoint:    &pluginhost.UDPEndpoint{Host: "127.0.0.1", Port: uint16(peerPort)},
	}); perr != nil {
		t.Fatalf("openStream: %v", perr)
	}
	if _, perr := state.startStream(streamID); perr != nil {
		t.Fatalf("startStream: %v", perr)
	}
	stream := state.audioStream(streamID)
	clock.advanceToNextTimer(t)
	_ = pwn303WaitPacket(t, packets)
	clock.advanceToNextTimer(t)
	select {
	case <-stream.procDone:
	case <-time.After(2 * time.Second):
		t.Fatal("process pump did not stop after plugin process error")
	}
	stats := stream.Stats()
	if stats.ProcessErrors == 0 || stats.Processed == 0 {
		t.Fatalf("stats after process error = %+v", stats)
	}
	reader := pluginhost.NewFrameReader(bytes.NewReader(output.Bytes()), pluginhost.DefaultMaxFrameBytes)
	var events []*pluginhost.EventStreamState
	for {
		frame, readErr := reader.ReadFrame()
		if readErr != nil {
			break
		}
		msg, decodeErr := pluginhost.Decode(frame)
		if decodeErr != nil {
			t.Fatalf("decode local IPC event: %v", decodeErr)
		}
		if msg.Type == pluginhost.TypeEventStreamState {
			event, ok := msg.Payload.(*pluginhost.EventStreamState)
			if !ok || event == nil {
				t.Fatalf("event payload = %#v", msg.Payload)
			}
			events = append(events, event)
		}
	}
	if len(events) != 1 || events[0].StreamID != streamID ||
		events[0].State != pluginhost.StreamStateFailed || events[0].Error == nil {
		t.Fatalf("stream failure events = %+v", events)
	}
	// Listener cleanup must not hang after the failed pump closed its socket.
	startClose := time.Now()
	if err := state.closeStream(); err != nil {
		t.Fatalf("closeStream after failure: %v", err)
	}
	if elapsed := time.Since(startClose); elapsed > time.Second {
		t.Fatalf("closeStream after failure took %s", elapsed)
	}
}

func TestPWN303FrameClockSharedAcrossStreams(t *testing.T) {
	clock := newInstanceFrameClock()
	if got := clock.StartStream(); got != 0 {
		t.Fatalf("first StartStream = %d, want 0", got)
	}
	clock.Advance(256)
	if got := clock.StartStream(); got != 256 {
		t.Fatalf("second StartStream = %d, want 256", got)
	}
	clock.Advance(128)
	if got := clock.Current(); got != 384 {
		t.Fatalf("Current = %d, want 384", got)
	}
}
