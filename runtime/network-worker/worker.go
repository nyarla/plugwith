// Package networkworker implements the network PoC worker process
// application. It parses worker configuration, runs the worker local-control
// loop over the framed IPC streams, and provides the process entry point.
package networkworker

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/proto"
	"github.com/nyarla/plugwith/network/worker"
)

// DefaultIDPrefix is the default prefix for worker-originated message IDs.
const DefaultIDPrefix = "worker-"

// Options configures the worker runtime.
type Options struct {
	// MaxFrameBytes bounds one local IPC frame. Zero uses
	// cfg.MaxFrameBytes when set, then worker.DefaultMaxFrameBytes.
	MaxFrameBytes int
	// IDPrefix is prepended to worker-originated message IDs. Empty uses
	// DefaultIDPrefix.
	IDPrefix string
	// PID is reported in ready and ping results. Non-positive uses os.Getpid().
	PID int
}

type runtimeState struct {
	writer   *worker.FrameWriter
	idPrefix string
	nextID   uint64
	pid      int
}

func (r *runtimeState) newID() string {
	r.nextID++
	return r.idPrefix + strconv.FormatUint(r.nextID, 10)
}

func (r *runtimeState) writeMessage(m *worker.Message) error {
	data, err := worker.Encode(m)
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

func newErrorFrame(id, replyTo string, perr *proto.Error) (*worker.Message, error) {
	ok := false
	m := &worker.Message{
		Version: worker.ProtocolVersion,
		Type:    worker.TypeError,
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

// Run runs the worker local-control loop using in/out as the supervisor IPC
// streams. In NET-006 the worker only performs startup/control lifecycle and
// does not load a plugin yet.
func Run(cfg config.WorkerConfig, in io.Reader, out io.Writer, opts Options) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	if in == nil {
		return errors.New("worker: stdin stream is required")
	}
	if out == nil {
		return errors.New("worker: stdout stream is required")
	}
	maxFrame := opts.MaxFrameBytes
	if maxFrame <= 0 {
		maxFrame = cfg.MaxFrameBytes
	}
	if maxFrame <= 0 {
		maxFrame = worker.DefaultMaxFrameBytes
	}
	idPrefix := opts.IDPrefix
	if idPrefix == "" {
		idPrefix = DefaultIDPrefix
	}
	pid := opts.PID
	if pid <= 0 {
		pid = os.Getpid()
	}
	reader := worker.NewFrameReader(in, maxFrame)
	writer := worker.NewFrameWriter(out, maxFrame)
	state := &runtimeState{writer: writer, idPrefix: idPrefix, pid: pid}

	ready, err := worker.NewNotification(state.newID(), worker.TypeReady, &worker.Ready{PID: pid})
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
			if errors.Is(err, worker.ErrFrameTooLarge) {
				if writeErr := state.writeError("", invalid("local IPC frame exceeds %d bytes", maxFrame)); writeErr != nil {
					return writeErr
				}
				continue
			}
			if errors.Is(err, worker.ErrTruncatedFrame) {
				perr := invalid("truncated local IPC frame: %v", err)
				if writeErr := state.writeError("", perr); writeErr != nil {
					return writeErr
				}
				return err
			}
			return err
		}

		msg, err := worker.Decode(frame)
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
		if msg.OK != nil || msg.Type == worker.TypeError {
			perr := invalid("worker only accepts request messages")
			if writeErr := state.writeError(msg.ID, perr); writeErr != nil {
				return writeErr
			}
			continue
		}

		switch msg.Type {
		case worker.TypePing:
			resp, err := worker.NewSuccessResponse(msg, state.newID(), &worker.PingResult{PID: state.pid})
			if err != nil {
				return err
			}
			if err := state.writeMessage(resp); err != nil {
				return err
			}
		case worker.TypeShutdown:
			resp, err := worker.NewSuccessResponse(msg, state.newID(), &worker.ShutdownResult{State: worker.ShutdownStateStopped})
			if err != nil {
				return err
			}
			if err := state.writeMessage(resp); err != nil {
				return err
			}
			return nil
		case worker.TypeReady:
			perr := invalid("ready is a worker-originated event")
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

// Main parses worker flags and runs the worker process CLI, returning the
// process exit code.
func Main(args []string) int {
	return runCLI(args, os.Stdin, os.Stdout, os.Stderr)
}

func runCLI(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if stderr == nil {
		stderr = io.Discard
	}
	cfg, err := config.ParseWorker(args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintf(stderr, "plugwith-net-worker: %v\n", err)
		return 2
	}
	if err := Run(cfg, stdin, stdout, Options{MaxFrameBytes: cfg.MaxFrameBytes}); err != nil {
		fmt.Fprintf(stderr, "plugwith-net-worker: %v\n", err)
		return 1
	}
	return 0
}
