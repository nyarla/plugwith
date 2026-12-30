package pwnetpluginhost

import (
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nyarla/plugwith/internal/clapfixture"
	"github.com/nyarla/plugwith/logging"
	"github.com/nyarla/plugwith/network/audio"
	"github.com/nyarla/plugwith/network/fixture"
	"github.com/nyarla/plugwith/network/pluginhost"
)

func TestPWN302ReceiveBufferOrderingDuplicatesGapsAndOverflow(t *testing.T) {
	now := time.Unix(100, 0)
	const (
		frames = 4
		delay  = 10 * time.Millisecond
	)
	samples := func(v float32) []float32 { return []float32{v, v, v, v, v, v, v, v} }

	t.Run("reorder and sequence validation", func(t *testing.T) {
		b := newStreamReceiveBuffer(8, frames, 8, delay, nil, false)
		// Start with a nonzero block to exercise the initial anchor window.
		if !b.insert(8, 2, 0, samples(2), nil, now) {
			t.Fatal("insert initial future packet failed")
		}
		// Initial packet waits for the anchor window before processing.
		if item, wait, ok := b.next(now); item.kind != streamDequeueWait || !ok || wait.IsZero() {
			t.Fatalf("initial next = %+v wait=%v ok=%v, want timed wait", item, wait, ok)
		}
		// An earlier packet rebases before processing and confirms the anchor.
		if !b.insert(0, 0, 0, samples(0), nil, now) {
			t.Fatal("insert rebased packet failed")
		}
		if !b.insert(4, 1, 0, samples(1), nil, now) {
			t.Fatal("insert reordered middle packet failed")
		}
		var got []uint64
		for {
			item, _, _ := b.next(now)
			if item.kind != streamDequeuePacket {
				break
			}
			got = append(got, item.samplePos)
			b.consumeSlot(item.slot, make([]float32, 8))
		}
		if len(got) != 3 || got[0] != 0 || got[1] != 4 || got[2] != 8 {
			t.Fatalf("processing order = %v, want [0 4 8]", got)
		}
		stats := b.statsSnapshot()
		if stats.Reordered == 0 || stats.Accepted != 3 || stats.Invalid != 0 || stats.Dropped != 0 {
			t.Fatalf("stats after reorder = %+v", stats)
		}
	})

	t.Run("duplicate stale and invalid", func(t *testing.T) {
		b := newStreamReceiveBuffer(8, frames, 8, delay, nil, false)
		if !b.insert(0, 0, 0, samples(0), nil, now) {
			t.Fatal("insert block 0 failed")
		}
		// Duplicate while the first block is still buffered/processing.
		if b.insert(0, 0, 0, samples(0), nil, now) {
			t.Fatal("buffered duplicate accepted")
		}
		item, _, _ := b.next(now)
		if item.kind != streamDequeuePacket || item.samplePos != 0 {
			t.Fatalf("next = %+v", item)
		}
		b.consumeSlot(item.slot, make([]float32, 8))
		// Immediate repeat of the last processed block is a duplicate.
		if b.insert(0, 0, 0, samples(0), nil, now) {
			t.Fatal("processed duplicate accepted")
		}
		// A non-consecutive sequence is invalid.
		if b.insert(4, 9, 0, samples(1), nil, now) {
			t.Fatal("sequence mismatch accepted")
		}
		// Wrong sample count is invalid.
		if b.insert(4, 1, 0, []float32{1}, nil, now) {
			t.Fatal("invalid sample shape accepted")
		}
		// Misaligned sample position is invalid.
		if b.insert(5, 1, 0, samples(1), nil, now) {
			t.Fatal("misaligned sample position accepted")
		}
		if !b.insert(4, 1, 0, samples(1), nil, now) {
			t.Fatal("insert block 1 failed")
		}
		item, _, _ = b.next(now)
		if item.kind != streamDequeuePacket || item.samplePos != 4 {
			t.Fatalf("next block 1 = %+v", item)
		}
		b.consumeSlot(item.slot, make([]float32, 8))
		// Old block 0 is stale, not a duplicate of the last processed block.
		if b.insert(0, 0, 0, samples(0), nil, now) {
			t.Fatal("stale packet accepted")
		}
		stats := b.statsSnapshot()
		if stats.Duplicate != 2 || stats.Stale != 1 || stats.Invalid != 3 || stats.Dropped != 6 || stats.Processed != 0 {
			t.Fatalf("stats after duplicate/stale/invalid = %+v", stats)
		}
	})

	t.Run("missing gap silence and statistics", func(t *testing.T) {
		b := newStreamReceiveBuffer(8, frames, 8, delay, nil, false)
		b.insert(0, 0, 0, samples(0), nil, now)
		item, _, _ := b.next(now)
		b.consumeSlot(item.slot, make([]float32, 8))
		if !b.insert(8, 2, audio.FlagDiscontinuity, samples(2), nil, now) {
			t.Fatal("insert gap future packet failed")
		}
		if item, wait, ok := b.next(now); item.kind != streamDequeueWait || !ok || wait.IsZero() {
			t.Fatalf("next with gap = %+v wait=%v ok=%v, want timed wait", item, wait, ok)
		}
		if item, _, _ := b.next(now.Add(delay - time.Millisecond)); item.kind != streamDequeueWait {
			t.Fatalf("gap fired early: %+v", item)
		}
		missing, _, _ := b.next(now.Add(delay))
		if missing.kind != streamDequeueMissing || missing.samplePos != 4 || missing.sequence != 1 ||
			missing.flags&audio.FlagSilence == 0 || missing.flags&audio.FlagDiscontinuity == 0 {
			t.Fatalf("missing block = %+v", missing)
		}
		item, _, _ = b.next(now.Add(delay))
		if item.kind != streamDequeuePacket || item.samplePos != 8 || item.sequence != 2 ||
			item.flags != audio.FlagDiscontinuity {
			t.Fatalf("packet after gap = %+v", item)
		}
		b.consumeSlot(item.slot, make([]float32, 8))
		stats := b.statsSnapshot()
		if stats.Lost != 1 || stats.Discontinuity != 2 || stats.Silence != 1 || stats.Accepted != 2 {
			t.Fatalf("stats after gap = %+v", stats)
		}
	})

	t.Run("queue overflow drops oldest buffered packet", func(t *testing.T) {
		b := newStreamReceiveBuffer(2, frames, 8, delay, nil, false)
		if !b.insert(0, 0, 0, samples(0), nil, now) {
			t.Fatal("insert block 0 failed")
		}
		item, _, _ := b.next(now)
		if item.kind != streamDequeuePacket || item.samplePos != 0 {
			t.Fatalf("first packet = %+v, want pos 0", item)
		}
		b.consumeSlot(item.slot, make([]float32, 8))
		// Fill two future slots, then overflow with a newer packet. The oldest
		// buffered future packet (pos 8) must be dropped, not the new packet.
		if !b.insert(8, 2, 0, samples(2), nil, now) {
			t.Fatal("insert pos 8 failed")
		}
		if !b.insert(12, 3, 0, samples(3), nil, now) {
			t.Fatal("insert pos 12 failed")
		}
		if !b.insert(16, 4, 0, samples(4), nil, now) {
			t.Fatal("insert pos 16 failed")
		}
		stats := b.statsSnapshot()
		if stats.QueueOverflow != 1 || stats.Dropped != 1 || stats.Accepted != 4 {
			t.Fatalf("overflow stats = %+v", stats)
		}
		if _, wait, ok := b.next(now); !ok || wait.IsZero() {
			t.Fatalf("future gap wait = %v ok=%v, want timed wait", wait, ok)
		}
		// pos 8 was dropped; after the gap deadline the missing pos 4 and pos 8
		// are synthesized before pos 12 and pos 16 are processed.
		missing, _, _ := b.next(now.Add(delay))
		if missing.kind != streamDequeueMissing || missing.samplePos != 4 {
			t.Fatalf("first missing = %+v", missing)
		}
		missing, _, _ = b.next(now.Add(delay))
		if missing.kind != streamDequeueMissing || missing.samplePos != 8 {
			t.Fatalf("second missing = %+v", missing)
		}
		item, _, _ = b.next(now.Add(delay))
		if item.kind != streamDequeuePacket || item.samplePos != 12 {
			t.Fatalf("surviving packet = %+v, want pos 12", item)
		}
	})

	t.Run("far future packet beyond horizon is dropped", func(t *testing.T) {
		b := newStreamReceiveBuffer(2, frames, 8, delay, nil, false)
		if !b.insert(0, 0, 0, samples(0), nil, now) {
			t.Fatal("insert block 0 failed")
		}
		item, _, _ := b.next(now)
		b.consumeSlot(item.slot, make([]float32, 8))
		// futureLimit is 2 * 4 = 8 blocks; block 9 (samplePos 36) is beyond it.
		if b.insert(9*frames, 9, 0, samples(1), nil, now) {
			t.Fatal("packet beyond future horizon accepted")
		}
		stats := b.statsSnapshot()
		if stats.QueueOverflow != 1 || stats.Dropped != 1 {
			t.Fatalf("far-future stats = %+v", stats)
		}
		if item, wait, ok := b.next(now); item.kind != streamDequeueWait || ok || !wait.IsZero() {
			t.Fatalf("next after rejected far-future = %+v wait=%v ok=%v", item, wait, ok)
		}
	})

	t.Run("source filtering", func(t *testing.T) {
		peerA := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 21000}
		peerB := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 21001}
		configured := newStreamReceiveBuffer(4, frames, 8, delay, peerA, true)
		if configured.insert(0, 0, 0, samples(0), peerB, now) {
			t.Fatal("configured source accepted packet from other peer")
		}
		if !configured.insert(0, 0, 0, samples(0), peerA, now) {
			t.Fatal("configured source rejected configured peer")
		}
		if stats := configured.statsSnapshot(); stats.SourceDropped != 1 || stats.Dropped != 1 {
			t.Fatalf("configured source stats = %+v", stats)
		}

		learned := newStreamReceiveBuffer(4, frames, 8, delay, nil, false)
		if !learned.insert(0, 0, 0, samples(0), peerA, now) {
			t.Fatal("first packet from peer A failed")
		}
		if learned.insert(4, 1, 0, samples(1), peerB, now) {
			t.Fatal("learned source accepted packet from other peer")
		}
		if stats := learned.statsSnapshot(); stats.SourceDropped != 1 {
			t.Fatalf("learned source stats = %+v", stats)
		}
	})
}

