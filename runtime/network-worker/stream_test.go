package networkworker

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
	"github.com/nyarla/plugwith/network/proto"
	"github.com/nyarla/plugwith/network/worker"
)

type workerTestSession struct {
	t        *testing.T
	cfg      config.WorkerConfig
	inW      *io.PipeWriter
	outR     *io.PipeReader
	writer   *worker.FrameWriter
	reader   *worker.FrameReader
	done     chan error
	nextID   int
	waitOnce sync.Once
	exitErr  error
}

func startWorkerTestSession(t *testing.T, cfg config.WorkerConfig) (*workerTestSession, *worker.Ready) {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	s := &workerTestSession{
		t:      t,
		cfg:    cfg,
		inW:    inW,
		outR:   outR,
		writer: worker.NewFrameWriter(inW, worker.DefaultMaxFrameBytes),
		reader: worker.NewFrameReader(outR, worker.DefaultMaxFrameBytes),
		done:   make(chan error, 1),
	}
	go func() {
		err := Run(cfg, inR, outW, Options{PID: 4242})
		_ = outW.Close()
		s.done <- err
	}()
	t.Cleanup(func() {
		_ = s.outR.Close()
		if err := s.waitExit(); err != nil {
			t.Errorf("worker Run: %v", err)
		}
	})
	readyMsg := s.readMessage()
	if readyMsg.Type != worker.TypeReady || readyMsg.Payload == nil {
		t.Fatalf("first worker message = %#v, want ready", readyMsg)
	}
	ready, ok := readyMsg.Payload.(*worker.Ready)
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

func (s *workerTestSession) waitExit() error {
	s.waitOnce.Do(func() {
		if s.inW != nil {
			_ = s.inW.Close()
		}
		select {
		case s.exitErr = <-s.done:
		case <-time.After(3 * time.Second):
			s.exitErr = errors.New("worker did not exit in time")
		}
	})
	return s.exitErr
}

func (s *workerTestSession) readMessage() *worker.Message {
	s.t.Helper()
	type result struct {
		msg *worker.Message
		err error
	}
	ch := make(chan result, 1)
	go func() {
		frame, err := s.reader.ReadFrame()
		if err != nil {
			ch <- result{err: err}
			return
		}
		msg, err := worker.Decode(frame)
		ch <- result{msg: msg, err: err}
	}()
	select {
	case res := <-ch:
		if res.err != nil {
			s.t.Fatalf("read worker message: %v", res.err)
		}
		return res.msg
	case <-time.After(3 * time.Second):
		s.t.Fatal("timed out waiting for worker message")
		return nil
	}
}

func (s *workerTestSession) request(typ worker.MessageType, payload any) *worker.Message {
	s.t.Helper()
	s.nextID++
	id := fmt.Sprintf("test-%d", s.nextID)
	req, err := worker.NewRequest(id, typ, payload)
	if err != nil {
		s.t.Fatalf("NewRequest(%s): %v", typ, err)
	}
	frame, err := worker.Encode(req)
	if err != nil {
		s.t.Fatalf("Encode(%s): %v", typ, err)
	}
	if err := s.writer.WriteFrame(frame); err != nil {
		s.t.Fatalf("WriteFrame(%s): %v", typ, err)
	}
	msg := s.readMessage()
	if msg.ReplyTo != id {
		s.t.Fatalf("%s replyTo = %q, want %q: %#v", typ, msg.ReplyTo, id, msg)
	}
	return msg
}

func (s *workerTestSession) expectSuccess(typ worker.MessageType, payload any) *worker.Message {
	s.t.Helper()
	msg := s.request(typ, payload)
	if msg.Type != typ || msg.OK == nil || !*msg.OK || msg.Error != nil {
		s.t.Fatalf("%s response = %#v, want success", typ, msg)
	}
	return msg
}

func (s *workerTestSession) expectError(typ worker.MessageType, payload any, code proto.ErrorCode) *worker.Message {
	s.t.Helper()
	msg := s.request(typ, payload)
	if msg.Type != worker.TypeError || msg.Error == nil || msg.Error.Code != code {
		s.t.Fatalf("%s response = %#v, want error code %s", typ, msg, code)
	}
	return msg
}

func workerUDPAddr(t *testing.T, endpoint *worker.UDPEndpoint) *net.UDPAddr {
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

func TestWorkerUDPStreamProcessesGainAndClosesSocket(t *testing.T) {
	requireNativeFixture(t)
	cfg := pluginTestConfig(t, gainModule)
	session, ready := startWorkerTestSession(t, cfg)

	openWithoutInstance := session.expectError(worker.TypeStreamOpen,
		&worker.StreamOpen{StreamID: 1}, proto.ErrorCodeUnknownInstance)
	_ = openWithoutInstance

	createMsg := session.expectSuccess(worker.TypeInstanceCreate, &worker.InstanceCreate{})
	info, ok := createMsg.Result.(*worker.InstanceInfo)
	if !ok || info == nil || info.UDPEndpoint == nil {
		t.Fatalf("instance.create result = %#v", createMsg.Result)
	}
	if info.UDPEndpoint.Host != ready.UDPEndpoint.Host || info.UDPEndpoint.Port != ready.UDPEndpoint.Port {
		t.Fatalf("instance UDP endpoint = %+v, ready endpoint = %+v", info.UDPEndpoint, ready.UDPEndpoint)
	}

	const streamID uint64 = 42
	openMsg := session.expectSuccess(worker.TypeStreamOpen, &worker.StreamOpen{
		StreamID:        streamID,
		Media:           "audio",
		Channels:        uint16(fixture.Channels),
		SampleRate:      fixture.SampleRate,
		FramesPerPacket: uint16(fixture.FramesPerPacket),
	})
	opened, ok := openMsg.Result.(*worker.StreamOpenResult)
	if !ok || opened == nil || opened.StreamID != streamID || opened.State != worker.StreamStateCreated ||
		opened.UDPEndpoint == nil {
		t.Fatalf("stream.open result = %#v", openMsg.Result)
	}
	if opened.UDPEndpoint.Port != ready.UDPEndpoint.Port {
		t.Fatalf("stream.open endpoint = %+v, want port %d", opened.UDPEndpoint, ready.UDPEndpoint.Port)
	}

	startMsg := session.expectSuccess(worker.TypeStreamStart, &worker.StreamStart{StreamID: streamID})
	if started, ok := startMsg.Result.(*worker.StreamStartResult); !ok || started == nil ||
		started.StreamID != streamID || started.State != worker.StreamStateStarted {
		t.Fatalf("stream.start result = %#v", startMsg.Result)
	}

	peer := newTestUDPPeer(t)
	workerAddr := workerUDPAddr(t, opened.UDPEndpoint)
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
		if _, err := peer.WriteToUDP(packet, workerAddr); err != nil {
			t.Fatalf("write invalid UDP packet: %v", err)
		}
	}

	if err := peer.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("SetDeadline: %v", err)
	}
	readBuf := make([]byte, audio.MaxPacketSize+64)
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
		if _, err := peer.WriteToUDP(encoded, workerAddr); err != nil {
			t.Fatalf("write audio block %d: %v", block, err)
		}
		n, from, err := peer.ReadFromUDP(readBuf)
		if err != nil {
			t.Fatalf("read audio response %d: %v", block, err)
		}
		if from.Port != int(opened.UDPEndpoint.Port) {
			t.Fatalf("response source = %v, want worker endpoint %v", from, opened.UDPEndpoint)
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

	closeMsg := session.expectSuccess(worker.TypeStreamClose, &worker.StreamClose{StreamID: streamID, Reason: "test done"})
	if closed, ok := closeMsg.Result.(*worker.StreamCloseResult); !ok || closed == nil ||
		closed.StreamID != streamID || closed.State != worker.StreamStateStopped {
		t.Fatalf("stream.close result = %#v", closeMsg.Result)
	}
	probe, err := net.ListenUDP("udp", workerAddr)
	if err != nil {
		t.Fatalf("worker UDP socket was not closed after stream.close: %v", err)
	}
	_ = probe.Close()

	// A new stream can reopen a fresh socket and process audio again.
	const secondStreamID uint64 = 43
	reopenedMsg := session.expectSuccess(worker.TypeStreamOpen, &worker.StreamOpen{StreamID: secondStreamID})
	reopened, ok := reopenedMsg.Result.(*worker.StreamOpenResult)
	if !ok || reopened == nil || reopened.StreamID != secondStreamID ||
		reopened.State != worker.StreamStateCreated || reopened.UDPEndpoint == nil {
		t.Fatalf("reopened stream.open result = %#v", reopenedMsg.Result)
	}
	session.expectSuccess(worker.TypeStreamStart, &worker.StreamStart{StreamID: secondStreamID})
	if err := peer.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("SetDeadline reopen: %v", err)
	}
	input, err := fixture.InputBlock(0)
	if err != nil {
		t.Fatalf("InputBlock reopen: %v", err)
	}
	encoded, err := codec.EncodeAudio(audio.AudioPacket{
		StreamID:  secondStreamID,
		Sequence:  7,
		SamplePos: 7 * uint64(fixture.FramesPerPacket),
		Frames:    audio.FramesPerPacket,
		Samples:   input,
	})
	if err != nil {
		t.Fatalf("EncodeAudio reopen: %v", err)
	}
	secondAddr := workerUDPAddr(t, reopened.UDPEndpoint)
	if _, err := peer.WriteToUDP(encoded, secondAddr); err != nil {
		t.Fatalf("write reopened audio: %v", err)
	}
	n, _, err := peer.ReadFromUDP(readBuf)
	if err != nil {
		t.Fatalf("read reopened audio: %v", err)
	}
	response, err := codec.DecodeAudio(readBuf[:n], secondStreamID)
	if err != nil {
		t.Fatalf("decode reopened audio: %v", err)
	}
	if response.Sequence != 7 {
		t.Fatalf("reopened response sequence = %d, want 7", response.Sequence)
	}
	want, err := golden.Block(0)
	if err != nil {
		t.Fatalf("golden.Block reopen: %v", err)
	}
	if err := fixture.CompareSamples(response.Samples, want); err != nil {
		t.Fatalf("reopened response samples do not match golden: %v", err)
	}
	session.expectSuccess(worker.TypeStreamClose, &worker.StreamClose{StreamID: secondStreamID})

	session.expectSuccess(worker.TypeShutdown, &worker.Shutdown{})
	if err := session.waitExit(); err != nil {
		t.Fatalf("Run after shutdown: %v", err)
	}
}

