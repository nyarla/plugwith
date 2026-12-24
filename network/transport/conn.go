package transport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/nyarla/plugwith/network/proto"
)

const (
	// DefaultPath is the control-plane WebSocket endpoint path.
	DefaultPath = "/v1/control"

	// DefaultIDPrefix is the default prefix for generated message IDs.
	DefaultIDPrefix = "msg-"

	// DefaultMaxMessageBytes is the default maximum size of one control
	// message frame.
	DefaultMaxMessageBytes int64 = 8 << 20

	// DefaultEventBuffer is the default buffer size of Conn.Events.
	DefaultEventBuffer = 64

	// DefaultWriteTimeout bounds writes performed by the transport. A write
	// that exceeds it closes the connection because a partial frame may have
	// been sent.
	DefaultWriteTimeout = 10 * time.Second
)

// RequestHandler handles a request received from the peer. It returns either
// a typed result matching req.Type or a structured protocol error.
type RequestHandler func(ctx context.Context, req *proto.Message) (any, *proto.Error)

// ConnRequestHandler handles a request received from the peer with access to
// the connection on which the request arrived. When both ConnHandler and
// Handler are configured, ConnHandler takes precedence.
type ConnRequestHandler func(ctx context.Context, conn *Conn, req *proto.Message) (any, *proto.Error)

type connConfig struct {
	handler         RequestHandler
	connHandler     ConnRequestHandler
	eventBuffer     int
	maxMessageBytes int64
	writeTimeout    time.Duration
	idPrefix        string
	onClose         func()
}

type callResult struct {
	msg *proto.Message
	err error
}

// Conn is a WebSocket control connection with request/response correlation,
// timeout handling, and ordered event delivery.
type Conn struct {
	ws              *websocket.Conn
	handler         RequestHandler
	connHandler     ConnRequestHandler
	maxMessageBytes int64
	writeTimeout    time.Duration
	idPrefix        string

	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}

	readDone chan struct{}

	nextID atomic.Uint64

	writeMu sync.Mutex

	mu          sync.Mutex
	pending     map[string]chan callResult
	terminalErr error
	closed      bool
	onClose     func()

	events chan *proto.Message
}

func newConn(ws *websocket.Conn, cfg connConfig) *Conn {
	if cfg.eventBuffer <= 0 {
		cfg.eventBuffer = DefaultEventBuffer
	}
	if cfg.maxMessageBytes <= 0 {
		cfg.maxMessageBytes = DefaultMaxMessageBytes
	}
	if cfg.writeTimeout <= 0 {
		cfg.writeTimeout = DefaultWriteTimeout
	}
	if cfg.idPrefix == "" {
		cfg.idPrefix = DefaultIDPrefix
	}
	ws.SetReadLimit(cfg.maxMessageBytes)

	ctx, cancel := context.WithCancel(context.Background())
	return &Conn{
		ws:              ws,
		handler:         cfg.handler,
		connHandler:     cfg.connHandler,
		maxMessageBytes: cfg.maxMessageBytes,
		writeTimeout:    cfg.writeTimeout,
		idPrefix:        cfg.idPrefix,
		ctx:             ctx,
		cancel:          cancel,
		done:            make(chan struct{}),
		readDone:        make(chan struct{}),
		pending:         make(map[string]chan callResult),
		onClose:         cfg.onClose,
		events:          make(chan *proto.Message, cfg.eventBuffer),
	}
}

func (c *Conn) start() {
	go c.readLoop()
}

// Events returns the ordered channel of events received from the peer. The
// channel is closed when the connection terminates.
func (c *Conn) Events() <-chan *proto.Message {
	return c.events
}

// Done is closed when the connection terminates.
func (c *Conn) Done() <-chan struct{} {
	return c.done
}

// Err returns the terminal transport error after Done is closed. It returns
// nil while the connection is active.
func (c *Conn) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.terminalErr
}

func (c *Conn) newID() string {
	return c.idPrefix + strconv.FormatUint(c.nextID.Add(1), 10)
}

func (c *Conn) isClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

func (c *Conn) terminalError() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return c.terminalErr
	}
	return nil
}

