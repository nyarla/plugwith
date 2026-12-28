package pwnetpluginhost

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/nyarla/plugwith/network/audio"
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/fixture"
	"github.com/nyarla/plugwith/network/pluginhost"
	"github.com/nyarla/plugwith/network/proto"
)

type pluginHostTestSession struct {
	t        *testing.T
	cfg      config.PluginHostConfig
	inW      *io.PipeWriter
	outR     *io.PipeReader
	writer   *pluginhost.FrameWriter
	reader   *pluginhost.FrameReader
	done     chan error
	nextID   int
	waitOnce sync.Once
	exitErr  error
}

func startPluginHostTestSession(t *testing.T, cfg config.PluginHostConfig) (*pluginHostTestSession, *pluginhost.Ready) {
	t.Helper()
	return startPluginHostTestSessionWithOptions(t, cfg, Options{PID: 4242})
}

func startPluginHostTestSessionWithOptions(t *testing.T, cfg config.PluginHostConfig, opts Options) (*pluginHostTestSession, *pluginhost.Ready) {
	t.Helper()
	if opts.PID <= 0 {
		opts.PID = 4242
	}
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	s := &pluginHostTestSession{
		t:      t,
		cfg:    cfg,
		inW:    inW,
		outR:   outR,
		writer: pluginhost.NewFrameWriter(inW, pluginhost.DefaultMaxFrameBytes),
		reader: pluginhost.NewFrameReader(outR, pluginhost.DefaultMaxFrameBytes),
		done:   make(chan error, 1),
	}
	go func() {
		err := Run(cfg, inR, outW, opts)
		_ = outW.Close()
		s.done <- err
	}()
	t.Cleanup(func() {
		_ = s.outR.Close()
		if err := s.waitExit(); err != nil {
			t.Errorf("pluginHost Run: %v", err)
		}
	})
	readyMsg := s.readMessage()
	if readyMsg.Type != pluginhost.TypeReady || readyMsg.Payload == nil {
		t.Fatalf("first pluginHost message = %#v, want ready", readyMsg)
	}
	ready, ok := readyMsg.Payload.(*pluginhost.Ready)
	if !ok || ready == nil {
		t.Fatalf("ready payload = %#v", readyMsg.Payload)
	}
	if ready.PID != 4242 {
		t.Fatalf("ready PID = %d, want 4242", ready.PID)
	}
	if ready.UDPEndpoint == nil {
		t.Fatal("ready has no UDP endpoint")
	}
	if ready.UDPEndpoint.Host != cfg.UDP.BindHost ||
		ready.UDPEndpoint.Port < cfg.UDP.PortMin || ready.UDPEndpoint.Port > cfg.UDP.PortMax {
		t.Fatalf("ready UDP endpoint = %+v, want host %s port in %d-%d",
			ready.UDPEndpoint, cfg.UDP.BindHost, cfg.UDP.PortMin, cfg.UDP.PortMax)
	}
	return s, ready
}

func (s *pluginHostTestSession) waitExit() error {
	s.waitOnce.Do(func() {
		if s.inW != nil {
			_ = s.inW.Close()
		}
		select {
		case s.exitErr = <-s.done:
		case <-time.After(3 * time.Second):
			s.exitErr = errors.New("pluginHost did not exit in time")
		}
	})
	return s.exitErr
}

func (s *pluginHostTestSession) readMessage() *pluginhost.Message {
	s.t.Helper()
	type result struct {
		msg *pluginhost.Message
		err error
	}
	ch := make(chan result, 1)
	go func() {
		frame, err := s.reader.ReadFrame()
		if err != nil {
			ch <- result{err: err}
			return
		}
		msg, err := pluginhost.Decode(frame)
		ch <- result{msg: msg, err: err}
	}()
	select {
	case res := <-ch:
		if res.err != nil {
			s.t.Fatalf("read pluginHost message: %v", res.err)
		}
		return res.msg
	case <-time.After(3 * time.Second):
		s.t.Fatal("timed out waiting for pluginHost message")
		return nil
	}
}

