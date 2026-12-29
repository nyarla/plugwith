// Package ctl implements the network PoC control client-plane connection
// and the PoC control sequence lifecycle.
package ctl

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/nyarla/plugwith/network/audio"
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/proto"
	"github.com/nyarla/plugwith/network/transport"
)

const (
	// DefaultHeartbeatInterval is the default interval between heartbeats
	// sent to the daemon node.
	DefaultHeartbeatInterval = time.Second

	// DefaultHeartbeatTimeout is the default time to wait for one heartbeat
	// acknowledgement.
	DefaultHeartbeatTimeout = 3 * time.Second

	// DefaultRequestTimeout is the default timeout for control requests.
	DefaultRequestTimeout = 10 * time.Second

	// DefaultConnectTimeout is the default timeout for dialing the daemon
	// node and registering with hello.
	DefaultConnectTimeout = 5 * time.Second

	// DefaultCleanupTimeout is the default timeout for best-effort cleanup
	// requests sent when the client closes a session after an error.
	DefaultCleanupTimeout = 5 * time.Second

	// DefaultIDPrefix is the default prefix for client-originated message IDs.
	DefaultIDPrefix = "ctl-"

	// DefaultParamChangeBuffer is the capacity of the event.param_changed
	// notification channel delivered to callers.
	DefaultParamChangeBuffer = 64
)

var (
	// ErrInvalidOptions reports invalid client options.
	ErrInvalidOptions = errors.New("ctl: invalid options")

	// ErrRegistration reports that hello registration with the daemon node
	// failed after the WebSocket connection was established.
	ErrRegistration = errors.New("ctl: registration failed")

	// ErrHeartbeatTimeout reports that a heartbeat acknowledgement was not
	// received before its timeout.
	ErrHeartbeatTimeout = errors.New("ctl: heartbeat timeout")

	// ErrHeartbeatFailed reports that a heartbeat request failed for a reason
	// other than a timeout.
	ErrHeartbeatFailed = errors.New("ctl: heartbeat failed")

	// ErrNotRegistered reports that a session/instance operation was attempted
	// before the client registered or without the required parent resource.
	ErrNotRegistered = errors.New("ctl: not registered")
)

// Options configures the control client connection. Zero-valued durations and
// buffers use package defaults; negative values are rejected.
type Options struct {
	// HeartbeatInterval is the interval between heartbeat requests.
	HeartbeatInterval time.Duration
	// HeartbeatTimeout bounds one heartbeat request/acknowledgement.
	HeartbeatTimeout time.Duration
	// RequestTimeout bounds one control request/response.
	RequestTimeout time.Duration
	// ConnectTimeout bounds dialing the daemon node and hello registration.
	ConnectTimeout time.Duration
	// CleanupTimeout bounds each best-effort cleanup request.
	CleanupTimeout time.Duration
	// IDPrefix is prepended to client-originated message IDs.
	IDPrefix string
	// Handler handles daemon-node requests other than the built-in stream
	// handling. Nil leaves the transport default (unsupported_message responses).
	Handler transport.RequestHandler
	// Events receives unsolicited events from the daemon node in order. Nil
	// drains and discards them so the transport read loop cannot block.
	Events func(*proto.Message)
	// ParamChanged receives validated event.param_changed notifications in
	// order after Events filtering. It runs on the event drain goroutine; it
	// must not block the control connection. Nil disables the callback.
	ParamChanged func(*proto.EventParamChanged)
	// EventBuffer is the capacity of the transport event queue.
	EventBuffer int
	// MaxMessageBytes is the maximum received control message size.
	MaxMessageBytes int64
	// WriteTimeout bounds transport frame writes.
	WriteTimeout time.Duration
}

func resolveOptions(opts Options) (Options, error) {
	if opts.HeartbeatInterval < 0 {
		return Options{}, fmt.Errorf("%w: heartbeat interval must not be negative", ErrInvalidOptions)
	}
	if opts.HeartbeatTimeout < 0 {
		return Options{}, fmt.Errorf("%w: heartbeat timeout must not be negative", ErrInvalidOptions)
	}
	if opts.RequestTimeout < 0 {
		return Options{}, fmt.Errorf("%w: request timeout must not be negative", ErrInvalidOptions)
	}
	if opts.ConnectTimeout < 0 {
		return Options{}, fmt.Errorf("%w: connect timeout must not be negative", ErrInvalidOptions)
	}
	if opts.CleanupTimeout < 0 {
		return Options{}, fmt.Errorf("%w: cleanup timeout must not be negative", ErrInvalidOptions)
	}
	if opts.EventBuffer < 0 {
		return Options{}, fmt.Errorf("%w: event buffer must not be negative", ErrInvalidOptions)
	}
	if opts.MaxMessageBytes < 0 {
		return Options{}, fmt.Errorf("%w: max message bytes must not be negative", ErrInvalidOptions)
	}
	if opts.WriteTimeout < 0 {
		return Options{}, fmt.Errorf("%w: write timeout must not be negative", ErrInvalidOptions)
	}
	if opts.HeartbeatInterval == 0 {
		opts.HeartbeatInterval = DefaultHeartbeatInterval
	}
	if opts.HeartbeatTimeout == 0 {
		opts.HeartbeatTimeout = DefaultHeartbeatTimeout
	}
	if opts.RequestTimeout == 0 {
		opts.RequestTimeout = DefaultRequestTimeout
	}
	if opts.ConnectTimeout == 0 {
		opts.ConnectTimeout = DefaultConnectTimeout
	}
	if opts.CleanupTimeout == 0 {
		opts.CleanupTimeout = DefaultCleanupTimeout
	}
	if opts.IDPrefix == "" {
		opts.IDPrefix = DefaultIDPrefix
	}
	return opts, nil
}

type ctlStream struct {
	id              uint64
	state           proto.StreamState
	media           proto.MediaType
	channels        uint16
	audioIn         uint16
	audioOut        uint16
	sampleRate      uint32
	framesPerPacket uint16
	sendEndpoint    *proto.UDPEndpoint
	receiveEndpoint *proto.UDPEndpoint
	config          *StreamConfig
	fromPending     *StreamConfig
}

