package ctl

import (
	"errors"
	"net"
	"testing"
	"time"

	"github.com/nyarla/plugwith/network/audio"
	"github.com/nyarla/plugwith/network/proto"
)

func newTestMIDIEngine(t *testing.T, base audio.Config, frames uint16, inputCap, outputCap, reorderCap int, reorderTimeout time.Duration) (*midiStreamIO, *audio.Codec) {
	t.Helper()
	cfg := midiCodecConfig(base, 48000, frames)
	codec, err := audio.NewCodec(cfg)
	if err != nil {
		t.Fatalf("NewCodec: %v", err)
	}
	e := newMIDIStreamIO(midiStreamOptions{
		streamID:        7,
		codec:           codec,
		cfg:             cfg,
		startSamplePos:  0,
		reorderTimeout:  reorderTimeout,
		inputCapacity:   inputCap,
		outputCapacity:  outputCap,
		reorderCapacity: reorderCap,
	})
	return e, codec
}

func testMIDIEvent(pos uint64, data ...byte) MIDIEvent {
	return MIDIEvent{SamplePos: pos, Data: append([]byte(nil), data...)}
}

func TestPWN309WriteMIDISortsValidatesAndPacketizes(t *testing.T) {
	e, codec := newTestMIDIEngine(t, audio.DefaultConfig(), 8, 8, 8, 4, 10*time.Millisecond)
	var sent [][]byte
	var sendErr error
	e.sendHook = func(data []byte, _ *net.UDPAddr) error {
		if sendErr != nil {
			return sendErr
		}
		sent = append(sent, append([]byte(nil), data...))
		return nil
	}
	// Unsorted events across two blocks, including two events at the same
	// sample position to verify stable ordering and same-position SysEx later.
	accepted, err := e.writeMIDI([]MIDIEvent{
		testMIDIEvent(12, 0x90, 60, 1),
		testMIDIEvent(2, 0x90, 61, 1),
		testMIDIEvent(2, 0x90, 62, 1),
		testMIDIEvent(9, 0x80, 60, 0),
		testMIDIEvent(3, 0xB0, 7, 100),
	})
	if err != nil || accepted != 5 {
		t.Fatalf("writeMIDI = (%d, %v), want (5, nil)", accepted, err)
	}
	stats := e.statsSnapshot()
	if stats.BufferedInputEvents != 5 {
		t.Fatalf("buffered input = %d, want 5", stats.BufferedInputEvents)
	}
	e.sendNextBlock()
	if len(sent) != 1 {
		t.Fatalf("sent packets after block 0 = %d, want 1", len(sent))
	}
	p0, err := codec.DecodeMIDI(sent[0], e.streamID)
	if err != nil {
		t.Fatalf("decode packet 0: %v", err)
	}
	if p0.Sequence != 0 || p0.SamplePos != 0 || p0.Frames != 8 {
		t.Fatalf("packet 0 header = %+v", p0)
	}
	want0 := []audio.MIDIEvent{
		{FrameOffset: 2, Data: []byte{0x90, 61, 1}},
		{FrameOffset: 2, Data: []byte{0x90, 62, 1}},
		{FrameOffset: 3, Data: []byte{0xB0, 7, 100}},
	}
	if len(p0.Events) != len(want0) {
		t.Fatalf("packet 0 events = %+v, want %+v", p0.Events, want0)
	}
	for i := range want0 {
		if p0.Events[i].FrameOffset != want0[i].FrameOffset || string(p0.Events[i].Data) != string(want0[i].Data) {
			t.Fatalf("packet 0 event %d = %+v, want %+v", i, p0.Events[i], want0[i])
		}
	}
	e.sendNextBlock()
	if len(sent) != 2 {
		t.Fatalf("sent packets after block 1 = %d, want 2", len(sent))
	}
	p1, err := codec.DecodeMIDI(sent[1], e.streamID)
	if err != nil {
		t.Fatalf("decode packet 1: %v", err)
	}
	if p1.Sequence != 1 || p1.SamplePos != 8 || p1.Frames != 8 {
		t.Fatalf("packet 1 header = %+v", p1)
	}
	want1 := []audio.MIDIEvent{
		{FrameOffset: 1, Data: []byte{0x80, 60, 0}},
		{FrameOffset: 4, Data: []byte{0x90, 60, 1}},
	}
	if len(p1.Events) != len(want1) {
		t.Fatalf("packet 1 events = %+v, want %+v", p1.Events, want1)
	}
	for i := range want1 {
		if p1.Events[i].FrameOffset != want1[i].FrameOffset || string(p1.Events[i].Data) != string(want1[i].Data) {
			t.Fatalf("packet 1 event %d = %+v, want %+v", i, p1.Events[i], want1[i])
		}
	}
	// Empty block sends no packet and does not increment sequence.
	e.sendNextBlock()
	if len(sent) != 2 {
		t.Fatalf("empty block sent a packet: %d", len(sent))
	}
	stats = e.statsSnapshot()
	if stats.SentPackets != 2 || stats.SentEvents != 5 || stats.SendErrors != 0 || stats.BufferedInputEvents != 0 {
		t.Fatalf("stats = %+v", stats)
	}
	// A past sample position is now out of range.
	if _, err := e.writeMIDI([]MIDIEvent{testMIDIEvent(8, 0x90, 60, 1)}); !errors.Is(err, ErrMIDIEventOutOfRange) {
		t.Fatalf("past writeMIDI error = %v, want ErrMIDIEventOutOfRange", err)
	}
	// Send failures increment SendErrors and do not count sent events.
	sendErr = errors.New("boom")
	if _, err := e.writeMIDI([]MIDIEvent{testMIDIEvent(24, 0x90, 64, 1)}); err != nil {
		t.Fatalf("writeMIDI for send failure: %v", err)
	}
	e.sendNextBlock()
	stats = e.statsSnapshot()
	if stats.SendErrors != 1 || stats.SentPackets != 2 || stats.SentEvents != 5 {
		t.Fatalf("stats after send error = %+v", stats)
	}
}