func pwn302OpenStream(t *testing.T, session *pluginHostTestSession, streamID uint64, sendEndpoint *pluginhost.UDPEndpoint) (*net.UDPAddr, uint64) {
	t.Helper()
	msg := session.expectSuccess(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{
		StreamID:        streamID,
		Media:           pluginhost.MediaAudio,
		Channels:        uint16(fixture.Channels),
		SampleRate:      fixture.SampleRate,
		FramesPerPacket: uint16(fixture.FramesPerPacket),
		SendEndpoint:    sendEndpoint,
	})
	opened, ok := msg.Result.(*pluginhost.StreamOpenResult)
	if !ok || opened == nil || opened.UDPEndpoint == nil {
		t.Fatalf("stream.open result = %#v", msg.Result)
	}
	startMsg := session.expectSuccess(pluginhost.TypeStreamStart, &pluginhost.StreamStart{StreamID: streamID})
	started, ok := startMsg.Result.(*pluginhost.StreamStartResult)
	if !ok || started == nil {
		t.Fatalf("stream.start result = %#v", startMsg.Result)
	}
	return pluginHostUDPAddr(t, opened.UDPEndpoint), started.StartSamplePos
}

func pwn302EncodeBlock(t *testing.T, codec *audio.Codec, streamID uint64, block int, sequence uint32, samplePos uint64, flags audio.Flags) []byte {
	t.Helper()
	return pwn302EncodeBlockSamples(t, codec, streamID, block, sequence, samplePos, flags)
}