type ctlConnection struct {
	info  *proto.ConnectionInfo
	media proto.MediaType
}

// Client is a running control client-plane connection registered with the
// daemon node. It owns the configured local UDP socket and exposes the
// PoC control sequence operations.
type Client struct {
	cfg  config.CtlConfig
	opts Options

	conn        *transport.Conn
	udpConn     *net.UDPConn
	endpoint    *proto.UDPEndpoint
	audioConfig audio.Config
	codec       *audio.Codec

	nodeID   string
	daemonID string

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	hbErrCh      chan error
	failures     chan error
	paramChanges chan *proto.EventParamChanged
	done         chan struct{}

	connectMu sync.Mutex

	mu             sync.Mutex
	cleanupMu      sync.Mutex
	terminalErr    error
	sessionID      string
	instance       *proto.InstanceInfo
	connections    map[string]*ctlConnection
	streams        map[uint64]*ctlStream
	udpClosed      bool
	pendingStream  *StreamConfig
	streamIO       *audioStreamIO
	midiIO         *midiStreamIO
	hasClosedAudio bool
	lastAudioStats AudioStreamStats
	hasClosedMIDI  bool
	lastMIDIStats  MIDIStreamStats
	udpHandlers    map[uint64]udpStreamHandler
	rxStarted      bool
	rxDone         chan struct{}

	pseudoMu     sync.Mutex
	pseudoLast   PseudoOutput
	pseudoNotify chan struct{}
}

// Start connects to the configured daemon node, binds a client UDP endpoint
// from cfg.UDP, registers with hello, and starts heartbeat and event loops.
// The ctx governs the client lifetime: cancelling it performs a clean shutdown,
// as does Close. Dial and hello registration are bounded by ConnectTimeout and
// RequestTimeout. On failure Start releases the connection and UDP socket before
// returning.
func Start(ctx context.Context, cfg config.CtlConfig, opts Options) (*Client, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	resolved, err := resolveOptions(opts)
	if err != nil {
		return nil, err
	}
	audioCfg, err := resolveCtlAudioConfig(cfg.Audio)
	if err != nil {
		return nil, fmt.Errorf("ctl: audio config: %w", err)
	}
	codec, err := audio.NewCodec(audioCfg)
	if err != nil {
		return nil, fmt.Errorf("ctl: audio codec: %w", err)
	}
	udpConn, endpoint, err := bindCtlUDP(cfg.UDP)
	if err != nil {
		return nil, err
	}

	lifeCtx, cancel := context.WithCancel(ctx)
	c := &Client{
		cfg:          cloneConfig(cfg),
		opts:         resolved,
		udpConn:      udpConn,
		endpoint:     endpoint,
		audioConfig:  audioCfg,
		codec:        codec,
		ctx:          lifeCtx,
		cancel:       cancel,
		hbErrCh:      make(chan error, 1),
		failures:     make(chan error, 4),
		paramChanges: make(chan *proto.EventParamChanged, DefaultParamChangeBuffer),
		done:         make(chan struct{}),
		connections:  make(map[string]*ctlConnection),
		streams:      make(map[uint64]*ctlStream),
		udpHandlers:  make(map[uint64]udpStreamHandler),
	}

	dialCtx, dialCancel := context.WithTimeout(lifeCtx, resolved.ConnectTimeout)
	conn, err := transport.Dial(dialCtx, cfg.DaemonURL, transport.ClientOptions{
		Handler:         c.handleRequest,
		EventBuffer:     resolved.EventBuffer,
		MaxMessageBytes: resolved.MaxMessageBytes,
		WriteTimeout:    resolved.WriteTimeout,
		IDPrefix:        resolved.IDPrefix,
	})
	dialCancel()
	if err != nil {
		cancel()
		c.closeUDP()
		return nil, fmt.Errorf("ctl: connect daemon: %w", err)
	}
	c.conn = conn

	hello := &proto.Hello{
		Role:         proto.RoleCtl,
		Name:         cfg.NodeID,
		Capabilities: []string{"audio"},
		UDPEndpoint:  cloneEndpoint(endpoint),
	}
	reqCtx, reqCancel := context.WithTimeout(lifeCtx, resolved.RequestTimeout)
	msg, err := conn.Request(reqCtx, proto.TypeHello, "", hello)
	reqCancel()
	if err != nil {
		cancel()
		_ = conn.Close()
		c.closeUDP()
		return nil, fmt.Errorf("%w: %w", ErrRegistration, err)
	}
	welcome, ok := msg.Result.(*proto.Welcome)
	if !ok || welcome == nil || strings.TrimSpace(welcome.NodeID) == "" {
		cancel()
		_ = conn.Close()
		c.closeUDP()
		return nil, fmt.Errorf("%w: unexpected welcome result %T", ErrRegistration, msg.Result)
	}
	c.nodeID = welcome.NodeID
	c.daemonID = welcome.DaemonID

	c.wg.Add(2)
	go c.drainEvents()
	go c.heartbeatLoop()
	go c.monitor()
	return c, nil
}

// Done is closed after the client has terminated and released its connection,
// UDP socket, and goroutines.
func (c *Client) Done() <-chan struct{} {
	if c == nil {
		ch := make(chan struct{})
		close(ch)
		return ch
	}
	return c.done
}

// Err returns the terminal error after Done is closed. It returns nil for a
// clean Close or parent context cancellation, and nil while running.
func (c *Client) Err() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.terminalErr
}

