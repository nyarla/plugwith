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

func resolveStreamOpenChannels(payload *proto.StreamOpen) (uint16, uint16, *proto.Error) {
	if payload.AudioIn != nil || payload.AudioOut != nil {
		if payload.AudioIn == nil || payload.AudioOut == nil {
			return 0, 0, protoError(proto.ErrorCodeInvalidMessage,
				"stream.open.audioIn and audioOut must be specified together")
		}
		in, out := *payload.AudioIn, *payload.AudioOut
		if in == 0 && out == 0 {
			return 0, 0, protoError(proto.ErrorCodeInvalidMessage,
				"stream.open audio stream requires at least one channel")
		}
		if payload.Channels != 0 && (payload.Channels != in || payload.Channels != out) {
			return 0, 0, protoError(proto.ErrorCodeInvalidMessage,
				"stream.open.channels %d does not match audioIn %d / audioOut %d",
				payload.Channels, in, out)
		}
		return in, out, nil
	}
	if payload.Channels == 0 {
		return 0, 0, protoError(proto.ErrorCodeInvalidMessage,
			"stream.open.channels must be positive for audio")
	}
	return payload.Channels, payload.Channels, nil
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
	media := payload.Media
	if media == "" {
		media = proto.MediaAudio
	}
	if media != proto.MediaAudio {
		return nil, protoError(proto.ErrorCodeInvalidMessage, "stream.open media %q is not supported", media)
	}
	if c.stream != nil {
		return nil, protoError(proto.ErrorCodeConnectionConflict, "control client already has an open stream")
	}
	audioIn, audioOut, perr := resolveStreamOpenChannels(payload)
	if perr != nil {
		return nil, perr
	}
	var streamCfg *StreamConfig
	if c.pendingStream != nil {
		cfg := cloneStreamConfig(*c.pendingStream)
		if payload.SampleRate != cfg.SampleRate {
			return nil, protoError(proto.ErrorCodeSampleRateMismatch,
				"stream.open sample rate %d does not match configured %d",
				payload.SampleRate, cfg.SampleRate)
		}
		if payload.FramesPerPacket != cfg.FramesPerPacket {
			return nil, protoError(proto.ErrorCodeInvalidMessage,
				"stream.open framesPerPacket %d does not match configured %d",
				payload.FramesPerPacket, cfg.FramesPerPacket)
		}
		if audioIn != cfg.AudioIn || audioOut != cfg.AudioOut {
			return nil, protoError(proto.ErrorCodeInvalidMessage,
				"stream.open channels %d/%d do not match configured %d/%d",
				audioIn, audioOut, cfg.AudioIn, cfg.AudioOut)
		}
		streamCfg = &cfg
		c.pendingStream = nil
	} else {
		if payload.SampleRate != c.cfg.Audio.SampleRate {
			return nil, protoError(proto.ErrorCodeSampleRateMismatch,
				"stream.open sample rate %d does not match configured %d",
				payload.SampleRate, c.cfg.Audio.SampleRate)
		}
		if audioIn != c.cfg.Audio.Channels || audioOut != c.cfg.Audio.Channels {
			return nil, protoError(proto.ErrorCodeInvalidMessage,
				"stream.open channels %d/%d do not match configured %d",
				audioIn, audioOut, c.cfg.Audio.Channels)
		}
		if payload.FramesPerPacket != c.cfg.Audio.FramesPerPacket {
			return nil, protoError(proto.ErrorCodeInvalidMessage,
				"stream.open framesPerPacket %d does not match configured %d",
				payload.FramesPerPacket, c.cfg.Audio.FramesPerPacket)
		}
	}
	channels := uint16(0)
	if audioIn == audioOut {
		channels = audioIn
	}
	c.stream = &ctlStream{
		id:              payload.StreamID,
		state:           proto.StreamCreated,
		media:           media,
		channels:        channels,
		audioIn:         audioIn,
		audioOut:        audioOut,
		sampleRate:      payload.SampleRate,
		framesPerPacket: payload.FramesPerPacket,
		sendEndpoint:    cloneEndpoint(payload.SendEndpoint),
		receiveEndpoint: cloneEndpoint(payload.ReceiveEndpoint),
		config:          streamCfg,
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
	var genericCfg *StreamConfig
	var restorePending *StreamConfig
	if c.stream == nil {
		if c.pendingStream != nil {
			original := c.pendingStream
			cfg := cloneStreamConfig(*original)
			restorePending = original
			c.pendingStream = nil
			channels := uint16(0)
			if cfg.AudioIn == cfg.AudioOut {
				channels = cfg.AudioIn
			}
			c.stream = &ctlStream{
				id:              payload.StreamID,
				state:           proto.StreamStarted,
				media:           cfg.Media,
				channels:        channels,
				audioIn:         cfg.AudioIn,
				audioOut:        cfg.AudioOut,
				sampleRate:      cfg.SampleRate,
				framesPerPacket: cfg.FramesPerPacket,
				config:          &cfg,
			}
			genericCfg = &cfg
			created = true
		} else {
			// This client is the source endpoint of the PoC ctl->plugin-host
			// connection, so the daemon node sends stream.start without a prior
			// stream.open.
			c.stream = &ctlStream{
				id:              payload.StreamID,
				state:           proto.StreamStarted,
				media:           proto.MediaAudio,
				channels:        c.cfg.Audio.Channels,
				audioIn:         c.cfg.Audio.Channels,
				audioOut:        c.cfg.Audio.Channels,
				sampleRate:      c.cfg.Audio.SampleRate,
				framesPerPacket: c.cfg.Audio.FramesPerPacket,
			}
			created = true
		}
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
		if c.stream.config != nil {
			cfg := cloneStreamConfig(*c.stream.config)
			genericCfg = &cfg
		}
	}
	c.mu.Unlock()

	var startErr *proto.Error
	if genericCfg != nil {
		startErr = c.startAudioStreamIO(payload.StreamID, *genericCfg)
	} else {
		startErr = c.startPseudoIO(payload.StreamID)
	}
	if startErr != nil {
		c.mu.Lock()
		if created {
			if c.stream != nil && c.stream.id == payload.StreamID {
				c.stream = nil
			}
			if restorePending != nil && c.pendingStream == nil {
				c.pendingStream = restorePending
			}
		} else if c.stream != nil && c.stream.id == payload.StreamID {
			c.stream.state = prevState
		}
		c.mu.Unlock()
		return nil, startErr
	}
	result := &proto.StreamStartResult{StreamID: payload.StreamID, State: proto.StreamStarted}
	if genericCfg != nil {
		result.StartSamplePos = genericCfg.StartSamplePos
	}
	return result, nil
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
	c.stopStreamIO()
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
	return fmt.Sprintf("stream %d (%s, %d/%d ch, %d Hz, %d frames)",
		c.stream.id, strings.TrimSpace(string(c.stream.state)),
		c.stream.audioIn, c.stream.audioOut, c.stream.sampleRate, c.stream.framesPerPacket)
}