func TestPWN309WriteMIDIValidationBoundariesSysExAndOverflow(t *testing.T) {
	base := audio.DefaultConfig()
	e, _ := newTestMIDIEngine(t, base, 8, 8, 8, 4, 10*time.Millisecond)
	var sent [][]byte
	e.sendHook = func(data []byte, _ *net.UDPAddr) error {
		sent = append(sent, append([]byte(nil), data...))
		return nil
	}
	maxData := e.cfg.MaxPayloadSize() - audio.MIDIEventHeaderSize
	// Valid SysEx and boundary offset frames-1.
	sysex := make([]byte, 8)
	sysex[0] = 0xF0
	for i := 1; i < len(sysex)-1; i++ {
		sysex[i] = byte(i)
	}
	sysex[len(sysex)-1] = 0xF7
	if accepted, err := e.writeMIDI([]MIDIEvent{
		{SamplePos: 7, Data: sysex},
		{SamplePos: 8, Data: []byte{0x90, 67, 1}},
	}); err != nil || accepted != 2 {
		t.Fatalf("valid boundary/SysEx writeMIDI = (%d, %v)", accepted, err)
	}
	e.sendNextBlock()
	p, err := e.codec.DecodeMIDI(sent[0], e.streamID)
	if err != nil {
		t.Fatalf("decode SysEx packet: %v", err)
	}
	if p.Events[0].FrameOffset != 7 || string(p.Events[0].Data) != string(sysex) {
		t.Fatalf("SysEx event = %+v", p.Events[0])
	}
	stats := e.statsSnapshot()
	if stats.SentSysExEvents != 1 || stats.SentEvents != 1 {
		t.Fatalf("SysEx stats = %+v", stats)
	}

	// Oversized single SysEx is rejected before any mutation.
	big := make([]byte, maxData+1)
	big[0] = 0xF0
	big[len(big)-1] = 0xF7
	if _, err := e.writeMIDI([]MIDIEvent{{SamplePos: 16, Data: big}}); !errors.Is(err, ErrMIDIPacketTooLarge) {
		t.Fatalf("oversized SysEx error = %v, want ErrMIDIPacketTooLarge", err)
	}
	// Malformed MIDI message and empty data are invalid.
	if _, err := e.writeMIDI([]MIDIEvent{{SamplePos: 16, Data: []byte{0x90, 0x40}}}); !errors.Is(err, ErrInvalidMIDIEvents) {
		t.Fatalf("malformed MIDI error = %v, want ErrInvalidMIDIEvents", err)
	}
	if _, err := e.writeMIDI([]MIDIEvent{{SamplePos: 16, Data: nil}}); !errors.Is(err, ErrInvalidMIDIEvents) {
		t.Fatalf("empty MIDI error = %v, want ErrInvalidMIDIEvents", err)
	}

	// Small payload config: two events in the same block exceed the packet
	// limit even though each fits individually.
	smallBase := audio.DefaultConfig()
	smallBase.MaxPacketSize = 40
	small, _ := newTestMIDIEngine(t, smallBase, 8, 8, 8, 4, 10*time.Millisecond)
	if _, err := small.writeMIDI([]MIDIEvent{
		testMIDIEvent(0, 0x90, 60, 1),
		testMIDIEvent(2, 0x90, 64, 1),
	}); !errors.Is(err, ErrMIDIPacketTooLarge) {
		t.Fatalf("combined block overflow error = %v, want ErrMIDIPacketTooLarge", err)
	}
	if accepted, err := small.writeMIDI([]MIDIEvent{
		testMIDIEvent(0, 0x90, 60, 1),
		testMIDIEvent(8, 0x90, 64, 1),
	}); err != nil || accepted != 2 {
		t.Fatalf("separate block small writes = (%d, %v)", accepted, err)
	}

	// Input ring overflow returns a partial count and updates stats.
	full, _ := newTestMIDIEngine(t, base, 8, 2, 8, 4, 10*time.Millisecond)
	accepted, err := full.writeMIDI([]MIDIEvent{
		testMIDIEvent(0, 0x90, 60, 1),
		testMIDIEvent(8, 0x90, 61, 1),
		testMIDIEvent(16, 0x90, 62, 1),
	})
	if err != nil || accepted != 2 {
		t.Fatalf("full writeMIDI = (%d, %v), want (2, nil)", accepted, err)
	}
	if stats := full.statsSnapshot(); stats.InputOverflowEvents != 1 || stats.BufferedInputEvents != 2 {
		t.Fatalf("full stats = %+v", stats)
	}

	// StartSamplePos offsets the valid range.
	started, _ := newTestMIDIEngine(t, base, 8, 4, 4, 4, 10*time.Millisecond)
	started.startSamplePos = 16
	started.deliveredEnd = 16
	started.nextSendSamplePos = 16
	if _, err := started.writeMIDI([]MIDIEvent{testMIDIEvent(15, 0x90, 60, 1)}); !errors.Is(err, ErrMIDIEventOutOfRange) {
		t.Fatalf("before start error = %v, want ErrMIDIEventOutOfRange", err)
	}
	if _, err := started.writeMIDI([]MIDIEvent{{SamplePos: 16, FrameOffset: 8, Data: []byte{0x90, 60, 1}}}); !errors.Is(err, ErrMIDIEventOutOfRange) {
		t.Fatalf("frameOffset out of range error = %v, want ErrMIDIEventOutOfRange", err)
	}
	if accepted, err := started.writeMIDI([]MIDIEvent{testMIDIEvent(16, 0x90, 60, 1)}); err != nil || accepted != 1 {
		t.Fatalf("at start writeMIDI = (%d, %v)", accepted, err)
	}
}