// Wait waits until the client terminates or ctx is done.
func (c *Client) Wait(ctx context.Context) error {
	if c == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-c.done:
		return c.Err()
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close requests a clean client shutdown and waits for completion. It is
// idempotent. It returns the terminal error if the connection had already
// failed before shutdown completed.
func (c *Client) Close() error {
	if c == nil {
		return nil
	}
	c.cancel()
	<-c.done
	return c.Err()
}

// NodeID returns the node ID assigned by the daemon node in welcome.
func (c *Client) NodeID() string {
	if c == nil {
		return ""
	}
	return c.nodeID
}

// DaemonID returns the daemon node ID reported in welcome, if any.
func (c *Client) DaemonID() string {
	if c == nil {
		return ""
	}
	return c.daemonID
}

// LocalEndpoint returns a copy of the UDP endpoint announced in hello.
func (c *Client) LocalEndpoint() *proto.UDPEndpoint {
	if c == nil {
		return nil
	}
	return cloneEndpoint(c.endpoint)
}

// Config returns a copy of the client configuration.
func (c *Client) Config() config.CtlConfig {
	if c == nil {
		return config.CtlConfig{}
	}
	return cloneConfig(c.cfg)
}

// Failures returns a channel receiving asynchronous failure events (for
// example event.instance_lost or event.stream_state failed) for the active
// session/stream. The channel is never closed; select it together with Done.
func (c *Client) Failures() <-chan error {
	if c == nil {
		ch := make(chan error)
		return ch
	}
	return c.failures
}

// ParamChanges returns a channel receiving validated event.param_changed
// notifications for this client. Events are delivered without blocking the
// control connection and are dropped when the buffer is full. The channel is
// not closed; select it together with Done.
func (c *Client) ParamChanges() <-chan *proto.EventParamChanged {
	if c == nil {
		return nil
	}
	return c.paramChanges
}

// SessionID returns the active session ID, or an empty string.
func (c *Client) SessionID() string {
	if c == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sessionID
}

// Instance returns a copy of the active instance info, if any.
func (c *Client) Instance() *proto.InstanceInfo {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return cloneInstance(c.instance)
}

// Connection returns a copy of the active audio connection, or the MIDI
// connection when no audio connection is active.
func (c *Client) Connection() *proto.ConnectionInfo {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	conn := c.primaryConnectionLocked()
	if conn == nil {
		return nil
	}
	return cloneConnection(conn.info)
}

// ConnectionForMedia returns a copy of the active connection for media
// (audio or midi), or nil when none is active.
func (c *Client) ConnectionForMedia(media proto.MediaType) *proto.ConnectionInfo {
	if c == nil {
		return nil
	}
	if media == "" {
		media = proto.MediaAudio
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, conn := range c.connections {
		if conn.media == media {
			return cloneConnection(conn.info)
		}
	}
	return nil
}

// Connections returns copies of all active connections in audio-then-MIDI
// order (then by connection ID for any additional entries).
func (c *Client) Connections() []*proto.ConnectionInfo {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []*proto.ConnectionInfo
	for _, media := range []proto.MediaType{proto.MediaAudio, proto.MediaMIDI} {
		for _, conn := range c.connections {
			if conn.media == media {
				out = append(out, cloneConnection(conn.info))
			}
		}
	}
	return out
}

func (c *Client) primaryConnectionLocked() *ctlConnection {
	for _, media := range []proto.MediaType{proto.MediaAudio, proto.MediaMIDI} {
		for _, conn := range c.connections {
			if conn.media == media {
				return conn
			}
		}
	}
	for _, conn := range c.connections {
		return conn
	}
	return nil
}

func (c *Client) streamForMediaLocked(media proto.MediaType) *ctlStream {
	if media == "" {
		media = proto.MediaAudio
	}
	for _, stream := range c.streams {
		if stream.media == media {
			return stream
		}
	}
	return nil
}

func (c *Client) primaryStreamLocked() *ctlStream {
	for _, media := range []proto.MediaType{proto.MediaAudio, proto.MediaMIDI} {
		for _, stream := range c.streams {
			if stream.media == media {
				return stream
			}
		}
	}
	for _, stream := range c.streams {
		return stream
	}
	return nil
}

func (c *Client) connectionForMediaLocked(media proto.MediaType) *ctlConnection {
	if media == "" {
		media = proto.MediaAudio
	}
	for _, conn := range c.connections {
		if conn.media == media {
			return conn
		}
	}
	return nil
}

// ActiveStreamID returns the active audio stream ID, or the MIDI stream ID
// when no audio stream is open, or zero if no stream is open.
func (c *Client) ActiveStreamID() uint64 {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	stream := c.primaryStreamLocked()
	if stream == nil {
		return 0
	}
	return stream.id
}

// ActiveStreamIDForMedia returns the active stream ID for media, or zero.
func (c *Client) ActiveStreamIDForMedia(media proto.MediaType) uint64 {
	if c == nil {
		return 0
	}
	if media == "" {
		media = proto.MediaAudio
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	stream := c.streamForMediaLocked(media)
	if stream == nil {
		return 0
	}
	return stream.id
}

func (c *Client) monitor() {
	defer close(c.done)
	err := c.waitCause()
	c.mu.Lock()
	c.terminalErr = err
	c.mu.Unlock()

	// Best-effort cleanup before closing the control connection on a clean
	// cancellation/Close so an active session is not left behind. On a broken
	// connection, skip network cleanup because the daemon node handles client
	// disconnect cleanup itself and the request would only wait for timeouts.
	if err == nil {
		_ = c.Cleanup()
	}

	c.cancel()
	if c.conn != nil {
		_ = c.conn.Close()
	}
	c.stopAllStreams()
	c.closeUDPAndWait()
	c.wg.Wait()
}

func (c *Client) waitCause() error {
	select {
	case <-c.ctx.Done():
		// Prefer an observed connection/heartbeat failure if it raced with a
		// local Close or parent cancellation, so terminal errors are not lost.
		select {
		case err := <-c.hbErrCh:
			return err
		case <-c.conn.Done():
			if err := c.conn.Err(); err != nil {
				return err
			}
			return transport.ErrDisconnected
		default:
			return nil
		}
	case err := <-c.hbErrCh:
		return err
	case <-c.conn.Done():
		if err := c.conn.Err(); err != nil {
			return err
		}
		return transport.ErrDisconnected
	}
}

func (c *Client) drainEvents() {
	defer c.wg.Done()
	for msg := range c.conn.Events() {
		c.observeEvent(msg)
		if c.opts.Events != nil {
			c.opts.Events(msg)
		}
	}
}

func (c *Client) heartbeatLoop() {
	defer c.wg.Done()
	ticker := time.NewTicker(c.opts.HeartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-ticker.C:
		}
		err := c.sendHeartbeat()
		if err == nil {
			continue
		}
		if c.ctx.Err() != nil {
			return
		}
		select {
		case c.hbErrCh <- err:
		default:
		}
		return
	}
}

func (c *Client) sendHeartbeat() error {
	msg, err := c.conn.RequestWithTimeout(
		c.ctx,
		c.opts.HeartbeatTimeout,
		proto.TypeHeartbeat,
		"",
		&proto.Heartbeat{NodeID: c.nodeID},
	)
	if err != nil {
		if errors.Is(err, transport.ErrTimeout) || errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("%w: %w", ErrHeartbeatTimeout, err)
		}
		return fmt.Errorf("%w: %w", ErrHeartbeatFailed, err)
	}
	ack, ok := msg.Result.(*proto.HeartbeatAck)
	if !ok || ack == nil {
		return fmt.Errorf("%w: unexpected heartbeat result %T", ErrHeartbeatFailed, msg.Result)
	}
	return nil
}

func (c *Client) closeUDP() {
	c.mu.Lock()
	conn := c.udpConn
	if c.udpClosed {
		c.mu.Unlock()
		return
	}
	c.udpClosed = true
	c.udpConn = nil
	c.mu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
}

// closeUDPAndWait closes the client UDP socket and waits for the shared
// receiver goroutine to exit. It must not be called from the receiver itself.
func (c *Client) closeUDPAndWait() {
	c.mu.Lock()
	conn := c.udpConn
	if !c.udpClosed {
		c.udpClosed = true
		c.udpConn = nil
	}
	done := c.rxDone
	c.mu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
	if done != nil {
		<-done
	}
}

func bindCtlUDP(cfg config.UDPConfig) (*net.UDPConn, *proto.UDPEndpoint, error) {
	var lastErr error
	for port := int(cfg.PortMin); port <= int(cfg.PortMax); port++ {
		addr, err := net.ResolveUDPAddr("udp", net.JoinHostPort(cfg.BindHost, strconv.Itoa(port)))
		if err != nil {
			return nil, nil, fmt.Errorf("ctl: resolve UDP %s:%d: %w", cfg.BindHost, port, err)
		}
		conn, err := net.ListenUDP("udp", addr)
		if err != nil {
			if errors.Is(err, syscall.EADDRINUSE) {
				lastErr = err
				continue
			}
			return nil, nil, fmt.Errorf("ctl: bind UDP %s:%d: %w", cfg.BindHost, port, err)
		}
		local := conn.LocalAddr().(*net.UDPAddr)
		if local.Port <= 0 || local.Port > 65535 {
			_ = conn.Close()
			return nil, nil, fmt.Errorf("ctl: bound invalid UDP port %d", local.Port)
		}
		return conn, &proto.UDPEndpoint{Host: cfg.BindHost, Port: uint16(local.Port)}, nil
	}
	if lastErr == nil {
		lastErr = errors.New("no ports in range")
	}
	return nil, nil, fmt.Errorf("ctl: no free UDP port in %s range %d-%d: %w",
		cfg.BindHost, cfg.PortMin, cfg.PortMax, lastErr)
}

func (c *Client) request(ctx context.Context, timeout time.Duration, typ proto.MessageType, sessionID string, payload any) (*proto.Message, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if c == nil || c.conn == nil {
		return nil, ErrNotRegistered
	}
	if timeout <= 0 {
		timeout = c.opts.RequestTimeout
	}
	return c.conn.RequestWithTimeout(ctx, timeout, typ, sessionID, payload)
}

// CreateSession sends session.create with the configured sample rate and
// stores the assigned session ID. The client supports one active session.
func (c *Client) CreateSession(ctx context.Context, name string) (*proto.SessionCreated, error) {
	c.mu.Lock()
	if c.sessionID != "" {
		c.mu.Unlock()
		return nil, protoError(proto.ErrorCodeInvalidMessage, "a session already exists")
	}
	c.mu.Unlock()

	msg, err := c.request(ctx, c.requestTimeout(), proto.TypeSessionCreate, "", &proto.SessionCreate{
		SampleRate: c.cfg.Audio.SampleRate,
		Name:       name,
	})
	if err != nil {
		return nil, err
	}
	created, ok := msg.Result.(*proto.SessionCreated)
	if !ok || created == nil {
		return nil, protoError(proto.ErrorCodeInvalidMessage, "session.create returned an unexpected result")
	}
	if strings.TrimSpace(created.SessionID) == "" {
		return nil, protoError(proto.ErrorCodeInvalidMessage, "session.create returned an empty sessionId")
	}
	if created.State != "" && created.State != proto.SessionConfiguring {
		return nil, protoError(proto.ErrorCodeInvalidMessage,
			"session.create returned state %q, want %q", created.State, proto.SessionConfiguring)
	}

	c.mu.Lock()
	if c.sessionID != "" {
		c.mu.Unlock()
		return nil, protoError(proto.ErrorCodeInvalidMessage, "a session already exists")
	}
	c.sessionID = created.SessionID
	c.mu.Unlock()
	return cloneSessionCreated(created), nil
}

// CreateInstance sends instance.create for the active session and stores the
// daemon-assigned instance info. Audio/MIDI channel constraints are left
// unconstrained so the plugin's real ports are reported back; callers use the
// returned ports with CreateConnection's StreamConfig.
func (c *Client) CreateInstance(ctx context.Context, selection proto.PluginSelection, target *proto.InstanceTarget) (*proto.InstanceInfo, error) {
	return c.CreateInstanceWithFramesPerPacket(ctx, selection, target, 0)
}

// CreateInstanceWithFramesPerPacket is CreateInstance with an optional
// requested processing block size. A zero framesPerPacket leaves the request
// unconstrained and uses the agent/plugin host default.
func (c *Client) CreateInstanceWithFramesPerPacket(ctx context.Context, selection proto.PluginSelection, target *proto.InstanceTarget, framesPerPacket uint16) (*proto.InstanceInfo, error) {
	c.mu.Lock()
	sessionID := c.sessionID
	hasInstance := c.instance != nil
	c.mu.Unlock()
	if sessionID == "" {
		return nil, protoError(proto.ErrorCodeUnknownSession, "no active session")
	}
	if hasInstance {
		return nil, protoError(proto.ErrorCodeInvalidMessage, "an instance already exists")
	}
	payload := &proto.InstanceCreate{
		Plugin:          selection,
		SampleRate:      c.cfg.Audio.SampleRate,
		FramesPerPacket: framesPerPacket,
		Target:          cloneTarget(target),
	}
	msg, err := c.request(ctx, c.requestTimeout(), proto.TypeInstanceCreate, sessionID, payload)
	if err != nil {
		return nil, err
	}
	info, ok := msg.Result.(*proto.InstanceInfo)
	if !ok || info == nil {
		return nil, protoError(proto.ErrorCodeInvalidMessage, "instance.create returned an unexpected result")
	}
	if strings.TrimSpace(info.InstanceID) == "" {
		return nil, protoError(proto.ErrorCodeInvalidMessage, "instance.create returned an empty instanceId")
	}
	if info.State != "" && info.State != proto.InstanceCreated {
		return nil, protoError(proto.ErrorCodeInvalidMessage,
			"instance.create returned state %q, want %q", info.State, proto.InstanceCreated)
	}

	c.mu.Lock()
	if c.sessionID != sessionID {
		c.mu.Unlock()
		return nil, protoError(proto.ErrorCodeUnknownSession, "session is no longer active")
	}
	if c.instance != nil {
		c.mu.Unlock()
		return nil, protoError(proto.ErrorCodeInvalidMessage, "an instance already exists")
	}
	c.instance = cloneInstance(info)
	c.mu.Unlock()
	return cloneInstance(info), nil
}

// DestroyInstance sends instance.destroy for the active instance and clears
// it on success.
func (c *Client) DestroyInstance(ctx context.Context) (*proto.InstanceDestroyed, error) {
	c.mu.Lock()
	sessionID := c.sessionID
	instance := cloneInstance(c.instance)
	c.mu.Unlock()
	if sessionID == "" {
		return nil, protoError(proto.ErrorCodeUnknownSession, "no active session")
	}
	if instance == nil {
		return nil, protoError(proto.ErrorCodeUnknownInstance, "no active instance")
	}
	msg, err := c.request(ctx, c.requestTimeout(), proto.TypeInstanceDestroy, sessionID, &proto.InstanceDestroy{
		InstanceID: instance.InstanceID,
	})
	if err != nil {
		return nil, err
	}
	destroyed, ok := msg.Result.(*proto.InstanceDestroyed)
	if !ok || destroyed == nil {
		return nil, protoError(proto.ErrorCodeInvalidMessage, "instance.destroy returned an unexpected result")
	}
	if destroyed.InstanceID != "" && destroyed.InstanceID != instance.InstanceID {
		return nil, protoError(proto.ErrorCodeInvalidMessage,
			"instance.destroy returned instanceId %q for %q", destroyed.InstanceID, instance.InstanceID)
	}
	if destroyed.State != "" && destroyed.State != proto.InstanceStopped {
		return nil, protoError(proto.ErrorCodeInvalidMessage,
			"instance.destroy returned state %q, want %q", destroyed.State, proto.InstanceStopped)
	}
	c.mu.Lock()
	if c.instance != nil && c.instance.InstanceID == instance.InstanceID {
		c.instance = nil
	}
	stoppedStream := len(c.connections) > 0 || len(c.streams) > 0
	// A destroyed instance's connections are closed by the daemon node.
	c.connections = make(map[string]*ctlConnection)
	c.mu.Unlock()
	if stoppedStream {
		c.stopAllStreams()
		c.closeUDPAndWait()
	}
	return &proto.InstanceDestroyed{InstanceID: destroyed.InstanceID, State: destroyed.State}, nil
}

// removeStreamAndStop removes streamID from the client's stream and handler
// maps, stops the corresponding media engine, and closes the UDP socket when
// no streams remain. It returns true when a stream record was removed.
func (c *Client) removeStreamAndStop(streamID uint64) bool {
	c.mu.Lock()
	stream := c.streams[streamID]
	if stream != nil {
		delete(c.streams, streamID)
	}
	delete(c.udpHandlers, streamID)
	remaining := len(c.streams)
	c.mu.Unlock()
	if stream == nil {
		return false
	}
	if stream.media == proto.MediaMIDI {
		c.stopMIDIStream()
	} else {
		c.stopStreamIO()
	}
	if remaining == 0 {
		c.closeUDPAndWait()
	}
	return true
}

// stopAllStreams stops both media engines and clears the active stream and
// handler records. The caller closes or reuses the UDP socket afterwards.
func (c *Client) stopAllStreams() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.streams = make(map[uint64]*ctlStream)
	c.udpHandlers = make(map[uint64]udpStreamHandler)
	c.mu.Unlock()
	c.stopStreamIO()
	c.stopMIDIStream()
}

