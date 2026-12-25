package agent_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	osexec "os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/nyarla/plugwith/internal/clapfixture"
	"github.com/nyarla/plugwith/network/agent"
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/fixture"
	"github.com/nyarla/plugwith/network/proto"
	"github.com/nyarla/plugwith/network/transport"
)

var (
	testPluginHostBuildOnce sync.Once
	testPluginHostBinary    string
	testPluginHostBuildDir  string
	testPluginHostBuildErr  error

	nativeGainOnce sync.Once
	nativeGainPath string
	nativeGainErr  error
)

func TestMain(m *testing.M) {
	code := m.Run()
	if testPluginHostBuildDir != "" {
		_ = os.RemoveAll(testPluginHostBuildDir)
	}
	os.Exit(code)
}

func builtTestPluginHost(t *testing.T) string {
	t.Helper()
	testPluginHostBuildOnce.Do(func() {
		goTool := filepath.Join(runtime.GOROOT(), "bin", "go")
		if _, err := os.Stat(goTool); err != nil {
			var lookErr error
			goTool, lookErr = osexec.LookPath("go")
			if lookErr != nil {
				testPluginHostBuildErr = lookErr
				return
			}
		}
		dir, err := os.MkdirTemp("", "plugwith-agent-pluginHost-test-*")
		if err != nil {
			testPluginHostBuildErr = err
			return
		}
		testPluginHostBuildDir = dir
		testPluginHostBinary = filepath.Join(dir, "pwnet-plugin-host")
		cmd := osexec.Command(goTool, "build", "-o", testPluginHostBinary, "../../cmd/pwnet-plugin-host")
		output, err := cmd.CombinedOutput()
		if err != nil {
			testPluginHostBuildErr = errors.New(string(output) + ": " + err.Error())
		}
	})
	if testPluginHostBuildErr != nil {
		t.Fatalf("build pluginHost binary: %v", testPluginHostBuildErr)
	}
	return testPluginHostBinary
}

func nativeGainFixture(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping native CLAP fixture in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native CLAP fixture is not available on %s", runtime.GOOS)
	}
	if _, err := clapfixture.Compiler(); err != nil {
		t.Skipf("C compiler not available: %v", err)
	}
	nativeGainOnce.Do(func() {
		nativeGainPath, nativeGainErr = fixture.BuildGainCLAP()
	})
	if nativeGainErr != nil {
		t.Fatalf("BuildGainCLAP: %v", nativeGainErr)
	}
	return nativeGainPath
}

func freeUDPConfig(t *testing.T) config.UDPConfig {
	t.Helper()
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("reserve UDP port: %v", err)
	}
	port := conn.LocalAddr().(*net.UDPAddr).Port
	_ = conn.Close()
	return config.UDPConfig{
		BindHost: "127.0.0.1",
		PortMin:  uint16(port),
		PortMax:  uint16(port),
	}
}

func writePIDPluginHostScript(t *testing.T, realPluginHost string) (scriptPath, pidFile string) {
	t.Helper()
	dir := t.TempDir()
	pidFile = filepath.Join(dir, "pluginhost.pid")
	scriptPath = filepath.Join(dir, "pluginHost-wrapper.sh")
	content := fmt.Sprintf("#!/bin/sh\necho $$ > %q\nexec %q \"$@\"\n", pidFile, realPluginHost)
	if err := os.WriteFile(scriptPath, []byte(content), 0o755); err != nil {
		t.Fatalf("write pluginHost wrapper: %v", err)
	}
	return scriptPath, pidFile
}

