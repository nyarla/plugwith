// Package daemon implements the network PoC daemon-node WebSocket server,
// node registration, liveness monitoring, and node messaging.
package daemon

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nyarla/plugwith/logging"
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/proto"
	"github.com/nyarla/plugwith/network/transport"
)

const (
	// DefaultDaemonID is the daemon-node ID reported in welcome results.
	DefaultDaemonID = "daemon-1"

	// DefaultNodeIDPrefix is the prefix for node IDs assigned to registered
	// connections.
	DefaultNodeIDPrefix = "node-"

	// DefaultIDPrefix is the default prefix for daemon-originated control
	// message IDs.
	DefaultIDPrefix = "daemon-"

	// DefaultHeartbeatTimeout is the default time without a heartbeat after
	// which a registered node is considered dead and disconnected.
	DefaultHeartbeatTimeout = 5 * time.Second

	// DefaultRequestTimeout is the default timeout for requests forwarded by the
	// daemon node to agents.
	DefaultRequestTimeout = 20 * time.Second

	// DefaultCleanupTimeout is the default timeout for best-effort cleanup
	// requests sent to agents after an ambiguous failure.
	DefaultCleanupTimeout = 15 * time.Second

	// DefaultSessionIDPrefix is the prefix for session IDs assigned by the
	// daemon node.
	DefaultSessionIDPrefix = "s-"

	// DefaultInstanceIDPrefix is the prefix for instance IDs assigned by the
	// daemon node.
	DefaultInstanceIDPrefix = "inst-"

	// DefaultConnectionIDPrefix is the prefix for connection IDs assigned by
	// the daemon node.
	DefaultConnectionIDPrefix = "conn-"
)

var (
	// ErrInvalidOptions reports invalid daemon-node options.
	ErrInvalidOptions = errors.New("daemon: invalid options")

	// ErrUnknownNode reports that no connected node has the requested ID.
	ErrUnknownNode = errors.New("daemon: unknown node")

	// ErrNodeDisconnected reports that the target node's connection has ended.
	ErrNodeDisconnected = errors.New("daemon: node disconnected")

	// ErrAlreadyServing reports that Serve was called on a server that was
	// already started.
	ErrAlreadyServing = errors.New("daemon: server already started")
)

// NodeRequestHandler handles a registered node's request other than hello and
// heartbeat. The node is a snapshot captured when the request was received.
type NodeRequestHandler func(ctx context.Context, node Node, req *proto.Message) (any, *proto.Error)

// Options configures the daemon-node server. Zero-valued durations, buffers,
// and prefixes use package defaults; negative values are rejected.
type Options struct {
	// DaemonID is the daemon-node ID returned in welcome results.
	DaemonID string
	// NodeIDPrefix is prepended to assigned node IDs.
	NodeIDPrefix string
	// HeartbeatTimeout is the maximum time without a heartbeat before a node
	// is disconnected and removed.
	HeartbeatTimeout time.Duration
	// IDPrefix is prepended to daemon-originated message IDs.
	IDPrefix string
	// Handler handles registered-node requests other than hello/heartbeat.
	// Nil leaves the transport default (unsupported_message responses).
	Handler NodeRequestHandler
	// Events receives events sent by nodes in order, along with the source
	// node ID (empty while unregistered). Nil drains and discards them.
	Events func(nodeID string, msg *proto.Message)
	// EventBuffer is the capacity of each connection's event queue.
	EventBuffer int
	// MaxMessageBytes is the maximum received control message size.
	MaxMessageBytes int64
	// WriteTimeout bounds transport frame writes.
	WriteTimeout time.Duration
	// RequestTimeout bounds requests forwarded from the daemon node to
	// agents.
	RequestTimeout time.Duration
	// CleanupTimeout bounds best-effort session cleanup requests sent after an
	// ambiguous instance-create failure.
	CleanupTimeout time.Duration
	// SessionIDPrefix is prepended to session IDs. Empty uses
	// DefaultSessionIDPrefix.
	SessionIDPrefix string
	// InstanceIDPrefix is prepended to daemon-assigned instance IDs. Empty uses
	// DefaultInstanceIDPrefix.
	InstanceIDPrefix string
	// ConnectionIDPrefix is prepended to connection IDs. Empty uses
	// DefaultConnectionIDPrefix.
	ConnectionIDPrefix string
	// Audio is the fixed PoC audio configuration used to validate sessions and
	// instance requests. A zero AudioConfig uses the default audio config in
	// NewServer and Start uses the DaemonConfig audio settings when zero.
	Audio config.AudioConfig
	// Logger receives leveled daemon diagnostics. Nil discards all output.
	Logger *logging.Logger
}

