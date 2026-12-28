package pluginhost

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/proto"
)

const (
	// DefaultStartTimeout is the default time to wait for the pluginHost ready
	// notification.
	DefaultStartTimeout = 5 * time.Second

	// DefaultRequestTimeout is the default timeout for a local IPC request when
	// the caller context has no deadline.
	DefaultRequestTimeout = 5 * time.Second

	// DefaultShutdownTimeout is the default time to wait for pluginHost exit.
	DefaultShutdownTimeout = 5 * time.Second

	// DefaultStderrCaptureBytes is the default maximum number of trailing
	// stderr bytes kept for error messages.
	DefaultStderrCaptureBytes = 64 << 10

	// DefaultRequestIDPrefix is the default prefix for supervisor request IDs.
	DefaultRequestIDPrefix = "req-"

	// DefaultEventBuffer is the default queue size for asynchronous local IPC
	// events delivered to Process.Events or ProcessOptions.EventHandler.
	DefaultEventBuffer = 64
)

var (
	// ErrInvalidOptions reports invalid pluginHost process options.
	ErrInvalidOptions = errors.New("pluginhost: invalid process options")

	// ErrProcessExited reports that the pluginHost process exited unexpectedly.
	ErrProcessExited = errors.New("pluginhost: process exited")

	// ErrProtocol reports a local IPC protocol violation by the pluginhost.
	ErrProtocol = errors.New("pluginhost: protocol error")

	// ErrTimeout reports that a local IPC operation exceeded its deadline.
	ErrTimeout = errors.New("pluginhost: timeout")
)

// ProcessOptions configures StartProcess.
type ProcessOptions struct {
	// Executable is the pluginHost executable path or name (required).
	Executable string
	// Config is passed to the pluginHost via the standard pluginHost CLI flags.
	Config config.PluginHostConfig
	// Stderr receives pluginHost stderr when non-nil. It is always captured for
	// error messages as well.
	Stderr io.Writer
	// StderrCaptureBytes bounds the trailing stderr kept for error messages.
	// Zero uses DefaultStderrCaptureBytes.
	StderrCaptureBytes int
	// MaxFrameBytes bounds one local IPC frame. Zero uses
	// DefaultMaxFrameBytes or Config.MaxFrameBytes when that is set.
	MaxFrameBytes int
	// StartTimeout bounds waiting for the ready notification. Zero uses
	// DefaultStartTimeout.
	StartTimeout time.Duration
	// RequestTimeout bounds requests without a caller deadline. Zero uses
	// DefaultRequestTimeout.
	RequestTimeout time.Duration
	// ShutdownTimeout bounds graceful shutdown, stdin-close cleanup and
	// cleanup after a failed start. Zero uses DefaultShutdownTimeout.
	ShutdownTimeout time.Duration
	// AbortTimeout bounds cleanup after a failed start. Zero uses
	// ShutdownTimeout.
	AbortTimeout time.Duration
	// RequestIDPrefix is prepended to generated supervisor request IDs. Empty
	// uses DefaultRequestIDPrefix.
	RequestIDPrefix string
	// EventHandler receives pluginHost-originated events asynchronously. It is
	// never called on the IPC read loop. Nil leaves events for Events().
	EventHandler func(*EventParamChanged)
	// StreamEventHandler receives pluginHost-originated stream state events
	// asynchronously. Nil leaves them for StreamEvents().
	StreamEventHandler func(*EventStreamState)
	// EventBuffer bounds the queued events. Zero uses DefaultEventBuffer. When
	// full, new events are dropped without blocking requests.
	EventBuffer int
}

type readyResult struct {
	ready *Ready
	err   error
}

type callResult struct {
	msg *Message
	err error
}

type pendingCall struct {
	typ MessageType
	ch  chan callResult
}

