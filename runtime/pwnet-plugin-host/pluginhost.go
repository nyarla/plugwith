// Package pwnetpluginhost implements the network PoC pluginHost process
// application. It parses pluginHost configuration, runs the pluginHost local-control
// loop over the framed IPC streams, and provides the process entry point.
package pwnetpluginhost

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nyarla/plugwith/logging"
	"github.com/nyarla/plugwith/network/audio"
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/pluginhost"
	"github.com/nyarla/plugwith/network/proto"
	rpluginhost "github.com/nyarla/plugwith/runtime/pluginhost"
)

// DefaultIDPrefix is the default prefix for pluginHost-originated message IDs.
const DefaultIDPrefix = "plugin-host-"

// Options configures the pluginHost runtime.
type Options struct {
	// MaxFrameBytes bounds one local IPC frame. Zero uses
	// cfg.MaxFrameBytes when set, then pluginhost.DefaultMaxFrameBytes.
	MaxFrameBytes int
	// IDPrefix is prepended to pluginHost-originated message IDs. Empty uses
	// DefaultIDPrefix.
	IDPrefix string
	// EventIDPrefix is prepended to pluginHost-originated event IDs (for
	// example evt-1). Empty uses "evt-".
	EventIDPrefix string
	// PID is reported in ready and ping results. Non-positive uses os.Getpid().
	PID int
	// Logger receives leveled pluginHost diagnostics. Nil discards all output.
	Logger *logging.Logger

	// streamClock, streamReorderDelay and streamSendHook are test hooks for
	// the continuous processing pump. Zero values use the real monotonic
	// clock, DefaultStreamReorderDelay and UDP writes.
	streamClock        streamClock
	streamReorderDelay time.Duration
	streamSendHook     func([]byte, *net.UDPAddr) error
}

type runtimeState struct {
	cfg           config.PluginHostConfig
	logger        *logging.Logger
	writer        *pluginhost.FrameWriter
	idPrefix      string
	nextID        uint64
	eventIDMu     sync.Mutex
	eventIDPrefix string
	nextEventID   uint64
	pid           int

	codec    *audio.Codec
	audioCfg audio.Config
	socket   *net.UDPConn
	endpoint *pluginhost.UDPEndpoint
	instance *PluginInstance

	streamMu    sync.RWMutex
	streams     map[uint64]runtimeStream
	recvMu      sync.Mutex
	recvStarted bool
	recvDone    chan struct{}
	headerCodec *audio.Codec

	pumpMu      sync.Mutex
	pumpOpMu    sync.Mutex
	pumpRunning bool
	pumpStop    chan struct{}
	pumpDone    chan struct{}

	pumpTimingMu  sync.Mutex
	pumpReset     chan struct{}
	pumpHoldUntil time.Time
	pumpTicks     uint64

	frameClockMu sync.Mutex
	frameClock   *instanceFrameClock

	pumpScratchFrames  int
	pumpScratchInputs  int
	pumpScratchOutputs int
	pumpInputSamples   []float32
	pumpOutputSamples  []float32
	pumpInputChannels  [][]float32
	pumpOutputChannels [][]float32
	pumpChunkEvents    []rpluginhost.MIDIEvent

	streamClock        streamClock
	streamReorderDelay time.Duration
	streamSendHook     func([]byte, *net.UDPAddr) error

	paramStop chan struct{}
	paramDone chan struct{}
}

func (r *runtimeState) newID() string {
	r.nextID++
	return r.idPrefix + strconv.FormatUint(r.nextID, 10)
}

func (r *runtimeState) newEventID() string {
	r.eventIDMu.Lock()
	defer r.eventIDMu.Unlock()
	r.nextEventID++
	return r.eventIDPrefix + strconv.FormatUint(r.nextEventID, 10)
}

func (r *runtimeState) writeEvent(typ pluginhost.MessageType, payload any) error {
	m, err := pluginhost.NewNotification(r.newEventID(), typ, payload)
	if err != nil {
		r.logErrorf("failed to build local IPC event: type=%s: %v", typ, err)
		return err
	}
	return r.writeMessage(m)
}