func (s *pluginHostTestSession) request(typ pluginhost.MessageType, payload any) *pluginhost.Message {
	s.t.Helper()
	s.nextID++
	id := fmt.Sprintf("test-%d", s.nextID)
	req, err := pluginhost.NewRequest(id, typ, payload)
	if err != nil {
		s.t.Fatalf("NewRequest(%s): %v", typ, err)
	}
	frame, err := pluginhost.Encode(req)
	if err != nil {
		s.t.Fatalf("Encode(%s): %v", typ, err)
	}
	if err := s.writer.WriteFrame(frame); err != nil {
		s.t.Fatalf("WriteFrame(%s): %v", typ, err)
	}
	for {
		msg := s.readMessage()
		if msg.ReplyTo == id {
			return msg
		}
		// Plugin-originated events may be interleaved with request responses.
		if msg.Type == pluginhost.TypeEventParamChanged && msg.ReplyTo == "" {
			continue
		}
		s.t.Fatalf("%s replyTo = %q, want %q: %#v", typ, msg.ReplyTo, id, msg)
	}
}

func (s *pluginHostTestSession) expectSuccess(typ pluginhost.MessageType, payload any) *pluginhost.Message {
	s.t.Helper()
	msg := s.request(typ, payload)
	if msg.Type != typ || msg.OK == nil || !*msg.OK || msg.Error != nil {
		s.t.Fatalf("%s response = %#v, want success", typ, msg)
	}
	return msg
}

func (s *pluginHostTestSession) expectError(typ pluginhost.MessageType, payload any, code proto.ErrorCode) *pluginhost.Message {
	s.t.Helper()
	msg := s.request(typ, payload)
	if msg.Type != pluginhost.TypeError || msg.Error == nil || msg.Error.Code != code {
		s.t.Fatalf("%s response = %#v, want error code %s", typ, msg, code)
	}
	return msg
}

func pluginHostUDPAddr(t *testing.T, endpoint *pluginhost.UDPEndpoint) *net.UDPAddr {
	t.Helper()
	addr, err := net.ResolveUDPAddr("udp", net.JoinHostPort(endpoint.Host, fmt.Sprintf("%d", endpoint.Port)))
	if err != nil {
		t.Fatalf("ResolveUDPAddr(%+v): %v", endpoint, err)
	}
	return addr
}

