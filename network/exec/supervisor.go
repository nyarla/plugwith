package exec

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/proto"
	"github.com/nyarla/plugwith/network/transport"
)

// Supervisor is a running execution-node supervisor control connection.
type Supervisor struct {
	cfg          config.ExecConfig
	opts         Options
	conn         *transport.Conn
	nodeID       string
	centralID    string
	capabilities []string
	catalog      []proto.CatalogEntry

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	hbErrCh chan error
	done    chan struct{}

	mu          sync.Mutex
	terminalErr error

	stateMu        sync.Mutex
	registered     bool
	closing        bool
	instance       *managedInstance
	nextInstanceID uint64
	workerWG       sync.WaitGroup
}

// Start connects to the configured central node, registers with hello, and
// starts the heartbeat and event loops. The ctx governs the supervisor
// lifetime: cancelling it performs a clean shutdown, as does Close. Dial and
// hello registration are additionally bounded by ConnectTimeout and
// RequestTimeout. On failure Start cleans up the connection before returning.
func Start(ctx context.Context, cfg config.ExecConfig, opts Options) (*Supervisor, error) {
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
	catalog, err := BuildCatalog(cfg.PluginPaths)
	if err != nil {
		return nil, err
	}

	lifeCtx, cancel := context.WithCancel(ctx)

	capabilities := catalogCapabilities(catalog)
	s := &Supervisor{
		cfg:          cloneConfig(cfg),
		opts:         resolved,
		capabilities: capabilities,
		catalog:      cloneCatalog(catalog),
		ctx:          lifeCtx,
		cancel:       cancel,
		hbErrCh:      make(chan error, 1),
		done:         make(chan struct{}),
	}

	dialCtx, dialCancel := context.WithTimeout(lifeCtx, resolved.ConnectTimeout)
	conn, err := transport.Dial(dialCtx, cfg.CentralURL, transport.ClientOptions{
		Handler:         s.handleRequest,
		EventBuffer:     resolved.EventBuffer,
		MaxMessageBytes: resolved.MaxMessageBytes,
		WriteTimeout:    resolved.WriteTimeout,
		IDPrefix:        resolved.IDPrefix,
	})
	dialCancel()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("exec: connect central: %w", err)
	}
	s.stateMu.Lock()
	s.conn = conn
	s.stateMu.Unlock()

	hello := &proto.Hello{
		Role:         proto.RoleExec,
		Name:         cfg.NodeID,
		Capabilities: capabilities,
		Catalog:      cloneCatalog(catalog),
	}

	reqCtx, reqCancel := context.WithTimeout(lifeCtx, resolved.RequestTimeout)
	msg, err := conn.Request(reqCtx, proto.TypeHello, "", hello)
	reqCancel()
	if err != nil {
		cancel()
		_ = conn.Close()
		return nil, fmt.Errorf("%w: %w", ErrRegistration, err)
	}
	welcome, ok := msg.Result.(*proto.Welcome)
	if !ok || welcome == nil {
		cancel()
		_ = conn.Close()
		return nil, fmt.Errorf("%w: unexpected welcome result %T", ErrRegistration, msg.Result)
	}
	s.nodeID = welcome.NodeID
	s.centralID = welcome.CentralID
	s.stateMu.Lock()
	s.registered = true
	s.stateMu.Unlock()

	s.wg.Add(2)
	go s.drainEvents()
	go s.heartbeatLoop()
	go s.monitor()
	return s, nil
}

// Run starts a supervisor and blocks until it terminates. A clean shutdown
// caused by cancelling ctx or calling Close returns nil; connection loss and
// heartbeat failure return the corresponding error.
func Run(ctx context.Context, cfg config.ExecConfig, opts Options) error {
	supervisor, err := Start(ctx, cfg, opts)
	if err != nil {
		return err
	}
	<-supervisor.Done()
	return supervisor.Err()
}

// Done is closed after the supervisor has terminated and released its
// connection and goroutines.
func (s *Supervisor) Done() <-chan struct{} {
	if s == nil {
		ch := make(chan struct{})
		close(ch)
		return ch
	}
	return s.done
}

// Err returns the terminal error after Done is closed. It returns nil for a
// clean Close or parent context cancellation, and nil while running.
func (s *Supervisor) Err() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.terminalErr
}

// NodeID returns the node ID assigned by the central node in welcome.
func (s *Supervisor) NodeID() string {
	if s == nil {
		return ""
	}
	return s.nodeID
}

// CentralID returns the central node ID reported in welcome, if any.
func (s *Supervisor) CentralID() string {
	if s == nil {
		return ""
	}
	return s.centralID
}

// Catalog returns a copy of the published plugin catalog.
func (s *Supervisor) Catalog() []proto.CatalogEntry {
	if s == nil {
		return nil
	}
	return cloneCatalog(s.catalog)
}

// Capabilities returns a copy of the capabilities published in hello.
func (s *Supervisor) Capabilities() []string {
	if s == nil {
		return nil
	}
	return append([]string(nil), s.capabilities...)
}

// Config returns a copy of the supervisor configuration.
func (s *Supervisor) Config() config.ExecConfig {
	if s == nil {
		return config.ExecConfig{}
	}
	return cloneConfig(s.cfg)
}

// Wait waits until the supervisor terminates or ctx is done. It returns the
// terminal supervisor error after Done closes, or ctx's error if it is
// cancelled first.
func (s *Supervisor) Wait(ctx context.Context) error {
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

// Close requests a clean supervisor shutdown and waits for completion. It is
// idempotent. It returns the terminal error if the connection had already
// failed before shutdown completed.
func (s *Supervisor) Close() error {
	if s == nil {
		return nil
	}
	s.cancel()
	<-s.done
	return s.Err()
}

func (s *Supervisor) monitor() {
	defer close(s.done)
	err := s.waitCause()
	s.mu.Lock()
	s.terminalErr = err
	s.mu.Unlock()

	s.cancel()
	_ = s.conn.Close()
	s.shutdownInstances()
	s.wg.Wait()
}

func (s *Supervisor) waitCause() error {
	select {
	case <-s.ctx.Done():
		return nil
	case err := <-s.hbErrCh:
		return err
	case <-s.conn.Done():
		if err := s.conn.Err(); err != nil {
			return err
		}
		return transport.ErrDisconnected
	}
}

func (s *Supervisor) drainEvents() {
	defer s.wg.Done()
	for msg := range s.conn.Events() {
		if s.opts.Events != nil {
			s.opts.Events(msg)
		}
	}
}

func (s *Supervisor) heartbeatLoop() {
	defer s.wg.Done()
	ticker := time.NewTicker(s.opts.HeartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
		}
		err := s.sendHeartbeat()
		if err == nil {
			continue
		}
		if s.ctx.Err() != nil {
			return
		}
		select {
		case s.hbErrCh <- err:
		default:
		}
		return
	}
}

func (s *Supervisor) sendHeartbeat() error {
	msg, err := s.conn.RequestWithTimeout(
		s.ctx,
		s.opts.HeartbeatTimeout,
		proto.TypeHeartbeat,
		"",
		&proto.Heartbeat{NodeID: s.nodeID},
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
