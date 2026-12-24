package networkcentral

import (
	"bytes"
	"context"
	"net"
	"testing"
	"time"

	"github.com/nyarla/plugwith/network/central"
	"github.com/nyarla/plugwith/network/proto"
	"github.com/nyarla/plugwith/network/transport"
)

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}
	return addr
}

func waitForServer(t *testing.T, addr string, exited <-chan int, stderr *bytes.Buffer) *transport.Conn {
	t.Helper()
	url := "ws://" + addr + transport.DefaultPath
	deadline := time.Now().Add(3 * time.Second)
	for {
		dctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		conn, err := transport.Dial(dctx, url, transport.ClientOptions{})
		cancel()
		if err == nil {
			return conn
		}
		select {
		case code := <-exited:
			t.Fatalf("process exited with code %d before accepting connections: %s", code, stderr.String())
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for central server on %s: %v", addr, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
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
	if code := runCLI(context.Background(), []string{"--help"}, &stderr); code != 0 {
		t.Fatalf("--help code = %d, stderr = %s", code, stderr.String())
	}

	for _, args := range [][]string{
		{"-unknown"},
		{"-listen", "bad-address"},
		{"-listen", "127.0.0.1:0"},
		{"-channels", "0"},
		{"extra"},
	} {
		stderr.Reset()
		code := runCLI(context.Background(), args, &stderr)
		if code != 2 {
			t.Fatalf("runCLI(%q) code = %d, want 2 (stderr %q)", args, code, stderr.String())
		}
		if stderr.Len() == 0 {
			t.Fatalf("runCLI(%q) wrote no stderr", args)
		}
	}
}

func TestRunCLIConnectsAndCleansUpOnCancel(t *testing.T) {
	addr := freeAddr(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stderr bytes.Buffer
	codeCh := make(chan int, 1)
	go func() {
		codeCh <- runCLIWithOptions(ctx, []string{"-listen", addr}, central.Options{
			CentralID:    "central-cli",
			NodeIDPrefix: "cli-node-",
		}, &stderr)
	}()

	conn := waitForServer(t, addr, codeCh, &stderr)
	defer conn.Close()
	reqCtx, reqCancel := context.WithTimeout(context.Background(), 2*time.Second)
	msg, err := conn.Request(reqCtx, proto.TypeHello, "", &proto.Hello{Role: proto.RoleClient, Name: "cli-client"})
	reqCancel()
	if err != nil {
		t.Fatalf("hello: %v", err)
	}
	welcome, ok := msg.Result.(*proto.Welcome)
	if !ok || welcome == nil || welcome.NodeID != "cli-node-1" || welcome.CentralID != "central-cli" {
		t.Fatalf("welcome = %#v", msg.Result)
	}

	cancel()
	select {
	case code := <-codeCh:
		if code != 0 {
			t.Fatalf("runCLI code after cancel = %d, stderr = %s", code, stderr.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("runCLI hung after cancel")
	}
	waitClosed(t, conn.Done(), "central connection close after cancel")
}

func TestRunCLIListenFailureExitCode(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	var stderr bytes.Buffer
	start := time.Now()
	code := runCLI(context.Background(), []string{"-listen", ln.Addr().String()}, &stderr)
	if code != 1 {
		t.Fatalf("runCLI code = %d, want 1 (stderr %s)", code, stderr.String())
	}
	if !bytes.Contains(stderr.Bytes(), []byte("plugwith-net-central:")) ||
		!bytes.Contains(stderr.Bytes(), []byte("listen")) {
		t.Fatalf("stderr = %q", stderr.String())
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("listen failure took %v", elapsed)
	}
}

func TestRunUsesOptionsAndStopsOnCancel(t *testing.T) {
	addr := freeAddr(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() {
		errCh <- Run(ctx, []string{"-listen", addr}, Options{
			CentralID:    "central-run",
			NodeIDPrefix: "run-node-",
		}, nil)
	}()

	url := "ws://" + addr + transport.DefaultPath
	var conn *transport.Conn
	deadline := time.Now().Add(3 * time.Second)
	for conn == nil {
		dctx, dcancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		c, err := transport.Dial(dctx, url, transport.ClientOptions{})
		dcancel()
		if err == nil {
			conn = c
			break
		}
		select {
		case err := <-errCh:
			t.Fatalf("Run exited before accepting connection: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for Run server: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	defer conn.Close()
	reqCtx, reqCancel := context.WithTimeout(context.Background(), 2*time.Second)
	msg, err := conn.Request(reqCtx, proto.TypeHello, "", &proto.Hello{Role: proto.RoleExec, Name: "exec"})
	reqCancel()
	if err != nil {
		t.Fatalf("hello: %v", err)
	}
	welcome, ok := msg.Result.(*proto.Welcome)
	if !ok || welcome == nil || welcome.CentralID != "central-run" || welcome.NodeID != "run-node-1" {
		t.Fatalf("welcome = %#v", msg.Result)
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
	waitClosed(t, conn.Done(), "connection close after Run cancel")
}

func TestRunRejectsInvalidConfig(t *testing.T) {
	if err := Run(context.Background(), []string{"-listen", "bad-address"}, Options{}, nil); err == nil {
		t.Fatal("Run with invalid listen address succeeded")
	}
}