func newTestUDPPeer(t *testing.T) *net.UDPConn {
	t.Helper()
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("ListenUDP peer: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func TestPluginHostUDPStreamProcessesGainAndClosesSocket(t *testing.T) {
	requireNativeFixture(t)
	cfg := pluginTestConfig(t, gainModule)
	session, ready := startPluginHostTestSessionWithOptions(t, cfg, Options{
		PID:                4242,
		streamReorderDelay: 100 * time.Millisecond,
	})

	openWithoutInstance := session.expectError(pluginhost.TypeStreamOpen,
		&pluginhost.StreamOpen{StreamID: 1}, proto.ErrorCodeUnknownInstance)
	_ = openWithoutInstance

	createMsg := session.expectSuccess(pluginhost.TypeInstanceCreate, &pluginhost.InstanceCreate{})
	info, ok := createMsg.Result.(*pluginhost.InstanceInfo)
	if !ok || info == nil || info.UDPEndpoint == nil {
		t.Fatalf("instance.create result = %#v", createMsg.Result)
	}
	// The PoC golden expects the gain fixture's -6 dB value, now configured
	// explicitly after PWN-102 removed the implicit pluginHost setup.
	session.expectSuccess(pluginhost.TypeParamSet, &pluginhost.ParamSet{ParameterID: "id:1", Value: 0.35})
	if info.UDPEndpoint.Host != ready.UDPEndpoint.Host || info.UDPEndpoint.Port != ready.UDPEndpoint.Port {
		t.Fatalf("instance UDP endpoint = %+v, ready endpoint = %+v", info.UDPEndpoint, ready.UDPEndpoint)
	}

	const streamID uint64 = 42
	openMsg := session.expectSuccess(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{
		StreamID:        streamID,
		Media:           "audio",
		Channels:        uint16(fixture.Channels),
		SampleRate:      fixture.SampleRate,
		FramesPerPacket: uint16(fixture.FramesPerPacket),
	})
	opened, ok := openMsg.Result.(*pluginhost.StreamOpenResult)
	if !ok || opened == nil || opened.StreamID != streamID || opened.State != pluginhost.StreamStateCreated ||
		opened.UDPEndpoint == nil {
		t.Fatalf("stream.open result = %#v", openMsg.Result)
	}
	if opened.UDPEndpoint.Port != ready.UDPEndpoint.Port {
		t.Fatalf("stream.open endpoint = %+v, want port %d", opened.UDPEndpoint, ready.UDPEndpoint.Port)
	}

	peer := newTestUDPPeer(t)
	pluginHostAddr := pluginHostUDPAddr(t, opened.UDPEndpoint)
	codec := audio.DefaultCodec()
	golden, err := fixture.LoadGolden()
	if err != nil {
		t.Fatalf("LoadGolden: %v", err)
	}

	// Invalid packets must be dropped without a response and without killing
	// the receive loop.
	baseInput, err := fixture.InputBlock(0)
	if err != nil {
		t.Fatalf("InputBlock: %v", err)
	}
	basePacket, err := codec.EncodeAudio(audio.AudioPacket{
		StreamID:  streamID,
		Sequence:  99,
		SamplePos: 99 * uint64(fixture.FramesPerPacket),
		Frames:    audio.FramesPerPacket,
		Samples:   baseInput,
	})
	if err != nil {
		t.Fatalf("EncodeAudio invalid base: %v", err)
	}
	invalidPackets := [][]byte{
		basePacket[:len(basePacket)-1],
	}
	mutateBase := func(fn func([]byte)) []byte {
		data := append([]byte(nil), basePacket...)
		fn(data)
		return data
	}
	invalidPackets = append(invalidPackets,
		mutateBase(func(b []byte) { b[8] ^= 0xff }), // unknown stream ID
		mutateBase(func(b []byte) { b[0] = 'X' }),   // bad magic
		mutateBase(func(b []byte) { b[4] = 2 }),     // unsupported version
		mutateBase(func(b []byte) { b[5] = byte(audio.MediaMIDI) }),
		mutateBase(func(b []byte) { b[6] = 0x04 }), // unknown flags
		mutateBase(func(b []byte) { binary.LittleEndian.PutUint16(b[20:22], audio.FramesPerPacket-1) }),
		mutateBase(func(b []byte) { binary.LittleEndian.PutUint16(b[22:24], uint16(audio.PayloadSize-1)) }),
		append(append([]byte(nil), basePacket...), 0),
		append(append([]byte(nil), basePacket...), make([]byte, audio.MaxPacketSize-len(basePacket)+1)...),
	)
	for _, packet := range invalidPackets {
		if _, err := peer.WriteToUDP(packet, pluginHostAddr); err != nil {
			t.Fatalf("write invalid UDP packet: %v", err)
		}
	}

	// Queue every input block before starting the continuous pump so the
	// receive loop drains them before the first processing tick.
	for block := 0; block < fixture.Blocks; block++ {
		input, err := fixture.InputBlock(block)
		if err != nil {
			t.Fatalf("InputBlock(%d): %v", block, err)
		}
		flags := audio.Flags(0)
		if block == 1 {
			flags = audio.FlagDiscontinuity
		}
		encoded, err := codec.EncodeAudio(audio.AudioPacket{
			Flags:     flags,
			StreamID:  streamID,
			Sequence:  uint32(block),
			SamplePos: uint64(block * fixture.FramesPerPacket),
			Frames:    audio.FramesPerPacket,
			Samples:   input,
		})
		if err != nil {
			t.Fatalf("EncodeAudio block %d: %v", block, err)
		}
		if _, err := peer.WriteToUDP(encoded, pluginHostAddr); err != nil {
			t.Fatalf("write audio block %d: %v", block, err)
		}
	}
	startMsg := session.expectSuccess(pluginhost.TypeStreamStart, &pluginhost.StreamStart{StreamID: streamID})
	if started, ok := startMsg.Result.(*pluginhost.StreamStartResult); !ok || started == nil ||
		started.StreamID != streamID || started.State != pluginhost.StreamStateStarted {
		t.Fatalf("stream.start result = %#v", startMsg.Result)
	}
	if err := peer.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("SetDeadline: %v", err)
	}
	readBuf := make([]byte, audio.MaxPacketSize+64)
	for block := 0; block < fixture.Blocks; block++ {
		flags := audio.Flags(0)
		if block == 1 {
			flags = audio.FlagDiscontinuity
		}
		n, from, err := peer.ReadFromUDP(readBuf)
		if err != nil {
			t.Fatalf("read audio response %d: %v", block, err)
		}
		if from.Port != int(opened.UDPEndpoint.Port) {
			t.Fatalf("response source = %v, want pluginHost endpoint %v", from, opened.UDPEndpoint)
		}
		response, err := codec.DecodeAudio(readBuf[:n], streamID)
		if err != nil {
			t.Fatalf("decode response %d: %v", block, err)
		}
		if response.StreamID != streamID || response.Sequence != uint32(block) ||
			response.SamplePos != uint64(block*fixture.FramesPerPacket) ||
			response.Frames != audio.FramesPerPacket || response.Flags != flags {
			t.Fatalf("response %d header = %+v, want stream %d seq %d flags %d",
				block, response, streamID, block, flags)
		}
		want, err := golden.Block(block)
		if err != nil {
			t.Fatalf("golden.Block(%d): %v", block, err)
		}
		if err := fixture.CompareSamples(response.Samples, want); err != nil {
			t.Fatalf("response %d samples do not match golden: %v", block, err)
		}
	}

	closeMsg := session.expectSuccess(pluginhost.TypeStreamClose, &pluginhost.StreamClose{StreamID: streamID, Reason: "test done"})
	if closed, ok := closeMsg.Result.(*pluginhost.StreamCloseResult); !ok || closed == nil ||
		closed.StreamID != streamID || closed.State != pluginhost.StreamStateStopped {
		t.Fatalf("stream.close result = %#v", closeMsg.Result)
	}
	probe, err := net.ListenUDP("udp", pluginHostAddr)
	if err != nil {
		t.Fatalf("pluginHost UDP socket was not closed after stream.close: %v", err)
	}
	_ = probe.Close()

	// A new stream can reopen a fresh socket and process audio again.
	const secondStreamID uint64 = 43
	reopenedMsg := session.expectSuccess(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{StreamID: secondStreamID})
	reopened, ok := reopenedMsg.Result.(*pluginhost.StreamOpenResult)
	if !ok || reopened == nil || reopened.StreamID != secondStreamID ||
		reopened.State != pluginhost.StreamStateCreated || reopened.UDPEndpoint == nil {
		t.Fatalf("reopened stream.open result = %#v", reopenedMsg.Result)
	}
	secondStartMsg := session.expectSuccess(pluginhost.TypeStreamStart, &pluginhost.StreamStart{StreamID: secondStreamID})
	secondStarted, ok := secondStartMsg.Result.(*pluginhost.StreamStartResult)
	if !ok || secondStarted == nil {
		t.Fatalf("reopened stream.start result = %#v", secondStartMsg.Result)
	}
	if secondStarted.StartSamplePos < uint64(fixture.Blocks*fixture.FramesPerPacket) ||
		secondStarted.StartSamplePos%uint64(fixture.FramesPerPacket) != 0 {
		t.Fatalf("reopened startSamplePos = %d, want advanced multiple of %d",
			secondStarted.StartSamplePos, fixture.FramesPerPacket)
	}
	if err := peer.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("SetDeadline reopen: %v", err)
	}
	input, err := fixture.InputBlock(0)
	if err != nil {
		t.Fatalf("InputBlock reopen: %v", err)
	}
	encoded, err := codec.EncodeAudio(audio.AudioPacket{
		StreamID:  secondStreamID,
		Sequence:  0,
		SamplePos: secondStarted.StartSamplePos,
		Frames:    audio.FramesPerPacket,
		Samples:   input,
	})
	if err != nil {
		t.Fatalf("EncodeAudio reopen: %v", err)
	}
	secondPeer := newTestUDPPeer(t)
	secondAddr := pluginHostUDPAddr(t, reopened.UDPEndpoint)
	if _, err := secondPeer.WriteToUDP(encoded, secondAddr); err != nil {
		t.Fatalf("write reopened audio: %v", err)
	}
	if err := secondPeer.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("SetDeadline reopened peer: %v", err)
	}
	n, _, err := secondPeer.ReadFromUDP(readBuf)
	if err != nil {
		t.Fatalf("read reopened audio: %v", err)
	}
	response, err := codec.DecodeAudio(readBuf[:n], secondStreamID)
	if err != nil {
		t.Fatalf("decode reopened audio: %v", err)
	}
	if response.Sequence != 0 || response.SamplePos != secondStarted.StartSamplePos {
		t.Fatalf("reopened response = %+v, want sequence 0 samplePos %d",
			response, secondStarted.StartSamplePos)
	}
	want, err := golden.Block(0)
	if err != nil {
		t.Fatalf("golden.Block reopen: %v", err)
	}
	if err := fixture.CompareSamples(response.Samples, want); err != nil {
		t.Fatalf("reopened response samples do not match golden: %v", err)
	}
	session.expectSuccess(pluginhost.TypeStreamClose, &pluginhost.StreamClose{StreamID: secondStreamID})

	session.expectSuccess(pluginhost.TypeShutdown, &pluginhost.Shutdown{})
	if err := session.waitExit(); err != nil {
		t.Fatalf("Run after shutdown: %v", err)
	}
}