func (c *Conn) terminate(err error) {
	if err == nil {
		err = ErrDisconnected
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	c.terminalErr = err
	pending := c.pending
	c.pending = nil
	c.mu.Unlock()

	c.cancel()
	for _, ch := range pending {
		ch <- callResult{err: err}
	}
	close(c.done)
	if c.onClose != nil {
		c.onClose()
	}
}

func (c *Conn) readLoop() {
	defer close(c.readDone)
	defer close(c.events)
	for {
		// The read context is deliberately not cancelled on Close: coder/websocket
		// closes the underlying socket when a read context is cancelled, which
		// prevents Close from performing the WebSocket close handshake.
		typ, data, err := c.ws.Read(context.Background())
		if err != nil {
			if c.isClosed() {
				return
			}
			if errors.Is(err, websocket.ErrMessageTooBig) {
				c.protocolError("message exceeds size limit")
				return
			}
			c.terminate(fmt.Errorf("%w: %v", ErrDisconnected, err))
			return
		}
		if typ != websocket.MessageText {
			c.protocolError("received non-text frame")
			return
		}
		msg, err := proto.Decode(data)
		if err != nil {
			c.protocolError(fmt.Sprintf("invalid control message: %v", err))
			return
		}
		if !c.dispatch(msg) {
			return
		}
	}
}

func (c *Conn) protocolError(reason string) {
	c.terminate(fmt.Errorf("%w: %s", ErrInvalidMessage, reason))
	_ = c.ws.Close(websocket.StatusPolicyViolation, "invalid control message")
}

func (c *Conn) dispatch(msg *proto.Message) bool {
	if msg.OK != nil {
		c.deliverResponse(msg)
		return true
	}
	if msg.Type.IsEvent() {
		return c.deliverEvent(msg)
	}
	c.handleRequest(msg)
	return true
}

func (c *Conn) deliverEvent(msg *proto.Message) bool {
	select {
	case c.events <- msg:
		return true
	case <-c.done:
		return false
	}
}

func (c *Conn) deliverResponse(msg *proto.Message) {
	c.mu.Lock()
	ch := c.pending[msg.ReplyTo]
	if ch != nil {
		delete(c.pending, msg.ReplyTo)
	}
	c.mu.Unlock()
	if ch == nil {
		// A response can arrive after its request timed out; ignore it.
		return
	}
	if msg.OK != nil && *msg.OK {
		ch <- callResult{msg: msg}
		return
	}
	perr := msg.Error
	if perr == nil {
		perr = &proto.Error{
			Code:    proto.ErrorCodeInvalidMessage,
			Message: "error response is missing error",
		}
	}
	ch <- callResult{err: perr}
}

func (c *Conn) handleRequest(req *proto.Message) {
	go func() {
		var result any
		var perr *proto.Error
		switch {
		case c.connHandler != nil:
			result, perr = invokeConnHandler(c.ctx, c.connHandler, c, req)
		case c.handler != nil:
			result, perr = invokeHandler(c.ctx, c.handler, req)
		default:
			perr = &proto.Error{
				Code:    proto.ErrorCodeUnsupportedMessage,
				Message: fmt.Sprintf("no handler registered for %s", req.Type),
			}
		}
		c.sendResponse(req, result, perr)
	}()
}

func invokeHandler(ctx context.Context, handler RequestHandler, req *proto.Message) (result any, perr *proto.Error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			result = nil
			perr = &proto.Error{
				Code:    proto.ErrorCodeInvalidMessage,
				Message: fmt.Sprintf("request handler panic: %v", recovered),
			}
		}
	}()
	return handler(ctx, req)
}

func invokeConnHandler(ctx context.Context, handler ConnRequestHandler, conn *Conn, req *proto.Message) (result any, perr *proto.Error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			result = nil
			perr = &proto.Error{
				Code:    proto.ErrorCodeInvalidMessage,
				Message: fmt.Sprintf("request handler panic: %v", recovered),
			}
		}
	}()
	return handler(ctx, conn, req)
}

func (c *Conn) sendResponse(req *proto.Message, result any, perr *proto.Error) {
	id := c.newID()
	var (
		resp *proto.Message
		err  error
	)
	if perr == nil {
		resp, err = proto.NewSuccessResponse(req, id, result)
		if err != nil {
			if pe, ok := proto.AsError(err); ok {
				perr = pe
			} else {
				perr = &proto.Error{
					Code:    proto.ErrorCodeInvalidMessage,
					Message: err.Error(),
				}
			}
		}
	}
	if perr != nil {
		resp, err = proto.NewErrorResponse(req, id, perr)
		if err != nil {
			resp, _ = proto.NewErrorResponse(req, id, &proto.Error{
				Code:    proto.ErrorCodeInvalidMessage,
				Message: "invalid request handler result",
			})
		}
	}
	if resp == nil {
		return
	}
	_ = c.writeMessage(c.ctx, resp)
}

func contextError(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	err := ctx.Err()
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return timeoutError(err)
	}
	return err
}

