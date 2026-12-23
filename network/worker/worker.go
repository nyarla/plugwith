package worker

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
)

// Options configures the worker runtime.
type Options struct {
	// MaxFrameBytes bounds one local IPC frame. Zero uses DefaultMaxFrameBytes.
	MaxFrameBytes int
}

type runtimeState struct {
	writer *FrameWriter
	nextID uint64
	pid    int
}

func (r *runtimeState) newID() string {
	r.nextID++
	return "worker-" + strconv.FormatUint(r.nextID, 10)
}

func (r *runtimeState) writeMessage(m *Message) error {
	data, err := Encode(m)
	if err != nil {
		return err
	}
	return r.writer.WriteFrame(data)
}

func (r *runtimeState) writeError(replyTo string, perr *proto.Error) error {
	m, err := newErrorMessage(r.newID(), replyTo, perr)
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
		maxFrame = DefaultMaxFrameBytes
	}
	reader := NewFrameReader(in, maxFrame)
	writer := NewFrameWriter(out, maxFrame)
	pid := os.Getpid()
	state := &runtimeState{writer: writer, pid: pid}

	ready, err := NewNotification(state.newID(), TypeReady, &Ready{PID: pid})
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
			if errors.Is(err, ErrFrameTooLarge) {
				if writeErr := state.writeError("", invalid("local IPC frame exceeds %d bytes", maxFrame)); writeErr != nil {
					return writeErr
				}
				continue
			}
			if errors.Is(err, ErrTruncatedFrame) {
				perr := invalid("truncated local IPC frame: %v", err)
				if writeErr := state.writeError("", perr); writeErr != nil {
					return writeErr
				}
				return err
			}
			return err
		}

		msg, err := Decode(frame)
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
		if msg.OK != nil || msg.Type == TypeError {
			perr := invalid("worker only accepts request messages")
			if writeErr := state.writeError(msg.ID, perr); writeErr != nil {
				return writeErr
			}
			continue
		}

		switch msg.Type {
		case TypePing:
			resp, err := NewSuccessResponse(msg, state.newID(), &PingResult{PID: state.pid})
			if err != nil {
				return err
			}
			if err := state.writeMessage(resp); err != nil {
				return err
			}
		case TypeShutdown:
			resp, err := NewSuccessResponse(msg, state.newID(), &ShutdownResult{State: ShutdownStateStopped})
			if err != nil {
				return err
			}
			if err := state.writeMessage(resp); err != nil {
				return err
			}
			return nil
		case TypeReady:
			perr := invalid("ready is a worker-originated event")
			if err := state.writeError(msg.ID, perr); err != nil {
				return err
			}
		default:
			perr := unsupportedMessage(msg.Type)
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

// RunCLI parses worker flags and runs the worker on the given standard streams,
// returning the process exit code.
func RunCLI(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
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
	if err := Run(cfg, stdin, stdout, Options{}); err != nil {
		fmt.Fprintf(stderr, "plugwith-net-worker: %v\n", err)
		return 1
	}
	return 0
}