// Process is a running pluginHost subprocess managed through its stdio local IPC.
type Process struct {
	opts     ProcessOptions
	cmd      *exec.Cmd
	stdin    *os.File
	stdout   *os.File
	writer   *FrameWriter
	reader   *FrameReader
	stderr   *syncBuffer
	maxFrame int

	nextID atomic.Uint64

	mu            sync.Mutex
	pending       map[string]pendingCall
	pendingClosed bool
	ready         *Ready
	readySignaled bool
	expectedExit  bool
	protocolErr   error
	asyncErr      *proto.Error
	waitErr       error
	readErr       error
	terminalErr   error

	readyCh  chan readyResult
	waitDone chan struct{}
	readDone chan struct{}
	done     chan struct{}

	closeStdinOnce sync.Once

	eventCh            chan *EventParamChanged
	eventHandler       func(*EventParamChanged)
	streamEventCh      chan *EventStreamState
	streamEventHandler func(*EventStreamState)
	droppedEvent       atomic.Uint64
	droppedStreamEvent atomic.Uint64
}

// StartProcess starts a pluginHost process with the configured pluginHost CLI flags,
// waits for its ready notification, and returns the running Process.
func StartProcess(ctx context.Context, opts ProcessOptions) (*Process, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := opts.Config.Validate(); err != nil {
		return nil, fmt.Errorf("pluginhost: invalid pluginHost config: %w", err)
	}
	if strings.TrimSpace(opts.Executable) == "" {
		return nil, fmt.Errorf("%w: executable is required", ErrInvalidOptions)
	}
	if opts.MaxFrameBytes <= 0 {
		if opts.Config.MaxFrameBytes > 0 {
			opts.MaxFrameBytes = opts.Config.MaxFrameBytes
		} else {
			opts.MaxFrameBytes = DefaultMaxFrameBytes
		}
	}
	// Pass the resolved limit to the pluginHost so both sides enforce the same
	// frame size, including when only ProcessOptions.MaxFrameBytes is set.
	opts.Config.MaxFrameBytes = opts.MaxFrameBytes
	if opts.StderrCaptureBytes <= 0 {
		opts.StderrCaptureBytes = DefaultStderrCaptureBytes
	}
	if opts.StartTimeout <= 0 {
		opts.StartTimeout = DefaultStartTimeout
	}
	if opts.RequestTimeout <= 0 {
		opts.RequestTimeout = DefaultRequestTimeout
	}
	if opts.ShutdownTimeout <= 0 {
		opts.ShutdownTimeout = DefaultShutdownTimeout
	}
	if opts.AbortTimeout <= 0 {
		opts.AbortTimeout = opts.ShutdownTimeout
	}
	if opts.RequestIDPrefix == "" {
		opts.RequestIDPrefix = DefaultRequestIDPrefix
	}
	if opts.EventBuffer <= 0 {
		opts.EventBuffer = DefaultEventBuffer
	}

	stdinChild, stdinParent, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("pluginhost: create stdin pipe: %w", err)
	}
	stdoutParent, stdoutChild, err := os.Pipe()
	if err != nil {
		_ = stdinChild.Close()
		_ = stdinParent.Close()
		return nil, fmt.Errorf("pluginhost: create stdout pipe: %w", err)
	}

	cmd := exec.Command(opts.Executable, pluginHostArgs(opts.Config)...)
	cmd.Stdin = stdinChild
	cmd.Stdout = stdoutChild
	capture := newSyncBuffer(opts.StderrCaptureBytes)
	if opts.Stderr != nil {
		cmd.Stderr = io.MultiWriter(opts.Stderr, capture)
	} else {
		cmd.Stderr = capture
	}

	p := &Process{
		opts:               opts,
		cmd:                cmd,
		stdin:              stdinParent,
		stdout:             stdoutParent,
		writer:             NewFrameWriter(stdinParent, opts.MaxFrameBytes),
		reader:             NewFrameReader(stdoutParent, opts.MaxFrameBytes),
		stderr:             capture,
		maxFrame:           opts.MaxFrameBytes,
		pending:            make(map[string]pendingCall),
		readyCh:            make(chan readyResult, 1),
		waitDone:           make(chan struct{}),
		readDone:           make(chan struct{}),
		done:               make(chan struct{}),
		eventCh:            make(chan *EventParamChanged, opts.EventBuffer),
		eventHandler:       opts.EventHandler,
		streamEventCh:      make(chan *EventStreamState, opts.EventBuffer),
		streamEventHandler: opts.StreamEventHandler,
	}

	if err := cmd.Start(); err != nil {
		_ = stdinChild.Close()
		_ = stdinParent.Close()
		_ = stdoutChild.Close()
		_ = stdoutParent.Close()
		return nil, fmt.Errorf("pluginhost: start %s: %w", opts.Executable, err)
	}
	_ = stdinChild.Close()
	_ = stdoutChild.Close()

	go p.readLoop()
	if p.eventHandler != nil {
		go p.dispatchEvents()
	}
	if p.streamEventHandler != nil {
		go p.dispatchStreamEvents()
	}
	go func() {
		err := cmd.Wait()
		p.mu.Lock()
		p.waitErr = err
		p.mu.Unlock()
		close(p.waitDone)
	}()
	go p.finish()

	if err := p.waitReady(ctx); err != nil {
		p.abortStart()
		return nil, err
	}
	return p, nil
}