func (c *Conn) writeMessage(ctx context.Context, msg *proto.Message) error {
	if err := contextError(ctx); err != nil {
		return err
	}
	if err := c.terminalError(); err != nil {
		return err
	}
	data, err := proto.Encode(msg)
	if err != nil {
		if _, ok := proto.AsError(err); ok {
			return err
		}
		return fmt.Errorf("%w: %v", ErrInvalidMessage, err)
	}

	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if err := contextError(ctx); err != nil {
		return err
	}
	if err := c.terminalError(); err != nil {
		return err
	}

	// Do not pass the caller context to coder/websocket: cancelling a write
	// context closes the underlying socket. Only the transport-owned write
	// timeout bounds the actual frame write.
	wctx, cancel := context.WithTimeout(context.Background(), c.writeTimeout)
	defer cancel()
	if err := c.ws.Write(wctx, websocket.MessageText, data); err != nil {
		if cerr := c.terminalError(); cerr != nil {
			return cerr
		}
		if errors.Is(wctx.Err(), context.DeadlineExceeded) {
			wrapped := fmt.Errorf("%w: write timeout exceeded", ErrDisconnected)
			c.terminate(wrapped)
			return timeoutError(wctx.Err())
		}
		wrapped := fmt.Errorf("%w: %v", ErrDisconnected, err)
		c.terminate(wrapped)
		return wrapped
	}
	return nil
}

// Request sends one request with an automatically assigned ID and waits for
// the correlated response. A failed protocol response is returned as
// *proto.Error. If ctx expires, Request returns an error wrapping ErrTimeout.
func (c *Conn) Request(ctx context.Context, typ proto.MessageType, sessionID string, payload any) (*proto.Message, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	req, err := proto.NewRequest(c.newID(), typ, sessionID, payload)
	if err != nil {
		return nil, err
	}
	return c.roundTrip(ctx, req)
}

// RequestWithTimeout is Request with a per-request timeout derived from ctx.
func (c *Conn) RequestWithTimeout(ctx context.Context, timeout time.Duration, typ proto.MessageType, sessionID string, payload any) (*proto.Message, error) {
	if timeout <= 0 {
		return nil, timeoutError(context.DeadlineExceeded)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return c.Request(rctx, typ, sessionID, payload)
}

func (c *Conn) roundTrip(ctx context.Context, req *proto.Message) (*proto.Message, error) {
	ch := make(chan callResult, 1)
	c.mu.Lock()
	if c.closed {
		err := c.terminalErr
		c.mu.Unlock()
		return nil, err
	}
	c.pending[req.ID] = ch
	c.mu.Unlock()

	err := c.writeMessage(ctx, req)
	if err != nil {
		c.mu.Lock()
		if c.pending[req.ID] == ch {
			delete(c.pending, req.ID)
		}
		c.mu.Unlock()
		return nil, err
	}

	select {
	case res := <-ch:
		return res.msg, res.err
	case <-ctx.Done():
		c.mu.Lock()
		if c.pending[req.ID] == ch {
			delete(c.pending, req.ID)
		}
		c.mu.Unlock()
		select {
		case res := <-ch:
			return res.msg, res.err
		default:
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, timeoutError(ctx.Err())
		}
		return nil, ctx.Err()
	case <-c.done:
		select {
		case res := <-ch:
			return res.msg, res.err
		default:
			if err := c.Err(); err != nil {
				return nil, err
			}
			return nil, ErrDisconnected
		}
	}
}

// SendEvent sends one event message. Events do not receive a response.
func (c *Conn) SendEvent(ctx context.Context, typ proto.MessageType, sessionID string, payload any) error {
	if ctx == nil {
		ctx = context.Background()
	}
	msg, err := proto.NewEvent(c.newID(), typ, sessionID, payload)
	if err != nil {
		return err
	}
	return c.writeMessage(ctx, msg)
}

// Close terminates the connection, unblocks pending requests with
// ErrDisconnected, and performs a WebSocket close handshake. Close is
// idempotent.
func (c *Conn) Close() error {
	alreadyClosed := c.isClosed()
	c.terminate(ErrDisconnected)

	err := c.ws.Close(websocket.StatusNormalClosure, "")
	if err != nil {
		_ = c.ws.CloseNow()
	}
	<-c.readDone
	if err != nil {
		if alreadyClosed || errors.Is(err, net.ErrClosed) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || websocket.CloseStatus(err) != -1 {
			return nil
		}
		return err
	}
	return nil
}

func timeoutError(cause error) error {
	if cause == nil {
		cause = context.DeadlineExceeded
	}
	return fmt.Errorf("%w: %w", ErrTimeout, cause)
}