// CreateConnection sends connection.create from this client node to the
// active instance and stores the daemon-assigned connection info. Without an
// explicit StreamConfig it uses the legacy PoC pseudo input/output stream
// configured by CtlConfig.Audio. Passing one StreamConfig selects the generic
// ctl audio stream API with asymmetric input/output channels, per-stream
// framesPerPacket, and optional send/receive UDP endpoint overrides.
//
// The daemon node sends stream.open to the destination and stream.start to
// this client before replying, so the stream handler must accept stream.start
// without a preceding client-side stream.open.
func (c *Client) CreateConnection(ctx context.Context, configs ...StreamConfig) (*proto.ConnectionInfo, error) {
	if len(configs) > 1 {
		return nil, protoError(proto.ErrorCodeInvalidMessage, "connection.create accepts at most one stream config")
	}
	var streamCfg *StreamConfig
	if len(configs) == 1 {
		resolved, perr := c.resolveStreamConfig(configs[0])
		if perr != nil {
			return nil, perr
		}
		streamCfg = &resolved
	}
	c.connectMu.Lock()
	defer c.connectMu.Unlock()
	c.mu.Lock()
	sessionID := c.sessionID
	instance := cloneInstance(c.instance)
	c.mu.Unlock()
	if sessionID == "" {
		return nil, protoError(proto.ErrorCodeUnknownSession, "no active session")
	}
	if instance == nil {
		return nil, protoError(proto.ErrorCodeUnknownInstance, "no active instance")
	}
	media := proto.MediaAudio
	if streamCfg != nil {
		media = streamCfg.Media
		if media == "" {
			media = proto.MediaAudio
		}
	}
	c.mu.Lock()
	existingConn := c.connectionForMediaLocked(media)
	existingStream := c.streamForMediaLocked(media)
	pendingBusy := c.pendingStream != nil
	genericConflict := streamCfg != nil && media == proto.MediaAudio &&
		c.streamIO != nil && c.streamIO.mode == streamModeGeneric
	if existingConn != nil || existingStream != nil || pendingBusy || genericConflict {
		c.mu.Unlock()
		return nil, protoError(proto.ErrorCodeConnectionConflict,
			"control client already has an active %s connection or stream", media)
	}
	var pending *StreamConfig
	if streamCfg != nil {
		copied := cloneStreamConfig(*streamCfg)
		pending = &copied
		c.pendingStream = pending
	}
	c.mu.Unlock()

	payload := &proto.ConnectionCreate{
		Source:          proto.EndpointRef{NodeID: c.nodeID},
		Destination:     proto.EndpointRef{InstanceID: instance.InstanceID},
		Channels:        c.cfg.Audio.Channels,
		SampleRate:      c.cfg.Audio.SampleRate,
		FramesPerPacket: c.cfg.Audio.FramesPerPacket,
	}
	if streamCfg != nil {
		in, out := streamCfg.AudioIn, streamCfg.AudioOut
		payload.Media = streamCfg.Media
		if media == proto.MediaAudio {
			payload.Channels = 0
			if in == out {
				payload.Channels = in
			}
			inCopy, outCopy := in, out
			payload.AudioIn = &inCopy
			payload.AudioOut = &outCopy
		} else {
			payload.Channels = 0
		}
		payload.SampleRate = streamCfg.SampleRate
		payload.FramesPerPacket = streamCfg.FramesPerPacket
	}
	abortPending := func() {
		if streamCfg == nil {
			return
		}
		var rollbackStreamID uint64
		c.mu.Lock()
		if c.pendingStream == pending {
			c.pendingStream = nil
		}
		// If the daemon already sent stream.start and this call started the
		// generic stream before the connection request failed, roll it back so
		// the client is not left with a stray stream or pending config.
		for id, stream := range c.streams {
			if stream.fromPending == pending {
				rollbackStreamID = id
				break
			}
		}
		c.mu.Unlock()
		if rollbackStreamID != 0 {
			c.removeStreamAndStop(rollbackStreamID)
		}
	}
	msg, err := c.request(ctx, c.requestTimeout(), proto.TypeConnectionCreate, sessionID, payload)
	if err != nil {
		abortPending()
		return nil, err
	}
	info, ok := msg.Result.(*proto.ConnectionInfo)
	if !ok || info == nil {
		abortPending()
		return nil, protoError(proto.ErrorCodeInvalidMessage, "connection.create returned an unexpected result")
	}
	if strings.TrimSpace(info.ConnectionID) == "" || info.StreamID == 0 {
		abortPending()
		return nil, protoError(proto.ErrorCodeInvalidMessage, "connection.create returned invalid connection info")
	}
	if info.State != "" && info.State != proto.StreamStarted {
		abortPending()
		return nil, protoError(proto.ErrorCodeInvalidMessage,
			"connection.create returned state %q, want %q", info.State, proto.StreamStarted)
	}

	c.mu.Lock()
	if c.sessionID != sessionID || c.instance == nil || c.instance.InstanceID != instance.InstanceID {
		c.mu.Unlock()
		abortPending()
		return nil, protoError(proto.ErrorCodeUnknownSession, "session or instance is no longer active")
	}
	if c.connectionForMediaLocked(media) != nil {
		c.mu.Unlock()
		abortPending()
		return nil, protoError(proto.ErrorCodeConnectionConflict, "a connection already exists")
	}
	if stream := c.streamForMediaLocked(media); stream != nil && stream.id != info.StreamID {
		activeID := stream.id
		c.mu.Unlock()
		abortPending()
		return nil, protoError(proto.ErrorCodeInvalidMessage,
			"connection.create returned streamId %d while active stream is %d", info.StreamID, activeID)
	}
	if pending != nil && c.pendingStream == pending {
		c.pendingStream = nil
	}
	if stream := c.streams[info.StreamID]; stream != nil {
		stream.fromPending = nil
	}
	if c.connections == nil {
		c.connections = make(map[string]*ctlConnection)
	}
	c.connections[info.ConnectionID] = &ctlConnection{
		info:  cloneConnection(info),
		media: media,
	}
	c.mu.Unlock()
	return cloneConnection(info), nil
}