func pluginHostArgs(cfg config.PluginHostConfig) []string {
	args := []string{
		"-plugin", cfg.PluginPath,
		"-udp-host", cfg.UDP.BindHost,
		"-udp-port-min", strconv.FormatUint(uint64(cfg.UDP.PortMin), 10),
		"-udp-port-max", strconv.FormatUint(uint64(cfg.UDP.PortMax), 10),
		"-sample-rate", strconv.FormatUint(uint64(cfg.Audio.SampleRate), 10),
		"-channels", strconv.FormatUint(uint64(cfg.Audio.Channels), 10),
		"-frames-per-packet", strconv.FormatUint(uint64(cfg.Audio.FramesPerPacket), 10),
	}
	if cfg.PluginFormat != "" {
		args = append(args, "-plugin-format", cfg.PluginFormat)
	}
	if cfg.PluginID != "" {
		args = append(args, "-plugin-id", cfg.PluginID)
	}
	if cfg.MaxFrameBytes > 0 {
		args = append(args, "-max-frame-bytes", strconv.FormatUint(uint64(cfg.MaxFrameBytes), 10))
	}
	if cfg.Audio.MaxPacketSize > 0 {
		args = append(args, "-max-packet-size", strconv.FormatUint(uint64(cfg.Audio.MaxPacketSize), 10))
	}
	if cfg.Audio.Version != 0 {
		args = append(args, "-packet-version", strconv.FormatUint(uint64(cfg.Audio.Version), 10))
	}
	if cfg.Audio.Magic != "" {
		args = append(args, "-magic", cfg.Audio.Magic)
	}
	return args
}

func (p *Process) waitReady(ctx context.Context) error {
	ctx, cancel := withDefaultTimeout(ctx, p.opts.StartTimeout)
	defer cancel()
	for {
		if done, err := p.takeReady(); done {
			return err
		}
		select {
		case rr := <-p.readyCh:
			return rr.err
		case <-p.done:
			if done, err := p.takeReady(); done {
				return err
			}
			if err := p.Err(); err != nil {
				return err
			}
			return fmt.Errorf("%w: exited before ready", ErrProcessExited)
		case <-ctx.Done():
			return contextOperationError("pluginHost start", ctx.Err())
		}
	}
}

func (p *Process) takeReady() (bool, error) {
	select {
	case rr := <-p.readyCh:
		return true, rr.err
	default:
		return false, nil
	}
}