func TestPluginHostStreamLifecycleErrors(t *testing.T) {
	requireNativeFixture(t)
	cfg := pluginTestConfig(t, gainModule)
	session, _ := startPluginHostTestSession(t, cfg)

	session.expectError(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{StreamID: 1}, proto.ErrorCodeUnknownInstance)

	session.expectSuccess(pluginhost.TypeInstanceCreate, &pluginhost.InstanceCreate{})
	session.expectError(pluginhost.TypeStreamStart, &pluginhost.StreamStart{StreamID: 1}, proto.ErrorCodeInvalidMessage)
	session.expectError(pluginhost.TypeStreamClose, &pluginhost.StreamClose{StreamID: 1}, proto.ErrorCodeInvalidMessage)
	session.expectError(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{
		StreamID:   1,
		SampleRate: fixture.SampleRate + 1,
	}, proto.ErrorCodeSampleRateMismatch)
	session.expectError(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{
		StreamID: 1,
		Channels: uint16(fixture.Channels) + 1,
	}, proto.ErrorCodeInvalidMessage)
	// Per-stream framesPerPacket may differ from the instance default, but
	// exceeding the packet MTU for the resolved channels is rejected at
	// stream.open time.
	session.expectError(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{
		StreamID:        1,
		FramesPerPacket: 147,
	}, proto.ErrorCodeInvalidMessage)
	const customFramesID uint64 = 5
	session.expectSuccess(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{
		StreamID:        customFramesID,
		Channels:        uint16(fixture.Channels),
		SampleRate:      fixture.SampleRate,
		FramesPerPacket: uint16(fixture.FramesPerPacket) - 64,
	})
	session.expectSuccess(pluginhost.TypeStreamClose, &pluginhost.StreamClose{StreamID: customFramesID})

	const unstartedID uint64 = 6
	session.expectSuccess(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{StreamID: unstartedID})
	session.expectSuccess(pluginhost.TypeStreamClose, &pluginhost.StreamClose{StreamID: unstartedID})

	const streamID uint64 = 7
	session.expectSuccess(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{StreamID: streamID})
	session.expectError(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{StreamID: 8}, proto.ErrorCodeConnectionConflict)
	session.expectSuccess(pluginhost.TypeStreamStart, &pluginhost.StreamStart{StreamID: streamID})
	session.expectError(pluginhost.TypeStreamStart, &pluginhost.StreamStart{StreamID: streamID}, proto.ErrorCodeInvalidMessage)
	session.expectSuccess(pluginhost.TypeStreamClose, &pluginhost.StreamClose{StreamID: streamID})
	session.expectError(pluginhost.TypeStreamClose, &pluginhost.StreamClose{StreamID: streamID}, proto.ErrorCodeInvalidMessage)
	session.expectError(pluginhost.TypeStreamStart, &pluginhost.StreamStart{StreamID: streamID}, proto.ErrorCodeInvalidMessage)

	// instance.destroy closes an active stream before unloading the plugin.
	const destroyStreamID uint64 = 10
	destroyOpen := session.expectSuccess(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{StreamID: destroyStreamID})
	destroyOpened, ok := destroyOpen.Result.(*pluginhost.StreamOpenResult)
	if !ok || destroyOpened == nil || destroyOpened.UDPEndpoint == nil {
		t.Fatalf("stream.open before destroy result = %#v", destroyOpen.Result)
	}
	session.expectSuccess(pluginhost.TypeStreamStart, &pluginhost.StreamStart{StreamID: destroyStreamID})
	session.expectSuccess(pluginhost.TypeInstanceDestroy, &pluginhost.InstanceDestroy{})
	destroyAddr := pluginHostUDPAddr(t, destroyOpened.UDPEndpoint)
	probe, err := net.ListenUDP("udp", destroyAddr)
	if err != nil {
		t.Fatalf("active stream socket remained open after instance.destroy: %v", err)
	}
	_ = probe.Close()
	session.expectError(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{StreamID: 9}, proto.ErrorCodeUnknownInstance)
	session.expectSuccess(pluginhost.TypeShutdown, &pluginhost.Shutdown{})
	if err := session.waitExit(); err != nil {
		t.Fatalf("Run after shutdown: %v", err)
	}
}