// RemoveConnection sends connection.remove for the active connection (audio
// first, then MIDI when both are active), which stops the stream on both
// endpoints. It clears the active connection and any matching active stream on
// success. Use RemoveConnectionForMedia or RemoveConnectionByID to select one
// of multiple simultaneous connections explicitly.
func (c *Client) RemoveConnection(ctx context.Context) (*proto.ConnectionRemoved, error) {
	return c.removeConnectionWithSelector(ctx, c.requestTimeout(), "", "")
}

// RemoveConnectionForMedia removes the active connection for media (audio or
// midi). It returns unknown_instance when no connection for that media exists.
func (c *Client) RemoveConnectionForMedia(ctx context.Context, media proto.MediaType) (*proto.ConnectionRemoved, error) {
	if media == "" {
		media = proto.MediaAudio
	}
	if media != proto.MediaAudio && media != proto.MediaMIDI {
		return nil, protoError(proto.ErrorCodeInvalidMessage, "unknown media %q", media)
	}
	return c.removeConnectionWithSelector(ctx, c.requestTimeout(), media, "")
}

// RemoveConnectionByID removes the active connection with connectionID.
func (c *Client) RemoveConnectionByID(ctx context.Context, connectionID string) (*proto.ConnectionRemoved, error) {
	if strings.TrimSpace(connectionID) == "" {
		return nil, protoError(proto.ErrorCodeInvalidMessage, "connectionId is required")
	}
	return c.removeConnectionWithSelector(ctx, c.requestTimeout(), "", connectionID)
}