func resolveOptions(opts Options) (Options, error) {
	if opts.HeartbeatTimeout < 0 {
		return Options{}, fmt.Errorf("%w: heartbeat timeout must not be negative", ErrInvalidOptions)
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
	if opts.RequestTimeout < 0 {
		return Options{}, fmt.Errorf("%w: request timeout must not be negative", ErrInvalidOptions)
	}
	if opts.CleanupTimeout < 0 {
		return Options{}, fmt.Errorf("%w: cleanup timeout must not be negative", ErrInvalidOptions)
	}
	if opts.Audio == (config.AudioConfig{}) {
		opts.Audio = config.DefaultAudioConfig()
	} else if err := opts.Audio.Validate(); err != nil {
		return Options{}, fmt.Errorf("%w: audio: %w", ErrInvalidOptions, err)
	}
	if opts.DaemonID == "" {
		opts.DaemonID = DefaultDaemonID
	}
	if opts.NodeIDPrefix == "" {
		opts.NodeIDPrefix = DefaultNodeIDPrefix
	}
	if opts.IDPrefix == "" {
		opts.IDPrefix = DefaultIDPrefix
	}
	if opts.HeartbeatTimeout == 0 {
		opts.HeartbeatTimeout = DefaultHeartbeatTimeout
	}
	if opts.RequestTimeout == 0 {
		opts.RequestTimeout = DefaultRequestTimeout
	}
	if opts.CleanupTimeout == 0 {
		opts.CleanupTimeout = DefaultCleanupTimeout
	}
	if opts.SessionIDPrefix == "" {
		opts.SessionIDPrefix = DefaultSessionIDPrefix
	}
	if opts.InstanceIDPrefix == "" {
		opts.InstanceIDPrefix = DefaultInstanceIDPrefix
	}
	if opts.ConnectionIDPrefix == "" {
		opts.ConnectionIDPrefix = DefaultConnectionIDPrefix
	}
	return opts, nil
}

// Node is a snapshot of a registered node's hello metadata and liveness.
type Node struct {
	ID           string
	Role         proto.NodeRole
	Name         string
	Capabilities []string
	UDPEndpoint  *proto.UDPEndpoint
	Catalog      []proto.CatalogEntry
	ConnectedAt  time.Time
	LastSeen     time.Time
}

// Server is a daemon-node WebSocket server tracking registered nodes.
type Server struct {
	opts      Options
	transport *transport.Server

	mu          sync.Mutex
	started     bool
	stopping    bool
	ctx         context.Context
	cancel      context.CancelFunc
	done        chan struct{}
	addr        string
	terminalErr error
	nextNodeID  uint64
	nodes       map[string]*nodeState
	byConn      map[*transport.Conn]*nodeState
	watchWG     sync.WaitGroup

	sessionMu          sync.Mutex
	sessions           map[string]*sessionState
	connections        map[string]*connectionState
	streamConnections  map[uint64]string
	streamReservations map[uint64]struct{}
	nextSessionID      uint64
	nextInstanceID     uint64
	nextConnectionID   uint64
	nextStreamID       uint64
}

// NewServer creates a daemon-node server with resolved options. The returned
// server is not serving until Serve or Start is called.
func NewServer(opts Options) (*Server, error) {
	resolved, err := resolveOptions(opts)
	if err != nil {
		return nil, err
	}
	s := &Server{
		opts:               resolved,
		done:               make(chan struct{}),
		nodes:              make(map[string]*nodeState),
		byConn:             make(map[*transport.Conn]*nodeState),
		sessions:           make(map[string]*sessionState),
		connections:        make(map[string]*connectionState),
		streamConnections:  make(map[uint64]string),
		streamReservations: make(map[uint64]struct{}),
	}
	s.transport = transport.NewServer(transport.ServerOptions{
		ConnHandler:     s.handleConnRequest,
		EventBuffer:     resolved.EventBuffer,
		MaxMessageBytes: resolved.MaxMessageBytes,
		WriteTimeout:    resolved.WriteTimeout,
		IDPrefix:        resolved.IDPrefix,
		OnConn:          s.handleConn,
	})
	return s, nil
}

// Start validates cfg, binds its listen address, and starts serving in the
// background. Cancelling ctx or calling Close performs a clean shutdown.
func Start(ctx context.Context, cfg config.DaemonConfig, opts Options) (*Server, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	opts.Logger.Debugf("starting daemon: listen=%s daemon-id=%s audio=%dHz/%dch/%dfpp",
		cfg.ListenAddr, opts.DaemonID, cfg.Audio.SampleRate, cfg.Audio.Channels, cfg.Audio.FramesPerPacket)
	if err := cfg.Validate(); err != nil {
		opts.Logger.Errorf("cannot start daemon: %v", err)
		return nil, err
	}
	if opts.Audio == (config.AudioConfig{}) {
		opts.Audio = cfg.Audio
	}
	s, err := NewServer(opts)
	if err != nil {
		opts.Logger.Errorf("cannot start daemon: %v", err)
		return nil, err
	}
	ln, err := net.Listen("tcp", cfg.ListenAddr)
	if err != nil {
		err = fmt.Errorf("daemon: listen %s: %w", cfg.ListenAddr, err)
		opts.Logger.Errorf("%v", err)
		return nil, err
	}
	lifeCtx, err := s.initServe(ctx, ln)
	if err != nil {
		_ = ln.Close()
		s.logErrorf("%v", err)
		return nil, err
	}
	go func() {
		_ = s.runServe(lifeCtx, ln)
	}()
	return s, nil
}

// Run starts the daemon server and blocks until it stops. A clean shutdown
// caused by cancelling ctx or calling Close returns nil.
func Run(ctx context.Context, cfg config.DaemonConfig, opts Options) error {
	s, err := Start(ctx, cfg, opts)
	if err != nil {
		return err
	}
	<-s.Done()
	return s.Err()
}

// Serve runs the daemon server on ln and blocks until ctx is cancelled,
// Close is called, or the listener fails. Cancelling ctx closes the listener
// and all active control connections.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if ln == nil {
		err := errors.New("daemon: listener is required")
		s.logErrorf("%v", err)
		return err
	}
	lifeCtx, err := s.initServe(ctx, ln)
	if err != nil {
		s.logErrorf("%v", err)
		return err
	}
	return s.runServe(lifeCtx, ln)
}