func pwn302EncodeBlockSamples(t *testing.T, codec *audio.Codec, streamID uint64, block int, sequence uint32, samplePos uint64, flags audio.Flags) []byte {
	t.Helper()
	input, err := fixture.InputBlock(block)
	if err != nil {
		t.Fatalf("InputBlock(%d): %v", block, err)
	}
	packet, err := codec.EncodeAudio(audio.AudioPacket{
		Flags:     flags,
		StreamID:  streamID,
		Sequence:  sequence,
		SamplePos: samplePos,
		Frames:    uint16(fixture.FramesPerPacket),
		Samples:   input,
	})
	if err != nil {
		t.Fatalf("EncodeAudio block %d: %v", block, err)
	}
	return packet
}

func pwn302ReadResponse(t *testing.T, peer *net.UDPConn, codec *audio.Codec, streamID uint64, timeout time.Duration) audio.AudioPacket {
	t.Helper()
	if err := peer.SetReadDeadline(time.Now().Add(timeout)); err != nil {
		t.Fatalf("SetReadDeadline: %v", err)
	}
	buf := make([]byte, audio.MaxPacketSize+64)
	n, _, err := peer.ReadFromUDP(buf)
	if err != nil {
		t.Fatalf("read stream response: %v", err)
	}
	packet, err := codec.DecodeAudio(buf[:n], streamID)
	if err != nil {
		t.Fatalf("DecodeAudio response: %v", err)
	}
	return packet
}