func TestWorkerStreamLifecycleErrors(t *testing.T) {
	requireNativeFixture(t)
	cfg := pluginTestConfig(t, gainModule)
	session, _ := startWorkerTestSession(t, cfg)

	session.expectError(worker.TypeStreamOpen, &worker.StreamOpen{StreamID: 1}, proto.ErrorCodeUnknownInstance)

	session.expectSuccess(worker.TypeInstanceCreate, &worker.InstanceCreate{})
	session.expectError(worker.TypeStreamStart, &worker.StreamStart{StreamID: 1}, proto.ErrorCodeInvalidMessage)
	session.expectError(worker.TypeStreamClose, &worker.StreamClose{StreamID: 1}, proto.ErrorCodeInvalidMessage)
	session.expectError(worker.TypeStreamOpen, &worker.StreamOpen{
		StreamID:   1,
		SampleRate: fixture.SampleRate + 1,
	}, proto.ErrorCodeSampleRateMismatch)
	session.expectError(worker.TypeStreamOpen, &worker.StreamOpen{
		StreamID: 1,
		Channels: uint16(fixture.Channels) + 1,
	}, proto.ErrorCodeInvalidMessage)
	session.expectError(worker.TypeStreamOpen, &worker.StreamOpen{
		StreamID:        1,
		FramesPerPacket: uint16(fixture.FramesPerPacket) + 1,
	}, proto.ErrorCodeInvalidMessage)

	const unstartedID uint64 = 6
	session.expectSuccess(worker.TypeStreamOpen, &worker.StreamOpen{StreamID: unstartedID})
	session.expectSuccess(worker.TypeStreamClose, &worker.StreamClose{StreamID: unstartedID})

	const streamID uint64 = 7
	session.expectSuccess(worker.TypeStreamOpen, &worker.StreamOpen{StreamID: streamID})
	session.expectError(worker.TypeStreamOpen, &worker.StreamOpen{StreamID: 8}, proto.ErrorCodeConnectionConflict)
	session.expectSuccess(worker.TypeStreamStart, &worker.StreamStart{StreamID: streamID})
	session.expectError(worker.TypeStreamStart, &worker.StreamStart{StreamID: streamID}, proto.ErrorCodeInvalidMessage)
	session.expectSuccess(worker.TypeStreamClose, &worker.StreamClose{StreamID: streamID})
	session.expectError(worker.TypeStreamClose, &worker.StreamClose{StreamID: streamID}, proto.ErrorCodeInvalidMessage)
	session.expectError(worker.TypeStreamStart, &worker.StreamStart{StreamID: streamID}, proto.ErrorCodeInvalidMessage)

	// instance.destroy closes an active stream before unloading the plugin.
	const destroyStreamID uint64 = 10
	destroyOpen := session.expectSuccess(worker.TypeStreamOpen, &worker.StreamOpen{StreamID: destroyStreamID})
	destroyOpened, ok := destroyOpen.Result.(*worker.StreamOpenResult)
	if !ok || destroyOpened == nil || destroyOpened.UDPEndpoint == nil {
		t.Fatalf("stream.open before destroy result = %#v", destroyOpen.Result)
	}
	session.expectSuccess(worker.TypeStreamStart, &worker.StreamStart{StreamID: destroyStreamID})
	session.expectSuccess(worker.TypeInstanceDestroy, &worker.InstanceDestroy{})
	destroyAddr := workerUDPAddr(t, destroyOpened.UDPEndpoint)
	probe, err := net.ListenUDP("udp", destroyAddr)
	if err != nil {
		t.Fatalf("active stream socket remained open after instance.destroy: %v", err)
	}
	_ = probe.Close()
	session.expectError(worker.TypeStreamOpen, &worker.StreamOpen{StreamID: 9}, proto.ErrorCodeUnknownInstance)
	session.expectSuccess(worker.TypeShutdown, &worker.Shutdown{})
	if err := session.waitExit(); err != nil {
		t.Fatalf("Run after shutdown: %v", err)
	}
}