func (s *Server) initServe(ctx context.Context, ln net.Listener) (context.Context, error) {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return nil, ErrAlreadyServing
	}
	s.started = true
	s.addr = ln.Addr().String()
	addr := s.addr
	lifeCtx, cancel := context.WithCancel(ctx)
	s.ctx = lifeCtx
	s.cancel = cancel
	s.mu.Unlock()
	s.logInfof("daemon listening on %s (%s)", addr, "ws://"+addr+transport.DefaultPath)
	s.logDebugf("daemon ready: id=%s heartbeat-timeout=%s request-timeout=%s cleanup-timeout=%s",
		s.opts.DaemonID, s.opts.HeartbeatTimeout, s.opts.RequestTimeout, s.opts.CleanupTimeout)
	return lifeCtx, nil
}

func (s *Server) runServe(lifeCtx context.Context, ln net.Listener) error {
	s.watchWG.Add(1)
	go func() {
		defer s.watchWG.Done()
		s.sweepLoop(lifeCtx)
	}()

	err := s.transport.Serve(lifeCtx, ln)
	if lifeCtx.Err() != nil {
		err = nil
	}
	s.mu.Lock()
	s.stopping = true
	s.terminalErr = err
	s.mu.Unlock()
	if err != nil {
		s.logErrorf("daemon server stopped with error: %v", err)
	} else {
		s.logInfof("daemon server stopped")
	}
	s.logDebugf("daemon shutdown: waiting for watchers")
	s.cancel()
	s.watchWG.Wait()
	close(s.done)
	return err
}