func pwn302AssertGolden(t *testing.T, got []float32, block int) {
	t.Helper()
	golden, err := fixture.LoadGolden()
	if err != nil {
		t.Fatalf("LoadGolden: %v", err)
	}
	want, err := golden.Block(block)
	if err != nil {
		t.Fatalf("golden.Block(%d): %v", block, err)
	}
	if err := fixture.CompareSamples(got, want); err != nil {
		t.Fatalf("block %d samples: %v", block, err)
	}
}

func pwn302StatsLineFor(t *testing.T, output *lockedBuffer, streamID uint64) string {
	t.Helper()
	prefix := "stream stats: id=" + strconv.FormatUint(streamID, 10) + " "
	for _, line := range strings.Split(output.String(), "\n") {
		if strings.Contains(line, prefix) {
			return line
		}
	}
	t.Fatalf("missing stats log %q in:\n%s", prefix, output.String())
	return ""
}

func pwn302StatsValue(t *testing.T, line, key string) uint64 {
	t.Helper()
	prefix := key + "="
	for _, field := range strings.Fields(line) {
		if strings.HasPrefix(field, prefix) {
			value, err := strconv.ParseUint(strings.TrimPrefix(field, prefix), 10, 64)
			if err != nil {
				t.Fatalf("parse %s from %q: %v", key, line, err)
			}
			return value
		}
	}
	t.Fatalf("missing %s in stats log line %q", key, line)
	return 0
}