func (r *runtimeState) writeMessage(m *pluginhost.Message) error {
	data, err := pluginhost.Encode(m)
	if err != nil {
		r.logErrorf("failed to encode local IPC message: type=%s id=%s: %v", m.Type, m.ID, err)
		return err
	}
	if err := r.writer.WriteFrame(data); err != nil {
		r.logErrorf("failed to write local IPC message: type=%s id=%s: %v", m.Type, m.ID, err)
		return err
	}
	r.logDebugf("local IPC message written: type=%s id=%s reply-to=%s", m.Type, m.ID, m.ReplyTo)
	return nil
}

func invalid(format string, args ...any) *proto.Error {
	return &proto.Error{
		Code:    proto.ErrorCodeInvalidMessage,
		Message: fmt.Sprintf(format, args...),
	}
}

func pluginError(code proto.ErrorCode, format string, args ...any) *proto.Error {
	return &proto.Error{
		Code:    code,
		Message: fmt.Sprintf(format, args...),
	}
}

func pluginSelectionEmpty(selection *pluginhost.PluginSelection) bool {
	return selection == nil || (selection.Format == "" && selection.Path == "" && selection.ID == "")
}

func (r *runtimeState) createInstance(payloads ...*pluginhost.InstanceCreate) (*pluginhost.InstanceInfo, *proto.Error) {
	if r.instance != nil {
		r.logWarnf("instance.create rejected: plugin instance already exists")
		return nil, invalid("plugin instance already exists")
	}
	var payload *pluginhost.InstanceCreate
	if len(payloads) > 0 {
		payload = payloads[0]
	}
	cfg := r.cfg
	if payload != nil {
		if !pluginSelectionEmpty(payload.Plugin) {
			selection := payload.Plugin
			cfg.PluginPath = selection.Path
			cfg.PluginFormat = selection.Format
			cfg.PluginID = selection.ID
		}
		if payload.SampleRate != 0 {
			cfg.Audio.SampleRate = payload.SampleRate
		}
		if payload.FramesPerPacket != 0 {
			cfg.Audio.FramesPerPacket = payload.FramesPerPacket
		}
	}
	formatName, err := resolvePluginFormat(cfg.PluginPath, cfg.PluginFormat, cfg.PluginID)
	if err != nil {
		r.logWarnf("instance.create rejected: invalid plugin selection: %v", err)
		return nil, invalid("instance.create plugin: %v", err)
	}
	cfg.PluginFormat = formatName
	if err := cfg.Validate(); err != nil {
		r.logWarnf("instance.create rejected: invalid audio/plugin configuration: %v", err)
		return nil, invalid("instance.create configuration: %v", err)
	}
	r.logDebugf("instance.create: loading plugin=%s format=%s id=%s channels=%d sample-rate=%d frames=%d",
		cfg.PluginPath, cfg.PluginFormat, cfg.PluginID, cfg.Audio.Channels, cfg.Audio.SampleRate, cfg.Audio.FramesPerPacket)
	instance, err := NewPluginInstance(cfg)
	if err != nil {
		r.logWarnf("instance.create failed: plugin=%s: %v", cfg.PluginPath, err)
		return nil, pluginError(proto.ErrorCodePluginLoadFailed, "load plugin: %v", err)
	}
	r.instance = instance
	r.frameClock = newInstanceFrameClock()
	r.startParamChangeDispatcher(instance)
	info := instance.Info()
	if info != nil && r.endpoint != nil {
		info.UDPEndpoint = clonePluginHostEndpoint(r.endpoint)
	}
	if info != nil {
		r.logInfof("plugin instance created: name=%q channels=%d/%d sample-rate=%d frames=%d",
			info.Name, info.Inputs, info.Outputs, info.SampleRate, info.FramesPerPacket)
		if r.endpoint != nil {
			r.logDebugf("plugin instance details: plugin=%s endpoint=%s:%d",
				cfg.PluginPath, r.endpoint.Host, r.endpoint.Port)
		} else {
			r.logDebugf("plugin instance details: plugin=%s", cfg.PluginPath)
		}
	}
	return info, nil
}