// Addr returns the bound listener address after Start or Serve begins.
func (s *Server) Addr() string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.addr
}

// URL returns the control-plane WebSocket URL for the bound listener.
func (s *Server) URL() string {
	addr := s.Addr()
	if addr == "" {
		return ""
	}
	return "ws://" + addr + transport.DefaultPath
}

// Done is closed after the server has stopped and released its connections.
func (s *Server) Done() <-chan struct{} {
	if s == nil {
		ch := make(chan struct{})
		close(ch)
		return ch
	}
	return s.done
}

// Err returns the terminal server error after Done is closed. It returns nil
// for a clean Close or parent context cancellation, and nil while running.
func (s *Server) Err() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.terminalErr
}

// Wait waits until the server terminates or ctx is done.
func (s *Server) Wait(ctx context.Context) error {
	if s == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-s.done:
		return s.Err()
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close requests a clean shutdown and waits for completion. It is idempotent.
// It returns the terminal error if the server had already failed.
func (s *Server) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	started := s.started
	cancel := s.cancel
	s.mu.Unlock()
	if !started {
		return nil
	}
	s.logDebugf("daemon shutdown requested")
	cancel()
	<-s.done
	return s.Err()
}

// Nodes returns snapshots of all registered nodes in registration order.
func (s *Server) Nodes() []Node {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	states := make([]*nodeState, 0, len(s.nodes))
	for _, st := range s.nodes {
		states = append(states, st)
	}
	sort.Slice(states, func(i, j int) bool {
		return states[i].seq < states[j].seq
	})
	out := make([]Node, 0, len(states))
	for _, st := range states {
		out = append(out, st.snapshotLocked())
	}
	return out
}