func TestPWN302PluginHostReorderMissingDuplicateAndStats(t *testing.T) {
	requireNativeFixture(t)
	cfg := pluginTestConfig(t, gainModule)
	var output lockedBuffer
	logger := newPluginHostTestLogger(t, logging.LevelDebug, &output)
	session, _ := startPluginHostTestSessionWithOptions(t, cfg, Options{
		PID:                4242,
		Logger:             logger,
		streamReorderDelay: 100 * time.Millisecond,
	})
	session.expectSuccess(pluginhost.TypeInstanceCreate, &pluginhost.InstanceCreate{})
	session.expectSuccess(pluginhost.TypeParamSet, &pluginhost.ParamSet{ParameterID: "id:1", Value: 0.35})

	peer := newTestUDPPeer(t)
	codec := audio.DefaultCodec()

	// Reordered initial packets 2, 0, 1 and a duplicate of block 2 plus block 3
	// are queued before stream.start. The receive loop drains them before the
	// first pump tick, so this test does not depend on per-block wall-clock
	// round trips.
	const reorderID uint64 = 302
	openMsg := session.expectSuccess(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{
		StreamID:        reorderID,
		Media:           pluginhost.MediaAudio,
		Channels:        uint16(fixture.Channels),
		SampleRate:      fixture.SampleRate,
		FramesPerPacket: uint16(fixture.FramesPerPacket),
	})
	opened, ok := openMsg.Result.(*pluginhost.StreamOpenResult)
	if !ok || opened == nil || opened.UDPEndpoint == nil {
		t.Fatalf("stream.open result = %#v", openMsg.Result)
	}
	addr := pluginHostUDPAddr(t, opened.UDPEndpoint)
	for _, block := range []int{2, 0, 1, 2, 3} {
		sequence := uint32(block)
		samplePos := uint64(block * fixture.FramesPerPacket)
		packet := pwn302EncodeBlock(t, codec, reorderID, block, sequence, samplePos, 0)
		if _, err := peer.WriteToUDP(packet, addr); err != nil {
			t.Fatalf("write block %d: %v", block, err)
		}
	}
	startMsg := session.expectSuccess(pluginhost.TypeStreamStart, &pluginhost.StreamStart{StreamID: reorderID})
	if started, ok := startMsg.Result.(*pluginhost.StreamStartResult); !ok || started == nil || started.StartSamplePos != 0 {
		t.Fatalf("stream.start result = %#v, want startSamplePos 0", startMsg.Result)
	}
	for block := 0; block < 4; block++ {
		response := pwn302ReadResponse(t, peer, codec, reorderID, 3*time.Second)
		if response.Sequence != uint32(block) || response.SamplePos != uint64(block*fixture.FramesPerPacket) {
			t.Fatalf("response %d header = %+v, want sequence/samplePos %d/%d",
				block, response, block, block*fixture.FramesPerPacket)
		}
		pwn302AssertGolden(t, response.Samples, block)
	}
	// A stale packet from earlier in the stream is discarded too. The
	// continuous pump keeps emitting the next silent block with a continuous
	// sequence/sample position instead of replaying the stale packet.
	stale := pwn302EncodeBlock(t, codec, reorderID, 0, 0, 0, 0)
	if _, err := peer.WriteToUDP(stale, addr); err != nil {
		t.Fatalf("write stale: %v", err)
	}
	next := pwn302ReadResponse(t, peer, codec, reorderID, 3*time.Second)
	if next.Sequence != 4 || next.SamplePos != uint64(4*fixture.FramesPerPacket) ||
		next.Flags&audio.FlagSilence == 0 {
		t.Fatalf("response after stale = %+v, want continuous silent block 4", next)
	}
	time.Sleep(50 * time.Millisecond)
	session.expectSuccess(pluginhost.TypeStreamClose, &pluginhost.StreamClose{StreamID: reorderID})
	waitForPluginHostLog(t, &output, "stream stats: id=302")
	statsLine := pwn302StatsLineFor(t, &output, reorderID)
	if pwn302StatsValue(t, statsLine, "reordered") != 2 ||
		pwn302StatsValue(t, statsLine, "duplicate") != 1 ||
		pwn302StatsValue(t, statsLine, "stale") != 1 ||
		pwn302StatsValue(t, statsLine, "overflow") != 0 {
		t.Fatalf("reorder stream stats line = %q", statsLine)
	}

	// Missing block 1 between blocks 0 and 2 must be filled with silence,
	// with sequence/samplePos continuing in order. Use a fresh peer so packets
	// still queued from the previous stream cannot mix into this one. Both
	// input blocks are sent immediately after start, well before the reorder
	// delay elapses.
	const missingID uint64 = 303
	missingPeer := newTestUDPPeer(t)
	addr, startSamplePos := pwn302OpenStream(t, session, missingID, nil)
	if _, err := missingPeer.WriteToUDP(pwn302EncodeBlock(t, codec, missingID, 0, 0, startSamplePos, 0), addr); err != nil {
		t.Fatalf("write block 0: %v", err)
	}
	if _, err := missingPeer.WriteToUDP(pwn302EncodeBlock(t, codec, missingID, 2, 2, startSamplePos+uint64(2*fixture.FramesPerPacket), 0), addr); err != nil {
		t.Fatalf("write block 2: %v", err)
	}
	first := pwn302ReadResponse(t, missingPeer, codec, missingID, 3*time.Second)
	if first.Sequence != 0 || first.SamplePos != startSamplePos {
		t.Fatalf("first response = %+v, want samplePos %d", first, startSamplePos)
	}
	pwn302AssertGolden(t, first.Samples, 0)
	missing := pwn302ReadResponse(t, missingPeer, codec, missingID, 3*time.Second)
	if missing.Sequence != 1 || missing.SamplePos != startSamplePos+uint64(fixture.FramesPerPacket) ||
		missing.Flags&audio.FlagSilence == 0 || missing.Flags&audio.FlagDiscontinuity == 0 {
		t.Fatalf("missing response = %+v", missing)
	}
	for i, sample := range missing.Samples {
		if sample != 0 {
			t.Fatalf("missing response sample %d = %v, want 0", i, sample)
		}
	}
	second := pwn302ReadResponse(t, missingPeer, codec, missingID, 3*time.Second)
	if second.Sequence != 2 || second.SamplePos != startSamplePos+uint64(2*fixture.FramesPerPacket) {
		t.Fatalf("second response = %+v", second)
	}
	pwn302AssertGolden(t, second.Samples, 2)
	session.expectSuccess(pluginhost.TypeStreamClose, &pluginhost.StreamClose{StreamID: missingID})
	waitForPluginHostLog(t, &output, "stream stats: id=303")
	missingStatsLine := pwn302StatsLineFor(t, &output, missingID)
	if lost := pwn302StatsValue(t, missingStatsLine, "lost"); lost < 1 {
		t.Fatalf("missing stream stats line = %q, want lost >= 1", missingStatsLine)
	}

	session.expectSuccess(pluginhost.TypeInstanceDestroy, &pluginhost.InstanceDestroy{})
	session.expectSuccess(pluginhost.TypeShutdown, &pluginhost.Shutdown{})
	if err := session.waitExit(); err != nil {
		t.Fatalf("Run after shutdown: %v", err)
	}
}