func (p *Process) abortStart() {
	_ = p.Kill()
	_ = p.stdin.Close()
	timeout := p.opts.AbortTimeout
	if timeout <= 0 {
		timeout = p.opts.ShutdownTimeout
	}
	if timeout <= 0 {
		timeout = DefaultShutdownTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	select {
	case <-p.done:
	case <-ctx.Done():
	}
}

func (p *Process) readLoop() {
	defer close(p.readDone)
	defer func() { _ = p.stdout.Close() }()
	for {
		frame, err := p.reader.ReadFrame()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return
			}
			if errors.Is(err, ErrFrameTooLarge) {
				p.recordProtocolError(err)
				continue
			}
			p.mu.Lock()
			if p.readErr == nil {
				p.readErr = err
			}
			p.mu.Unlock()
			return
		}
		msg, err := Decode(frame)
		if err != nil {
			p.recordProtocolError(err)
			continue
		}
		p.handleMessage(msg)
	}
}

func (p *Process) handleMessage(msg *Message) {
	if msg.OK != nil {
		if msg.ReplyTo != "" {
			p.resolvePending(msg.ReplyTo, msg)
			return
		}
		if msg.Error != nil {
			p.mu.Lock()
			if p.asyncErr == nil {
				copied := *msg.Error
				p.asyncErr = &copied
			}
			p.mu.Unlock()
			p.signalReady(msg.Error)
			return
		}
		p.recordProtocolError(errors.New("response is missing replyTo"))
		return
	}
	if msg.Type == TypeReady {
		payload, ok := msg.Payload.(*Ready)
		if !ok || payload == nil {
			p.recordProtocolError(errors.New("ready event has invalid payload"))
			return
		}
		p.deliverReady(payload)
		return
	}
	if msg.Type == TypeEventParamChanged {
		payload, ok := msg.Payload.(*EventParamChanged)
		if !ok || payload == nil {
			p.recordProtocolError(errors.New("event.param_changed has invalid payload"))
			return
		}
		copied := *payload
		if payload.Index != nil {
			index := *payload.Index
			copied.Index = &index
		}
		p.deliverEvent(&copied)
		return
	}
	if msg.Type == TypeEventStreamState {
		payload, ok := msg.Payload.(*EventStreamState)
		if !ok || payload == nil {
			p.recordProtocolError(errors.New("event.stream_state has invalid payload"))
			return
		}
		copied := *payload
		if payload.Error != nil {
			errCopy := *payload.Error
			copied.Error = &errCopy
		}
		p.deliverStreamEvent(&copied)
		return
	}
	p.recordProtocolError(fmt.Errorf("unexpected pluginHost event type %s", msg.Type))
}

func cloneUDPEndpoint(e *UDPEndpoint) *UDPEndpoint {
	if e == nil {
		return nil
	}
	copied := *e
	return &copied
}

func (p *Process) deliverReady(r *Ready) {
	p.mu.Lock()
	if p.ready != nil {
		p.mu.Unlock()
		p.recordProtocolError(errors.New("duplicate ready event"))
		return
	}
	copied := *r
	copied.UDPEndpoint = cloneUDPEndpoint(r.UDPEndpoint)
	p.ready = &copied
	p.mu.Unlock()
	p.signalReady(nil)
}

func (p *Process) signalReady(err error) {
	p.mu.Lock()
	if p.readySignaled {
		p.mu.Unlock()
		return
	}
	p.readySignaled = true
	p.mu.Unlock()
	p.readyCh <- readyResult{err: err}
}

func (p *Process) recordProtocolError(err error) {
	if err == nil {
		return
	}
	p.mu.Lock()
	if p.protocolErr == nil {
		p.protocolErr = err
	}
	p.mu.Unlock()
	p.signalReady(fmt.Errorf("%w: %v", ErrProtocol, err))
}

func (p *Process) resolvePending(replyTo string, msg *Message) {
	p.mu.Lock()
	call, ok := p.pending[replyTo]
	if ok {
		delete(p.pending, replyTo)
	}
	p.mu.Unlock()
	if !ok {
		return
	}
	if msg.Type != TypeError && msg.Type != call.typ {
		call.ch <- callResult{err: fmt.Errorf("%w: got response type %s for request %s", ErrProtocol, msg.Type, call.typ)}
		return
	}
	call.ch <- callResult{msg: msg}
}