// Node returns a snapshot of the registered node with id.
func (s *Server) Node(id string) (Node, bool) {
	if s == nil {
		return Node{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.nodes[id]
	if st == nil {
		return Node{}, false
	}
	return st.snapshotLocked(), true
}

// Request sends a request to the registered node and waits for its response.
// A failed protocol response is returned as *proto.Error. An unknown node
// returns ErrUnknownNode; a node whose connection ended returns
// ErrNodeDisconnected (wrapping transport.ErrDisconnected when the send fails).
func (s *Server) Request(ctx context.Context, nodeID string, typ proto.MessageType, sessionID string, payload any) (*proto.Message, error) {
	s.logDebugf("sending request: node=%s type=%s session=%q", nodeID, typ, sessionID)
	st, err := s.connectedNode(nodeID)
	if err != nil {
		s.logDebugf("request not sent: node=%s type=%s: %v", nodeID, typ, err)
		return nil, err
	}
	msg, err := st.conn.Request(ctx, typ, sessionID, payload)
	if err != nil {
		if errors.Is(err, transport.ErrDisconnected) {
			err = fmt.Errorf("%w: %s: %w", ErrNodeDisconnected, nodeID, err)
		}
		s.logDebugf("request failed: node=%s type=%s session=%q: %v", nodeID, typ, sessionID, err)
		return nil, err
	}
	s.logDebugf("request completed: node=%s type=%s session=%q", nodeID, typ, sessionID)
	return msg, nil
}

// SendEvent sends an event to the registered node. An unknown node returns
// ErrUnknownNode; a disconnected node returns ErrNodeDisconnected.
func (s *Server) SendEvent(ctx context.Context, nodeID string, typ proto.MessageType, sessionID string, payload any) error {
	s.logDebugf("sending event: node=%s type=%s session=%q", nodeID, typ, sessionID)
	st, err := s.connectedNode(nodeID)
	if err != nil {
		s.logDebugf("event not sent: node=%s type=%s: %v", nodeID, typ, err)
		return err
	}
	if err := st.conn.SendEvent(ctx, typ, sessionID, payload); err != nil {
		if errors.Is(err, transport.ErrDisconnected) {
			err = fmt.Errorf("%w: %s: %w", ErrNodeDisconnected, nodeID, err)
		}
		s.logDebugf("event failed: node=%s type=%s session=%q: %v", nodeID, typ, sessionID, err)
		return err
	}
	s.logDebugf("event sent: node=%s type=%s session=%q", nodeID, typ, sessionID)
	return nil
}

func (s *Server) connectedNode(nodeID string) (*nodeState, error) {
	if strings.TrimSpace(nodeID) == "" {
		return nil, fmt.Errorf("%w: empty node id", ErrUnknownNode)
	}
	s.mu.Lock()
	st := s.nodes[nodeID]
	s.mu.Unlock()
	if st == nil {
		return nil, fmt.Errorf("%w: %s", ErrUnknownNode, nodeID)
	}
	select {
	case <-st.conn.Done():
		return nil, fmt.Errorf("%w: %s", ErrNodeDisconnected, nodeID)
	default:
		return st, nil
	}
}

func (s *Server) sweepLoop(ctx context.Context) {
	interval := s.opts.HeartbeatTimeout / 4
	if interval < time.Millisecond {
		interval = time.Millisecond
	}
	if interval > 250*time.Millisecond {
		interval = 250 * time.Millisecond
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		now := time.Now()
		s.mu.Lock()
		var expired []*nodeState
		for _, st := range s.nodes {
			if st.expiring || now.Sub(st.lastSeen) <= s.opts.HeartbeatTimeout {
				continue
			}
			st.expiring = true
			expired = append(expired, st)
		}
		s.mu.Unlock()
		for _, st := range expired {
			s.logWarnf("node %s heartbeat timed out after %s", st.id, s.opts.HeartbeatTimeout)
			go func(conn *transport.Conn) {
				_ = conn.Close()
			}(st.conn)
		}
	}
}

func (s *Server) handleConn(conn *transport.Conn) {
	s.mu.Lock()
	if s.stopping {
		s.mu.Unlock()
		s.logWarnf("rejecting control connection while daemon is shutting down")
		go func() { _ = conn.Close() }()
		return
	}
	s.watchWG.Add(1)
	s.mu.Unlock()
	s.logInfof("control connection accepted")
	s.logDebugf("tracking control connection")

	go s.drainConnEvents(conn)
	go func() {
		defer s.watchWG.Done()
		<-conn.Done()
		if st := s.removeConn(conn); st != nil {
			s.logInfof("node %s disconnected: role=%s name=%q", st.id, st.role, st.name)
			if err := conn.Err(); err != nil {
				if errors.Is(err, transport.ErrDisconnected) {
					s.logDebugf("node %s transport closed: %v", st.id, err)
				} else {
					s.logWarnf("node %s connection ended with error: %v", st.id, err)
				}
			}
			s.handleNodeRemoved(st)
			return
		}
		s.logInfof("control connection closed")
		if err := conn.Err(); err != nil {
			if errors.Is(err, transport.ErrDisconnected) {
				s.logDebugf("control connection transport closed: %v", err)
			} else {
				s.logWarnf("control connection ended with error: %v", err)
			}
		}
	}()
}

func (s *Server) drainConnEvents(conn *transport.Conn) {
	nodeID := ""
	for msg := range conn.Events() {
		s.mu.Lock()
		if st := s.byConn[conn]; st != nil {
			nodeID = st.id
		}
		s.mu.Unlock()
		if msg != nil {
			s.logDebugf("event received: node=%q type=%s session=%q", nodeID, msg.Type, msg.SessionID)
		}
		s.handleNodeEvent(nodeID, msg)
		if s.opts.Events != nil {
			s.opts.Events(nodeID, msg)
		}
	}
}

func (s *Server) removeConn(conn *transport.Conn) *nodeState {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.byConn[conn]
	if st == nil {
		return nil
	}
	delete(s.byConn, conn)
	if s.nodes[st.id] == st {
		delete(s.nodes, st.id)
	}
	return st
}

func (s *Server) handleConnRequest(ctx context.Context, conn *transport.Conn, req *proto.Message) (any, *proto.Error) {
	switch req.Type {
	case proto.TypeHello, proto.TypeHeartbeat:
		s.mu.Lock()
		st := s.byConn[conn]
		nodeID := ""
		if st != nil {
			nodeID = st.id
		}
		s.mu.Unlock()
		s.logDebugf("request received: node=%q type=%s session=%q", nodeID, req.Type, req.SessionID)
		if req.Type == proto.TypeHello {
			return s.handleHello(conn, req)
		}
		return s.handleHeartbeat(conn, req)
	}

	s.mu.Lock()
	st := s.byConn[conn]
	var node Node
	if st != nil {
		node = st.snapshotLocked()
	}
	s.mu.Unlock()
	if st == nil {
		s.logWarnf("request %s rejected: hello is required", req.Type)
		return nil, &proto.Error{
			Code:    proto.ErrorCodeInvalidMessage,
			Message: fmt.Sprintf("hello is required before %s", req.Type),
		}
	}
	s.logDebugf("request received: node=%s type=%s session=%q", node.ID, req.Type, req.SessionID)
	var result any
	var perr *proto.Error
	switch req.Type {
	case proto.TypeSessionCreate:
		result, perr = s.handleSessionCreate(ctx, node, req)
	case proto.TypeSessionClose:
		result, perr = s.handleSessionClose(ctx, node, req)
	case proto.TypeInstanceCreate:
		result, perr = s.handleInstanceCreate(ctx, node, req)
	case proto.TypeInstanceDestroy:
		result, perr = s.handleInstanceDestroy(ctx, node, req)
	case proto.TypeParamList:
		result, perr = s.handleParamList(ctx, node, req)
	case proto.TypeParamGet:
		result, perr = s.handleParamGet(ctx, node, req)
	case proto.TypeParamSet:
		result, perr = s.handleParamSet(ctx, node, req)
	case proto.TypeConnectionCreate:
		result, perr = s.handleConnectionCreate(ctx, node, req)
	case proto.TypeConnectionRemove:
		result, perr = s.handleConnectionRemove(ctx, node, req)
	default:
		if s.opts.Handler == nil {
			perr = &proto.Error{
				Code:    proto.ErrorCodeUnsupportedMessage,
				Message: fmt.Sprintf("unsupported message type %q", req.Type),
			}
		} else {
			result, perr = s.opts.Handler(ctx, node, req)
		}
	}
	if perr != nil {
		s.logWarnf("request %s from node %s failed: code=%s message=%s", req.Type, node.ID, perr.Code, perr.Message)
	} else {
		s.logDebugf("request %s from node %s completed", req.Type, node.ID)
	}
	return result, perr
}

func (s *Server) handleHello(conn *transport.Conn, req *proto.Message) (any, *proto.Error) {
	hello, ok := req.Payload.(*proto.Hello)
	if !ok || hello == nil {
		s.logWarnf("hello rejected: payload is required")
		return nil, &proto.Error{Code: proto.ErrorCodeInvalidMessage, Message: "hello payload is required"}
	}
	s.mu.Lock()
	if s.stopping {
		s.mu.Unlock()
		s.logWarnf("hello rejected: daemon node is shutting down")
		return nil, &proto.Error{Code: proto.ErrorCodeNodeUnavailable, Message: "daemon node is shutting down"}
	}
	if s.byConn[conn] != nil {
		s.mu.Unlock()
		s.logWarnf("hello rejected: connection is already registered")
		return nil, &proto.Error{Code: proto.ErrorCodeInvalidMessage, Message: "connection is already registered"}
	}
	s.nextNodeID++
	id := s.opts.NodeIDPrefix + strconv.FormatUint(s.nextNodeID, 10)
	now := time.Now()
	st := &nodeState{
		id:           id,
		seq:          s.nextNodeID,
		conn:         conn,
		role:         hello.Role,
		name:         hello.Name,
		capabilities: append([]string(nil), hello.Capabilities...),
		udpEndpoint:  cloneEndpoint(hello.UDPEndpoint),
		catalog:      append([]proto.CatalogEntry(nil), hello.Catalog...),
		connectedAt:  now,
		lastSeen:     now,
	}
	s.nodes[id] = st
	s.byConn[conn] = st
	select {
	case <-conn.Done():
		delete(s.byConn, conn)
		delete(s.nodes, id)
		s.mu.Unlock()
		s.logWarnf("hello rejected: connection closed before registration completed")
		return nil, &proto.Error{
			Code:    proto.ErrorCodeNodeUnavailable,
			Message: "connection closed before registration completed",
		}
	default:
	}
	daemonID := s.opts.DaemonID
	s.mu.Unlock()

	s.logInfof("node registered: id=%s role=%s name=%q capabilities=%d catalog=%d",
		id, hello.Role, hello.Name, len(hello.Capabilities), len(hello.Catalog))
	s.logDebugf("node %s details: endpoint=%v capabilities=%v catalog=%v",
		id, hello.UDPEndpoint, hello.Capabilities, hello.Catalog)
	return &proto.Welcome{
		NodeID:   id,
		DaemonID: daemonID,
	}, nil
}

func (s *Server) handleHeartbeat(conn *transport.Conn, req *proto.Message) (any, *proto.Error) {
	hb, ok := req.Payload.(*proto.Heartbeat)
	if !ok || hb == nil {
		s.logWarnf("heartbeat rejected: payload is required")
		return nil, &proto.Error{Code: proto.ErrorCodeInvalidMessage, Message: "heartbeat payload is required"}
	}
	s.mu.Lock()
	st := s.byConn[conn]
	if st == nil {
		s.mu.Unlock()
		s.logWarnf("heartbeat rejected: hello is required")
		return nil, &proto.Error{Code: proto.ErrorCodeInvalidMessage, Message: "hello is required before heartbeat"}
	}
	if hb.NodeID != "" && hb.NodeID != st.id {
		assigned := st.id
		s.mu.Unlock()
		s.logWarnf("heartbeat rejected: nodeId %q does not match registered node %q", hb.NodeID, assigned)
		return nil, &proto.Error{
			Code:    proto.ErrorCodeInvalidMessage,
			Message: fmt.Sprintf("heartbeat nodeId %q does not match registered node %q", hb.NodeID, assigned),
		}
	}
	nodeID := st.id
	st.lastSeen = time.Now()
	s.mu.Unlock()
	s.logDebugf("heartbeat received: node=%s", nodeID)
	return &proto.HeartbeatAck{}, nil
}

func cloneEndpoint(endpoint *proto.UDPEndpoint) *proto.UDPEndpoint {
	if endpoint == nil {
		return nil
	}
	cloned := *endpoint
	return &cloned
}