func TestPWN302PluginHostRejectsOtherSourceAndReportsStats(t *testing.T) {
	requireNativeFixture(t)
	cfg := pluginTestConfig(t, gainModule)
	var output lockedBuffer
	logger := newPluginHostTestLogger(t, logging.LevelDebug, &output)
	session, _ := startPluginHostTestSessionWithOptions(t, cfg, Options{
		PID:                4242,
		Logger:             logger,
		streamReorderDelay: 100 * time.Millisecond,
	})
	session.expectSuccess(pluginhost.TypeInstanceCreate, &pluginhost.InstanceCreate{})
	session.expectSuccess(pluginhost.TypeParamSet, &pluginhost.ParamSet{ParameterID: "id:1", Value: 0.35})

	peerA := newTestUDPPeer(t)
	peerB := newTestUDPPeer(t)
	peerAPort := uint16(peerA.LocalAddr().(*net.UDPAddr).Port)
	const streamID uint64 = 310
	addr, _ := pwn302OpenStream(t, session, streamID, &pluginhost.UDPEndpoint{Host: "127.0.0.1", Port: peerAPort})
	codec := audio.DefaultCodec()

	if _, err := peerB.WriteToUDP(pwn302EncodeBlock(t, codec, streamID, 0, 0, 0, 0), addr); err != nil {
		t.Fatalf("write from peer B: %v", err)
	}
	if _, err := peerA.WriteToUDP(pwn302EncodeBlock(t, codec, streamID, 0, 0, 0, 0), addr); err != nil {
		t.Fatalf("write from peer A: %v", err)
	}
	response := pwn302ReadResponse(t, peerA, codec, streamID, 3*time.Second)
	if response.Sequence != 0 || response.SamplePos != 0 {
		t.Fatalf("peer A response = %+v", response)
	}
	pwn302AssertGolden(t, response.Samples, 0)
	session.expectSuccess(pluginhost.TypeStreamClose, &pluginhost.StreamClose{StreamID: streamID})
	waitForPluginHostLog(t, &output, "stream stats: id=310")
	if line := pwn302StatsLineFor(t, &output, streamID); pwn302StatsValue(t, line, "source-dropped") != 1 {
		t.Fatalf("stream stats did not record source-dropped=1: %q", line)
	}
	session.expectSuccess(pluginhost.TypeInstanceDestroy, &pluginhost.InstanceDestroy{})
	session.expectSuccess(pluginhost.TypeShutdown, &pluginhost.Shutdown{})
	if err := session.waitExit(); err != nil {
		t.Fatalf("Run after shutdown: %v", err)
	}
}