func TestPluginHostShutdownClosesActiveStreamSocket(t *testing.T) {
	requireNativeFixture(t)
	cfg := pluginTestConfig(t, gainModule)
	session, ready := startPluginHostTestSession(t, cfg)
	session.expectSuccess(pluginhost.TypeInstanceCreate, &pluginhost.InstanceCreate{})
	const streamID uint64 = 11
	openMsg := session.expectSuccess(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{StreamID: streamID})
	opened, ok := openMsg.Result.(*pluginhost.StreamOpenResult)
	if !ok || opened == nil || opened.UDPEndpoint == nil {
		t.Fatalf("stream.open result = %#v", openMsg.Result)
	}
	session.expectSuccess(pluginhost.TypeStreamStart, &pluginhost.StreamStart{StreamID: streamID})
	// Let the receive goroutine enter its blocking read before shutdown.
	time.Sleep(20 * time.Millisecond)

	session.expectSuccess(pluginhost.TypeShutdown, &pluginhost.Shutdown{})
	if err := session.waitExit(); err != nil {
		t.Fatalf("Run after shutdown: %v", err)
	}
	probe, err := net.ListenUDP("udp", pluginHostUDPAddr(t, ready.UDPEndpoint))
	if err != nil {
		t.Fatalf("pluginHost UDP socket remained open after shutdown: %v", err)
	}
	_ = probe.Close()
}