func TestWorkerShutdownClosesActiveStreamSocket(t *testing.T) {
	requireNativeFixture(t)
	cfg := pluginTestConfig(t, gainModule)
	session, ready := startWorkerTestSession(t, cfg)
	session.expectSuccess(worker.TypeInstanceCreate, &worker.InstanceCreate{})
	const streamID uint64 = 11
	openMsg := session.expectSuccess(worker.TypeStreamOpen, &worker.StreamOpen{StreamID: streamID})
	opened, ok := openMsg.Result.(*worker.StreamOpenResult)
	if !ok || opened == nil || opened.UDPEndpoint == nil {
		t.Fatalf("stream.open result = %#v", openMsg.Result)
	}
	session.expectSuccess(worker.TypeStreamStart, &worker.StreamStart{StreamID: streamID})
	// Let the receive goroutine enter its blocking read before shutdown.
	time.Sleep(20 * time.Millisecond)

	session.expectSuccess(worker.TypeShutdown, &worker.Shutdown{})
	if err := session.waitExit(); err != nil {
		t.Fatalf("Run after shutdown: %v", err)
	}
	probe, err := net.ListenUDP("udp", workerUDPAddr(t, ready.UDPEndpoint))
	if err != nil {
		t.Fatalf("worker UDP socket remained open after shutdown: %v", err)
	}
	_ = probe.Close()
}

