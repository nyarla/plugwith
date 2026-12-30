package ctl

import (
	"context"
	"testing"

	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/proto"
)

func testStreamClient(t *testing.T) *Client {
	t.Helper()
	cfg := config.DefaultCtlConfig()
	return &Client{
		cfg:      cfg,
		opts:     Options{},
		failures: make(chan error, 1),
	}
}

func mustRequestMessage(t *testing.T, typ proto.MessageType, payload any) *proto.Message {
	t.Helper()
	msg, err := proto.NewRequest("req-1", typ, "s-1", payload)
	if err != nil {
		t.Fatalf("NewRequest(%s): %v", typ, err)
	}
	return msg
}

func TestCtlStreamOpenStartCloseHandling(t *testing.T) {
	cfg := config.DefaultCtlConfig()
	c := testStreamClient(t)
	c.cfg = cfg

	open := &proto.StreamOpen{
		StreamID:        1,
		Media:           proto.MediaAudio,
		Channels:        cfg.Audio.Channels,
		SampleRate:      cfg.Audio.SampleRate,
		FramesPerPacket: cfg.Audio.FramesPerPacket,
		SendEndpoint:    &proto.UDPEndpoint{Host: "127.0.0.1", Port: 25000},
		ReceiveEndpoint: &proto.UDPEndpoint{Host: "127.0.0.1", Port: 20100},
	}
	result, perr := c.handleStreamOpen(mustRequestMessage(t, proto.TypeStreamOpen, open))
	if perr != nil {
		t.Fatalf("stream.open error: %v", perr)
	}
	opened, ok := result.(*proto.StreamOpenResult)
	if !ok || opened.StreamID != 1 || opened.State != proto.StreamCreated {
		t.Fatalf("stream.open result = %#v", result)
	}
	if c.ActiveStreamID() != 1 {
		t.Fatalf("ActiveStreamID() = %d", c.ActiveStreamID())
	}

	if _, perr := c.handleStreamOpen(mustRequestMessage(t, proto.TypeStreamOpen, open)); perr == nil || perr.Code != proto.ErrorCodeConnectionConflict {
		t.Fatalf("duplicate stream.open error = %v", perr)
	}

	result, perr = c.handleStreamStart(mustRequestMessage(t, proto.TypeStreamStart, &proto.StreamStart{StreamID: 1}))
	if perr != nil {
		t.Fatalf("stream.start error: %v", perr)
	}
	started, ok := result.(*proto.StreamStartResult)
	if !ok || started.StreamID != 1 || started.State != proto.StreamStarted {
		t.Fatalf("stream.start result = %#v", result)
	}
	if _, perr := c.handleStreamStart(mustRequestMessage(t, proto.TypeStreamStart, &proto.StreamStart{StreamID: 1})); perr == nil || perr.Code != proto.ErrorCodeInvalidMessage {
		t.Fatalf("duplicate stream.start error = %v", perr)
	}
	if _, perr := c.handleStreamStart(mustRequestMessage(t, proto.TypeStreamStart, &proto.StreamStart{StreamID: 2})); perr == nil || perr.Code != proto.ErrorCodeConnectionConflict {
		t.Fatalf("mismatched stream.start error = %v", perr)
	}

	result, perr = c.handleStreamClose(mustRequestMessage(t, proto.TypeStreamClose, &proto.StreamClose{StreamID: 1}))
	if perr != nil {
		t.Fatalf("stream.close error: %v", perr)
	}
	closed, ok := result.(*proto.StreamCloseResult)
	if !ok || closed.StreamID != 1 || closed.State != proto.StreamStopped {
		t.Fatalf("stream.close result = %#v", result)
	}
	if c.ActiveStreamID() != 0 || c.ActiveStreamInfo() != "" {
		t.Fatalf("active stream after close = %d %q", c.ActiveStreamID(), c.ActiveStreamInfo())
	}
	if _, perr := c.handleStreamClose(mustRequestMessage(t, proto.TypeStreamClose, &proto.StreamClose{StreamID: 1})); perr == nil || perr.Code != proto.ErrorCodeUnknownInstance {
		t.Fatalf("close without stream error = %v", perr)
	}
}