func (p *Process) finish() {
	<-p.waitDone
	<-p.readDone

	if p.eventCh != nil {
		close(p.eventCh)
	}
	if p.streamEventCh != nil {
		close(p.streamEventCh)
	}

	p.mu.Lock()
	waitErr := p.waitErr
	readErr := p.readErr
	expected := p.expectedExit
	p.pendingClosed = true
	pending := p.pending
	p.pending = nil

	var terminal error
	switch {
	case waitErr != nil:
		terminal = p.exitErrorLocked(waitErr)
	case readErr != nil:
		terminal = fmt.Errorf("%w: %w", ErrProtocol, readErr)
	case !expected:
		terminal = fmt.Errorf("%w: exited with status 0", ErrProcessExited)
	default:
		terminal = nil
	}
	p.terminalErr = terminal
	p.mu.Unlock()

	for _, call := range pending {
		err := terminal
		if err == nil {
			err = fmt.Errorf("%w: process exited", ErrProcessExited)
		}
		call.ch <- callResult{err: err}
	}
	close(p.done)
}

func (p *Process) exitErrorLocked(waitErr error) error {
	message := strings.TrimSpace(p.stderr.String())
	if message == "" {
		return fmt.Errorf("%w: %v", ErrProcessExited, waitErr)
	}
	return fmt.Errorf("%w: %v: %s", ErrProcessExited, waitErr, message)
}

func (p *Process) deliverEvent(event *EventParamChanged) {
	if p.eventCh == nil {
		p.droppedEvent.Add(1)
		return
	}
	select {
	case p.eventCh <- event:
	default:
		p.droppedEvent.Add(1)
	}
}

func (p *Process) dispatchEvents() {
	for event := range p.eventCh {
		p.eventHandler(event)
	}
}

func (p *Process) deliverStreamEvent(event *EventStreamState) {
	if p.streamEventCh == nil {
		p.droppedStreamEvent.Add(1)
		return
	}
	select {
	case p.streamEventCh <- event:
	default:
		p.droppedStreamEvent.Add(1)
	}
}

func (p *Process) dispatchStreamEvents() {
	for event := range p.streamEventCh {
		p.streamEventHandler(event)
	}
}

// Events returns the channel carrying pluginHost-originated events. Events are
// dropped instead of blocking requests when the channel is full. When an
// EventHandler is configured, this channel is consumed by the internal
// dispatcher and should not be read directly.
func (p *Process) Events() <-chan *EventParamChanged {
	if p == nil {
		return nil
	}
	return p.eventCh
}

// StreamEvents returns the channel carrying pluginHost-originated stream
// state events. Like Events, events are dropped instead of blocking requests
// when the channel is full. When StreamEventHandler is configured, this
// channel is consumed by the internal dispatcher and should not be read
// directly.
func (p *Process) StreamEvents() <-chan *EventStreamState {
	if p == nil {
		return nil
	}
	return p.streamEventCh
}

// DroppedStreamEvents reports how many stream state events were dropped
// because the event queue was full or unavailable.
func (p *Process) DroppedStreamEvents() uint64 {
	if p == nil {
		return 0
	}
	return p.droppedStreamEvent.Load()
}

// DroppedEvents reports how many asynchronous events were dropped because the
// event queue was full or unavailable.
func (p *Process) DroppedEvents() uint64 {
	if p == nil {
		return 0
	}
	return p.droppedEvent.Load()
}

// Done is closed after the pluginHost process has exited and its output drained.
func (p *Process) Done() <-chan struct{} {
	return p.done
}

// PID returns the pluginHost process ID, or 0 before start.
func (p *Process) PID() int {
	if p == nil || p.cmd == nil || p.cmd.Process == nil {
		return 0
	}
	return p.cmd.Process.Pid
}

// Ready returns a copy of the ready notification payload received at startup.
func (p *Process) Ready() *Ready {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ready == nil {
		return nil
	}
	copied := *p.ready
	copied.UDPEndpoint = cloneUDPEndpoint(p.ready.UDPEndpoint)
	return &copied
}

