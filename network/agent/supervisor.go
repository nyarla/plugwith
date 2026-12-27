package agent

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

// Supervisor is a running agent supervisor control connection.
type Supervisor struct {
	cfg          config.AgentConfig
	opts         Options
	conn         *transport.Conn
	nodeID       string
	daemonID     string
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
	pluginHostWG   sync.WaitGroup
}

// Start connects to the configured daemon node, registers with hello, and
// starts the heartbeat and event loops. The ctx governs the supervisor
// lifetime: cancelling it performs a clean shutdown, as does Close. Dial and
// hello registration are additionally bounded by ConnectTimeout and
// RequestTimeout. On failure Start cleans up the connection before returning.
func Start(ctx context.Context, cfg config.AgentConfig, opts Options) (*Supervisor, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	opts.Logger.Debugf("starting agent: daemon-url=%s node-id=%s plugin-host=%s plugins=%d audio=%dHz/%dch/%dfpp udp=%s:%d-%d",
		cfg.DaemonURL, cfg.NodeID, cfg.PluginHostPath, len(cfg.PluginPaths),
		cfg.Audio.SampleRate, cfg.Audio.Channels, cfg.Audio.FramesPerPacket,
		cfg.UDP.BindHost, cfg.UDP.PortMin, cfg.UDP.PortMax)
	if err := cfg.Validate(); err != nil {
		opts.Logger.Errorf("cannot start agent: %v", err)
		return nil, err
	}
	resolved, err := resolveOptions(opts)
	if err != nil {
		opts.Logger.Errorf("cannot start agent: %v", err)
		return nil, err
	}
	catalog, err := BuildCatalog(cfg.PluginPaths)
	if err != nil {
		opts.Logger.Errorf("cannot start agent: %v", err)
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
	s.logDebugf("catalog built: capabilities=%v plugins=%d", capabilities, len(catalog))

	s.logDebugf("connecting to daemon: url=%s timeout=%s", cfg.DaemonURL, resolved.ConnectTimeout)
	dialCtx, dialCancel := context.WithTimeout(lifeCtx, resolved.ConnectTimeout)
	conn, err := transport.Dial(dialCtx, cfg.DaemonURL, transport.ClientOptions{
		Handler:         s.handleRequest,
		EventBuffer:     resolved.EventBuffer,
		MaxMessageBytes: resolved.MaxMessageBytes,
		WriteTimeout:    resolved.WriteTimeout,
		IDPrefix:        resolved.IDPrefix,
	})
	dialCancel()
	if err != nil {
		cancel()
		err = fmt.Errorf("agent: connect daemon: %w", err)
		s.logErrorf("%v", err)
		return nil, err
	}
	s.stateMu.Lock()
	s.conn = conn
	s.stateMu.Unlock()
	s.logInfof("connected to daemon: url=%s", cfg.DaemonURL)

	hello := &proto.Hello{
		Role:         proto.RoleAgent,
		Name:         cfg.NodeID,
		Capabilities: capabilities,
		Catalog:      cloneCatalog(catalog),
	}

	s.logDebugf("sending hello: node-id=%s capabilities=%v catalog=%d", cfg.NodeID, capabilities, len(catalog))
	reqCtx, reqCancel := context.WithTimeout(lifeCtx, resolved.RequestTimeout)
	msg, err := conn.Request(reqCtx, proto.TypeHello, "", hello)
	reqCancel()
	if err != nil {
		cancel()
		_ = conn.Close()
		err = fmt.Errorf("%w: %w", ErrRegistration, err)
		s.logErrorf("registration failed: %v", err)
		return nil, err
	}
	welcome, ok := msg.Result.(*proto.Welcome)
	if !ok || welcome == nil {
		cancel()
		_ = conn.Close()
		err := fmt.Errorf("%w: unexpected welcome result %T", ErrRegistration, msg.Result)
		s.logErrorf("registration failed: %v", err)
		return nil, err
	}
	s.nodeID = welcome.NodeID
	s.daemonID = welcome.DaemonID
	s.stateMu.Lock()
	s.registered = true
	s.stateMu.Unlock()
	s.logInfof("agent registered: node=%s daemon=%s name=%q capabilities=%d catalog=%d",
		welcome.NodeID, welcome.DaemonID, cfg.NodeID, len(capabilities), len(catalog))
	s.logDebugf("registration details: capabilities=%v catalog=%v", capabilities, catalog)

	s.wg.Add(2)
	go s.drainEvents()
	go s.heartbeatLoop()
	go s.monitor()
	return s, nil
}

// Run starts a supervisor and blocks until it terminates. A clean shutdown
// caused by cancelling ctx or calling Close returns nil; connection loss and
// heartbeat failure return the corresponding error.
func Run(ctx context.Context, cfg config.AgentConfig, opts Options) error {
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

// NodeID returns the node ID assigned by the daemon node in welcome.
func (s *Supervisor) NodeID() string {
	if s == nil {
		return ""
	}
	return s.nodeID
}

// DaemonID returns the daemon node ID reported in welcome, if any.
func (s *Supervisor) DaemonID() string {
	if s == nil {
		return ""
	}
	return s.daemonID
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
func (s *Supervisor) Config() config.AgentConfig {
	if s == nil {
		return config.AgentConfig{}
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
	s.logDebugf("agent close requested")
	s.cancel()
	<-s.done
	return s.Err()
}

func (s *Supervisor) monitor() {
	defer close(s.done)
	err := s.waitCause()
	if err != nil {
		s.logErrorf("agent stopped with error: %v", err)
	} else {
		s.logDebugf("agent shutdown requested")
	}
	s.mu.Lock()
	s.terminalErr = err
	s.mu.Unlock()

	s.cancel()
	s.logDebugf("closing daemon connection")
	if closeErr := s.conn.Close(); closeErr != nil {
		s.logWarnf("failed to close daemon connection: %v", closeErr)
	}
	s.shutdownInstances()
	s.wg.Wait()
	if err == nil {
		s.logInfof("agent stopped")
	}
}

func (s *Supervisor) waitCause() error {
	select {
	case <-s.ctx.Done():
		s.logDebugf("shutdown context cancelled")
		return nil
	case err := <-s.hbErrCh:
		s.logDebugf("heartbeat failure ended supervisor: %v", err)
		return err
	case <-s.conn.Done():
		if err := s.conn.Err(); err != nil {
			return err
		}
		s.logDebugf("daemon connection closed")
		return transport.ErrDisconnected
	}
}

func (s *Supervisor) drainEvents() {
	defer s.wg.Done()
	s.logDebugf("event loop started")
	defer s.logDebugf("event loop stopped")
	for msg := range s.conn.Events() {
		if msg != nil {
			s.logDebugf("event received: type=%s session=%q", msg.Type, msg.SessionID)
		}
		if s.opts.Events != nil {
			s.opts.Events(msg)
		}
	}
}

func (s *Supervisor) heartbeatLoop() {
	defer s.wg.Done()
	s.logDebugf("heartbeat loop started: interval=%s timeout=%s", s.opts.HeartbeatInterval, s.opts.HeartbeatTimeout)
	defer s.logDebugf("heartbeat loop stopped")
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
			s.logDebugf("heartbeat stopped after shutdown: %v", err)
			return
		}
		s.logWarnf("heartbeat failed: %v", err)
		select {
		case s.hbErrCh <- err:
		default:
		}
		return
	}
}

func (s *Supervisor) sendHeartbeat() error {
	s.logDebugf("sending heartbeat: node=%s", s.nodeID)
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
	s.logDebugf("heartbeat acknowledged: node=%s", s.nodeID)
	return nil
}