func TestCtlStreamOpenValidation(t *testing.T) {
	cfg := config.DefaultCtlConfig()
	c := testStreamClient(t)
	c.cfg = cfg
	base := func() *proto.StreamOpen {
		return &proto.StreamOpen{
			StreamID:        1,
			Media:           proto.MediaAudio,
			Channels:        cfg.Audio.Channels,
			SampleRate:      cfg.Audio.SampleRate,
			FramesPerPacket: cfg.Audio.FramesPerPacket,
		}
	}
	tests := []struct {
		name   string
		mutate func(*proto.StreamOpen)
		want   proto.ErrorCode
	}{
		{name: "sample rate", mutate: func(p *proto.StreamOpen) { p.SampleRate++ }, want: proto.ErrorCodeSampleRateMismatch},
		{name: "channels", mutate: func(p *proto.StreamOpen) { p.Channels = 1 }, want: proto.ErrorCodeInvalidMessage},
		{name: "frames", mutate: func(p *proto.StreamOpen) { p.FramesPerPacket++ }, want: proto.ErrorCodeInvalidMessage},
		{name: "midi frames", mutate: func(p *proto.StreamOpen) { p.Media = proto.MediaMIDI; p.Channels = 0; p.FramesPerPacket++ }, want: proto.ErrorCodeInvalidMessage},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			payload := base()
			tt.mutate(payload)
			if _, perr := c.handleStreamOpen(mustRequestMessage(t, proto.TypeStreamOpen, payload)); perr == nil || perr.Code != tt.want {
				t.Fatalf("error = %v, want %s", perr, tt.want)
			}
			if c.ActiveStreamID() != 0 {
				t.Fatalf("stream became active after rejection: %d", c.ActiveStreamID())
			}
		})
	}
}

func TestCtlStreamStartWithoutOpenAsSource(t *testing.T) {
	c := testStreamClient(t)
	result, perr := c.handleStreamStart(mustRequestMessage(t, proto.TypeStreamStart, &proto.StreamStart{StreamID: 9}))
	if perr != nil {
		t.Fatalf("source stream.start error: %v", perr)
	}
	started, ok := result.(*proto.StreamStartResult)
	if !ok || started.StreamID != 9 || started.State != proto.StreamStarted {
		t.Fatalf("source stream.start result = %#v", result)
	}
	if c.ActiveStreamID() != 9 {
		t.Fatalf("ActiveStreamID() = %d, want 9", c.ActiveStreamID())
	}
	if _, perr := c.handleStreamClose(mustRequestMessage(t, proto.TypeStreamClose, &proto.StreamClose{StreamID: 9})); perr != nil {
		t.Fatalf("source stream.close error: %v", perr)
	}
}

func TestCtlRequestHandlerDelegatesUnknownRequests(t *testing.T) {
	c := testStreamClient(t)
	called := false
	c.opts.Handler = func(_ context.Context, req *proto.Message) (any, *proto.Error) {
		called = true
		return &proto.HeartbeatAck{}, nil
	}
	result, perr := c.handleRequest(context.Background(), mustRequestMessage(t, proto.TypeHeartbeat, &proto.Heartbeat{}))
	if perr != nil || !called {
		t.Fatalf("delegated handler result=%#v err=%v called=%v", result, perr, called)
	}
	c.opts.Handler = nil
	if _, perr := c.handleRequest(context.Background(), mustRequestMessage(t, proto.TypeHeartbeat, &proto.Heartbeat{})); perr == nil || perr.Code != proto.ErrorCodeUnsupportedMessage {
		t.Fatalf("default handler error = %v", perr)
	}
}

func TestResolveOptionsDefaultsAndValidation(t *testing.T) {
	opts, err := resolveOptions(Options{})
	if err != nil {
		t.Fatalf("resolveOptions: %v", err)
	}
	if opts.HeartbeatInterval != DefaultHeartbeatInterval || opts.HeartbeatTimeout != DefaultHeartbeatTimeout ||
		opts.RequestTimeout != DefaultRequestTimeout || opts.ConnectTimeout != DefaultConnectTimeout ||
		opts.CleanupTimeout != DefaultCleanupTimeout || opts.IDPrefix != DefaultIDPrefix {
		t.Fatalf("resolved options = %+v", opts)
	}
	if _, err := resolveOptions(Options{CleanupTimeout: -1}); err == nil {
		t.Fatal("resolveOptions accepted negative cleanup timeout")
	}
}
