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

	"github.com/nyarla/plugwith/network/audio"
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/pluginhost"
	"github.com/nyarla/plugwith/network/proto"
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
	// PID is reported in ready and ping results. Non-positive uses os.Getpid().
	PID int
}

type runtimeState struct {
	cfg      config.PluginHostConfig
	writer   *pluginhost.FrameWriter
	idPrefix string
	nextID   uint64
	pid      int

	codec    *audio.Codec
	audioCfg audio.Config
	socket   *net.UDPConn
	endpoint *pluginhost.UDPEndpoint
	instance *PluginInstance
	stream   *pluginHostStream
}

func (r *runtimeState) newID() string {
	r.nextID++
	return r.idPrefix + strconv.FormatUint(r.nextID, 10)
}

func (r *runtimeState) writeMessage(m *pluginhost.Message) error {
	data, err := pluginhost.Encode(m)
	if err != nil {
		return err
	}
	return r.writer.WriteFrame(data)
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

func (r *runtimeState) createInstance() (*pluginhost.InstanceInfo, *proto.Error) {
	if r.instance != nil {
		return nil, invalid("plugin instance already exists")
	}
	instance, err := NewPluginInstance(r.cfg)
	if err != nil {
		return nil, pluginError(proto.ErrorCodePluginLoadFailed, "load plugin: %v", err)
	}
	r.instance = instance
	info := instance.Info()
	if info != nil && r.endpoint != nil {
		info.UDPEndpoint = clonePluginHostEndpoint(r.endpoint)
	}
	return info, nil
}

func (r *runtimeState) destroyInstance() *proto.Error {
	if r.instance == nil {
		return pluginError(proto.ErrorCodeUnknownInstance, "pluginHost has no active plugin instance")
	}
	if err := r.closeStream(); err != nil {
		return pluginError(proto.ErrorCodeUDPUnreachable, "close pluginHost UDP socket: %v", err)
	}
	instance := r.instance
	r.instance = nil
	if err := instance.Close(); err != nil {
		return pluginError(proto.ErrorCodePluginLoadFailed, "close plugin: %v", err)
	}
	return nil
}

func (r *runtimeState) closeInstance() error {
	if r.instance == nil {
		return nil
	}
	instance := r.instance
	r.instance = nil
	return instance.Close()
}

func (r *runtimeState) closeResources() {
	_ = r.closeStream()
	_ = r.closeSocket()
	_ = r.closeInstance()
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
		return err
	}
	return r.writeMessage(m)
}