func (c *Client) selectConnectionLocked(media proto.MediaType, connectionID string) *ctlConnection {
	if connectionID != "" {
		if conn := c.connections[connectionID]; conn != nil {
			return conn
		}
		return nil
	}
	if media != "" {
		return c.connectionForMediaLocked(media)
	}
	return c.primaryConnectionLocked()
}

func (c *Client) removeConnectionWithSelector(ctx context.Context, timeout time.Duration, media proto.MediaType, connectionID string) (*proto.ConnectionRemoved, error) {
	c.mu.Lock()
	sessionID := c.sessionID
	conn := c.selectConnectionLocked(media, connectionID)
	var connInfo *proto.ConnectionInfo
	if conn != nil {
		connInfo = cloneConnection(conn.info)
	}
	c.mu.Unlock()
	if sessionID == "" {
		return nil, protoError(proto.ErrorCodeUnknownSession, "no active session")
	}
	if connInfo == nil {
		return nil, protoError(proto.ErrorCodeUnknownInstance, "no active connection")
	}
	msg, err := c.request(ctx, timeout, proto.TypeConnectionRemove, sessionID, &proto.ConnectionRemove{
		ConnectionID: connInfo.ConnectionID,
	})
	if err != nil {
		return nil, err
	}
	removed, ok := msg.Result.(*proto.ConnectionRemoved)
	if !ok || removed == nil {
		return nil, protoError(proto.ErrorCodeInvalidMessage, "connection.remove returned an unexpected result")
	}
	if removed.ConnectionID != "" && removed.ConnectionID != connInfo.ConnectionID {
		return nil, protoError(proto.ErrorCodeInvalidMessage,
			"connection.remove returned connectionId %q for %q", removed.ConnectionID, connInfo.ConnectionID)
	}
	c.mu.Lock()
	if current, ok := c.connections[connInfo.ConnectionID]; ok &&
		current.info.ConnectionID == connInfo.ConnectionID {
		delete(c.connections, connInfo.ConnectionID)
	}
	c.mu.Unlock()
	c.removeStreamAndStop(connInfo.StreamID)
	return &proto.ConnectionRemoved{ConnectionID: removed.ConnectionID}, nil
}