func TestPWN309MIDIReceiveReorderDuplicateStaleMissingAndOverflow(t *testing.T) {
	e, codec := newTestMIDIEngine(t, audio.DefaultConfig(), 8, 8, 16, 4, 10*time.Millisecond)
	t0 := time.Unix(100, 0)
	encode := func(seq uint32, pos uint64, events []audio.MIDIEvent) []byte {
		t.Helper()
		raw, err := codec.EncodeMIDI(audio.MIDIPacket{
			StreamID:  e.streamID,
			Sequence:  seq,
			SamplePos: pos,
			Frames:    8,
			Events:    events,
		})
		if err != nil {
			t.Fatalf("encode MIDI seq=%d: %v", seq, err)
		}
		return raw
	}
	feed := func(raw []byte, now time.Time) {
		t.Helper()
		packet, err := codec.DecodeMIDI(raw, e.streamID)
		if err != nil {
			t.Fatalf("decode MIDI: %v", err)
		}
		e.processIncoming(packet, raw, now)
	}
	// seq1 arrives before seq0; both are held/released in order and events
	// within a packet are ordered by frame offset.
	feed(encode(1, 8, []audio.MIDIEvent{
		{FrameOffset: 3, Data: []byte{0x90, 62, 1}},
		{FrameOffset: 1, Data: []byte{0x90, 61, 1}},
	}), t0)
	var out [4]MIDIEvent
	if n := e.output.readInto(out[:]); n != 0 {
		t.Fatalf("early read = %d, want 0", n)
	}
	feed(encode(0, 0, []audio.MIDIEvent{
		{FrameOffset: 5, Data: []byte{0x90, 60, 1}},
		{FrameOffset: 0, Data: []byte{0xB0, 7, 100}},
	}), t0)
	n := e.output.readInto(out[:])
	if n != 4 {
		t.Fatalf("read after reorder = %d, want 4", n)
	}
	want := []MIDIEvent{
		{SamplePos: 0, FrameOffset: 0, Data: []byte{0xB0, 7, 100}},
		{SamplePos: 5, FrameOffset: 5, Data: []byte{0x90, 60, 1}},
		{SamplePos: 9, FrameOffset: 1, Data: []byte{0x90, 61, 1}},
		{SamplePos: 11, FrameOffset: 3, Data: []byte{0x90, 62, 1}},
	}
	for i := range want {
		if out[i].SamplePos != want[i].SamplePos || out[i].FrameOffset != want[i].FrameOffset ||
			string(out[i].Data) != string(want[i].Data) {
			t.Fatalf("reordered event %d = %+v, want %+v", i, out[i], want[i])
		}
	}
	stats := e.statsSnapshot()
	if stats.AcceptedPackets != 2 || stats.ReorderedPackets != 1 || stats.ReceivedEvents != 4 ||
		stats.DuplicatePackets != 0 || stats.LostPackets != 0 {
		t.Fatalf("stats after reorder = %+v", stats)
	}

	// Duplicate of a delivered packet is rejected as duplicate.
	feed(encode(0, 0, []audio.MIDIEvent{{FrameOffset: 0, Data: []byte{0xB0, 7, 100}}}), t0)
	stats = e.statsSnapshot()
	if stats.DuplicatePackets != 1 || stats.DroppedPackets != 1 {
		t.Fatalf("stats after duplicate = %+v", stats)
	}
	// Missing sequence: expected seq2 is skipped and seq3 is buffered and
	// released after the reorder timeout with one lost packet.
	feed(encode(3, 24, []audio.MIDIEvent{{FrameOffset: 2, Data: []byte{0x90, 64, 1}}}), t0)
	if stats = e.statsSnapshot(); stats.AcceptedPackets != 3 || stats.BufferedOutputEvents != 0 {
		t.Fatalf("stats after buffered future = %+v", stats)
	}
	e.flushReceiveGaps(t0.Add(11 * time.Millisecond))
	n = e.output.readInto(out[:])
	if n != 1 || out[0].SamplePos != 26 || out[0].FrameOffset != 2 {
		t.Fatalf("released future event = %d %+v", n, out[0])
	}
	stats = e.statsSnapshot()
	if stats.LostPackets != 1 || stats.AcceptedPackets != 3 {
		t.Fatalf("stats after timeout release = %+v", stats)
	}

	// Old packet beyond recent history is classified stale.
	for seq := uint32(4); seq < 23; seq++ {
		pos := uint64(seq) * 8
		feed(encode(seq, pos, []audio.MIDIEvent{{FrameOffset: 0, Data: []byte{0x90, 60, 1}}}), t0)
		e.output.readInto(out[:])
	}
	feed(encode(0, 0, []audio.MIDIEvent{{FrameOffset: 0, Data: []byte{0xB0, 7, 100}}}), t0)
	stats = e.statsSnapshot()
	if stats.StalePackets != 1 {
		t.Fatalf("stats after stale = %+v", stats)
	}

	// Reorder queue overflow evicts the oldest buffered packet.
	ov, codecOv := newTestMIDIEngine(t, audio.DefaultConfig(), 8, 8, 8, 2, 10*time.Millisecond)
	feedOv := func(seq uint32, pos uint64) {
		raw, err := codecOv.EncodeMIDI(audio.MIDIPacket{
			StreamID: ov.streamID, Sequence: seq, SamplePos: pos, Frames: 8,
			Events: []audio.MIDIEvent{{FrameOffset: 1, Data: []byte{0x90, 60, 1}}},
		})
		if err != nil {
			t.Fatalf("encode overflow MIDI: %v", err)
		}
		packet, err := codecOv.DecodeMIDI(raw, ov.streamID)
		if err != nil {
			t.Fatalf("decode overflow MIDI: %v", err)
		}
		ov.processIncoming(packet, raw, t0)
	}
	feedOv(1, 8)
	feedOv(2, 16)
	feedOv(3, 24)
	ovStats := ov.statsSnapshot()
	if ovStats.QueueOverflowPackets != 1 || ovStats.AcceptedPackets != 3 || ovStats.DroppedEvents != 1 {
		t.Fatalf("overflow stats = %+v", ovStats)
	}
	ov.flushReceiveGaps(t0.Add(11 * time.Millisecond))
	if s := ov.statsSnapshot(); s.LostPackets != 2 {
		t.Fatalf("overflow lost stats = %+v", s)
	}

	// Output ring overflow drops the oldest event.
	oo, codecOO := newTestMIDIEngine(t, audio.DefaultConfig(), 8, 8, 2, 4, 10*time.Millisecond)
	raw, err := codecOO.EncodeMIDI(audio.MIDIPacket{
		StreamID: oo.streamID, Sequence: 0, SamplePos: 0, Frames: 8,
		Events: []audio.MIDIEvent{
			{FrameOffset: 1, Data: []byte{0x90, 60, 1}},
			{FrameOffset: 2, Data: []byte{0x90, 61, 1}},
			{FrameOffset: 3, Data: []byte{0x90, 62, 1}},
		},
	})
	if err != nil {
		t.Fatalf("encode output overflow MIDI: %v", err)
	}
	packet, err := codecOO.DecodeMIDI(raw, oo.streamID)
	if err != nil {
		t.Fatalf("decode output overflow MIDI: %v", err)
	}
	oo.processIncoming(packet, raw, t0)
	ooStats := oo.statsSnapshot()
	if ooStats.OutputOverflowEvents != 1 || ooStats.DroppedEvents != 1 || ooStats.BufferedOutputEvents != 2 {
		t.Fatalf("output overflow stats = %+v", ooStats)
	}
	var got [3]MIDIEvent
	if n := oo.output.readInto(got[:]); n != 2 {
		t.Fatalf("output overflow read = %d, want 2", n)
	}
	if got[0].SamplePos != 2 || got[1].SamplePos != 3 {
		t.Fatalf("output overflow events = %+v", got)
	}
}