func TestWorkerBindUDPSelectsFreePortInRange(t *testing.T) {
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
	conn, endpoint, err := bindWorkerUDP(cfg)
	if err != nil {
		t.Fatalf("bindWorkerUDP: %v", err)
	}
	defer conn.Close()
	if endpoint.Port == uint16(port) {
		t.Fatalf("bindWorkerUDP reused busy port %d", port)
	}
	if endpoint.Host != cfg.BindHost || endpoint.Port < cfg.PortMin || endpoint.Port > cfg.PortMax {
		t.Fatalf("endpoint = %+v, want host %s port in %d-%d", endpoint, cfg.BindHost, cfg.PortMin, cfg.PortMax)
	}

	single := config.UDPConfig{BindHost: "127.0.0.1", PortMin: uint16(port), PortMax: uint16(port)}
	if conn, endpoint, err := bindWorkerUDP(single); err == nil {
		_ = conn.Close()
		t.Fatalf("bindWorkerUDP on busy single port returned %+v", endpoint)
	}
}

func TestWorkerStreamReceiveDoesNotHangOnConcurrentClose(t *testing.T) {
	requireNativeFixture(t)
	cfg := pluginTestConfig(t, gainModule)
	session, _ := startWorkerTestSession(t, cfg)
	session.expectSuccess(worker.TypeInstanceCreate, &worker.InstanceCreate{})
	const streamID uint64 = 77
	session.expectSuccess(worker.TypeStreamOpen, &worker.StreamOpen{StreamID: streamID})
	session.expectSuccess(worker.TypeStreamStart, &worker.StreamStart{StreamID: streamID})
	// Close without ever sending a packet must unblock the receive goroutine.
	session.nextID++
	id := fmt.Sprintf("test-%d", session.nextID)
	req, err := worker.NewRequest(id, worker.TypeStreamClose, &worker.StreamClose{StreamID: streamID})
	if err != nil {
		t.Fatalf("NewRequest stream.close: %v", err)
	}
	frame, err := worker.Encode(req)
	if err != nil {
		t.Fatalf("Encode stream.close: %v", err)
	}
	if err := session.writer.WriteFrame(frame); err != nil {
		t.Fatalf("WriteFrame stream.close: %v", err)
	}
	type closeResult struct {
		msg *worker.Message
		err error
	}
	done := make(chan closeResult, 1)
	go func() {
		frame, err := session.reader.ReadFrame()
		if err != nil {
			done <- closeResult{err: err}
			return
		}
		msg, err := worker.Decode(frame)
		done <- closeResult{msg: msg, err: err}
	}()
	select {
	case res := <-done:
		if res.err != nil {
			t.Fatalf("read stream.close response: %v", res.err)
		}
		if res.msg.Type != worker.TypeStreamClose || res.msg.OK == nil || !*res.msg.OK {
			t.Fatalf("stream.close response = %#v", res.msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("stream.close hung with an idle receive goroutine")
	}
	session.expectSuccess(worker.TypeShutdown, &worker.Shutdown{})
	if err := session.waitExit(); err != nil {
		t.Fatalf("Run after shutdown: %v", err)
	}
}