// CloseSession sends session.close for the active session. On success it
// clears the session, instance, connection, and stream state.
func (c *Client) CloseSession(ctx context.Context, reason string) (*proto.SessionClosed, error) {
	return c.closeSessionWithTimeout(ctx, c.requestTimeout(), reason)
}

func (c *Client) closeSessionWithTimeout(ctx context.Context, timeout time.Duration, reason string) (*proto.SessionClosed, error) {
	c.mu.Lock()
	sessionID := c.sessionID
	c.mu.Unlock()
	if sessionID == "" {
		return nil, protoError(proto.ErrorCodeUnknownSession, "no active session")
	}
	msg, err := c.request(ctx, timeout, proto.TypeSessionClose, sessionID, &proto.SessionClose{Reason: reason})
	if err != nil {
		return nil, err
	}
	closed, ok := msg.Result.(*proto.SessionClosed)
	if !ok || closed == nil {
		return nil, protoError(proto.ErrorCodeInvalidMessage, "session.close returned an unexpected result")
	}
	if closed.SessionID != "" && closed.SessionID != sessionID {
		return nil, protoError(proto.ErrorCodeInvalidMessage,
			"session.close returned sessionId %q for %q", closed.SessionID, sessionID)
	}
	if closed.State != "" && closed.State != proto.SessionStopped {
		return nil, protoError(proto.ErrorCodeInvalidMessage,
			"session.close returned state %q, want %q", closed.State, proto.SessionStopped)
	}
	c.mu.Lock()
	if c.sessionID == sessionID {
		c.sessionID = ""
		c.instance = nil
		c.connections = make(map[string]*ctlConnection)
	}
	c.mu.Unlock()
	c.stopAllStreams()
	c.closeUDPAndWait()
	return &proto.SessionClosed{SessionID: closed.SessionID, State: closed.State}, nil
}

// Cleanup performs best-effort cleanup of the active connection and session
// using CleanupTimeout per request. It is intended to be called while the
// control connection is still open, including after the parent context was
// cancelled. Already-closed local state is skipped.
func (c *Client) Cleanup() error {
	if c == nil {
		return nil
	}
	c.cleanupMu.Lock()
	defer c.cleanupMu.Unlock()
	var removeErr error
	conns := c.Connections()
	for _, conn := range conns {
		ctx, cancel := context.WithTimeout(context.Background(), c.opts.CleanupTimeout)
		_, err := c.removeConnectionWithSelector(ctx, c.opts.CleanupTimeout, "", conn.ConnectionID)
		cancel()
		if err != nil {
			if isClosedError(err) {
				c.mu.Lock()
				delete(c.connections, conn.ConnectionID)
				c.mu.Unlock()
				c.removeStreamAndStop(conn.StreamID)
			} else if removeErr == nil {
				removeErr = fmt.Errorf("remove connection: %w", err)
			}
		}
	}
	var closeErr error
	sessionClosed := true
	if c.SessionID() != "" {
		sessionClosed = false
		ctx, cancel := context.WithTimeout(context.Background(), c.opts.CleanupTimeout)
		_, err := c.closeSessionWithTimeout(ctx, c.opts.CleanupTimeout, "ctl cleanup")
		cancel()
		if err != nil {
			if isClosedError(err) {
				c.mu.Lock()
				c.sessionID = ""
				c.instance = nil
				c.connections = make(map[string]*ctlConnection)
				c.mu.Unlock()
				c.stopAllStreams()
				c.closeUDPAndWait()
				sessionClosed = true
			} else {
				closeErr = fmt.Errorf("close session: %w", err)
			}
		} else {
			sessionClosed = true
		}
	}
	if closeErr != nil {
		return errors.Join(removeErr, closeErr)
	}
	// A successful session.close also closes the session's connections on the
	// daemon node, so it subsumes an earlier connection.remove failure.
	if sessionClosed {
		return nil
	}
	return removeErr
}