func TestPWN309MIDIReceiveValidationSourceAndOffsets(t *testing.T) {
	e, codec := newTestMIDIEngine(t, audio.DefaultConfig(), 8, 8, 8, 4, 10*time.Millisecond)
	source := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 25000}
	wrong := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 25001}
	e.expectedSource = source
	valid, err := codec.EncodeMIDI(audio.MIDIPacket{
		StreamID: e.streamID, Sequence: 0, SamplePos: 0, Frames: 8,
		Events: []audio.MIDIEvent{{FrameOffset: 7, Data: []byte{0xF0, 1, 2, 0xF7}}},
	})
	if err != nil {
		t.Fatalf("encode valid MIDI: %v", err)
	}
	e.handleUDPPacket(valid, wrong)
	stats := e.statsSnapshot()
	if stats.WrongSourcePackets != 1 || stats.DroppedPackets != 1 || stats.AcceptedPackets != 0 {
		t.Fatalf("wrong source stats = %+v", stats)
	}
	e.handleUDPPacket(valid, source)
	stats = e.statsSnapshot()
	if stats.AcceptedPackets != 1 || stats.ReceivedSysExEvents != 1 || stats.ReceivedPackets != 2 {
		t.Fatalf("valid receive stats = %+v", stats)
	}
	// FrameOffset == Frames (out of range) and truncated payloads are invalid.
	badOffset := append([]byte(nil), valid...)
	badOffset[audio.HeaderSize] = 8
	badOffset[audio.HeaderSize+1] = 0
	e.handleUDPPacket(badOffset, source)
	e.handleUDPPacket(valid[:len(valid)-1], source)
	stats = e.statsSnapshot()
	if stats.InvalidPackets != 2 || stats.DroppedPackets != 3 || stats.AcceptedPackets != 1 {
		t.Fatalf("invalid stats = %+v", stats)
	}

	// ReadMIDI with preallocated event buffers reuses their data slices.
	out := make([]MIDIEvent, 2)
	for i := range out {
		out[i].Data = make([]byte, 0, 8)
	}
	backing := &out[0].Data[:1][0]
	if n := e.output.readInto(out); n != 1 {
		t.Fatalf("output read = %d, want 1", n)
	}
	if out[0].SamplePos != 7 || out[0].FrameOffset != 7 || string(out[0].Data) != string([]byte{0xF0, 1, 2, 0xF7}) {
		t.Fatalf("received event = %+v", out[0])
	}
	if &out[0].Data[:1][0] != backing {
		t.Fatal("readInto replaced a preallocated Data buffer")
	}
}