func waitPIDFile(t *testing.T, pidFile string) int {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		data, err := os.ReadFile(pidFile)
		if err == nil {
			pid, parseErr := strconv.Atoi(strings.TrimSpace(string(data)))
			if parseErr == nil && pid > 0 {
				return pid
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for pid file %s", pidFile)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func waitProcessGone(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		err := syscall.Kill(pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("process %d still exists (kill(0) = %v)", pid, err)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func stopProcess(t *testing.T, pid int) {
	t.Helper()
	if err := syscall.Kill(pid, syscall.SIGSTOP); err != nil {
		t.Fatalf("stop pluginHost %d: %v", pid, err)
	}
	deadline := time.Now().Add(3 * time.Second)
	statusPath := fmt.Sprintf("/proc/%d/status", pid)
	for {
		data, err := os.ReadFile(statusPath)
		if err == nil {
			for _, line := range strings.Split(string(data), "\n") {
				if !strings.HasPrefix(line, "State:") {
					continue
				}
				fields := strings.Fields(line)
				if len(fields) >= 2 && (fields[1] == "T" || fields[1] == "t") {
					return
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for pluginHost %d to stop (last error: %v)", pid, err)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func waitUDPPortFree(t *testing.T, port uint16) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: int(port)}
	for {
		conn, err := net.ListenUDP("udp", addr)
		if err == nil {
			_ = conn.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("UDP port %d is still bound: %v", port, err)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func udpPortBound(port uint16) bool {
	addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: int(port)}
	conn, err := net.ListenUDP("udp", addr)
	if err == nil {
		_ = conn.Close()
		return false
	}
	return true
}

func startPluginHostTestDaemon(t *testing.T) *daemonHarness {
	t.Helper()
	return startDaemon(t, transport.ServerOptions{
		Handler: func(_ context.Context, req *proto.Message) (any, *proto.Error) {
			switch req.Type {
			case proto.TypeHello:
				return &proto.Welcome{NodeID: "node-agent-pluginHost", DaemonID: "daemon-pluginHost-test"}, nil
			case proto.TypeHeartbeat:
				return &proto.HeartbeatAck{}, nil
			default:
				return nil, &proto.Error{Code: proto.ErrorCodeUnsupportedMessage, Message: "unsupported"}
			}
		},
	})
}

func startPluginHostTestSupervisor(t *testing.T, cfg config.AgentConfig, opts agent.Options) (*agent.Supervisor, *daemonHarness, *transport.Conn) {
	t.Helper()
	h := startPluginHostTestDaemon(t)
	cfg.DaemonURL = h.url
	sup, err := agent.Start(context.Background(), cfg, opts)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = sup.Close() })
	return sup, h, h.connection(t)
}

func requestOK(t *testing.T, conn *transport.Conn, typ proto.MessageType, sessionID string, payload any) *proto.Message {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	msg, err := conn.Request(ctx, typ, sessionID, payload)
	if err != nil {
		t.Fatalf("request %s: %v", typ, err)
	}
	return msg
}

func requestError(t *testing.T, conn *transport.Conn, typ proto.MessageType, sessionID string, payload any) *proto.Error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := conn.Request(ctx, typ, sessionID, payload)
	if err == nil {
		t.Fatalf("request %s succeeded, want error", typ)
	}
	var perr *proto.Error
	if !errors.As(err, &perr) {
		t.Fatalf("request %s error = %v, want *proto.Error", typ, err)
	}
	return perr
}

func instanceCreatePayload(pluginPath string) *proto.InstanceCreate {
	return &proto.InstanceCreate{
		Plugin:     proto.PluginSelection{Format: proto.FormatCLAP, Path: pluginPath},
		SampleRate: 48000,
		Channels:   proto.AudioPorts{AudioIn: 2, AudioOut: 2},
	}
}

func TestSupervisorInstanceLifecycleStreamRelayAndCleanup(t *testing.T) {
	pluginPath := nativeGainFixture(t)
	pluginHostBinary := builtTestPluginHost(t)
	wrapper, pidFile := writePIDPluginHostScript(t, pluginHostBinary)
	udp := freeUDPConfig(t)

	cfg := config.DefaultAgentConfig()
	cfg.NodeID = "agent-pluginHost-test"
	cfg.PluginHostPath = wrapper
	cfg.PluginPaths = []string{pluginPath}
	cfg.UDP = udp
	opts := testOptions()
	opts.PluginHostStartTimeout = 2 * time.Second
	opts.PluginHostRequestTimeout = time.Second
	opts.InstanceCreateTimeout = 5 * time.Second
	opts.PluginHostShutdownTimeout = 2 * time.Second
	_, _, conn := startPluginHostTestSupervisor(t, cfg, opts)

	createPayload := instanceCreatePayload(pluginPath)
	createPayload.Target = &proto.InstanceTarget{NodeID: "node-agent-pluginHost"}
	msg := requestOK(t, conn, proto.TypeInstanceCreate, "sess-1", createPayload)
	info, ok := msg.Result.(*proto.InstanceInfo)
	if !ok || info == nil {
		t.Fatalf("instance.create result = %#v", msg.Result)
	}
	if info.InstanceID != "inst-1" || info.NodeID != "node-agent-pluginHost" ||
		info.Ports.AudioIn != 2 || info.Ports.AudioOut != 2 || info.State != proto.InstanceCreated {
		t.Fatalf("InstanceInfo = %+v", info)
	}
	if info.UDPEndpoint == nil || info.UDPEndpoint.Host != udp.BindHost || info.UDPEndpoint.Port != udp.PortMin {
		t.Fatalf("UDPEndpoint = %+v, want %s:%d", info.UDPEndpoint, udp.BindHost, udp.PortMin)
	}
	if !udpPortBound(info.UDPEndpoint.Port) {
		t.Fatalf("pluginHost UDP port %d is not bound", info.UDPEndpoint.Port)
	}
	pid := waitPIDFile(t, pidFile)

	if perr := requestError(t, conn, proto.TypeInstanceCreate, "sess-1", instanceCreatePayload(pluginPath)); perr.Code != proto.ErrorCodeConnectionConflict {
		t.Fatalf("duplicate instance.create code = %s, want connection_conflict", perr.Code)
	}
	if perr := requestError(t, conn, proto.TypeInstanceCreate, "other-session", instanceCreatePayload(pluginPath)); perr.Code != proto.ErrorCodeConnectionConflict {
		t.Fatalf("duplicate instance.create other session code = %s, want connection_conflict", perr.Code)
	}

	openPayload := &proto.StreamOpen{
		StreamID:        77,
		Media:           proto.MediaAudio,
		Channels:        2,
		SampleRate:      48000,
		FramesPerPacket: 128,
	}
	if perr := requestError(t, conn, proto.TypeStreamOpen, "wrong-session", openPayload); perr.Code != proto.ErrorCodeUnknownSession {
		t.Fatalf("stream.open wrong session code = %s, want unknown_session", perr.Code)
	}
	wrongRate := *openPayload
	wrongRate.SampleRate = 44100
	if perr := requestError(t, conn, proto.TypeStreamOpen, "sess-1", &wrongRate); perr.Code != proto.ErrorCodeSampleRateMismatch {
		t.Fatalf("stream.open wrong rate code = %s, want sample_rate_mismatch", perr.Code)
	}
	msg = requestOK(t, conn, proto.TypeStreamOpen, "sess-1", openPayload)
	opened, ok := msg.Result.(*proto.StreamOpenResult)
	if !ok || opened == nil || opened.StreamID != 77 || opened.State != proto.StreamCreated {
		t.Fatalf("stream.open result = %#v", msg.Result)
	}
	if perr := requestError(t, conn, proto.TypeStreamOpen, "sess-1", openPayload); perr.Code != proto.ErrorCodeConnectionConflict {
		t.Fatalf("duplicate stream.open code = %s, want connection_conflict", perr.Code)
	}

	msg = requestOK(t, conn, proto.TypeStreamStart, "sess-1", &proto.StreamStart{StreamID: 77})
	started, ok := msg.Result.(*proto.StreamStartResult)
	if !ok || started == nil || started.StreamID != 77 || started.State != proto.StreamStarted {
		t.Fatalf("stream.start result = %#v", msg.Result)
	}
	if perr := requestError(t, conn, proto.TypeStreamStart, "sess-1", &proto.StreamStart{StreamID: 77}); perr.Code != proto.ErrorCodeInvalidMessage {
		t.Fatalf("duplicate stream.start code = %s, want invalid_message", perr.Code)
	}
	if perr := requestError(t, conn, proto.TypeStreamStart, "sess-1", &proto.StreamStart{StreamID: 78}); perr.Code != proto.ErrorCodeInvalidMessage {
		t.Fatalf("unknown stream.start code = %s, want invalid_message", perr.Code)
	}

	msg = requestOK(t, conn, proto.TypeStreamClose, "sess-1", &proto.StreamClose{StreamID: 77, Reason: "done"})
	closed, ok := msg.Result.(*proto.StreamCloseResult)
	if !ok || closed == nil || closed.StreamID != 77 || closed.State != proto.StreamStopped {
		t.Fatalf("stream.close result = %#v", msg.Result)
	}
	if perr := requestError(t, conn, proto.TypeStreamClose, "sess-1", &proto.StreamClose{StreamID: 77}); perr.Code != proto.ErrorCodeInvalidMessage {
		t.Fatalf("duplicate stream.close code = %s, want invalid_message", perr.Code)
	}
	waitUDPPortFree(t, info.UDPEndpoint.Port)

	if perr := requestError(t, conn, proto.TypeInstanceDestroy, "other-session", &proto.InstanceDestroy{InstanceID: info.InstanceID}); perr.Code != proto.ErrorCodeUnknownSession {
		t.Fatalf("destroy wrong session code = %s, want unknown_session", perr.Code)
	}
	msg = requestOK(t, conn, proto.TypeInstanceDestroy, "sess-1", &proto.InstanceDestroy{InstanceID: info.InstanceID})
	destroyed, ok := msg.Result.(*proto.InstanceDestroyed)
	if !ok || destroyed == nil || destroyed.InstanceID != info.InstanceID || destroyed.State != proto.InstanceStopped {
		t.Fatalf("instance.destroy result = %#v", msg.Result)
	}
	waitProcessGone(t, pid)
	waitUDPPortFree(t, info.UDPEndpoint.Port)
	if perr := requestError(t, conn, proto.TypeInstanceDestroy, "sess-1", &proto.InstanceDestroy{InstanceID: info.InstanceID}); perr.Code != proto.ErrorCodeUnknownInstance {
		t.Fatalf("second instance.destroy code = %s, want unknown_instance", perr.Code)
	}

	// A destroyed instance can be re-created, and session.close stops its pluginhost.
	msg = requestOK(t, conn, proto.TypeInstanceCreate, "sess-1", instanceCreatePayload(pluginPath))
	info2, ok := msg.Result.(*proto.InstanceInfo)
	if !ok || info2 == nil || info2.InstanceID != "inst-2" {
		t.Fatalf("second instance.create result = %#v", msg.Result)
	}
	pid2 := waitPIDFile(t, pidFile)
	if !udpPortBound(info2.UDPEndpoint.Port) {
		t.Fatalf("second pluginHost UDP port %d is not bound", info2.UDPEndpoint.Port)
	}
	msg = requestOK(t, conn, proto.TypeSessionClose, "sess-1", &proto.SessionClose{Reason: "done"})
	sessionClosed, ok := msg.Result.(*proto.SessionClosed)
	if !ok || sessionClosed == nil || sessionClosed.SessionID != "sess-1" || sessionClosed.State != proto.SessionStopped {
		t.Fatalf("session.close result = %#v", msg.Result)
	}
	waitProcessGone(t, pid2)
	waitUDPPortFree(t, info2.UDPEndpoint.Port)
	if perr := requestError(t, conn, proto.TypeInstanceDestroy, "sess-1", &proto.InstanceDestroy{InstanceID: info2.InstanceID}); perr.Code != proto.ErrorCodeUnknownInstance {
		t.Fatalf("destroy after session.close code = %s, want unknown_instance", perr.Code)
	}
}

func TestSupervisorPluginHostCrashNotifiesAndCleansUp(t *testing.T) {
	pluginPath := nativeGainFixture(t)
	wrapper, pidFile := writePIDPluginHostScript(t, builtTestPluginHost(t))
	udp := freeUDPConfig(t)

	cfg := config.DefaultAgentConfig()
	cfg.PluginHostPath = wrapper
	cfg.PluginPaths = []string{pluginPath}
	cfg.UDP = udp
	opts := testOptions()
	opts.PluginHostStartTimeout = 2 * time.Second
	opts.PluginHostRequestTimeout = time.Second
	opts.InstanceCreateTimeout = 5 * time.Second
	opts.PluginHostShutdownTimeout = time.Second
	sup, _, conn := startPluginHostTestSupervisor(t, cfg, opts)

	msg := requestOK(t, conn, proto.TypeInstanceCreate, "sess-crash", instanceCreatePayload(pluginPath))
	info, ok := msg.Result.(*proto.InstanceInfo)
	if !ok || info == nil {
		t.Fatalf("instance.create result = %#v", msg.Result)
	}
	msg = requestOK(t, conn, proto.TypeStreamOpen, "sess-crash", &proto.StreamOpen{
		StreamID:        9,
		Media:           proto.MediaAudio,
		Channels:        2,
		SampleRate:      48000,
		FramesPerPacket: 128,
	})
	if _, ok := msg.Result.(*proto.StreamOpenResult); !ok {
		t.Fatalf("stream.open result = %#v", msg.Result)
	}
	requestOK(t, conn, proto.TypeStreamStart, "sess-crash", &proto.StreamStart{StreamID: 9})
	pid := waitPIDFile(t, pidFile)
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatalf("kill pluginHost: %v", err)
	}

	var streamLost, instanceLost *proto.Message
	deadline := time.After(5 * time.Second)
	for instanceLost == nil {
		select {
		case event, ok := <-conn.Events():
			if !ok {
				t.Fatal("daemon events channel closed")
			}
			switch event.Type {
			case proto.TypeEventStreamState:
				streamLost = event
			case proto.TypeEventInstanceLost:
				instanceLost = event
			}
		case <-deadline:
			t.Fatal("timed out waiting for crash events")
		}
	}
	if streamLost == nil {
		t.Fatal("missing event.stream_state for active stream on crash")
	}
	streamState, ok := streamLost.Payload.(*proto.EventStreamState)
	if !ok || streamState == nil || streamState.StreamID != 9 || streamState.State != proto.StreamFailed ||
		streamState.Error == nil || streamState.Error.Code != proto.ErrorCodeNodeUnavailable {
		t.Fatalf("event.stream_state = %#v", streamLost)
	}
	if streamLost.SessionID != "sess-crash" {
		t.Fatalf("event.stream_state session = %q", streamLost.SessionID)
	}
	lost, ok := instanceLost.Payload.(*proto.EventInstanceLost)
	if !ok || lost == nil || lost.InstanceID != info.InstanceID ||
		lost.Code != proto.ErrorCodeNodeUnavailable || lost.Message == "" {
		t.Fatalf("event.instance_lost = %#v", instanceLost)
	}
	if instanceLost.SessionID != "sess-crash" {
		t.Fatalf("event.instance_lost session = %q", instanceLost.SessionID)
	}
	waitProcessGone(t, pid)
	waitUDPPortFree(t, info.UDPEndpoint.Port)
	if perr := requestError(t, conn, proto.TypeInstanceDestroy, "sess-crash", &proto.InstanceDestroy{InstanceID: info.InstanceID}); perr.Code != proto.ErrorCodeUnknownInstance {
		t.Fatalf("destroy after crash code = %s, want unknown_instance", perr.Code)
	}
	select {
	case <-sup.Done():
		t.Fatalf("supervisor terminated after pluginHost crash: %v", sup.Err())
	default:
	}

	// The supervisor does not auto-restart, but an explicit instance.create works again.
	msg = requestOK(t, conn, proto.TypeInstanceCreate, "sess-crash", instanceCreatePayload(pluginPath))
	restarted, ok := msg.Result.(*proto.InstanceInfo)
	if !ok || restarted == nil || restarted.InstanceID != "inst-2" {
		t.Fatalf("instance.create after crash result = %#v", msg.Result)
	}
	pid2 := waitPIDFile(t, pidFile)
	requestOK(t, conn, proto.TypeInstanceDestroy, "sess-crash", &proto.InstanceDestroy{InstanceID: restarted.InstanceID})
	waitProcessGone(t, pid2)
	waitUDPPortFree(t, restarted.UDPEndpoint.Port)
}

func TestSupervisorLoadAndPluginHostStartFailuresCleanUp(t *testing.T) {
	t.Run("plugin load failure", func(t *testing.T) {
		dir := t.TempDir()
		badPlugin := filepath.Join(dir, "bad.clap")
		if err := os.WriteFile(badPlugin, []byte("not a real plugin"), 0o644); err != nil {
			t.Fatalf("write bad plugin: %v", err)
		}
		wrapper, pidFile := writePIDPluginHostScript(t, builtTestPluginHost(t))
		cfg := config.DefaultAgentConfig()
		cfg.PluginHostPath = wrapper
		cfg.PluginPaths = []string{badPlugin}
		cfg.UDP = freeUDPConfig(t)
		var stderr bytes.Buffer
		opts := testOptions()
		opts.PluginHostStderr = &stderr
		opts.PluginHostShutdownTimeout = time.Second
		opts.InstanceCreateTimeout = 2 * time.Second
		_, _, conn := startPluginHostTestSupervisor(t, cfg, opts)

		perr := requestError(t, conn, proto.TypeInstanceCreate, "sess-load", instanceCreatePayload(badPlugin))
		if perr.Code != proto.ErrorCodePluginLoadFailed {
			t.Fatalf("instance.create code = %s, want plugin_load_failed (%v)", perr.Code, perr)
		}
		pid := waitPIDFile(t, pidFile)
		waitProcessGone(t, pid)
		if perr := requestError(t, conn, proto.TypeStreamOpen, "sess-load", &proto.StreamOpen{
			StreamID: 1, Media: proto.MediaAudio, Channels: 2, SampleRate: 48000, FramesPerPacket: 128,
		}); perr.Code != proto.ErrorCodeUnknownInstance {
			t.Fatalf("stream.open after failed load code = %s, want unknown_instance", perr.Code)
		}
	})

	t.Run("missing pluginHost executable", func(t *testing.T) {
		dir := t.TempDir()
		plugin := filepath.Join(dir, "gain.clap")
		if err := os.WriteFile(plugin, []byte("not loaded"), 0o644); err != nil {
			t.Fatalf("write plugin: %v", err)
		}
		cfg := config.DefaultAgentConfig()
		cfg.PluginHostPath = filepath.Join(dir, "missing-pluginHost")
		cfg.PluginPaths = []string{plugin}
		cfg.UDP = freeUDPConfig(t)
		_, _, conn := startPluginHostTestSupervisor(t, cfg, testOptions())

		perr := requestError(t, conn, proto.TypeInstanceCreate, "sess-start", instanceCreatePayload(plugin))
		if perr.Code != proto.ErrorCodePluginLoadFailed {
			t.Fatalf("instance.create code = %s, want plugin_load_failed (%v)", perr.Code, perr)
		}
	})

	t.Run("pluginHost exits before ready", func(t *testing.T) {
		dir := t.TempDir()
		plugin := filepath.Join(dir, "gain.clap")
		if err := os.WriteFile(plugin, []byte("not loaded"), 0o644); err != nil {
			t.Fatalf("write plugin: %v", err)
		}
		script := filepath.Join(dir, "fail-pluginhost.sh")
		if err := os.WriteFile(script, []byte("#!/bin/sh\necho startup-boom >&2\nexit 3\n"), 0o755); err != nil {
			t.Fatalf("write failing pluginHost: %v", err)
		}
		cfg := config.DefaultAgentConfig()
		cfg.PluginHostPath = script
		cfg.PluginPaths = []string{plugin}
		cfg.UDP = freeUDPConfig(t)
		opts := testOptions()
		opts.PluginHostStartTimeout = time.Second
		_, _, conn := startPluginHostTestSupervisor(t, cfg, opts)

		perr := requestError(t, conn, proto.TypeInstanceCreate, "sess-exit", instanceCreatePayload(plugin))
		if perr.Code != proto.ErrorCodePluginLoadFailed || !strings.Contains(perr.Message, "startup-boom") {
			t.Fatalf("instance.create error = %v, want plugin_load_failed with startup-boom", perr)
		}
	})
}

func TestSupervisorHungPluginHostTimeoutsForceKillAndNotify(t *testing.T) {
	t.Run("pluginHost ready timeout", func(t *testing.T) {
		dir := t.TempDir()
		plugin := filepath.Join(dir, "gain.clap")
		if err := os.WriteFile(plugin, []byte("not loaded"), 0o644); err != nil {
			t.Fatalf("write plugin: %v", err)
		}
		pidFile := filepath.Join(dir, "pluginhost.pid")
		script := filepath.Join(dir, "silent-pluginhost.sh")
		content := fmt.Sprintf("#!/bin/sh\necho $$ > %q\nexec sleep 30\n", pidFile)
		if err := os.WriteFile(script, []byte(content), 0o755); err != nil {
			t.Fatalf("write silent pluginHost: %v", err)
		}
		cfg := config.DefaultAgentConfig()
		cfg.PluginHostPath = script
		cfg.PluginPaths = []string{plugin}
		cfg.UDP = freeUDPConfig(t)
		opts := testOptions()
		opts.PluginHostStartTimeout = 100 * time.Millisecond
		opts.PluginHostShutdownTimeout = 100 * time.Millisecond
		_, _, conn := startPluginHostTestSupervisor(t, cfg, opts)

		start := time.Now()
		perr := requestError(t, conn, proto.TypeInstanceCreate, "sess-hang-start", instanceCreatePayload(plugin))
		if perr.Code != proto.ErrorCodeTimeout {
			t.Fatalf("instance.create code = %s, want timeout (%v)", perr.Code, perr)
		}
		if elapsed := time.Since(start); elapsed > 3*time.Second {
			t.Fatalf("ready timeout took %v", elapsed)
		}
		waitProcessGone(t, waitPIDFile(t, pidFile))
	})

	t.Run("instance.create timeout", func(t *testing.T) {
		dir := t.TempDir()
		plugin := filepath.Join(dir, "gain.clap")
		if err := os.WriteFile(plugin, []byte("not loaded"), 0o644); err != nil {
			t.Fatalf("write plugin: %v", err)
		}
		pidFile := filepath.Join(dir, "pluginhost.pid")
		script := filepath.Join(dir, "ready-then-hang.sh")
		content := fmt.Sprintf(`#!/bin/sh
echo $$ > %q
printf '{"v":1,"type":"ready","id":"r1","payload":{"pid":%%s,"udpEndpoint":{"host":"127.0.0.1","port":20000}}}\n' "$$"
exec sleep 30
`, pidFile)
		if err := os.WriteFile(script, []byte(content), 0o755); err != nil {
			t.Fatalf("write hanging pluginHost: %v", err)
		}
		cfg := config.DefaultAgentConfig()
		cfg.PluginHostPath = script
		cfg.PluginPaths = []string{plugin}
		cfg.UDP = freeUDPConfig(t)
		opts := testOptions()
		opts.PluginHostStartTimeout = time.Second
		opts.InstanceCreateTimeout = 100 * time.Millisecond
		opts.PluginHostShutdownTimeout = 100 * time.Millisecond
		_, _, conn := startPluginHostTestSupervisor(t, cfg, opts)

		start := time.Now()
		perr := requestError(t, conn, proto.TypeInstanceCreate, "sess-hang-create", instanceCreatePayload(plugin))
		if perr.Code != proto.ErrorCodeTimeout {
			t.Fatalf("instance.create code = %s, want timeout (%v)", perr.Code, perr)
		}
		if elapsed := time.Since(start); elapsed > 3*time.Second {
			t.Fatalf("instance.create timeout took %v", elapsed)
		}
		waitProcessGone(t, waitPIDFile(t, pidFile))
	})

	t.Run("stream request timeout", func(t *testing.T) {
		dir := t.TempDir()
		plugin := filepath.Join(dir, "gain.clap")
		if err := os.WriteFile(plugin, []byte("not loaded"), 0o644); err != nil {
			t.Fatalf("write plugin: %v", err)
		}
		pidFile := filepath.Join(dir, "pluginhost.pid")
		script := filepath.Join(dir, "create-then-hang.sh")
		content := fmt.Sprintf(`#!/bin/sh
echo $$ > %q
printf '{"v":1,"type":"ready","id":"r1","payload":{"pid":%%s,"udpEndpoint":{"host":"127.0.0.1","port":20000}}}\n' "$$"
IFS= read -r line
printf '{"v":1,"type":"instance.create","id":"w2","replyTo":"req-1","ok":true,"result":{"name":"Fake","inputs":2,"outputs":2,"sampleRate":48000,"framesPerPacket":128,"state":"created","udpEndpoint":{"host":"127.0.0.1","port":20000}}}\n'
exec sleep 30
`, pidFile)
		if err := os.WriteFile(script, []byte(content), 0o755); err != nil {
			t.Fatalf("write hanging pluginHost: %v", err)
		}
		cfg := config.DefaultAgentConfig()
		cfg.PluginHostPath = script
		cfg.PluginPaths = []string{plugin}
		cfg.UDP = freeUDPConfig(t)
		opts := testOptions()
		opts.PluginHostStartTimeout = time.Second
		opts.PluginHostRequestTimeout = 100 * time.Millisecond
		opts.InstanceCreateTimeout = time.Second
		opts.PluginHostShutdownTimeout = 100 * time.Millisecond
		_, _, conn := startPluginHostTestSupervisor(t, cfg, opts)

		msg := requestOK(t, conn, proto.TypeInstanceCreate, "sess-hang-stream", instanceCreatePayload(plugin))
		info, ok := msg.Result.(*proto.InstanceInfo)
		if !ok || info == nil {
			t.Fatalf("instance.create result = %#v", msg.Result)
		}
		pid := waitPIDFile(t, pidFile)
		start := time.Now()
		perr := requestError(t, conn, proto.TypeStreamOpen, "sess-hang-stream", &proto.StreamOpen{
			StreamID: 3, Media: proto.MediaAudio, Channels: 2, SampleRate: 48000, FramesPerPacket: 128,
		})
		if perr.Code != proto.ErrorCodeTimeout {
			t.Fatalf("stream.open code = %s, want timeout (%v)", perr.Code, perr)
		}
		if elapsed := time.Since(start); elapsed > 3*time.Second {
			t.Fatalf("stream.open timeout took %v", elapsed)
		}
		waitProcessGone(t, pid)
		select {
		case event, ok := <-conn.Events():
			if !ok {
				t.Fatal("events channel closed")
			}
			if event.Type != proto.TypeEventInstanceLost {
				t.Fatalf("event = %#v, want event.instance_lost", event)
			}
			lost, ok := event.Payload.(*proto.EventInstanceLost)
			if !ok || lost == nil || lost.InstanceID != info.InstanceID || lost.Code != proto.ErrorCodeTimeout {
				t.Fatalf("event.instance_lost = %#v", event)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for event.instance_lost after stream timeout")
		}
		if perr := requestError(t, conn, proto.TypeInstanceDestroy, "sess-hang-stream", &proto.InstanceDestroy{InstanceID: info.InstanceID}); perr.Code != proto.ErrorCodeUnknownInstance {
			t.Fatalf("destroy after timeout code = %s, want unknown_instance", perr.Code)
		}
	})

	t.Run("stream close timeout", func(t *testing.T) {
		pluginPath := nativeGainFixture(t)
		wrapper, pidFile := writePIDPluginHostScript(t, builtTestPluginHost(t))
		cfg := config.DefaultAgentConfig()
		cfg.PluginHostPath = wrapper
		cfg.PluginPaths = []string{pluginPath}
		cfg.UDP = freeUDPConfig(t)
		opts := testOptions()
		opts.PluginHostStartTimeout = 2 * time.Second
		opts.PluginHostRequestTimeout = 100 * time.Millisecond
		opts.InstanceCreateTimeout = 2 * time.Second
		opts.PluginHostShutdownTimeout = 100 * time.Millisecond
		_, _, conn := startPluginHostTestSupervisor(t, cfg, opts)

		msg := requestOK(t, conn, proto.TypeInstanceCreate, "sess-hang-close", instanceCreatePayload(pluginPath))
		info, ok := msg.Result.(*proto.InstanceInfo)
		if !ok || info == nil {
			t.Fatalf("instance.create result = %#v", msg.Result)
		}
		requestOK(t, conn, proto.TypeStreamOpen, "sess-hang-close", &proto.StreamOpen{
			StreamID: 9, Media: proto.MediaAudio, Channels: 2, SampleRate: 48000, FramesPerPacket: 128,
		})
		requestOK(t, conn, proto.TypeStreamStart, "sess-hang-close", &proto.StreamStart{StreamID: 9})
		pid := waitPIDFile(t, pidFile)
		stopProcess(t, pid)

		start := time.Now()
		perr := requestError(t, conn, proto.TypeStreamClose, "sess-hang-close", &proto.StreamClose{StreamID: 9})
		if perr.Code != proto.ErrorCodeTimeout {
			t.Fatalf("stream.close code = %s, want timeout (%v)", perr.Code, perr)
		}
		if elapsed := time.Since(start); elapsed > 3*time.Second {
			t.Fatalf("stream.close timeout took %v", elapsed)
		}
		waitProcessGone(t, pid)
		waitUDPPortFree(t, info.UDPEndpoint.Port)
		var streamFailed, instanceLost bool
		deadline := time.After(3 * time.Second)
		for !streamFailed || !instanceLost {
			select {
			case event, ok := <-conn.Events():
				if !ok {
					t.Fatal("events channel closed")
				}
				switch event.Type {
				case proto.TypeEventStreamState:
					state, ok := event.Payload.(*proto.EventStreamState)
					if !ok || state == nil || state.StreamID != 9 || state.State != proto.StreamFailed ||
						state.Error == nil || state.Error.Code != proto.ErrorCodeTimeout {
						t.Fatalf("event.stream_state = %#v", event)
					}
					streamFailed = true
				case proto.TypeEventInstanceLost:
					lost, ok := event.Payload.(*proto.EventInstanceLost)
					if !ok || lost == nil || lost.InstanceID != info.InstanceID || lost.Code != proto.ErrorCodeTimeout {
						t.Fatalf("event.instance_lost = %#v", event)
					}
					instanceLost = true
				}
			case <-deadline:
				t.Fatalf("timed out waiting for close timeout events: stream=%v instance=%v", streamFailed, instanceLost)
			}
		}
		if perr := requestError(t, conn, proto.TypeStreamClose, "sess-hang-close", &proto.StreamClose{StreamID: 9}); perr.Code != proto.ErrorCodeUnknownInstance {
			t.Fatalf("stream.close after timeout code = %s, want unknown_instance", perr.Code)
		}
	})

	t.Run("instance destroy timeout", func(t *testing.T) {
		pluginPath := nativeGainFixture(t)
		wrapper, pidFile := writePIDPluginHostScript(t, builtTestPluginHost(t))
		cfg := config.DefaultAgentConfig()
		cfg.PluginHostPath = wrapper
		cfg.PluginPaths = []string{pluginPath}
		cfg.UDP = freeUDPConfig(t)
		opts := testOptions()
		opts.PluginHostStartTimeout = 2 * time.Second
		opts.PluginHostRequestTimeout = 100 * time.Millisecond
		opts.InstanceCreateTimeout = 2 * time.Second
		opts.PluginHostShutdownTimeout = 100 * time.Millisecond
		_, _, conn := startPluginHostTestSupervisor(t, cfg, opts)

		msg := requestOK(t, conn, proto.TypeInstanceCreate, "sess-hang-destroy", instanceCreatePayload(pluginPath))
		info, ok := msg.Result.(*proto.InstanceInfo)
		if !ok || info == nil {
			t.Fatalf("instance.create result = %#v", msg.Result)
		}
		pid := waitPIDFile(t, pidFile)
		stopProcess(t, pid)

		start := time.Now()
		perr := requestError(t, conn, proto.TypeInstanceDestroy, "sess-hang-destroy", &proto.InstanceDestroy{InstanceID: info.InstanceID})
		if perr.Code != proto.ErrorCodeTimeout {
			t.Fatalf("instance.destroy code = %s, want timeout (%v)", perr.Code, perr)
		}
		if elapsed := time.Since(start); elapsed > 3*time.Second {
			t.Fatalf("instance.destroy timeout took %v", elapsed)
		}
		waitProcessGone(t, pid)
		waitUDPPortFree(t, info.UDPEndpoint.Port)
		if perr := requestError(t, conn, proto.TypeInstanceDestroy, "sess-hang-destroy", &proto.InstanceDestroy{InstanceID: info.InstanceID}); perr.Code != proto.ErrorCodeUnknownInstance {
			t.Fatalf("destroy after timeout code = %s, want unknown_instance", perr.Code)
		}
		if perr := requestError(t, conn, proto.TypeStreamOpen, "sess-hang-destroy", &proto.StreamOpen{
			StreamID: 10, Media: proto.MediaAudio, Channels: 2, SampleRate: 48000, FramesPerPacket: 128,
		}); perr.Code != proto.ErrorCodeUnknownInstance {
			t.Fatalf("stream.open after timeout code = %s, want unknown_instance", perr.Code)
		}
	})

	t.Run("supervisor shutdown timeout", func(t *testing.T) {
		pluginPath := nativeGainFixture(t)
		wrapper, pidFile := writePIDPluginHostScript(t, builtTestPluginHost(t))
		cfg := config.DefaultAgentConfig()
		cfg.PluginHostPath = wrapper
		cfg.PluginPaths = []string{pluginPath}
		cfg.UDP = freeUDPConfig(t)
		opts := testOptions()
		opts.PluginHostStartTimeout = 2 * time.Second
		opts.InstanceCreateTimeout = 2 * time.Second
		opts.PluginHostShutdownTimeout = 100 * time.Millisecond
		sup, _, conn := startPluginHostTestSupervisor(t, cfg, opts)

		msg := requestOK(t, conn, proto.TypeInstanceCreate, "sess-hang-shutdown", instanceCreatePayload(pluginPath))
		info, ok := msg.Result.(*proto.InstanceInfo)
		if !ok || info == nil {
			t.Fatalf("instance.create result = %#v", msg.Result)
		}
		pid := waitPIDFile(t, pidFile)
		stopProcess(t, pid)

		start := time.Now()
		if err := sup.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if elapsed := time.Since(start); elapsed > 3*time.Second {
			t.Fatalf("supervisor shutdown timeout took %v", elapsed)
		}
		waitProcessGone(t, pid)
		waitUDPPortFree(t, info.UDPEndpoint.Port)
	})
}

func TestSupervisorShutdownStopsActivePluginHost(t *testing.T) {
	pluginPath := nativeGainFixture(t)
	wrapper, pidFile := writePIDPluginHostScript(t, builtTestPluginHost(t))
	cfg := config.DefaultAgentConfig()
	cfg.PluginHostPath = wrapper
	cfg.PluginPaths = []string{pluginPath}
	cfg.UDP = freeUDPConfig(t)
	opts := testOptions()
	opts.PluginHostStartTimeout = 2 * time.Second
	opts.PluginHostShutdownTimeout = 2 * time.Second
	sup, _, conn := startPluginHostTestSupervisor(t, cfg, opts)

	msg := requestOK(t, conn, proto.TypeInstanceCreate, "sess-shutdown", instanceCreatePayload(pluginPath))
	info, ok := msg.Result.(*proto.InstanceInfo)
	if !ok || info == nil {
		t.Fatalf("instance.create result = %#v", msg.Result)
	}
	pid := waitPIDFile(t, pidFile)
	if err := sup.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	waitProcessGone(t, pid)
	waitUDPPortFree(t, info.UDPEndpoint.Port)
}

func TestSupervisorRejectsInvalidPluginHostRequests(t *testing.T) {
	dir := t.TempDir()
	okPlugin := filepath.Join(dir, "gain.clap")
	if err := os.WriteFile(okPlugin, []byte("not loaded"), 0o644); err != nil {
		t.Fatalf("write plugin: %v", err)
	}
	otherPlugin := filepath.Join(dir, "other.clap")
	if err := os.WriteFile(otherPlugin, []byte("not loaded"), 0o644); err != nil {
		t.Fatalf("write other plugin: %v", err)
	}
	cfg := config.DefaultAgentConfig()
	cfg.PluginHostPath = filepath.Join(dir, "unused-pluginHost")
	cfg.PluginPaths = []string{okPlugin}
	cfg.UDP = freeUDPConfig(t)
	_, _, conn := startPluginHostTestSupervisor(t, cfg, testOptions())

	unknown := instanceCreatePayload(otherPlugin)
	if perr := requestError(t, conn, proto.TypeInstanceCreate, "sess-invalid", unknown); perr.Code != proto.ErrorCodePluginNotFound {
		t.Fatalf("unknown plugin code = %s, want plugin_not_found", perr.Code)
	}
	wrongFormat := instanceCreatePayload(okPlugin)
	wrongFormat.Plugin.Format = proto.FormatVST3
	if perr := requestError(t, conn, proto.TypeInstanceCreate, "sess-invalid", wrongFormat); perr.Code != proto.ErrorCodePluginNotFound {
		t.Fatalf("wrong format code = %s, want plugin_not_found", perr.Code)
	}
	rate := instanceCreatePayload(okPlugin)
	rate.SampleRate = 44100
	if perr := requestError(t, conn, proto.TypeInstanceCreate, "sess-invalid", rate); perr.Code != proto.ErrorCodeSampleRateMismatch {
		t.Fatalf("sample rate code = %s, want sample_rate_mismatch", perr.Code)
	}
	channels := instanceCreatePayload(okPlugin)
	channels.Channels = proto.AudioPorts{AudioIn: 1, AudioOut: 1}
	if perr := requestError(t, conn, proto.TypeInstanceCreate, "sess-invalid", channels); perr.Code != proto.ErrorCodeInvalidMessage {
		t.Fatalf("channels code = %s, want invalid_message", perr.Code)
	}
	midi := instanceCreatePayload(okPlugin)
	midi.Channels.MidiIn = 1
	if perr := requestError(t, conn, proto.TypeInstanceCreate, "sess-invalid", midi); perr.Code != proto.ErrorCodeInvalidMessage {
		t.Fatalf("midi code = %s, want invalid_message", perr.Code)
	}
	wrongNode := instanceCreatePayload(okPlugin)
	wrongNode.Target = &proto.InstanceTarget{NodeID: "other-node"}
	if perr := requestError(t, conn, proto.TypeInstanceCreate, "sess-invalid", wrongNode); perr.Code != proto.ErrorCodeNodeUnavailable {
		t.Fatalf("target node code = %s, want node_unavailable", perr.Code)
	}
	env := instanceCreatePayload(okPlugin)
	env.Target = &proto.InstanceTarget{Environment: &proto.Environment{OS: "linux", Runtime: "native"}}
	if perr := requestError(t, conn, proto.TypeInstanceCreate, "sess-invalid", env); perr.Code != proto.ErrorCodeEnvironmentUnavailable {
		t.Fatalf("target environment code = %s, want environment_unavailable", perr.Code)
	}
	if perr := requestError(t, conn, proto.TypeStreamOpen, "sess-invalid", &proto.StreamOpen{
		StreamID: 1, Media: proto.MediaAudio, Channels: 2, SampleRate: 48000, FramesPerPacket: 128,
	}); perr.Code != proto.ErrorCodeUnknownInstance {
		t.Fatalf("stream.open without instance code = %s, want unknown_instance", perr.Code)
	}
	if perr := requestError(t, conn, proto.TypeStreamStart, "sess-invalid", &proto.StreamStart{StreamID: 1}); perr.Code != proto.ErrorCodeUnknownInstance {
		t.Fatalf("stream.start without instance code = %s, want unknown_instance", perr.Code)
	}
	if perr := requestError(t, conn, proto.TypeStreamClose, "sess-invalid", &proto.StreamClose{StreamID: 1}); perr.Code != proto.ErrorCodeUnknownInstance {
		t.Fatalf("stream.close without instance code = %s, want unknown_instance", perr.Code)
	}
	if perr := requestError(t, conn, proto.TypeInstanceDestroy, "sess-invalid", &proto.InstanceDestroy{InstanceID: "inst-1"}); perr.Code != proto.ErrorCodeUnknownInstance {
		t.Fatalf("destroy without instance code = %s, want unknown_instance", perr.Code)
	}
	msg := requestOK(t, conn, proto.TypeSessionClose, "sess-invalid", &proto.SessionClose{Reason: "empty"})
	closed, ok := msg.Result.(*proto.SessionClosed)
	if !ok || closed == nil || closed.State != proto.SessionStopped {
		t.Fatalf("session.close on empty supervisor result = %#v", msg.Result)
	}
}