// UDPEndpoint returns a copy of the pluginHost UDP endpoint reported in ready,
// or nil before ready or when no endpoint is available.
func (p *Process) UDPEndpoint() *UDPEndpoint {
	ready := p.Ready()
	if ready == nil {
		return nil
	}
	return ready.UDPEndpoint
}

// AsyncError returns the first unsolicited error notification received from
// the pluginHost, if any.
func (p *Process) AsyncError() *proto.Error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.asyncErr == nil {
		return nil
	}
	copied := *p.asyncErr
	return &copied
}

// Err returns the terminal process error after Done is closed. A clean,
// expected exit returns nil.
func (p *Process) Err() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.terminalErr
}

// Wait waits until the pluginHost process exits or ctx is done.
func (p *Process) Wait(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-p.done:
		return p.Err()
	case <-ctx.Done():
		return contextOperationError("pluginHost wait", ctx.Err())
	}
}

// Request sends one local IPC request and waits for its matching response.
func (p *Process) Request(ctx context.Context, typ MessageType, payload any) (*Message, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := withDefaultTimeout(ctx, p.opts.RequestTimeout)
	defer cancel()

	id := p.opts.RequestIDPrefix + strconv.FormatUint(p.nextID.Add(1), 10)
	req, err := NewRequest(id, typ, payload)
	if err != nil {
		return nil, err
	}
	frame, err := Encode(req)
	if err != nil {
		return nil, err
	}

	call := pendingCall{typ: typ, ch: make(chan callResult, 1)}
	p.mu.Lock()
	if p.pendingClosed {
		err := p.terminalErr
		if err == nil {
			err = fmt.Errorf("%w: process not running", ErrProcessExited)
		}
		p.mu.Unlock()
		return nil, err
	}
	p.pending[id] = call
	p.mu.Unlock()

	if err := p.writer.WriteFrame(frame); err != nil {
		p.removePending(id)
		return nil, fmt.Errorf("pluginhost: write request %s: %w", typ, err)
	}
	defer p.removePending(id)

	select {
	case res := <-call.ch:
		if res.err != nil {
			return nil, res.err
		}
		if res.msg == nil {
			return nil, fmt.Errorf("%w: empty response", ErrProtocol)
		}
		if res.msg.Error != nil {
			return nil, res.msg.Error
		}
		if res.msg.OK == nil || !*res.msg.OK {
			return nil, fmt.Errorf("%w: malformed response", ErrProtocol)
		}
		return res.msg, nil
	case <-ctx.Done():
		return nil, contextOperationError("pluginHost request "+string(typ), ctx.Err())
	}
}

func (p *Process) removePending(id string) {
	p.mu.Lock()
	delete(p.pending, id)
	p.mu.Unlock()
}

// Ping checks that the pluginHost control loop is responsive and returns its PID.
func (p *Process) Ping(ctx context.Context) (*PingResult, error) {
	msg, err := p.Request(ctx, TypePing, &Ping{})
	if err != nil {
		return nil, err
	}
	result, ok := msg.Result.(*PingResult)
	if !ok || result == nil {
		return nil, fmt.Errorf("%w: unexpected ping result %T", ErrProtocol, msg.Result)
	}
	return result, nil
}

// CreateInstance asks the pluginHost to load a plugin and returns the created
// instance information. With no payload it falls back to the pluginHost startup
// configuration. Initial plugin loading can exceed the default RequestTimeout,
// so callers with slow plugins may pass a longer context deadline.
func (p *Process) CreateInstance(ctx context.Context, payloads ...*InstanceCreate) (*InstanceInfo, error) {
	if len(payloads) > 1 {
		return nil, fmt.Errorf("%w: instance.create accepts at most one payload", ErrInvalidOptions)
	}
	payload := &InstanceCreate{}
	if len(payloads) == 1 && payloads[0] != nil {
		payload = payloads[0]
	}
	msg, err := p.Request(ctx, TypeInstanceCreate, payload)
	if err != nil {
		return nil, err
	}
	result, ok := msg.Result.(*InstanceInfo)
	if !ok || result == nil {
		return nil, fmt.Errorf("%w: unexpected instance.create result %T", ErrProtocol, msg.Result)
	}
	return result, nil
}

