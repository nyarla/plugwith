package transport

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// ClientOptions configures Dial and the resulting connection.
type ClientOptions struct {
	// Handler handles requests initiated by the server.
	Handler RequestHandler
	// ConnHandler handles requests initiated by the server with access to the
	// connection. When set, it takes precedence over Handler.
	ConnHandler ConnRequestHandler
	// EventBuffer is the capacity of Conn.Events. When full, the receive loop
	// waits and applies backpressure instead of dropping events. Zero uses the default.
	EventBuffer int
	// MaxMessageBytes is the maximum received message size. Zero uses the default.
	MaxMessageBytes int64
	// WriteTimeout bounds writes not already bounded by the caller context.
	WriteTimeout time.Duration
	// IDPrefix is prepended to generated message IDs.
	IDPrefix string
}

// ServerOptions configures a Server and its accepted connections.
type ServerOptions struct {
	// Path is the accepted WebSocket endpoint path. Empty uses DefaultPath.
	Path string
	// Handler handles requests initiated by clients.
	Handler RequestHandler
	// ConnHandler handles requests initiated by clients with access to the
	// connection. When set, it takes precedence over Handler.
	ConnHandler ConnRequestHandler
	// EventBuffer is the capacity of each Conn.Events. When full, the receive
	// loop waits and applies backpressure instead of dropping events. Zero uses the default.
	EventBuffer int
	// MaxMessageBytes is the maximum received message size. Zero uses the default.
	MaxMessageBytes int64
	// WriteTimeout bounds response writes not already bounded by a deadline.
	WriteTimeout time.Duration
	// IDPrefix is prepended to generated message IDs.
	IDPrefix string
	// OnConn is called after a connection is accepted and its read loop starts.
	OnConn func(*Conn)
	// OriginPatterns configures the WebSocket origin allowlist.
	OriginPatterns []string
	// InsecureSkipVerify disables WebSocket origin verification.
	InsecureSkipVerify bool
}

// Dial opens a control-plane WebSocket connection to rawURL.
func Dial(ctx context.Context, rawURL string, opts ClientOptions) (*Conn, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ws, resp, err := websocket.Dial(ctx, rawURL, nil)
	if err != nil {
		if resp != nil {
			return nil, fmt.Errorf("transport: dial %s: %w (status %s)", rawURL, err, resp.Status)
		}
		return nil, fmt.Errorf("transport: dial %s: %w", rawURL, err)
	}
	c := newConn(ws, connConfig{
		handler:         opts.Handler,
		connHandler:     opts.ConnHandler,
		eventBuffer:     opts.EventBuffer,
		maxMessageBytes: opts.MaxMessageBytes,
		writeTimeout:    opts.WriteTimeout,
		idPrefix:        opts.IDPrefix,
	})
	c.start()
	return c, nil
}

// Server accepts control-plane WebSocket connections on DefaultPath.
type Server struct {
	opts ServerOptions

	mu         sync.Mutex
	httpServer *http.Server
	conns      map[*Conn]struct{}
}

// NewServer creates a Server. Zero-valued options use transport defaults.
func NewServer(opts ServerOptions) *Server {
	return &Server{
		opts:  opts,
		conns: make(map[*Conn]struct{}),
	}
}

// ServeHTTP accepts a WebSocket connection on DefaultPath.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := s.opts.Path
	if path == "" {
		path = DefaultPath
	}
	if r.URL.Path != path {
		http.NotFound(w, r)
		return
	}
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		OriginPatterns:     s.opts.OriginPatterns,
		InsecureSkipVerify: s.opts.InsecureSkipVerify,
	})
	if err != nil {
		return
	}

	var c *Conn
	c = newConn(ws, connConfig{
		handler:         s.opts.Handler,
		connHandler:     s.opts.ConnHandler,
		eventBuffer:     s.opts.EventBuffer,
		maxMessageBytes: s.opts.MaxMessageBytes,
		writeTimeout:    s.opts.WriteTimeout,
		idPrefix:        s.opts.IDPrefix,
		onClose: func() {
			s.removeConn(c)
		},
	})
	s.addConn(c)
	c.start()
	if s.opts.OnConn != nil {
		s.opts.OnConn(c)
	}
}

func (s *Server) addConn(c *Conn) {
	s.mu.Lock()
	s.conns[c] = struct{}{}
	s.mu.Unlock()
}

func (s *Server) removeConn(c *Conn) {
	s.mu.Lock()
	delete(s.conns, c)
	s.mu.Unlock()
}

func (s *Server) snapshotConns() []*Conn {
	s.mu.Lock()
	defer s.mu.Unlock()
	conns := make([]*Conn, 0, len(s.conns))
	for c := range s.conns {
		conns = append(conns, c)
	}
	return conns
}

func (s *Server) closeConns() {
	conns := s.snapshotConns()
	var wg sync.WaitGroup
	wg.Add(len(conns))
	for _, c := range conns {
		go func(c *Conn) {
			defer wg.Done()
			_ = c.Close()
		}(c)
	}
	wg.Wait()
}

// Serve runs the HTTP/WebSocket server on ln until ctx is cancelled, the
// listener fails, or Shutdown is called. Cancelling ctx closes the listener
// and all active control connections.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	if ctx == nil {
		ctx = context.Background()
	}
	httpSrv := &http.Server{Handler: s}
	s.mu.Lock()
	s.httpServer = httpSrv
	s.mu.Unlock()

	serveDone := make(chan struct{})
	watcherDone := make(chan struct{})
	go func() {
		defer close(watcherDone)
		select {
		case <-ctx.Done():
			_ = httpSrv.Close()
			s.closeConns()
		case <-serveDone:
		}
	}()

	err := httpSrv.Serve(ln)
	close(serveDone)
	<-watcherDone
	s.closeConns()

	s.mu.Lock()
	if s.httpServer == httpSrv {
		s.httpServer = nil
	}
	s.mu.Unlock()

	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Shutdown stops the listener and closes all active control connections.
func (s *Server) Shutdown(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.Lock()
	httpSrv := s.httpServer
	s.mu.Unlock()

	var err error
	if httpSrv != nil {
		err = httpSrv.Shutdown(ctx)
	}
	s.closeConns()
	return err
}