func (r *runtimeState) destroyInstance() *proto.Error {
	if r.instance == nil {
		r.logWarnf("instance.destroy rejected: pluginHost has no active plugin instance")
		return pluginError(proto.ErrorCodeUnknownInstance, "pluginHost has no active plugin instance")
	}
	if err := r.closeStream(); err != nil {
		r.logWarnf("instance.destroy failed: close pluginHost UDP socket: %v", err)
		return pluginError(proto.ErrorCodeUDPUnreachable, "close pluginHost UDP socket: %v", err)
	}
	r.stopParamChangeDispatcher()
	instance := r.instance
	r.instance = nil
	if err := instance.Close(); err != nil {
		r.logWarnf("instance.destroy failed: close plugin: %v", err)
		return pluginError(proto.ErrorCodePluginLoadFailed, "close plugin: %v", err)
	}
	r.logInfof("plugin instance destroyed: name=%q", instance.name)
	return nil
}

func (r *runtimeState) closeInstance() error {
	if r.instance == nil {
		r.stopParamChangeDispatcher()
		return nil
	}
	r.stopParamChangeDispatcher()
	instance := r.instance
	r.instance = nil
	r.logDebugf("closing plugin instance: name=%q", instance.name)
	if err := instance.Close(); err != nil {
		return err
	}
	r.logInfof("plugin instance closed: name=%q", instance.name)
	return nil
}

func (r *runtimeState) closeResources() {
	r.logDebugf("closing pluginHost resources")
	if err := r.closeStream(); err != nil {
		r.logWarnf("failed to close active stream during cleanup: %v", err)
	}
	if err := r.closeSocket(); err != nil {
		r.logWarnf("failed to close pluginHost UDP socket during cleanup: %v", err)
	}
	if err := r.closeInstance(); err != nil {
		r.logWarnf("failed to close plugin instance during cleanup: %v", err)
	}
}

