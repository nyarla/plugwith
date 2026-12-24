// Package central implements the network PoC central-node WebSocket server,
// node registration, liveness monitoring, and node messaging.
package central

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

	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/proto"
	"github.com/nyarla/plugwith/network/transport"
)

const (
	// DefaultCentralID is the central-node ID reported in welcome results.
	DefaultCentralID = "central-1"

	// DefaultNodeIDPrefix is the prefix for node IDs assigned to registered
	// connections.
	DefaultNodeIDPrefix = "node-"

	// DefaultIDPrefix is the default prefix for central-originated control
	// message IDs.
	DefaultIDPrefix = "central-"

	// DefaultHeartbeatTimeout is the default time without a heartbeat after
	// which a registered node is considered dead and disconnected.
	DefaultHeartbeatTimeout = 5 * time.Second

	// DefaultRequestTimeout is the default timeout for requests forwarded by the
	// central node to execution nodes.
	DefaultRequestTimeout = 20 * time.Second

	// DefaultCleanupTimeout is the default timeout for best-effort cleanup
	// requests sent to execution nodes after an ambiguous failure.
	DefaultCleanupTimeout = 15 * time.Second

	// DefaultSessionIDPrefix is the prefix for session IDs assigned by the
	// central node.
	DefaultSessionIDPrefix = "s-"

	// DefaultInstanceIDPrefix is the prefix for instance IDs assigned by the
	// central node.
	DefaultInstanceIDPrefix = "inst-"

	// DefaultConnectionIDPrefix is the prefix for connection IDs assigned by
	// the central node.
	DefaultConnectionIDPrefix = "conn-"
)

var (
	// ErrInvalidOptions reports invalid central-node options.
	ErrInvalidOptions = errors.New("central: invalid options")

	// ErrUnknownNode reports that no connected node has the requested ID.
	ErrUnknownNode = errors.New("central: unknown node")

	// ErrNodeDisconnected reports that the target node's connection has ended.
	ErrNodeDisconnected = errors.New("central: node disconnected")

	// ErrAlreadyServing reports that Serve was called on a server that was
	// already started.
	ErrAlreadyServing = errors.New("central: server already started")
)

// NodeRequestHandler handles a registered node's request other than hello and
// heartbeat. The node is a snapshot captured when the request was received.
type NodeRequestHandler func(ctx context.Context, node Node, req *proto.Message) (any, *proto.Error)

// Options configures the central-node server. Zero-valued durations, buffers,
// and prefixes use package defaults; negative values are rejected.
type Options struct {
	// CentralID is the central-node ID returned in welcome results.
	CentralID string
	// NodeIDPrefix is prepended to assigned node IDs.
	NodeIDPrefix string
	// HeartbeatTimeout is the maximum time without a heartbeat before a node
	// is disconnected and removed.
	HeartbeatTimeout time.Duration
	// IDPrefix is prepended to central-originated message IDs.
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
	// RequestTimeout bounds requests forwarded from the central node to
	// execution nodes.
	RequestTimeout time.Duration
	// CleanupTimeout bounds best-effort session cleanup requests sent after an
	// ambiguous instance-create failure.
	CleanupTimeout time.Duration
	// SessionIDPrefix is prepended to session IDs. Empty uses
	// DefaultSessionIDPrefix.
	SessionIDPrefix string
	// InstanceIDPrefix is prepended to central-assigned instance IDs. Empty uses
	// DefaultInstanceIDPrefix.
	InstanceIDPrefix string
	// ConnectionIDPrefix is prepended to connection IDs. Empty uses
	// DefaultConnectionIDPrefix.
	ConnectionIDPrefix string
	// Audio is the fixed PoC audio configuration used to validate sessions and
	// instance requests. A zero AudioConfig uses the default audio config in
	// NewServer and Start uses the CentralConfig audio settings when zero.
	Audio config.AudioConfig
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
	if opts.CentralID == "" {
		opts.CentralID = DefaultCentralID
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

// Server is a central-node WebSocket server tracking registered nodes.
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

// NewServer creates a central-node server with resolved options. The returned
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
func Start(ctx context.Context, cfg config.CentralConfig, opts Options) (*Server, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if opts.Audio == (config.AudioConfig{}) {
		opts.Audio = cfg.Audio
	}
	s, err := NewServer(opts)
	if err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", cfg.ListenAddr)
	if err != nil {
		return nil, fmt.Errorf("central: listen %s: %w", cfg.ListenAddr, err)
	}
	lifeCtx, err := s.initServe(ctx, ln)
	if err != nil {
		_ = ln.Close()
		return nil, err
	}
	go func() {
		_ = s.runServe(lifeCtx, ln)
	}()
	return s, nil
}

// Run starts the central server and blocks until it stops. A clean shutdown
// caused by cancelling ctx or calling Close returns nil.
func Run(ctx context.Context, cfg config.CentralConfig, opts Options) error {
	s, err := Start(ctx, cfg, opts)
	if err != nil {
		return err
	}
	<-s.Done()
	return s.Err()
}

// Serve runs the central server on ln and blocks until ctx is cancelled,
// Close is called, or the listener fails. Cancelling ctx closes the listener
// and all active control connections.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if ln == nil {
		return errors.New("central: listener is required")
	}
	lifeCtx, err := s.initServe(ctx, ln)
	if err != nil {
		return err
	}
	return s.runServe(lifeCtx, ln)
}