// DestroyInstance asks the pluginHost to close its active plugin instance.
func (p *Process) DestroyInstance(ctx context.Context) (*InstanceDestroyed, error) {
	msg, err := p.Request(ctx, TypeInstanceDestroy, &InstanceDestroy{})
	if err != nil {
		return nil, err
	}
	result, ok := msg.Result.(*InstanceDestroyed)
	if !ok || result == nil {
		return nil, fmt.Errorf("%w: unexpected instance.destroy result %T", ErrProtocol, msg.Result)
	}
	return result, nil
}

// StreamOpen asks the pluginHost to prepare its UDP stream receive buffers and
// returns the pluginHost's current UDP endpoint.
func (p *Process) StreamOpen(ctx context.Context, payload *StreamOpen) (*StreamOpenResult, error) {
	if payload == nil {
		payload = &StreamOpen{}
	}
	msg, err := p.Request(ctx, TypeStreamOpen, payload)
	if err != nil {
		return nil, err
	}
	result, ok := msg.Result.(*StreamOpenResult)
	if !ok || result == nil {
		return nil, fmt.Errorf("%w: unexpected stream.open result %T", ErrProtocol, msg.Result)
	}
	return result, nil
}

// StreamStart asks the pluginHost to start processing its opened UDP stream.
func (p *Process) StreamStart(ctx context.Context, streamID uint64) (*StreamStartResult, error) {
	msg, err := p.Request(ctx, TypeStreamStart, &StreamStart{StreamID: streamID})
	if err != nil {
		return nil, err
	}
	result, ok := msg.Result.(*StreamStartResult)
	if !ok || result == nil {
		return nil, fmt.Errorf("%w: unexpected stream.start result %T", ErrProtocol, msg.Result)
	}
	return result, nil
}

// StreamClose asks the pluginHost to stop its opened UDP stream and release its
// socket and receive buffers.
func (p *Process) StreamClose(ctx context.Context, streamID uint64) (*StreamCloseResult, error) {
	msg, err := p.Request(ctx, TypeStreamClose, &StreamClose{StreamID: streamID})
	if err != nil {
		return nil, err
	}
	result, ok := msg.Result.(*StreamCloseResult)
	if !ok || result == nil {
		return nil, fmt.Errorf("%w: unexpected stream.close result %T", ErrProtocol, msg.Result)
	}
	return result, nil
}

// ListParams asks the pluginHost for its active instance parameters.
func (p *Process) ListParams(ctx context.Context) (*ParamListResult, error) {
	msg, err := p.Request(ctx, TypeParamList, &ParamList{})
	if err != nil {
		return nil, err
	}
	result, ok := msg.Result.(*ParamListResult)
	if !ok || result == nil {
		return nil, fmt.Errorf("%w: unexpected param.list result %T", ErrProtocol, msg.Result)
	}
	return result, nil
}

// GetParam asks the pluginHost for one active instance parameter.
func (p *Process) GetParam(ctx context.Context, payload *ParamGet) (*ParamValue, error) {
	if payload == nil {
		payload = &ParamGet{}
	}
	msg, err := p.Request(ctx, TypeParamGet, payload)
	if err != nil {
		return nil, err
	}
	result, ok := msg.Result.(*ParamValue)
	if !ok || result == nil {
		return nil, fmt.Errorf("%w: unexpected param.get result %T", ErrProtocol, msg.Result)
	}
	return result, nil
}

