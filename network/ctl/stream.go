package ctl

import (
	"context"
	"fmt"
	"strings"

	"github.com/nyarla/plugwith/network/proto"
)

func (c *Client) handleRequest(ctx context.Context, req *proto.Message) (any, *proto.Error) {
	switch req.Type {
	case proto.TypeStreamOpen:
		return c.handleStreamOpen(req)
	case proto.TypeStreamStart:
		return c.handleStreamStart(req)
	case proto.TypeStreamClose:
		return c.handleStreamClose(req)
	default:
		if c.opts.Handler != nil {
			return c.opts.Handler(ctx, req)
		}
		return nil, protoError(proto.ErrorCodeUnsupportedMessage,
			"unsupported message type %q", req.Type)
	}
}

func (c *Client) handleStreamOpen(req *proto.Message) (any, *proto.Error) {
	payload, ok := req.Payload.(*proto.StreamOpen)
	if !ok || payload == nil {
		return nil, protoError(proto.ErrorCodeInvalidMessage, "stream.open payload is required")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if payload.StreamID == 0 {
		return nil, protoError(proto.ErrorCodeInvalidMessage, "stream.open streamId must be non-zero")
	}
	if payload.Media != proto.MediaAudio {
		return nil, protoError(proto.ErrorCodeInvalidMessage, "stream.open media %q is not supported", payload.Media)
	}
	if c.stream != nil {
		return nil, protoError(proto.ErrorCodeConnectionConflict, "control client already has an open stream")
	}
	if payload.SampleRate != c.cfg.Audio.SampleRate {
		return nil, protoError(proto.ErrorCodeSampleRateMismatch,
			"stream.open sample rate %d does not match configured %d",
			payload.SampleRate, c.cfg.Audio.SampleRate)
	}
	if payload.Channels != c.cfg.Audio.Channels {
		return nil, protoError(proto.ErrorCodeInvalidMessage,
			"stream.open channels %d does not match configured %d",
			payload.Channels, c.cfg.Audio.Channels)
	}
	if payload.FramesPerPacket != c.cfg.Audio.FramesPerPacket {
		return nil, protoError(proto.ErrorCodeInvalidMessage,
			"stream.open framesPerPacket %d does not match configured %d",
			payload.FramesPerPacket, c.cfg.Audio.FramesPerPacket)
	}
	c.stream = &ctlStream{
		id:              payload.StreamID,
		state:           proto.StreamCreated,
		channels:        payload.Channels,
		sampleRate:      payload.SampleRate,
		framesPerPacket: payload.FramesPerPacket,
		sendEndpoint:    cloneEndpoint(payload.SendEndpoint),
		receiveEndpoint: cloneEndpoint(payload.ReceiveEndpoint),
	}
	return &proto.StreamOpenResult{StreamID: payload.StreamID, State: proto.StreamCreated}, nil
}

func (c *Client) handleStreamStart(req *proto.Message) (any, *proto.Error) {
	payload, ok := req.Payload.(*proto.StreamStart)
	if !ok || payload == nil {
		return nil, protoError(proto.ErrorCodeInvalidMessage, "stream.start payload is required")
	}
	if payload.StreamID == 0 {
		return nil, protoError(proto.ErrorCodeInvalidMessage, "stream.start streamId must be non-zero")
	}
	c.mu.Lock()
	created := false
	var prevState proto.StreamState
	if c.stream == nil {
		// This client is the source endpoint of the PoC ctl->plugin-host
		// connection, so the daemon node sends stream.start without a prior
		// stream.open.
		c.stream = &ctlStream{
			id:              payload.StreamID,
			state:           proto.StreamStarted,
			channels:        c.cfg.Audio.Channels,
			sampleRate:      c.cfg.Audio.SampleRate,
			framesPerPacket: c.cfg.Audio.FramesPerPacket,
		}
		created = true
	} else {
		if c.stream.id != payload.StreamID {
			c.mu.Unlock()
			return nil, protoError(proto.ErrorCodeConnectionConflict,
				"stream %d is active, cannot start stream %d", c.stream.id, payload.StreamID)
		}
		if c.stream.state == proto.StreamStarted {
			c.mu.Unlock()
			return nil, protoError(proto.ErrorCodeInvalidMessage, "stream %d is already started", payload.StreamID)
		}
		prevState = c.stream.state
		c.stream.state = proto.StreamStarted
	}
	c.mu.Unlock()

	if perr := c.startPseudoIO(payload.StreamID); perr != nil {
		c.mu.Lock()
		if created {
			if c.stream != nil && c.stream.id == payload.StreamID {
				c.stream = nil
			}
		} else if c.stream != nil && c.stream.id == payload.StreamID {
			c.stream.state = prevState
		}
		c.mu.Unlock()
		return nil, perr
	}
	return &proto.StreamStartResult{StreamID: payload.StreamID, State: proto.StreamStarted}, nil
}

func (c *Client) handleStreamClose(req *proto.Message) (any, *proto.Error) {
	payload, ok := req.Payload.(*proto.StreamClose)
	if !ok || payload == nil {
		return nil, protoError(proto.ErrorCodeInvalidMessage, "stream.close payload is required")
	}
	if payload.StreamID == 0 {
		return nil, protoError(proto.ErrorCodeInvalidMessage, "stream.close streamId must be non-zero")
	}
	c.mu.Lock()
	if c.stream == nil || c.stream.id != payload.StreamID {
		c.mu.Unlock()
		return nil, protoError(proto.ErrorCodeUnknownInstance, "stream %d is not open", payload.StreamID)
	}
	c.stream = nil
	c.mu.Unlock()
	c.stopPseudoIO()
	c.closeUDP()
	return &proto.StreamCloseResult{StreamID: payload.StreamID, State: proto.StreamStopped}, nil
}

// ActiveStreamInfo returns a human-readable description of the active stream
// for diagnostics, or an empty string when no stream is open.
func (c *Client) ActiveStreamInfo() string {
	if c == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stream == nil {
		return ""
	}
	return fmt.Sprintf("stream %d (%s, %d ch, %d Hz, %d frames)",
		c.stream.id, strings.TrimSpace(string(c.stream.state)),
		c.stream.channels, c.stream.sampleRate, c.stream.framesPerPacket)
}