func TestPWN309ClientStreamOpenMIDIAndSimultaneousMedia(t *testing.T) {
	c := testStreamClient(t)
	midiOpen := &proto.StreamOpen{
		StreamID:        50,
		Media:           proto.MediaMIDI,
		SampleRate:      c.cfg.Audio.SampleRate,
		FramesPerPacket: c.cfg.Audio.FramesPerPacket,
	}
	result, perr := c.handleStreamOpen(mustRequestMessage(t, proto.TypeStreamOpen, midiOpen))
	if perr != nil {
		t.Fatalf("MIDI stream.open error: %v", perr)
	}
	opened, ok := result.(*proto.StreamOpenResult)
	if !ok || opened.StreamID != 50 || opened.State != proto.StreamCreated {
		t.Fatalf("MIDI stream.open result = %#v", result)
	}
	if c.ActiveStreamIDForMedia(proto.MediaMIDI) != 50 {
		t.Fatalf("active MIDI stream = %d", c.ActiveStreamIDForMedia(proto.MediaMIDI))
	}
	if _, perr := c.handleStreamOpen(mustRequestMessage(t, proto.TypeStreamOpen, &proto.StreamOpen{
		StreamID:        52,
		Media:           proto.MediaMIDI,
		SampleRate:      c.cfg.Audio.SampleRate,
		FramesPerPacket: c.cfg.Audio.FramesPerPacket,
	})); perr == nil || perr.Code != proto.ErrorCodeConnectionConflict {
		t.Fatalf("duplicate MIDI stream.open error = %v, want connection_conflict", perr)
	}
	audioOpen := &proto.StreamOpen{
		StreamID:        51,
		Media:           proto.MediaAudio,
		Channels:        c.cfg.Audio.Channels,
		SampleRate:      c.cfg.Audio.SampleRate,
		FramesPerPacket: c.cfg.Audio.FramesPerPacket,
	}
	if _, perr := c.handleStreamOpen(mustRequestMessage(t, proto.TypeStreamOpen, audioOpen)); perr != nil {
		t.Fatalf("simultaneous audio stream.open error: %v", perr)
	}
	if c.ActiveStreamIDForMedia(proto.MediaAudio) != 51 || c.ActiveStreamIDForMedia(proto.MediaMIDI) != 50 {
		t.Fatalf("active streams audio=%d midi=%d",
			c.ActiveStreamIDForMedia(proto.MediaAudio), c.ActiveStreamIDForMedia(proto.MediaMIDI))
	}
	if _, perr := c.handleStreamClose(mustRequestMessage(t, proto.TypeStreamClose, &proto.StreamClose{StreamID: 50})); perr != nil {
		t.Fatalf("close MIDI stream error: %v", perr)
	}
	if c.ActiveStreamIDForMedia(proto.MediaMIDI) != 0 || c.ActiveStreamIDForMedia(proto.MediaAudio) != 51 {
		t.Fatalf("after MIDI close audio=%d midi=%d",
			c.ActiveStreamIDForMedia(proto.MediaAudio), c.ActiveStreamIDForMedia(proto.MediaMIDI))
	}
	if _, perr := c.handleStreamClose(mustRequestMessage(t, proto.TypeStreamClose, &proto.StreamClose{StreamID: 51})); perr != nil {
		t.Fatalf("close audio stream error: %v", perr)
	}
	if c.ActiveStreamID() != 0 {
		t.Fatalf("active stream after closing both = %d", c.ActiveStreamID())
	}
}