// Run runs the pluginHost local-control loop using in/out as the supervisor IPC
// streams. The configured plugin is loaded and closed by local instance.create
// and instance.destroy requests; shutdown and EOF also close an active
// instance before the pluginHost exits.
func Run(cfg config.PluginHostConfig, in io.Reader, out io.Writer, opts Options) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	if in == nil {
		return errors.New("pluginhost: stdin stream is required")
	}
	if out == nil {
		return errors.New("pluginhost: stdout stream is required")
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
	pid := opts.PID
	if pid <= 0 {
		pid = os.Getpid()
	}
	reader := pluginhost.NewFrameReader(in, maxFrame)
	writer := pluginhost.NewFrameWriter(out, maxFrame)
	audioCfg, err := pluginHostAudioConfig(cfg.Audio)
	if err != nil {
		return err
	}
	codec, err := audio.NewCodec(audioCfg)
	if err != nil {
		return err
	}
	state := &runtimeState{
		cfg:      cfg,
		writer:   writer,
		idPrefix: idPrefix,
		pid:      pid,
		codec:    codec,
		audioCfg: audioCfg,
	}
	defer state.closeResources()
	if err := state.bindSocket(); err != nil {
		return err
	}

	ready, err := pluginhost.NewNotification(state.newID(), pluginhost.TypeReady, &pluginhost.Ready{
		PID:         pid,
		UDPEndpoint: clonePluginHostEndpoint(state.endpoint),
	})
	if err != nil {
		return err
	}
	if err := state.writeMessage(ready); err != nil {
		return err
	}

	for {
		frame, err := reader.ReadFrame()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			if errors.Is(err, pluginhost.ErrFrameTooLarge) {
				if writeErr := state.writeError("", invalid("local IPC frame exceeds %d bytes", maxFrame)); writeErr != nil {
					return writeErr
				}
				continue
			}
			if errors.Is(err, pluginhost.ErrTruncatedFrame) {
				perr := invalid("truncated local IPC frame: %v", err)
				if writeErr := state.writeError("", perr); writeErr != nil {
					return writeErr
				}
				return err
			}
			return err
		}

		msg, err := pluginhost.Decode(frame)
		if err != nil {
			perr, ok := proto.AsError(err)
			if !ok {
				perr = invalid("invalid local IPC message: %v", err)
			}
			if writeErr := state.writeError(peekMessageID(frame), perr); writeErr != nil {
				return writeErr
			}
			continue
		}
		if msg.OK != nil || msg.Type == pluginhost.TypeError {
			perr := invalid("pluginHost only accepts request messages")
			if writeErr := state.writeError(msg.ID, perr); writeErr != nil {
				return writeErr
			}
			continue
		}

		switch msg.Type {
		case pluginhost.TypePing:
			resp, err := pluginhost.NewSuccessResponse(msg, state.newID(), &pluginhost.PingResult{PID: state.pid})
			if err != nil {
				return err
			}
			if err := state.writeMessage(resp); err != nil {
				return err
			}
		case pluginhost.TypeInstanceCreate:
			info, perr := state.createInstance()
			if perr != nil {
				if err := state.writeError(msg.ID, perr); err != nil {
					return err
				}
				continue
			}
			resp, err := pluginhost.NewSuccessResponse(msg, state.newID(), info)
			if err != nil {
				return err
			}
			if err := state.writeMessage(resp); err != nil {
				return err
			}
		case pluginhost.TypeInstanceDestroy:
			if perr := state.destroyInstance(); perr != nil {
				if err := state.writeError(msg.ID, perr); err != nil {
					return err
				}
				continue
			}
			resp, err := pluginhost.NewSuccessResponse(msg, state.newID(), &pluginhost.InstanceDestroyed{State: pluginhost.InstanceStateStopped})
			if err != nil {
				return err
			}
			if err := state.writeMessage(resp); err != nil {
				return err
			}
		case pluginhost.TypeStreamOpen:
			payload, ok := msg.Payload.(*pluginhost.StreamOpen)
			if !ok || payload == nil {
				perr := invalid("invalid stream.open payload")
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
			resp, err := pluginhost.NewSuccessResponse(msg, state.newID(), result)
			if err != nil {
				return err
			}
			if err := state.writeMessage(resp); err != nil {
				return err
			}
		case pluginhost.TypeStreamStart:
			payload, ok := msg.Payload.(*pluginhost.StreamStart)
			if !ok || payload == nil {
				perr := invalid("invalid stream.start payload")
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
			resp, err := pluginhost.NewSuccessResponse(msg, state.newID(), result)
			if err != nil {
				return err
			}
			if err := state.writeMessage(resp); err != nil {
				return err
			}
		case pluginhost.TypeStreamClose:
			payload, ok := msg.Payload.(*pluginhost.StreamClose)
			if !ok || payload == nil {
				perr := invalid("invalid stream.close payload")
				if err := state.writeError(msg.ID, perr); err != nil {
					return err
				}
				continue
			}
			result, perr := state.closeStreamByID(payload.StreamID)
			if perr != nil {
				if err := state.writeError(msg.ID, perr); err != nil {
					return err
				}
				continue
			}
			resp, err := pluginhost.NewSuccessResponse(msg, state.newID(), result)
			if err != nil {
				return err
			}
			if err := state.writeMessage(resp); err != nil {
				return err
			}
		case pluginhost.TypeShutdown:
			if err := state.closeStream(); err != nil {
				perr := pluginError(proto.ErrorCodeUDPUnreachable, "close pluginHost UDP socket: %v", err)
				if writeErr := state.writeError(msg.ID, perr); writeErr != nil {
					return writeErr
				}
				return err
			}
			if err := state.closeInstance(); err != nil {
				perr := pluginError(proto.ErrorCodePluginLoadFailed, "close plugin: %v", err)
				if writeErr := state.writeError(msg.ID, perr); writeErr != nil {
					return writeErr
				}
				return err
			}
			resp, err := pluginhost.NewSuccessResponse(msg, state.newID(), &pluginhost.ShutdownResult{State: pluginhost.ShutdownStateStopped})
			if err != nil {
				return err
			}
			if err := state.writeMessage(resp); err != nil {
				return err
			}
			return nil
		case pluginhost.TypeReady:
			perr := invalid("ready is a pluginHost-originated event")
			if err := state.writeError(msg.ID, perr); err != nil {
				return err
			}
		default:
			perr := &proto.Error{
				Code:    proto.ErrorCodeUnsupportedMessage,
				Message: fmt.Sprintf("unsupported local IPC message type %q", msg.Type),
			}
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
	if err := Run(cfg, stdin, stdout, Options{MaxFrameBytes: cfg.MaxFrameBytes}); err != nil {
		fmt.Fprintf(stderr, "pwnet-plugin-host: %v\n", err)
		return 1
	}
	return 0
}