func newErrorFrame(id, replyTo string, perr *proto.Error) (*pluginhost.Message, error) {
	ok := false
	m := &pluginhost.Message{
		Version: pluginhost.ProtocolVersion,
		Type:    pluginhost.TypeError,
		ID:      id,
		ReplyTo: replyTo,
		OK:      &ok,
		Error:   perr,
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return m, nil
}

func (r *runtimeState) writeError(replyTo string, perr *proto.Error) error {
	m, err := newErrorFrame(r.newID(), replyTo, perr)
	if err != nil {
		r.logErrorf("failed to build error response: reply-to=%s: %v", replyTo, err)
		return err
	}
	return r.writeMessage(m)
}

func (r *runtimeState) writeResponse(req *pluginhost.Message, result any) error {
	resp, err := pluginhost.NewSuccessResponse(req, r.newID(), result)
	if err != nil {
		r.logErrorf("failed to build response for %s: id=%s: %v", req.Type, req.ID, err)
		return err
	}
	return r.writeMessage(resp)
}

// Run runs the pluginHost local-control loop using in/out as the supervisor IPC
// streams. The configured plugin is loaded and closed by local instance.create
// and instance.destroy requests; shutdown and EOF also close an active
// instance before the pluginHost exits.
func Run(cfg config.PluginHostConfig, in io.Reader, out io.Writer, opts Options) error {
	logger := opts.Logger
	logger.Debugf("starting pluginHost: plugin=%s udp=%s:%d-%d audio=%dHz/%dch/%dfpp max-frame-bytes=%d",
		cfg.PluginPath, cfg.UDP.BindHost, cfg.UDP.PortMin, cfg.UDP.PortMax,
		cfg.Audio.SampleRate, cfg.Audio.Channels, cfg.Audio.FramesPerPacket, cfg.MaxFrameBytes)
	if err := cfg.Validate(); err != nil {
		logger.Errorf("cannot start pluginHost: %v", err)
		return err
	}
	if in == nil {
		err := errors.New("pluginhost: stdin stream is required")
		logger.Errorf("cannot start pluginHost: %v", err)
		return err
	}
	if out == nil {
		err := errors.New("pluginhost: stdout stream is required")
		logger.Errorf("cannot start pluginHost: %v", err)
		return err
	}
	maxFrame := opts.MaxFrameBytes
	if maxFrame <= 0 {
		maxFrame = cfg.MaxFrameBytes
	}
	if maxFrame <= 0 {
		maxFrame = pluginhost.DefaultMaxFrameBytes
	}
	idPrefix := opts.IDPrefix
	if idPrefix == "" {
		idPrefix = DefaultIDPrefix
	}
	eventIDPrefix := opts.EventIDPrefix
	if eventIDPrefix == "" {
		eventIDPrefix = "evt-"
	}
	pid := opts.PID
	if pid <= 0 {
		pid = os.Getpid()
	}
	logger.Debugf("pluginHost options: max-frame-bytes=%d id-prefix=%s pid=%d", maxFrame, idPrefix, pid)
	reader := pluginhost.NewFrameReader(in, maxFrame)
	writer := pluginhost.NewFrameWriter(out, maxFrame)
	audioCfg, err := pluginHostAudioConfig(cfg.Audio)
	if err != nil {
		logger.Errorf("cannot start pluginHost: %v", err)
		return err
	}
	codec, err := audio.NewCodec(audioCfg)
	if err != nil {
		logger.Errorf("cannot start pluginHost: %v", err)
		return err
	}
	state := &runtimeState{
		cfg:                cfg,
		logger:             opts.Logger,
		writer:             writer,
		idPrefix:           idPrefix,
		eventIDPrefix:      eventIDPrefix,
		pid:                pid,
		codec:              codec,
		audioCfg:           audioCfg,
		streams:            make(map[uint64]runtimeStream),
		frameClock:         newInstanceFrameClock(),
		streamClock:        opts.streamClock,
		streamReorderDelay: opts.streamReorderDelay,
		streamSendHook:     opts.streamSendHook,
	}
	defer state.closeResources()
	if err := state.bindSocket(); err != nil {
		state.logErrorf("cannot start pluginHost: %v", err)
		return err
	}

	ready, err := pluginhost.NewNotification(state.newID(), pluginhost.TypeReady, &pluginhost.Ready{
		PID:         pid,
		UDPEndpoint: clonePluginHostEndpoint(state.endpoint),
	})
	if err != nil {
		state.logErrorf("cannot build ready notification: %v", err)
		return err
	}
	if err := state.writeMessage(ready); err != nil {
		return err
	}
	state.logInfof("pluginHost ready: pid=%d udp=%s:%d", pid, state.endpoint.Host, state.endpoint.Port)

	for {
		frame, err := reader.ReadFrame()
		if err != nil {
			if errors.Is(err, io.EOF) {
				state.logInfof("pluginHost stopped: local IPC EOF")
				return nil
			}
			if errors.Is(err, pluginhost.ErrFrameTooLarge) {
				perr := invalid("local IPC frame exceeds %d bytes", maxFrame)
				state.logWarnf("local IPC frame rejected: %s", perr.Message)
				if writeErr := state.writeError("", perr); writeErr != nil {
					return writeErr
				}
				continue
			}
			if errors.Is(err, pluginhost.ErrTruncatedFrame) {
				perr := invalid("truncated local IPC frame: %v", err)
				state.logErrorf("local IPC read failed: %v", err)
				if writeErr := state.writeError("", perr); writeErr != nil {
					return writeErr
				}
				return err
			}
			state.logErrorf("local IPC read failed: %v", err)
			return err
		}

		msg, err := pluginhost.Decode(frame)
		if err != nil {
			perr, ok := proto.AsError(err)
			if !ok {
				perr = invalid("invalid local IPC message: %v", err)
			}
			state.logWarnf("local IPC message rejected: code=%s message=%s", perr.Code, perr.Message)
			if writeErr := state.writeError(peekMessageID(frame), perr); writeErr != nil {
				return writeErr
			}
			continue
		}
		if msg.OK != nil || msg.Type == pluginhost.TypeError {
			perr := invalid("pluginHost only accepts request messages")
			state.logWarnf("local IPC message rejected: id=%s type=%s: %s", msg.ID, msg.Type, perr.Message)
			if writeErr := state.writeError(msg.ID, perr); writeErr != nil {
				return writeErr
			}
			continue
		}

		state.logDebugf("request received: type=%s id=%s", msg.Type, msg.ID)
		switch msg.Type {
		case pluginhost.TypePing:
			state.logDebugf("ping requested: id=%s pid=%d", msg.ID, state.pid)
			if err := state.writeResponse(msg, &pluginhost.PingResult{PID: state.pid}); err != nil {
				return err
			}
		case pluginhost.TypeInstanceCreate:
			payload, ok := msg.Payload.(*pluginhost.InstanceCreate)
			if !ok || payload == nil {
				perr := invalid("invalid instance.create payload")
				state.logWarnf("request instance.create rejected: id=%s: %s", msg.ID, perr.Message)
				if err := state.writeError(msg.ID, perr); err != nil {
					return err
				}
				continue
			}
			info, perr := state.createInstance(payload)
			if perr != nil {
				if err := state.writeError(msg.ID, perr); err != nil {
					return err
				}
				continue
			}
			if err := state.writeResponse(msg, info); err != nil {
				return err
			}
		case pluginhost.TypeInstanceDestroy:
			if perr := state.destroyInstance(); perr != nil {
				if err := state.writeError(msg.ID, perr); err != nil {
					return err
				}
				continue
			}
			if err := state.writeResponse(msg, &pluginhost.InstanceDestroyed{State: pluginhost.InstanceStateStopped}); err != nil {
				return err
			}
		case pluginhost.TypeStreamOpen:
			payload, ok := msg.Payload.(*pluginhost.StreamOpen)
			if !ok || payload == nil {
				perr := invalid("invalid stream.open payload")
				state.logWarnf("request stream.open rejected: id=%s: %s", msg.ID, perr.Message)
				if err := state.writeError(msg.ID, perr); err != nil {
					return err
				}
				continue
			}
			result, perr := state.openStream(payload)
			if perr != nil {
				if err := state.writeError(msg.ID, perr); err != nil {
					return err
				}
				continue
			}
			if err := state.writeResponse(msg, result); err != nil {
				return err
			}
		case pluginhost.TypeStreamStart:
			payload, ok := msg.Payload.(*pluginhost.StreamStart)
			if !ok || payload == nil {
				perr := invalid("invalid stream.start payload")
				state.logWarnf("request stream.start rejected: id=%s: %s", msg.ID, perr.Message)
				if err := state.writeError(msg.ID, perr); err != nil {
					return err
				}
				continue
			}
			result, perr := state.startStream(payload.StreamID)
			if perr != nil {
				if err := state.writeError(msg.ID, perr); err != nil {
					return err
				}
				continue
			}
			if err := state.writeResponse(msg, result); err != nil {
				return err
			}
		case pluginhost.TypeStreamClose:
			payload, ok := msg.Payload.(*pluginhost.StreamClose)
			if !ok || payload == nil {
				perr := invalid("invalid stream.close payload")
				state.logWarnf("request stream.close rejected: id=%s: %s", msg.ID, perr.Message)
				if err := state.writeError(msg.ID, perr); err != nil {
					return err
				}
				continue
			}
			result, perr := state.closeStreamByID(payload.StreamID, payload.Reason)
			if perr != nil {
				if err := state.writeError(msg.ID, perr); err != nil {
					return err
				}
				continue
			}
			if err := state.writeResponse(msg, result); err != nil {
				return err
			}
		case pluginhost.TypeParamList:
			payload, ok := msg.Payload.(*pluginhost.ParamList)
			if !ok || payload == nil {
				perr := invalid("invalid param.list payload")
				state.logWarnf("request param.list rejected: id=%s: %s", msg.ID, perr.Message)
				if err := state.writeError(msg.ID, perr); err != nil {
					return err
				}
				continue
			}
			result, perr := state.listParams()
			if perr != nil {
				if err := state.writeError(msg.ID, perr); err != nil {
					return err
				}
				continue
			}
			if err := state.writeResponse(msg, result); err != nil {
				return err
			}
		case pluginhost.TypeParamGet:
			payload, ok := msg.Payload.(*pluginhost.ParamGet)
			if !ok || payload == nil {
				perr := invalid("invalid param.get payload")
				state.logWarnf("request param.get rejected: id=%s: %s", msg.ID, perr.Message)
				if err := state.writeError(msg.ID, perr); err != nil {
					return err
				}
				continue
			}
			result, perr := state.getParam(payload)
			if perr != nil {
				if err := state.writeError(msg.ID, perr); err != nil {
					return err
				}
				continue
			}
			if err := state.writeResponse(msg, result); err != nil {
				return err
			}
		case pluginhost.TypeParamSet:
			payload, ok := msg.Payload.(*pluginhost.ParamSet)
			if !ok || payload == nil {
				perr := invalid("invalid param.set payload")
				state.logWarnf("request param.set rejected: id=%s: %s", msg.ID, perr.Message)
				if err := state.writeError(msg.ID, perr); err != nil {
					return err
				}
				continue
			}
			result, perr := state.setParam(payload)
			if perr != nil {
				if err := state.writeError(msg.ID, perr); err != nil {
					return err
				}
				continue
			}
			if err := state.writeResponse(msg, result); err != nil {
				return err
			}
		case pluginhost.TypeShutdown:
			reason := ""
			if payload, ok := msg.Payload.(*pluginhost.Shutdown); ok && payload != nil {
				reason = payload.Reason
			}
			state.logInfof("pluginHost shutdown requested: id=%s reason=%q", msg.ID, reason)
			if err := state.closeStream(); err != nil {
				state.logErrorf("pluginHost shutdown failed: close pluginHost stream: %v", err)
				perr := pluginError(proto.ErrorCodeUDPUnreachable, "close pluginHost UDP socket: %v", err)
				if writeErr := state.writeError(msg.ID, perr); writeErr != nil {
					return writeErr
				}
				return err
			}
			if err := state.closeInstance(); err != nil {
				state.logErrorf("pluginHost shutdown failed: close plugin instance: %v", err)
				perr := pluginError(proto.ErrorCodePluginLoadFailed, "close plugin: %v", err)
				if writeErr := state.writeError(msg.ID, perr); writeErr != nil {
					return writeErr
				}
				return err
			}
			if err := state.writeResponse(msg, &pluginhost.ShutdownResult{State: pluginhost.ShutdownStateStopped}); err != nil {
				return err
			}
			state.logInfof("pluginHost stopped: shutdown")
			return nil
		case pluginhost.TypeReady:
			perr := invalid("ready is a pluginHost-originated event")
			state.logWarnf("request rejected: id=%s type=%s: %s", msg.ID, msg.Type, perr.Message)
			if err := state.writeError(msg.ID, perr); err != nil {
				return err
			}
		case pluginhost.TypeEventParamChanged:
			perr := invalid("event.param_changed is a pluginHost-originated event")
			state.logWarnf("request rejected: id=%s type=%s: %s", msg.ID, msg.Type, perr.Message)
			if err := state.writeError(msg.ID, perr); err != nil {
				return err
			}
		default:
			perr := &proto.Error{
				Code:    proto.ErrorCodeUnsupportedMessage,
				Message: fmt.Sprintf("unsupported local IPC message type %q", msg.Type),
			}
			state.logWarnf("request rejected: id=%s type=%s: %s", msg.ID, msg.Type, perr.Message)
			if err := state.writeError(msg.ID, perr); err != nil {
				return err
			}
		}
	}
}

func peekMessageID(frame []byte) string {
	trimmed := bytes.TrimSpace(frame)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return ""
	}
	var v struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(trimmed, &v); err != nil {
		return ""
	}
	if strings.TrimSpace(v.ID) == "" {
		return ""
	}
	return v.ID
}