func TestPWN302PluginHostInputlessAndOutputlessStreams(t *testing.T) {
	requireNativeFixture(t)

	t.Run("inputless stream produces without received packets", func(t *testing.T) {
		path, err := clapfixture.BuildVariant("gain-asym-0in-2out")
		if err != nil {
			t.Fatalf("build 0in/2out fixture: %v", err)
		}
		cfg := pluginTestConfig(t, path)
		var output lockedBuffer
		logger := newPluginHostTestLogger(t, logging.LevelDebug, &output)
		session, _ := startPluginHostTestSessionWithOptions(t, cfg, Options{PID: 4242, Logger: logger})
		session.expectSuccess(pluginhost.TypeInstanceCreate, &pluginhost.InstanceCreate{})

		peer := newTestUDPPeer(t)
		port := uint16(peer.LocalAddr().(*net.UDPAddr).Port)
		const streamID uint64 = 320
		in, out := uint16(0), uint16(2)
		openMsg := session.expectSuccess(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{
			StreamID:        streamID,
			Media:           pluginhost.MediaAudio,
			AudioIn:         &in,
			AudioOut:        &out,
			SampleRate:      fixture.SampleRate,
			FramesPerPacket: uint16(fixture.FramesPerPacket),
			SendEndpoint:    &pluginhost.UDPEndpoint{Host: "127.0.0.1", Port: port},
		})
		opened, ok := openMsg.Result.(*pluginhost.StreamOpenResult)
		if !ok || opened == nil || opened.UDPEndpoint == nil {
			t.Fatalf("stream.open result = %#v", openMsg.Result)
		}
		session.expectSuccess(pluginhost.TypeStreamStart, &pluginhost.StreamStart{StreamID: streamID})

		codec := pwn301StreamCodec(t, uint16(fixture.FramesPerPacket), 0, 2)
		first := pwn302ReadResponse(t, peer, codec, streamID, 3*time.Second)
		second := pwn302ReadResponse(t, peer, codec, streamID, 3*time.Second)
		if first.Sequence != 0 || first.SamplePos != 0 || first.Frames != uint16(fixture.FramesPerPacket) ||
			len(first.Samples) != 2*fixture.FramesPerPacket {
			t.Fatalf("inputless first response = %+v", first)
		}
		if second.Sequence != 1 || second.SamplePos != uint64(fixture.FramesPerPacket) ||
			second.Frames != uint16(fixture.FramesPerPacket) {
			t.Fatalf("inputless second response = %+v", second)
		}
		session.expectSuccess(pluginhost.TypeStreamClose, &pluginhost.StreamClose{StreamID: streamID})
		endpoint := pluginHostUDPAddr(t, opened.UDPEndpoint)
		probe, err := net.ListenUDP("udp", endpoint)
		if err != nil {
			t.Fatalf("UDP socket not released after inputless stream close: %v", err)
		}
		_ = probe.Close()
		waitForPluginHostLog(t, &output, "stream stats: id=320")
		session.expectSuccess(pluginhost.TypeInstanceDestroy, &pluginhost.InstanceDestroy{})
		session.expectSuccess(pluginhost.TypeShutdown, &pluginhost.Shutdown{})
		if err := session.waitExit(); err != nil {
			t.Fatalf("Run after shutdown: %v", err)
		}
	})

	t.Run("outputless stream processes without sending packets", func(t *testing.T) {
		path, err := clapfixture.BuildVariant("gain-asym-2in-0out")
		if err != nil {
			t.Fatalf("build 2in/0out fixture: %v", err)
		}
		cfg := pluginTestConfig(t, path)
		var output lockedBuffer
		logger := newPluginHostTestLogger(t, logging.LevelDebug, &output)
		session, _ := startPluginHostTestSessionWithOptions(t, cfg, Options{PID: 4242, Logger: logger})
		session.expectSuccess(pluginhost.TypeInstanceCreate, &pluginhost.InstanceCreate{})

		peer := newTestUDPPeer(t)
		const streamID uint64 = 321
		in, out := uint16(2), uint16(0)
		openMsg := session.expectSuccess(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{
			StreamID:        streamID,
			Media:           pluginhost.MediaAudio,
			AudioIn:         &in,
			AudioOut:        &out,
			SampleRate:      fixture.SampleRate,
			FramesPerPacket: uint16(fixture.FramesPerPacket),
		})
		opened, ok := openMsg.Result.(*pluginhost.StreamOpenResult)
		if !ok || opened == nil || opened.UDPEndpoint == nil {
			t.Fatalf("stream.open result = %#v", openMsg.Result)
		}
		session.expectSuccess(pluginhost.TypeStreamStart, &pluginhost.StreamStart{StreamID: streamID})
		addr := pluginHostUDPAddr(t, opened.UDPEndpoint)
		codec := pwn301StreamCodec(t, uint16(fixture.FramesPerPacket), 2, 0)
		input, err := fixture.InputBlock(0)
		if err != nil {
			t.Fatalf("InputBlock: %v", err)
		}
		packet, err := codec.EncodeAudio(audio.AudioPacket{
			StreamID:  streamID,
			Sequence:  0,
			SamplePos: 0,
			Frames:    uint16(fixture.FramesPerPacket),
			Samples:   input,
		})
		if err != nil {
			t.Fatalf("EncodeAudio: %v", err)
		}
		if _, err := peer.WriteToUDP(packet, addr); err != nil {
			t.Fatalf("write outputless packet: %v", err)
		}
		// Let the continuous pump process at least the first block.
		time.Sleep(100 * time.Millisecond)
		if err := peer.SetReadDeadline(time.Now().Add(60 * time.Millisecond)); err != nil {
			t.Fatalf("SetReadDeadline: %v", err)
		}
		buf := make([]byte, audio.MaxPacketSize+64)
		if n, _, err := peer.ReadFromUDP(buf); err == nil {
			t.Fatalf("outputless stream returned unexpected %d-byte packet", n)
		} else if netErr, ok := err.(net.Error); !ok || !netErr.Timeout() {
			t.Fatalf("outputless read error = %v, want timeout", err)
		}
		session.expectSuccess(pluginhost.TypeStreamClose, &pluginhost.StreamClose{StreamID: streamID})
		waitForPluginHostLog(t, &output, "stream stats: id=321")
		got := output.String()
		if !strings.Contains(got, "output=0") || strings.Contains(got, "processed=0") || !strings.Contains(got, "processed=") {
			t.Fatalf("outputless stats = %s", got)
		}
		probe, err := net.ListenUDP("udp", addr)
		if err != nil {
			t.Fatalf("UDP socket not released after outputless close: %v", err)
		}
		_ = probe.Close()
		session.expectSuccess(pluginhost.TypeInstanceDestroy, &pluginhost.InstanceDestroy{})
		session.expectSuccess(pluginhost.TypeShutdown, &pluginhost.Shutdown{})
		if err := session.waitExit(); err != nil {
			t.Fatalf("Run after shutdown: %v", err)
		}
	})
}