func (s *Server) initServe(ctx context.Context, ln net.Listener) (context.Context, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return nil, ErrAlreadyServing
	}
	s.started = true
	s.addr = ln.Addr().String()
	lifeCtx, cancel := context.WithCancel(ctx)
	s.ctx = lifeCtx
	s.cancel = cancel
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
	st, err := s.connectedNode(nodeID)
	if err != nil {
		return nil, err
	}
	msg, err := st.conn.Request(ctx, typ, sessionID, payload)
	if err != nil {
		if errors.Is(err, transport.ErrDisconnected) {
			return nil, fmt.Errorf("%w: %s: %w", ErrNodeDisconnected, nodeID, err)
		}
		return nil, err
	}
	return msg, nil
}

// SendEvent sends an event to the registered node. An unknown node returns
// ErrUnknownNode; a disconnected node returns ErrNodeDisconnected.
func (s *Server) SendEvent(ctx context.Context, nodeID string, typ proto.MessageType, sessionID string, payload any) error {
	st, err := s.connectedNode(nodeID)
	if err != nil {
		return err
	}
	if err := st.conn.SendEvent(ctx, typ, sessionID, payload); err != nil {
		if errors.Is(err, transport.ErrDisconnected) {
			return fmt.Errorf("%w: %s: %w", ErrNodeDisconnected, nodeID, err)
		}
		return err
	}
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
		go func() { _ = conn.Close() }()
		return
	}
	s.watchWG.Add(1)
	s.mu.Unlock()

	go s.drainConnEvents(conn)
	go func() {
		defer s.watchWG.Done()
		<-conn.Done()
		if st := s.removeConn(conn); st != nil {
			s.handleNodeRemoved(st)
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
	case proto.TypeHello:
		return s.handleHello(conn, req)
	case proto.TypeHeartbeat:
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
		return nil, &proto.Error{
			Code:    proto.ErrorCodeInvalidMessage,
			Message: fmt.Sprintf("hello is required before %s", req.Type),
		}
	}
	switch req.Type {
	case proto.TypeSessionCreate:
		return s.handleSessionCreate(ctx, node, req)
	case proto.TypeSessionClose:
		return s.handleSessionClose(ctx, node, req)
	case proto.TypeInstanceCreate:
		return s.handleInstanceCreate(ctx, node, req)
	case proto.TypeInstanceDestroy:
		return s.handleInstanceDestroy(ctx, node, req)
	case proto.TypeConnectionCreate:
		return s.handleConnectionCreate(ctx, node, req)
	case proto.TypeConnectionRemove:
		return s.handleConnectionRemove(ctx, node, req)
	}
	if s.opts.Handler == nil {
		return nil, &proto.Error{
			Code:    proto.ErrorCodeUnsupportedMessage,
			Message: fmt.Sprintf("unsupported message type %q", req.Type),
		}
	}
	return s.opts.Handler(ctx, node, req)
}

func (s *Server) handleHello(conn *transport.Conn, req *proto.Message) (any, *proto.Error) {
	hello, ok := req.Payload.(*proto.Hello)
	if !ok || hello == nil {
		return nil, &proto.Error{Code: proto.ErrorCodeInvalidMessage, Message: "hello payload is required"}
	}
	s.mu.Lock()
	if s.stopping {
		s.mu.Unlock()
		return nil, &proto.Error{Code: proto.ErrorCodeNodeUnavailable, Message: "central node is shutting down"}
	}
	if s.byConn[conn] != nil {
		s.mu.Unlock()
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
		return nil, &proto.Error{
			Code:    proto.ErrorCodeNodeUnavailable,
			Message: "connection closed before registration completed",
		}
	default:
	}
	centralID := s.opts.CentralID
	s.mu.Unlock()

	return &proto.Welcome{
		NodeID:    id,
		CentralID: centralID,
	}, nil
}

func (s *Server) handleHeartbeat(conn *transport.Conn, req *proto.Message) (any, *proto.Error) {
	hb, ok := req.Payload.(*proto.Heartbeat)
	if !ok || hb == nil {
		return nil, &proto.Error{Code: proto.ErrorCodeInvalidMessage, Message: "heartbeat payload is required"}
	}
	s.mu.Lock()
	st := s.byConn[conn]
	if st == nil {
		s.mu.Unlock()
		return nil, &proto.Error{Code: proto.ErrorCodeInvalidMessage, Message: "hello is required before heartbeat"}
	}
	if hb.NodeID != "" && hb.NodeID != st.id {
		assigned := st.id
		s.mu.Unlock()
		return nil, &proto.Error{
			Code:    proto.ErrorCodeInvalidMessage,
			Message: fmt.Sprintf("heartbeat nodeId %q does not match registered node %q", hb.NodeID, assigned),
		}
	}
	st.lastSeen = time.Now()
	s.mu.Unlock()
	return &proto.HeartbeatAck{}, nil
}

func cloneEndpoint(endpoint *proto.UDPEndpoint) *proto.UDPEndpoint {
	if endpoint == nil {
		return nil
	}
	cloned := *endpoint
	return &cloned
}
