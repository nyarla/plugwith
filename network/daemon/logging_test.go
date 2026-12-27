package daemon_test

import (
	"bytes"
	"context"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nyarla/plugwith/logging"
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/daemon"
	"github.com/nyarla/plugwith/network/proto"
	"github.com/nyarla/plugwith/network/transport"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func newDaemonTestLogger(t *testing.T, level logging.Level, output *lockedBuffer) *logging.Logger {
	t.Helper()
	logger, err := logging.New(logging.Config{Level: level, Output: output})
	if err != nil {
		t.Fatalf("logging.New: %v", err)
	}
	return logger
}

func TestServerLogsConnectionEventsByLevel(t *testing.T) {
	var output lockedBuffer
	logger := newDaemonTestLogger(t, logging.LevelDebug, &output)
	tc := startTestDaemon(t, daemon.Options{DaemonID: "daemon-log", Logger: logger})

	conn := dialTestConn(t, tc.url, transport.ClientOptions{})
	welcome := registerNode(t, conn, &proto.Hello{Role: proto.RoleCtl, Name: "ctl-log"})

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	_, err := conn.Request(ctx, proto.TypeHeartbeat, "", &proto.Heartbeat{NodeID: "wrong-node"})
	cancel()
	requireProtoError(t, err, proto.ErrorCodeInvalidMessage)

	ctx, cancel = context.WithTimeout(context.Background(), 2*time.Second)
	msg, err := conn.Request(ctx, proto.TypeHeartbeat, "", &proto.Heartbeat{NodeID: welcome.NodeID})
	cancel()
	if err != nil {
		t.Fatalf("heartbeat: %v", err)
	}
	if _, ok := msg.Result.(*proto.HeartbeatAck); !ok {
		t.Fatalf("heartbeat result = %#v", msg.Result)
	}

	if err := conn.Close(); err != nil {
		t.Fatalf("close connection: %v", err)
	}
	waitUntil(t, "node removal", func() bool {
		_, ok := tc.srv.Node(welcome.NodeID)
		return !ok
	})
	if err := tc.srv.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	got := output.String()
	for _, want := range []string{
		"[INFO] daemon listening on",
		"[DEBUG] daemon ready: id=daemon-log",
		"[INFO] control connection accepted",
		"[INFO] node registered: id=node-1 role=ctl name=\"ctl-log\"",
		"[DEBUG] request received: node=\"node-1\" type=heartbeat",
		"[DEBUG] heartbeat received: node=node-1",
		"[WARN] heartbeat rejected: nodeId \"wrong-node\" does not match registered node \"node-1\"",
		"[INFO] node node-1 disconnected",
		"[INFO] daemon server stopped",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("daemon log does not contain %q:\n%s", want, got)
		}
	}
}

func TestServerLoggingRespectsLevelFilter(t *testing.T) {
	var output lockedBuffer
	logger := newDaemonTestLogger(t, logging.LevelWarn, &output)
	tc := startTestDaemon(t, daemon.Options{Logger: logger})

	conn := dialTestConn(t, tc.url, transport.ClientOptions{})
	welcome := registerNode(t, conn, &proto.Hello{Role: proto.RoleAgent, Name: "agent-warn"})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	_, err := conn.Request(ctx, proto.TypeHeartbeat, "", &proto.Heartbeat{NodeID: "wrong-node"})
	cancel()
	requireProtoError(t, err, proto.ErrorCodeInvalidMessage)

	if err := conn.Close(); err != nil {
		t.Fatalf("close connection: %v", err)
	}
	waitUntil(t, "node removal", func() bool {
		_, ok := tc.srv.Node(welcome.NodeID)
		return !ok
	})
	if err := tc.srv.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	got := output.String()
	if !strings.Contains(got, "[WARN] heartbeat rejected: nodeId \"wrong-node\"") {
		t.Fatalf("warn log missing rejection: %q", got)
	}
	for _, unwanted := range []string{"[DEBUG]", "[INFO]", "[ERROR]"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("warn level log contains %s:\n%s", unwanted, got)
		}
	}
}

func TestStartLogsListenFailureAtError(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	var output lockedBuffer
	logger := newDaemonTestLogger(t, logging.LevelError, &output)
	cfg := config.DefaultDaemonConfig()
	cfg.ListenAddr = ln.Addr().String()
	if _, err := daemon.Start(context.Background(), cfg, daemon.Options{Logger: logger}); err == nil {
		t.Fatal("Start on an occupied address succeeded")
	}
	got := output.String()
	if !strings.Contains(got, "[ERROR]") || !strings.Contains(got, "daemon: listen") {
		t.Fatalf("error log missing listen failure: %q", got)
	}
	for _, unwanted := range []string{"[DEBUG]", "[INFO]", "[WARN]"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("error level log contains %s:\n%s", unwanted, got)
		}
	}
}

func TestServerLogsSessionLifecycleAtInfo(t *testing.T) {
	var output lockedBuffer
	logger := newDaemonTestLogger(t, logging.LevelInfo, &output)
	tc := startTestDaemon(t, daemon.Options{Logger: logger})

	_ = newAgentStub(t, tc, "agent-log", gainCatalog("/plugins/gain.clap"), agentHooks{})
	client, _ := registerClient(t, tc, "ctl-log")
	session := createSession(t, client, "log-session")
	createInstance(t, client, session.SessionID, gainCreate("/plugins/gain.clap"))
	msg := request(t, client, proto.TypeSessionClose, session.SessionID, &proto.SessionClose{Reason: "done"})
	if closed, ok := msg.Result.(*proto.SessionClosed); !ok || closed.SessionID != session.SessionID {
		t.Fatalf("session.close result = %#v", msg.Result)
	}
	if err := client.Close(); err != nil {
		t.Fatalf("close client: %v", err)
	}
	if err := tc.srv.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	got := output.String()
	for _, want := range []string{
		"[INFO] session created: id=s-1 owner=node-2 name=\"log-session\" sample-rate=48000",
		"[INFO] instance created: id=inst-1 session=s-1 node=node-1",
		"[INFO] session closed: id=s-1 reason=\"done\"",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("daemon log does not contain %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "[DEBUG]") {
		t.Errorf("info level log contains debug entries:\n%s", got)
	}
}
