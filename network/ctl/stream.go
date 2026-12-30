package ctl

import (
	"context"
	"fmt"
	"strings"

	"github.com/nyarla/plugwith/network/proto"
)

func normalizeStreamMedia(media proto.MediaType) proto.MediaType {
	if media == "" {
		return proto.MediaAudio
	}
	return media
}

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
	if payload.StreamID == 0 {
		return nil, protoError(proto.ErrorCodeInvalidMessage, "stream.open streamId must be non-zero")
	}
	media := normalizeStreamMedia(payload.Media)
	if media != proto.MediaAudio && media != proto.MediaMIDI {
		return nil, protoError(proto.ErrorCodeInvalidMessage, "stream.open media %q is not supported", media)
	}
	if payload.SampleRate == 0 || payload.FramesPerPacket == 0 {
		return nil, protoError(proto.ErrorCodeInvalidMessage,
			"stream.open sampleRate and framesPerPacket must be positive")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.streams[payload.StreamID]; exists {
		return nil, protoError(proto.ErrorCodeConnectionConflict, "control client already has an open stream")
	}
	if c.streamForMediaLocked(media) != nil {
		return nil, protoError(proto.ErrorCodeConnectionConflict,
			"control client already has an open %s stream", media)
	}
	var audioIn, audioOut uint16
	var streamCfg *StreamConfig
	if media == proto.MediaMIDI {
		if payload.Channels != 0 ||
			(payload.AudioIn != nil && *payload.AudioIn != 0) ||
			(payload.AudioOut != nil && *payload.AudioOut != 0) {
			return nil, protoError(proto.ErrorCodeInvalidMessage,
				"stream.open MIDI stream requires zero audio channels")
		}
		if c.pendingStream != nil && normalizeStreamMedia(c.pendingStream.Media) == proto.MediaMIDI {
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
			streamCfg = &cfg
			c.pendingStream = nil
		} else {
			if payload.SampleRate != c.cfg.Audio.SampleRate {
				return nil, protoError(proto.ErrorCodeSampleRateMismatch,
					"stream.open sample rate %d does not match configured %d",
					payload.SampleRate, c.cfg.Audio.SampleRate)
			}
			if payload.FramesPerPacket != c.cfg.Audio.FramesPerPacket {
				return nil, protoError(proto.ErrorCodeInvalidMessage,
					"stream.open framesPerPacket %d does not match configured %d",
					payload.FramesPerPacket, c.cfg.Audio.FramesPerPacket)
			}
			cfg := StreamConfig{
				Media:           proto.MediaMIDI,
				FramesPerPacket: payload.FramesPerPacket,
				SampleRate:      payload.SampleRate,
				SendEndpoint:    cloneEndpoint(payload.SendEndpoint),
				ReceiveEndpoint: cloneEndpoint(payload.ReceiveEndpoint),
			}
			resolved, perr := c.resolveMIDIStreamConfig(cfg)
			if perr != nil {
				return nil, perr
			}
			streamCfg = &resolved
		}
	} else {
		var perr *proto.Error
		audioIn, audioOut, perr = resolveStreamOpenChannels(payload)
		if perr != nil {
			return nil, perr
		}
		if c.pendingStream != nil && normalizeStreamMedia(c.pendingStream.Media) == proto.MediaAudio {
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
	}
	channels := uint16(0)
	if media == proto.MediaAudio && audioIn == audioOut {
		channels = audioIn
	}
	if c.streams == nil {
		c.streams = make(map[uint64]*ctlStream)
	}
	c.streams[payload.StreamID] = &ctlStream{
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
	var prevState proto.StreamState
	var genericCfg *StreamConfig
	var restorePending *StreamConfig
	var stream *ctlStream
	created := false
	stream = c.streams[payload.StreamID]
	if stream != nil {
		if stream.state == proto.StreamStarted {
			c.mu.Unlock()
			return nil, protoError(proto.ErrorCodeInvalidMessage, "stream %d is already started", payload.StreamID)
		}
		prevState = stream.state
		stream.state = proto.StreamStarted
		if stream.config != nil {
			cfg := cloneStreamConfig(*stream.config)
			if payload.StartSamplePos != nil {
				cfg.StartSamplePos = *payload.StartSamplePos
			}
			genericCfg = &cfg
		}
	} else if c.pendingStream != nil {
		original := c.pendingStream
		cfg := cloneStreamConfig(*original)
		if payload.StartSamplePos != nil {
			cfg.StartSamplePos = *payload.StartSamplePos
		}
		media := normalizeStreamMedia(cfg.Media)
		if existing := c.streamForMediaLocked(media); existing != nil {
			c.mu.Unlock()
			return nil, protoError(proto.ErrorCodeConnectionConflict,
				"stream %d is active, cannot start stream %d", existing.id, payload.StreamID)
		}
		restorePending = original
		c.pendingStream = nil
		channels := uint16(0)
		if media == proto.MediaAudio && cfg.AudioIn == cfg.AudioOut {
			channels = cfg.AudioIn
		}
		if c.streams == nil {
			c.streams = make(map[uint64]*ctlStream)
		}
		stream = &ctlStream{
			id:              payload.StreamID,
			state:           proto.StreamStarted,
			media:           media,
			channels:        channels,
			audioIn:         cfg.AudioIn,
			audioOut:        cfg.AudioOut,
			sampleRate:      cfg.SampleRate,
			framesPerPacket: cfg.FramesPerPacket,
			sendEndpoint:    cloneEndpoint(cfg.SendEndpoint),
			receiveEndpoint: cloneEndpoint(cfg.ReceiveEndpoint),
			config:          &cfg,
			fromPending:     original,
		}
		c.streams[payload.StreamID] = stream
		genericCfg = &cfg
		created = true
	} else {
		// This client is the source endpoint of the PoC ctl->plugin-host
		// connection, so the daemon node sends stream.start without a prior
		// stream.open.
		if existing := c.streamForMediaLocked(proto.MediaAudio); existing != nil {
			c.mu.Unlock()
			return nil, protoError(proto.ErrorCodeConnectionConflict,
				"stream %d is active, cannot start stream %d", existing.id, payload.StreamID)
		}
		stream = &ctlStream{
			id:              payload.StreamID,
			state:           proto.StreamStarted,
			media:           proto.MediaAudio,
			channels:        c.cfg.Audio.Channels,
			audioIn:         c.cfg.Audio.Channels,
			audioOut:        c.cfg.Audio.Channels,
			sampleRate:      c.cfg.Audio.SampleRate,
			framesPerPacket: c.cfg.Audio.FramesPerPacket,
		}
		if c.streams == nil {
			c.streams = make(map[uint64]*ctlStream)
		}
		c.streams[payload.StreamID] = stream
		created = true
	}
	media := stream.media
	streamFrames := stream.framesPerPacket
	streamSampleRate := stream.sampleRate
	sendEndpoint := cloneEndpoint(stream.sendEndpoint)
	receiveEndpoint := cloneEndpoint(stream.receiveEndpoint)
	c.mu.Unlock()

	var startErr *proto.Error
	if media == proto.MediaMIDI {
		var cfg StreamConfig
		if genericCfg != nil {
			cfg = *genericCfg
		} else {
			cfg = StreamConfig{
				Media:           proto.MediaMIDI,
				FramesPerPacket: streamFrames,
				SampleRate:      streamSampleRate,
				SendEndpoint:    sendEndpoint,
				ReceiveEndpoint: receiveEndpoint,
			}
			resolved, perr := c.resolveMIDIStreamConfig(cfg)
			if perr != nil {
				startErr = perr
			} else {
				cfg = resolved
			}
		}
		if startErr == nil {
			startErr = c.startMIDIStreamIO(payload.StreamID, cfg)
		}
	} else if genericCfg != nil {
		startErr = c.startAudioStreamIO(payload.StreamID, *genericCfg)
	} else {
		startErr = c.startPseudoIO(payload.StreamID)
	}
	if startErr != nil {
		c.mu.Lock()
		if created {
			if current := c.streams[payload.StreamID]; current != nil {
				delete(c.streams, payload.StreamID)
			}
			delete(c.udpHandlers, payload.StreamID)
			if restorePending != nil && c.pendingStream == nil {
				c.pendingStream = restorePending
			}
		} else if current := c.streams[payload.StreamID]; current != nil {
			current.state = prevState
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
	_, exists := c.streams[payload.StreamID]
	c.mu.Unlock()
	if !exists {
		return nil, protoError(proto.ErrorCodeUnknownInstance, "stream %d is not open", payload.StreamID)
	}
	c.removeStreamAndStop(payload.StreamID)
	return &proto.StreamCloseResult{StreamID: payload.StreamID, State: proto.StreamStopped}, nil
}

// ActiveStreamInfo returns a human-readable description of the primary active
// stream for diagnostics, or an empty string when no stream is open.
func (c *Client) ActiveStreamInfo() string {
	if c == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	stream := c.primaryStreamLocked()
	if stream == nil {
		return ""
	}
	return fmt.Sprintf("stream %d (%s, %s, %d/%d ch, %d Hz, %d frames)",
		stream.id, strings.TrimSpace(string(stream.state)), stream.media,
		stream.audioIn, stream.audioOut, stream.sampleRate, stream.framesPerPacket)
}