// Main parses pluginHost flags and runs the pluginHost process CLI, returning the
// process exit code.
func Main(args []string) int {
	return runCLI(args, os.Stdin, os.Stdout, os.Stderr)
}

func runCLI(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return runCLIWithOptions(args, stdin, stdout, Options{}, stderr)
}

func runCLIWithOptions(args []string, stdin io.Reader, stdout io.Writer, opts Options, stderr io.Writer) int {
	if stderr == nil {
		stderr = io.Discard
	}
	cfg, err := config.ParsePluginHost(args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintf(stderr, "pwnet-plugin-host: %v\n", err)
		return 2
	}
	logger := opts.Logger
	if logger == nil {
		logCfg := cfg.Logging
		if logCfg.File == "" && logCfg.Output == nil {
			logCfg.Output = stderr
		}
		logger, err = logging.New(logCfg)
		if err != nil {
			fmt.Fprintf(stderr, "pwnet-plugin-host: %v\n", err)
			return 2
		}
		defer logger.Close()
	}
	opts.Logger = logger
	if opts.MaxFrameBytes <= 0 {
		opts.MaxFrameBytes = cfg.MaxFrameBytes
	}
	if err := Run(cfg, stdin, stdout, opts); err != nil {
		fmt.Fprintf(stderr, "pwnet-plugin-host: %v\n", err)
		return 1
	}
	return 0
}