func TestPluginHostBindUDPSelectsFreePortInRange(t *testing.T) {
	reserved, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("ListenUDP reserved: %v", err)
	}
	defer reserved.Close()
	port := reserved.LocalAddr().(*net.UDPAddr).Port
	maxPort := port + 50
	if maxPort > 65535 {
		maxPort = 65535
	}
	cfg := config.UDPConfig{
		BindHost: "127.0.0.1",
		PortMin:  uint16(port),
		PortMax:  uint16(maxPort),
	}
	conn, endpoint, err := bindPluginHostUDP(cfg)
	if err != nil {
		t.Fatalf("bindPluginHostUDP: %v", err)
	}
	defer conn.Close()
	if endpoint.Port == uint16(port) {
		t.Fatalf("bindPluginHostUDP reused busy port %d", port)
	}
	if endpoint.Host != cfg.BindHost || endpoint.Port < cfg.PortMin || endpoint.Port > cfg.PortMax {
		t.Fatalf("endpoint = %+v, want host %s port in %d-%d", endpoint, cfg.BindHost, cfg.PortMin, cfg.PortMax)
	}

	single := config.UDPConfig{BindHost: "127.0.0.1", PortMin: uint16(port), PortMax: uint16(port)}
	if conn, endpoint, err := bindPluginHostUDP(single); err == nil {
		_ = conn.Close()
		t.Fatalf("bindPluginHostUDP on busy single port returned %+v", endpoint)
	}
}