func TestPWN302GapWaitStillAcceptsReorderedPacket(t *testing.T) {
	// Verify the receive path only enqueues and wakes the processing goroutine;
	// a stream blocked waiting for a gap deadline still accepts later packets.
	b := newStreamReceiveBuffer(4, 4, 8, time.Hour, nil, false)
	now := time.Unix(200, 0)
	b.insert(0, 0, 0, make([]float32, 8), nil, now)
	item, _, _ := b.next(now)
	b.consumeSlot(item.slot, make([]float32, 8))
	b.insert(8, 2, 0, make([]float32, 8), nil, now)
	if item, wait, ok := b.next(now); item.kind != streamDequeueWait || !ok || wait.IsZero() {
		t.Fatalf("gap wait = %+v wait=%v ok=%v", item, wait, ok)
	}
	// Inserting the missing block must be accepted without waiting for the
	// hour-long gap deadline and must unblock ordered processing.
	if !b.insert(4, 1, 0, make([]float32, 8), nil, now.Add(time.Millisecond)) {
		t.Fatal("insert missing block failed while gap timer pending")
	}
	for _, want := range []uint64{4, 8} {
		item, _, _ := b.next(now.Add(time.Millisecond))
		if item.kind != streamDequeuePacket || item.samplePos != want {
			t.Fatalf("next = %+v, want packet %d", item, want)
		}
		b.consumeSlot(item.slot, make([]float32, 8))
	}
	if stats := b.statsSnapshot(); stats.Lost != 0 || stats.Reordered == 0 {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestPWN302ReceiveLoopDoesNotWaitForPluginProcessing(t *testing.T) {
	requireNativeFixture(t)
	cfg := pluginTestConfig(t, gainModule)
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
		cfg:      cfg,
		audioCfg: audioCfg,
		instance: instance,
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
	const streamID uint64 = 330
	if _, perr := state.openStream(&pluginhost.StreamOpen{
		StreamID:        streamID,
		Media:           pluginhost.MediaAudio,
		Channels:        uint16(fixture.Channels),
		SampleRate:      fixture.SampleRate,
		FramesPerPacket: uint16(fixture.FramesPerPacket),
	}); perr != nil {
		t.Fatalf("openStream: %v", perr)
	}
	if _, perr := state.startStream(streamID); perr != nil {
		t.Fatalf("startStream: %v", perr)
	}
	stream := state.audioStream(streamID)

	// Hold the instance write lock so ProcessFloat blocks at its RLock. The
	// receive loop must still accept and buffer incoming packets.
	instance.mu.Lock()
	locked := true
	unlock := func() {
		if locked {
			instance.mu.Unlock()
			locked = false
		}
	}
	defer unlock()

	peer := newTestUDPPeer(t)
	addr := pluginHostUDPAddr(t, state.endpoint)
	codec := audio.DefaultCodec()
	for block := 0; block < 2; block++ {
		packet := pwn302EncodeBlock(t, codec, streamID, block, uint32(block), uint64(block*fixture.FramesPerPacket), 0)
		if _, err := peer.WriteToUDP(packet, addr); err != nil {
			t.Fatalf("write block %d: %v", block, err)
		}
	}
	deadline := time.Now().Add(2 * time.Second)
	for stream.Stats().Accepted < 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if got := stream.Stats(); got.Accepted < 2 || got.Processed != 0 {
		t.Fatalf("while plugin processing blocked: stats = %+v, want 2 accepted and 0 processed", got)
	}
	unlock()
	// After unlocking, both accepted blocks are processed and returned.
	for block := 0; block < 2; block++ {
		response := pwn302ReadResponse(t, peer, codec, streamID, 2*time.Second)
		if response.Sequence != uint32(block) || response.SamplePos != uint64(block*fixture.FramesPerPacket) {
			t.Fatalf("response %d = %+v", block, response)
		}
	}
}
