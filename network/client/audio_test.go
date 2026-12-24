package client_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/nyarla/plugwith/network/audio"
	"github.com/nyarla/plugwith/network/central"
	"github.com/nyarla/plugwith/network/client"
	"github.com/nyarla/plugwith/network/fixture"
	"github.com/nyarla/plugwith/network/proto"
)

func TestClientPseudoAudioRoundTripAndStop(t *testing.T) {
	srv, url := startTestCentral(t, central.Options{})
	_ = srv
	exec := startFakeExec(t, url)

	peer, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("listen UDP peer: %v", err)
	}
	t.Cleanup(func() { _ = peer.Close() })
	peerPort := uint16(peer.LocalAddr().(*net.UDPAddr).Port)
	exec.setEndpoint(&proto.UDPEndpoint{Host: "127.0.0.1", Port: peerPort})

	cfg := testClientConfig(t, url)
	c, err := client.Start(context.Background(), cfg, client.Options{})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = c.Close()
		}
	}()
	if _, err := c.CreateSession(context.Background(), "main"); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if _, err := c.CreateInstance(context.Background(), proto.PluginSelection{
		Format: proto.FormatCLAP,
		Path:   testPluginPath,
	}, nil); err != nil {
		t.Fatalf("CreateInstance: %v", err)
	}
	connInfo, err := c.CreateConnection(context.Background())
	if err != nil {
		t.Fatalf("CreateConnection: %v", err)
	}

	peerDone := make(chan error, 1)
	go func() {
		peerDone <- runAudioPeer(peer, uint16(cfg.UDP.PortMin), connInfo.StreamID)
	}()

	waitCtx, waitCancel := context.WithTimeout(context.Background(), 3*time.Second)
	out, err := c.WaitPseudoOutput(waitCtx, fixture.Frames)
	waitCancel()
	if err != nil {
		t.Fatalf("WaitPseudoOutput: %v", err)
	}
	select {
	case err := <-peerDone:
		if err != nil {
			t.Fatalf("audio peer: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for audio peer")
	}

	if out.StreamID != connInfo.StreamID || out.SampleRate != fixture.SampleRate ||
		out.Channels != fixture.Channels || out.FramesPerPacket != fixture.FramesPerPacket ||
		out.Frames != fixture.Frames || out.Packets != fixture.Blocks ||
		len(out.Samples) != fixture.Channels*fixture.Frames {
		t.Fatalf("pseudo output metadata = %+v", out)
	}
	if out.Sent != fixture.Blocks || out.SendErrors != 0 {
		t.Fatalf("pseudo input sent=%d sendErrors=%d, want %d sent and 0 errors",
			out.Sent, out.SendErrors, fixture.Blocks)
	}
	if out.Dropped < 7 {
		t.Fatalf("Dropped = %d, want at least 7 rejected packets", out.Dropped)
	}
	golden, err := fixture.LoadGolden()
	if err != nil {
		t.Fatalf("LoadGolden: %v", err)
	}
	if err := fixture.CompareSamples(out.Samples, golden.Samples); err != nil {
		t.Fatalf("pseudo output samples: %v", err)
	}

	if _, err := c.RemoveConnection(context.Background()); err != nil {
		t.Fatalf("RemoveConnection: %v", err)
	}
	if c.ActiveStreamID() != 0 || c.Connection() != nil {
		t.Fatalf("client state after stream stop: stream=%d connection=%#v",
			c.ActiveStreamID(), c.Connection())
	}
	probe, err := net.ListenUDP("udp", &net.UDPAddr{
		IP:   net.ParseIP(cfg.UDP.BindHost),
		Port: int(cfg.UDP.PortMin),
	})
	if err != nil {
		t.Fatalf("client UDP socket remained bound after stream stop: %v", err)
	}
	_ = probe.Close()

	stopped := c.PseudoOutput()
	if stopped.StreamID != connInfo.StreamID || stopped.Frames != fixture.Frames ||
		stopped.Packets != fixture.Blocks {
		t.Fatalf("pseudo output after stop = %+v", stopped)
	}
	if err := fixture.CompareSamples(stopped.Samples, golden.Samples); err != nil {
		t.Fatalf("pseudo output after stop: %v", err)
	}
	// Returned snapshots must not alias internal accumulated storage.
	if len(stopped.Samples) > 0 {
		stopped.Samples[0] += 1
		again := c.PseudoOutput()
		if err := fixture.CompareSamples(again.Samples, golden.Samples); err != nil {
			t.Fatalf("PseudoOutput returned aliased storage: %v", err)
		}
	}

	if _, err := c.CloseSession(context.Background(), "done"); err != nil {
		t.Fatalf("CloseSession: %v", err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	closed = true
	if got := c.PseudoOutput(); got.Frames != fixture.Frames {
		t.Fatalf("pseudo output after Close = %+v", got)
	}
	probe, err = net.ListenUDP("udp", &net.UDPAddr{
		IP:   net.ParseIP(cfg.UDP.BindHost),
		Port: int(cfg.UDP.PortMin),
	})
	if err != nil {
		t.Fatalf("client UDP socket remained bound after Close: %v", err)
	}
	_ = probe.Close()
}

func runAudioPeer(peer *net.UDPConn, wantClientPort uint16, streamID uint64) error {
	codec := audio.DefaultCodec()
	golden, err := fixture.LoadGolden()
	if err != nil {
		return fmt.Errorf("LoadGolden: %w", err)
	}
	readBuf := make([]byte, audio.MaxPacketSize+16)
	decodeSamples := make([]float32, fixture.Channels*fixture.FramesPerPacket)
	var clientAddr *net.UDPAddr
	for block := 0; block < fixture.Blocks; block++ {
		if err := peer.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
			return fmt.Errorf("SetReadDeadline input %d: %w", block, err)
		}
		n, from, err := peer.ReadFromUDP(readBuf)
		if err != nil {
			return fmt.Errorf("read pseudo input %d: %w", block, err)
		}
		if from.Port != int(wantClientPort) {
			return fmt.Errorf("pseudo input %d source port = %d, want %d", block, from.Port, wantClientPort)
		}
		packet, err := codec.DecodeAudioInto(decodeSamples, readBuf[:n], streamID)
		if err != nil {
			return fmt.Errorf("decode pseudo input %d: %w", block, err)
		}
		if packet.Sequence != uint32(block) || packet.SamplePos != uint64(block*fixture.FramesPerPacket) ||
			packet.Frames != audio.FramesPerPacket || packet.Flags != 0 {
			return fmt.Errorf("pseudo input %d header = %+v", block, packet)
		}
		want, err := fixture.InputBlock(block)
		if err != nil {
			return fmt.Errorf("InputBlock(%d): %w", block, err)
		}
		if err := fixture.CompareSamples(packet.Samples, want); err != nil {
			return fmt.Errorf("pseudo input %d samples: %w", block, err)
		}
		if clientAddr == nil {
			clientAddr = from
		}
	}

	reply := func(block int, mutate func(*audio.AudioPacket)) ([]byte, error) {
		samples, err := golden.Block(block)
		if err != nil {
			return nil, err
		}
		packet := audio.AudioPacket{
			Flags:     0,
			StreamID:  streamID,
			Sequence:  uint32(block),
			SamplePos: uint64(block * fixture.FramesPerPacket),
			Frames:    audio.FramesPerPacket,
			Samples:   samples,
		}
		if mutate != nil {
			mutate(&packet)
		}
		encoded, err := codec.EncodeAudio(packet)
		if err != nil {
			return nil, fmt.Errorf("encode reply block %d: %w", block, err)
		}
		return encoded, nil
	}
	reply0, err := reply(0, nil)
	if err != nil {
		return err
	}
	reply1, err := reply(1, nil)
	if err != nil {
		return err
	}
	reply2, err := reply(2, nil)
	if err != nil {
		return err
	}
	reply3, err := reply(3, nil)
	if err != nil {
		return err
	}

	// Reject malformed, wrong-stream, and unknown-version packets.
	mutateByte := func(data []byte, index int, value byte) []byte {
		copied := append([]byte(nil), data...)
		copied[index] = value
		return copied
	}
	badPackets := [][]byte{
		append([]byte(nil), reply0[:len(reply0)-1]...),
		mutateByte(reply0, 0, 'X'),
		mutateByte(reply0, 4, 2),
	}
	wrongStreamSamples, err := golden.Block(3)
	if err != nil {
		return fmt.Errorf("golden.Block(3): %w", err)
	}
	wrongStream, err := codec.EncodeAudio(audio.AudioPacket{
		StreamID:  streamID + 100,
		Sequence:  0,
		SamplePos: 0,
		Frames:    audio.FramesPerPacket,
		Samples:   wrongStreamSamples,
	})
	if err != nil {
		return fmt.Errorf("encode wrong-stream packet: %w", err)
	}
	badPackets = append(badPackets, wrongStream)
	for i, packet := range badPackets {
		if _, err := peer.WriteToUDP(packet, clientAddr); err != nil {
			return fmt.Errorf("write invalid packet %d: %w", i, err)
		}
	}

	// A valid packet from an unexpected source endpoint must be rejected.
	wrongSource, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		return fmt.Errorf("listen wrong-source UDP socket: %w", err)
	}
	if _, err := wrongSource.WriteToUDP(reply0, clientAddr); err != nil {
		_ = wrongSource.Close()
		return fmt.Errorf("write wrong-source packet: %w", err)
	}
	_ = wrongSource.Close()

	// Out-of-order, duplicate, and mismatched sample-position packets are
	// rejected without disturbing the expected ordered sequence.
	if _, err := peer.WriteToUDP(reply1, clientAddr); err != nil {
		return fmt.Errorf("write early block 1: %w", err)
	}
	if _, err := peer.WriteToUDP(reply0, clientAddr); err != nil {
		return fmt.Errorf("write block 0: %w", err)
	}
	if _, err := peer.WriteToUDP(reply1, clientAddr); err != nil {
		return fmt.Errorf("write block 1: %w", err)
	}
	if _, err := peer.WriteToUDP(reply1, clientAddr); err != nil {
		return fmt.Errorf("write duplicate block 1: %w", err)
	}
	wrongSamplePos, err := reply(2, func(p *audio.AudioPacket) {
		p.SamplePos += uint64(fixture.FramesPerPacket / 2)
	})
	if err != nil {
		return err
	}
	if _, err := peer.WriteToUDP(wrongSamplePos, clientAddr); err != nil {
		return fmt.Errorf("write wrong samplePos block 2: %w", err)
	}
	if _, err := peer.WriteToUDP(reply2, clientAddr); err != nil {
		return fmt.Errorf("write block 2: %w", err)
	}
	if _, err := peer.WriteToUDP(reply3, clientAddr); err != nil {
		return fmt.Errorf("write block 3: %w", err)
	}
	return nil
}

func TestClientWaitPseudoOutputCancelAndClose(t *testing.T) {
	_, url := startTestCentral(t, central.Options{})
	cfg := testClientConfig(t, url)
	c, err := client.Start(context.Background(), cfg, client.Options{})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if _, err := c.WaitPseudoOutput(context.Background(), -1); !errors.Is(err, client.ErrInvalidPseudoFrames) {
		t.Fatalf("WaitPseudoOutput(-1) error = %v, want ErrInvalidPseudoFrames", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if out, err := c.WaitPseudoOutput(ctx, 1); !errors.Is(err, context.DeadlineExceeded) || out.Frames != 0 {
		t.Fatalf("WaitPseudoOutput timeout = (%+v, %v), want deadline exceeded with no frames", out, err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if out, err := c.WaitPseudoOutput(context.Background(), 1); !errors.Is(err, client.ErrPseudoOutputIncomplete) || out.Frames != 0 {
		t.Fatalf("WaitPseudoOutput after Close = (%+v, %v), want ErrPseudoOutputIncomplete", out, err)
	}
}