func TestPluginHostStreamReceiveDoesNotHangOnConcurrentClose(t *testing.T) {
	requireNativeFixture(t)
	cfg := pluginTestConfig(t, gainModule)
	session, _ := startPluginHostTestSession(t, cfg)
	session.expectSuccess(pluginhost.TypeInstanceCreate, &pluginhost.InstanceCreate{})
	const streamID uint64 = 77
	session.expectSuccess(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{StreamID: streamID})
	session.expectSuccess(pluginhost.TypeStreamStart, &pluginhost.StreamStart{StreamID: streamID})
	// Close without ever sending a packet must unblock the receive goroutine.
	session.nextID++
	id := fmt.Sprintf("test-%d", session.nextID)
	req, err := pluginhost.NewRequest(id, pluginhost.TypeStreamClose, &pluginhost.StreamClose{StreamID: streamID})
	if err != nil {
		t.Fatalf("NewRequest stream.close: %v", err)
	}
	frame, err := pluginhost.Encode(req)
	if err != nil {
		t.Fatalf("Encode stream.close: %v", err)
	}
	if err := session.writer.WriteFrame(frame); err != nil {
		t.Fatalf("WriteFrame stream.close: %v", err)
	}
	type closeResult struct {
		msg *pluginhost.Message
		err error
	}
	done := make(chan closeResult, 1)
	go func() {
		frame, err := session.reader.ReadFrame()
		if err != nil {
			done <- closeResult{err: err}
			return
		}
		msg, err := pluginhost.Decode(frame)
		done <- closeResult{msg: msg, err: err}
	}()
	select {
	case res := <-done:
		if res.err != nil {
			t.Fatalf("read stream.close response: %v", res.err)
		}
		if res.msg.Type != pluginhost.TypeStreamClose || res.msg.OK == nil || !*res.msg.OK {
			t.Fatalf("stream.close response = %#v", res.msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("stream.close hung with an idle receive goroutine")
	}
	session.expectSuccess(pluginhost.TypeShutdown, &pluginhost.Shutdown{})
	if err := session.waitExit(); err != nil {
		t.Fatalf("Run after shutdown: %v", err)
	}
}