func isClosedError(err error) bool {
	perr, ok := proto.AsError(err)
	if !ok || perr == nil {
		return false
	}
	return perr.Code == proto.ErrorCodeUnknownSession || perr.Code == proto.ErrorCodeUnknownInstance
}

func (c *Client) requestTimeout() time.Duration {
	if c == nil || c.opts.RequestTimeout <= 0 {
		return DefaultRequestTimeout
	}
	return c.opts.RequestTimeout
}

func (c *Client) observeEvent(msg *proto.Message) {
	if msg == nil || !msg.Type.IsEvent() {
		return
	}
	switch msg.Type {
	case proto.TypeEventInstanceLost:
		payload, ok := msg.Payload.(*proto.EventInstanceLost)
		if !ok || payload == nil {
			return
		}
		c.mu.Lock()
		instance := cloneInstance(c.instance)
		sessionID := c.sessionID
		c.mu.Unlock()
		if instance != nil && payload.InstanceID != instance.InstanceID {
			return
		}
		if instance == nil && (sessionID == "" || (msg.SessionID != "" && msg.SessionID != sessionID)) {
			return
		}
		code := payload.Code
		if code == "" {
			code = proto.ErrorCodeNodeUnavailable
		}
		message := strings.TrimSpace(payload.Message)
		if message == "" {
			message = fmt.Sprintf("instance %q lost", payload.InstanceID)
		}
		c.reportFailure(fmt.Errorf("ctl: event.instance_lost %q: %w", payload.InstanceID,
			&proto.Error{Code: code, Message: message}))
	case proto.TypeEventParamChanged:
		c.observeParamChanged(msg)
		return
	case proto.TypeEventStreamState:
		payload, ok := msg.Payload.(*proto.EventStreamState)
		if !ok || payload == nil || payload.State != proto.StreamFailed {
			return
		}
		c.mu.Lock()
		_, active := c.streams[payload.StreamID]
		if !active {
			for _, conn := range c.connections {
				if conn.info.StreamID == payload.StreamID {
					active = true
					break
				}
			}
		}
		c.mu.Unlock()
		if !active {
			return
		}
		var cause error
		if payload.Error != nil {
			cause = payload.Error
		} else {
			cause = protoError(proto.ErrorCodeNodeUnavailable, "stream %d failed", payload.StreamID)
		}
		c.reportFailure(fmt.Errorf("ctl: event.stream_state stream %d failed: %w", payload.StreamID, cause))
	}
}

func (c *Client) observeParamChanged(msg *proto.Message) {
	if msg == nil {
		return
	}
	payload, ok := msg.Payload.(*proto.EventParamChanged)
	if !ok || payload == nil {
		return
	}
	c.mu.Lock()
	sessionID := c.sessionID
	instance := c.instance
	var instanceID string
	if instance != nil {
		instanceID = instance.InstanceID
	}
	c.mu.Unlock()
	if msg.SessionID != "" && sessionID != "" && msg.SessionID != sessionID {
		return
	}
	if instanceID != "" && payload.InstanceID != "" && payload.InstanceID != instanceID {
		return
	}
	if c.opts.ParamChanged != nil {
		c.opts.ParamChanged(cloneEventParamChanged(payload))
	}
	if c.paramChanges != nil {
		select {
		case c.paramChanges <- cloneEventParamChanged(payload):
		default:
		}
	}
}

func (c *Client) reportFailure(err error) {
	if err == nil {
		return
	}
	select {
	case c.failures <- err:
	default:
	}
}

func protoError(code proto.ErrorCode, format string, args ...any) *proto.Error {
	return &proto.Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

func cloneConfig(cfg config.CtlConfig) config.CtlConfig {
	return cfg
}

func cloneEndpoint(endpoint *proto.UDPEndpoint) *proto.UDPEndpoint {
	if endpoint == nil {
		return nil
	}
	copied := *endpoint
	return &copied
}

func cloneTarget(target *proto.InstanceTarget) *proto.InstanceTarget {
	if target == nil {
		return nil
	}
	copied := *target
	if target.Environment != nil {
		env := *target.Environment
		copied.Environment = &env
	}
	return &copied
}

func cloneInstance(info *proto.InstanceInfo) *proto.InstanceInfo {
	if info == nil {
		return nil
	}
	copied := *info
	copied.UDPEndpoint = cloneEndpoint(info.UDPEndpoint)
	if info.Environment != nil {
		env := *info.Environment
		copied.Environment = &env
	}
	return &copied
}

func cloneEventParamChanged(event *proto.EventParamChanged) *proto.EventParamChanged {
	if event == nil {
		return nil
	}
	copied := *event
	if event.Index != nil {
		index := *event.Index
		copied.Index = &index
	}
	return &copied
}

func cloneConnection(info *proto.ConnectionInfo) *proto.ConnectionInfo {
	if info == nil {
		return nil
	}
	copied := *info
	return &copied
}

func cloneSessionCreated(created *proto.SessionCreated) *proto.SessionCreated {
	if created == nil {
		return nil
	}
	copied := *created
	return &copied
}