// SetParam asks the pluginHost to set one active instance parameter.
func (p *Process) SetParam(ctx context.Context, payload *ParamSet) (*ParamValue, error) {
	if payload == nil {
		payload = &ParamSet{}
	}
	msg, err := p.Request(ctx, TypeParamSet, payload)
	if err != nil {
		return nil, err
	}
	result, ok := msg.Result.(*ParamValue)
	if !ok || result == nil {
		return nil, fmt.Errorf("%w: unexpected param.set result %T", ErrProtocol, msg.Result)
	}
	return result, nil
}

// Shutdown requests a clean pluginHost shutdown and waits for the process to exit.
func (p *Process) Shutdown(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := withDefaultTimeout(ctx, p.opts.ShutdownTimeout)
	defer cancel()

	p.markExpectedExit()
	msg, err := p.Request(ctx, TypeShutdown, &Shutdown{})
	if err != nil {
		_ = p.Close()
		return err
	}
	if result, ok := msg.Result.(*ShutdownResult); !ok || result == nil {
		_ = p.Close()
		return fmt.Errorf("%w: unexpected shutdown result %T", ErrProtocol, msg.Result)
	}
	if err := p.Wait(ctx); err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			_ = p.Kill()
			cleanupCtx, cleanupCancel := withDefaultTimeout(context.Background(), p.opts.ShutdownTimeout)
			_ = p.Wait(cleanupCtx)
			cleanupCancel()
		}
		return err
	}
	return p.Err()
}

func (p *Process) markExpectedExit() {
	p.mu.Lock()
	p.expectedExit = true
	p.mu.Unlock()
}

// Kill forcefully signals the pluginHost process. It does not wait for exit.
func (p *Process) Kill() error {
	if p == nil || p.cmd == nil || p.cmd.Process == nil {
		return nil
	}
	err := p.cmd.Process.Kill()
	if err != nil && !errors.Is(err, os.ErrProcessDone) {
		return fmt.Errorf("pluginhost: kill process: %w", err)
	}
	return nil
}

// Close closes the pluginHost stdin to request an EOF-triggered clean exit, waits
// for the process, and kills it if it does not exit within ShutdownTimeout.
// Close is idempotent.
func (p *Process) Close() error {
	if p == nil {
		return nil
	}
	p.markExpectedExit()
	var closeErr error
	p.closeStdinOnce.Do(func() {
		if p.stdin != nil {
			closeErr = p.stdin.Close()
		}
	})
	timeout := p.opts.ShutdownTimeout
	if timeout <= 0 {
		timeout = DefaultShutdownTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	select {
	case <-p.done:
		if err := p.Err(); err != nil {
			return err
		}
		return closeErr
	case <-ctx.Done():
		_ = p.Kill()
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), timeout)
		defer cleanupCancel()
		select {
		case <-p.done:
			return fmt.Errorf("%w: pluginHost did not exit after stdin close", ErrTimeout)
		case <-cleanupCtx.Done():
			return fmt.Errorf("%w: pluginHost did not exit after kill", ErrTimeout)
		}
	}
}

func withDefaultTimeout(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	if timeout <= 0 {
		timeout = DefaultRequestTimeout
	}
	if _, ok := ctx.Deadline(); ok {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, timeout)
}

func contextOperationError(prefix string, err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w: %s: %w", ErrTimeout, prefix, err)
	}
	return fmt.Errorf("%s: %w", prefix, err)
}

type syncBuffer struct {
	mu  sync.Mutex
	buf []byte
	max int
}

func newSyncBuffer(max int) *syncBuffer {
	return &syncBuffer{max: max}
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.max <= 0 {
		return len(p), nil
	}
	if len(p) >= b.max {
		b.buf = append(b.buf[:0], p[len(p)-b.max:]...)
		return len(p), nil
	}
	if len(b.buf)+len(p) > b.max {
		drop := len(b.buf) + len(p) - b.max
		if drop >= len(b.buf) {
			b.buf = b.buf[:0]
		} else {
			copy(b.buf, b.buf[drop:])
			b.buf = b.buf[:len(b.buf)-drop]
		}
	}
	b.buf = append(b.buf, p...)
	return len(p), nil
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}
