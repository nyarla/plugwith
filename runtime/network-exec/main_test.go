package networkexec

import (
	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/nyarla/plugwith/network/proto"
	"github.com/nyarla/plugwith/network/transport"
)

type testServer struct {
	url    string
	cancel context.CancelFunc
	conns  chan *transport.Conn
}

func startTestCentral(t *testing.T, handler transport.RequestHandler) *testServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ts := &testServer{
		url:    "ws://" + ln.Addr().String() + transport.DefaultPath,
		cancel: cancel,
		conns:  make(chan *transport.Conn, 4),
	}
	srv := transport.NewServer(transport.ServerOptions{
		Handler: handler,
		OnConn: func(conn *transport.Conn) {
			ts.conns <- conn
		},
	})
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ctx, ln) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-serveErr:
			if err != nil {
				t.Errorf("central Serve: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("central server did not stop")
		}
	})
	return ts
}

func waitClosed(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func TestRunCLIHelpAndConfigErrors(t *testing.T) {
	var stderr bytes.Buffer
	if code := runCLI(context.Background(), []string{"-h"}, &stderr); code != 0 {
		t.Fatalf("-h code = %d, stderr = %s", code, stderr.String())
	}

	for _, args := range [][]string{
		{},
		{"-unknown"},
		{"-plugin", "gain.clap", "-central-url", "http://127.0.0.1:7070/v1/control"},
		{"-plugin", "gain.clap", "-node-id", "  "},
		{"-plugin", "gain.clap", "extra"},
	} {
		stderr.Reset()
		code := runCLI(context.Background(), args, &stderr)
		if code != 2 {
			t.Fatalf("runCLI(%q) code = %d, want 2", args, code)
		}
		if stderr.Len() == 0 {
			t.Fatalf("runCLI(%q) wrote no stderr", args)
		}
	}
}

func TestRunCLIConnectsAndCleansUpOnCancel(t *testing.T) {
	pluginPath := filepath.Join(t.TempDir(), "gain.clap")
	if err := os.WriteFile(pluginPath, []byte("fixture"), 0o644); err != nil {
		t.Fatalf("write plugin: %v", err)
	}
	helloCh := make(chan *proto.Hello, 1)
	var (
		mu        sync.Mutex
		helloName string
	)
	connCh := make(chan *transport.Conn, 1)
	closed := make(chan struct{})
	var closedOnce sync.Once
	heartbeatSeen := make(chan struct{})
	var heartbeatOnce sync.Once
	ts := startTestCentral(t, func(_ context.Context, req *proto.Message) (any, *proto.Error) {
		switch req.Type {
		case proto.TypeHello:
			hello, ok := req.Payload.(*proto.Hello)
			if !ok || hello == nil {
				return nil, &proto.Error{Code: proto.ErrorCodeInvalidMessage, Message: "hello missing"}
			}
			mu.Lock()
			helloName = hello.Name
			mu.Unlock()
			helloCh <- hello
			return &proto.Welcome{NodeID: "node-exec-cli"}, nil
		case proto.TypeHeartbeat:
			heartbeatOnce.Do(func() { close(heartbeatSeen) })
			return &proto.HeartbeatAck{}, nil
		default:
			return nil, &proto.Error{Code: proto.ErrorCodeUnsupportedMessage, Message: "unsupported"}
		}
	})
	go func() {
		conn := <-ts.conns
		connCh <- conn
		<-conn.Done()
		closedOnce.Do(func() { close(closed) })
	}()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stderr bytes.Buffer
	codeCh := make(chan int, 1)
	go func() {
		codeCh <- runCLIWithOptions(ctx, []string{
			"-central-url", ts.url,
			"-node-id", "exec-cli-test",
			"-plugin", pluginPath,
		}, Options{
			HeartbeatInterval: 15 * time.Millisecond,
			HeartbeatTimeout:  200 * time.Millisecond,
		}, &stderr)
	}()

	var hello *proto.Hello
	select {
	case hello = <-helloCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for hello")
	}
	if hello.Role != proto.RoleExec || hello.Name != "exec-cli-test" {
		t.Fatalf("hello = %#v", hello)
	}
	if len(hello.Catalog) != 1 || hello.Catalog[0].Format != proto.FormatCLAP ||
		hello.Catalog[0].Name != "gain" || hello.Catalog[0].Path != pluginPath {
		t.Fatalf("hello.Catalog = %#v", hello.Catalog)
	}
	if len(hello.Capabilities) != 1 || hello.Capabilities[0] != "clap" {
		t.Fatalf("hello.Capabilities = %#v", hello.Capabilities)
	}
	if hello.Catalog[0].ID != "" {
		t.Fatalf("hello catalog id = %q, want empty", hello.Catalog[0].ID)
	}
	if hello.UDPEndpoint != nil {
		t.Fatalf("hello udpEndpoint = %#v, want omitted", hello.UDPEndpoint)
	}
	mu.Lock()
	if helloName != "exec-cli-test" {
		mu.Unlock()
		t.Fatalf("hello name = %q", helloName)
	}
	mu.Unlock()

	waitClosed(t, heartbeatSeen, "heartbeat after registration")
	cancel()
	select {
	case code := <-codeCh:
		if code != 0 {
			t.Fatalf("runCLI code after cancel = %d, stderr = %s", code, stderr.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("runCLI hung after cancel")
	}
	waitClosed(t, closed, "central connection close")
}

func TestRunCLIRegistrationFailureExitCode(t *testing.T) {
	pluginPath := filepath.Join(t.TempDir(), "gain.clap")
	if err := os.WriteFile(pluginPath, []byte("fixture"), 0o644); err != nil {
		t.Fatalf("write plugin: %v", err)
	}
	ts := startTestCentral(t, func(_ context.Context, _ *proto.Message) (any, *proto.Error) {
		return nil, &proto.Error{Code: proto.ErrorCodeNodeUnavailable, Message: "not ready"}
	})
	var stderr bytes.Buffer
	start := time.Now()
	code := runCLI(context.Background(), []string{
		"-central-url", ts.url,
		"-plugin", pluginPath,
	}, &stderr)
	if code != 1 {
		t.Fatalf("runCLI code = %d, want 1 (stderr %s)", code, stderr.String())
	}
	if !bytes.Contains(stderr.Bytes(), []byte("plugwith-net-exec:")) ||
		!bytes.Contains(stderr.Bytes(), []byte("registration failed")) {
		t.Fatalf("stderr = %q", stderr.String())
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("registration failure took %v", elapsed)
	}
}

func TestRunUsesOptionsAndStopsOnCancel(t *testing.T) {
	pluginPath := filepath.Join(t.TempDir(), "gain.clap")
	if err := os.WriteFile(pluginPath, []byte("fixture"), 0o644); err != nil {
		t.Fatalf("write plugin: %v", err)
	}
	heartbeatCh := make(chan struct{}, 4)
	ts := startTestCentral(t, func(_ context.Context, req *proto.Message) (any, *proto.Error) {
		switch req.Type {
		case proto.TypeHello:
			return &proto.Welcome{NodeID: "node-exec-run"}, nil
		case proto.TypeHeartbeat:
			heartbeatCh <- struct{}{}
			return &proto.HeartbeatAck{}, nil
		default:
			return nil, &proto.Error{Code: proto.ErrorCodeUnsupportedMessage, Message: "unsupported"}
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() {
		errCh <- Run(ctx, []string{
			"-central-url", ts.url,
			"-plugin", pluginPath,
		}, Options{
			HeartbeatInterval: 15 * time.Millisecond,
			HeartbeatTimeout:  200 * time.Millisecond,
		}, nil)
	}()
	select {
	case <-heartbeatCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for heartbeat using Run options")
	}
	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Run after cancel: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Run hung after cancel")
	}
}

func TestRunRejectsInvalidConfig(t *testing.T) {
	if err := Run(context.Background(), []string{"-plugin", "gain.clap"}, Options{}, nil); err == nil {
		t.Fatal("Run with missing required flags succeeded")
	}
}
