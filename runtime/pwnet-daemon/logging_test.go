package pwnetdaemon

import (
	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nyarla/plugwith/logging"
	"github.com/nyarla/plugwith/network/daemon"
	"github.com/nyarla/plugwith/network/proto"
)

func TestRunCLILogsLifecycleAndHonorsLevels(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "daemon.log")
	addr := freeAddr(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stderr bytes.Buffer
	codeCh := make(chan int, 1)
	go func() {
		codeCh <- runCLIWithOptions(ctx, []string{
			"-listen", addr,
			"-log-level", "debug",
			"-log-file", logPath,
		}, daemon.Options{
			DaemonID:     "daemon-log",
			NodeIDPrefix: "log-node-",
		}, &stderr)
	}()

	conn := waitForServer(t, addr, codeCh, &stderr)
	defer conn.Close()
	reqCtx, reqCancel := context.WithTimeout(context.Background(), 2*time.Second)
	msg, err := conn.Request(reqCtx, proto.TypeHello, "", &proto.Hello{Role: proto.RoleCtl, Name: "log-ctl"})
	reqCancel()
	if err != nil {
		t.Fatalf("hello: %v", err)
	}
	welcome, ok := msg.Result.(*proto.Welcome)
	if !ok || welcome == nil || welcome.NodeID != "log-node-1" {
		t.Fatalf("welcome = %#v", msg.Result)
	}

	reqCtx, reqCancel = context.WithTimeout(context.Background(), 2*time.Second)
	_, err = conn.Request(reqCtx, proto.TypeHeartbeat, "", &proto.Heartbeat{NodeID: "wrong-node"})
	reqCancel()
	if err == nil {
		t.Fatal("mismatched heartbeat succeeded")
	}
	reqCtx, reqCancel = context.WithTimeout(context.Background(), 2*time.Second)
	msg, err = conn.Request(reqCtx, proto.TypeHeartbeat, "", &proto.Heartbeat{NodeID: welcome.NodeID})
	reqCancel()
	if err != nil {
		t.Fatalf("heartbeat: %v", err)
	}
	if _, ok := msg.Result.(*proto.HeartbeatAck); !ok {
		t.Fatalf("heartbeat result = %#v", msg.Result)
	}
	if err := conn.Close(); err != nil {
		t.Fatalf("close connection: %v", err)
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

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	got := string(data)
	for _, want := range []string{
		"[INFO] daemon listening on " + addr,
		"[INFO] control connection accepted",
		"[INFO] node registered: id=log-node-1 role=ctl name=\"log-ctl\"",
		"[DEBUG] heartbeat received: node=log-node-1",
		"[WARN] heartbeat rejected: nodeId \"wrong-node\" does not match registered node \"log-node-1\"",
		"[INFO] node log-node-1 disconnected",
		"[INFO] daemon server stopped",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("log file does not contain %q:\n%s", want, got)
		}
	}
}

func TestRunCLIInvalidLogLevel(t *testing.T) {
	var stderr bytes.Buffer
	if code := runCLI(context.Background(), []string{"-log-level", "verbose"}, &stderr); code != 2 {
		t.Fatalf("runCLI code = %d, want 2 (stderr %s)", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "invalid log level") {
		t.Fatalf("stderr = %q, want invalid log level error", stderr.String())
	}
}

func TestRunCLILogsFatalErrorToFileFromEnvironment(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	logPath := filepath.Join(t.TempDir(), "error.log")
	t.Setenv(logging.EnvLevel, "error")
	t.Setenv(logging.EnvFile, logPath)

	var stderr bytes.Buffer
	if code := runCLI(context.Background(), []string{"-listen", ln.Addr().String()}, &stderr); code != 1 {
		t.Fatalf("runCLI code = %d, want 1 (stderr %s)", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "pwnet-daemon:") {
		t.Fatalf("stderr = %q, want pwnet-daemon error", stderr.String())
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	got := string(data)
	if !strings.Contains(got, "[ERROR]") || !strings.Contains(got, "daemon: listen") {
		t.Fatalf("log file = %q, want listen error", got)
	}
	for _, unwanted := range []string{"[DEBUG]", "[INFO]", "[WARN]"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("error level log contains %s:\n%s", unwanted, got)
		}
	}
}
