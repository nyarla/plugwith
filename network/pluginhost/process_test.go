package pluginhost

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/nyarla/plugwith/internal/clapfixture"
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/proto"
)

var (
	pluginHostBuildOnce sync.Once
	pluginHostBinary    string
	pluginHostBuildDir  string
	pluginHostBuildErr  error
)

func TestMain(m *testing.M) {
	code := m.Run()
	if pluginHostBuildDir != "" {
		_ = os.RemoveAll(pluginHostBuildDir)
	}
	os.Exit(code)
}

func builtPluginHostBinary(t *testing.T) string {
	t.Helper()
	pluginHostBuildOnce.Do(func() {
		goTool := filepath.Join(runtime.GOROOT(), "bin", "go")
		if _, err := os.Stat(goTool); err != nil {
			var lookErr error
			goTool, lookErr = exec.LookPath("go")
			if lookErr != nil {
				pluginHostBuildErr = lookErr
				return
			}
		}
		dir, err := os.MkdirTemp("", "plugwith-plugin-host-test-*")
		if err != nil {
			pluginHostBuildErr = err
			return
		}
		pluginHostBuildDir = dir
		pluginHostBinary = filepath.Join(dir, "pwnet-plugin-host")
		cmd := exec.Command(goTool, "build", "-o", pluginHostBinary, "../../cmd/pwnet-plugin-host")
		output, err := cmd.CombinedOutput()
		if err != nil {
			pluginHostBuildErr = errors.New(string(output) + ": " + err.Error())
		}
	})
	if pluginHostBuildErr != nil {
		t.Fatalf("build pluginHost binary: %v", pluginHostBuildErr)
	}
	return pluginHostBinary
}

func processTestConfig(t *testing.T) config.PluginHostConfig {
	t.Helper()
	cfg := config.DefaultPluginHostConfig()
	cfg.PluginPath = filepath.Join(t.TempDir(), "gain.clap")
	return cfg
}

func TestProcessOptionsValidation(t *testing.T) {
	cfg := processTestConfig(t)
	if _, err := StartProcess(context.Background(), ProcessOptions{Config: cfg}); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("empty executable error = %v, want ErrInvalidOptions", err)
	}
	bad := cfg
	bad.PluginPath = ""
	if _, err := StartProcess(context.Background(), ProcessOptions{Executable: "/bin/true", Config: bad}); err == nil {
		t.Fatal("invalid config succeeded")
	}
}

func TestProcessLifecycle(t *testing.T) {
	bin := builtPluginHostBinary(t)
	cfg := processTestConfig(t)
	var stderr bytes.Buffer
	p, err := StartProcess(context.Background(), ProcessOptions{
		Executable: bin,
		Config:     cfg,
		Stderr:     &stderr,
	})
	if err != nil {
		t.Fatalf("StartProcess: %v", err)
	}
	pid := p.PID()
	if pid <= 0 {
		t.Fatalf("PID = %d", pid)
	}
	ready := p.Ready()
	if ready == nil || ready.PID != pid {
		t.Fatalf("Ready = %#v, PID = %d", ready, pid)
	}
	endpoint := p.UDPEndpoint()
	if endpoint == nil || endpoint.Host != cfg.UDP.BindHost ||
		endpoint.Port < cfg.UDP.PortMin || endpoint.Port > cfg.UDP.PortMax {
		t.Fatalf("UDPEndpoint = %#v, want host %s port in %d-%d",
			endpoint, cfg.UDP.BindHost, cfg.UDP.PortMin, cfg.UDP.PortMax)
	}
	ping, err := p.Ping(context.Background())
	if err != nil {
		t.Fatalf("Ping: %v", err)
	}
	if ping.PID != pid {
		t.Fatalf("Ping PID = %d, want %d", ping.PID, pid)
	}
	if err := p.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	select {
	case <-p.Done():
	default:
		t.Fatal("Done is not closed after Shutdown")
	}
	if err := p.Err(); err != nil {
		t.Fatalf("Err after clean shutdown = %v", err)
	}
	if err := p.Close(); err != nil {
		t.Fatalf("Close after Shutdown: %v", err)
	}
	if err := p.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("pluginHost process still exists: kill(0) = %v", err)
	}
	if strings.Contains(stderr.String(), "TODO") {
		t.Fatalf("unexpected stderr: %s", stderr.String())
	}
}

func TestProcessInstanceCreateFailureKeepsPluginHostAlive(t *testing.T) {
	bin := builtPluginHostBinary(t)
	p, err := StartProcess(context.Background(), ProcessOptions{
		Executable: bin,
		Config:     processTestConfig(t),
	})
	if err != nil {
		t.Fatalf("StartProcess: %v", err)
	}
	defer p.Close()
	if _, err := p.CreateInstance(context.Background()); err == nil {
		t.Fatal("CreateInstance with a missing plugin succeeded")
	} else {
		perr, ok := AsError(err)
		if !ok || perr.Code != proto.ErrorCodePluginLoadFailed {
			t.Fatalf("CreateInstance error = %v, want plugin_load_failed", err)
		}
	}
	if _, err := p.Ping(context.Background()); err != nil {
		t.Fatalf("Ping after load failure: %v", err)
	}
	if _, err := p.DestroyInstance(context.Background()); err == nil {
		t.Fatal("DestroyInstance without an active instance succeeded")
	} else {
		perr, ok := AsError(err)
		if !ok || perr.Code != proto.ErrorCodeUnknownInstance {
			t.Fatalf("DestroyInstance error = %v, want unknown_instance", err)
		}
	}
	if err := p.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
}

func TestProcessInstanceLifecycle(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping native CLAP fixture in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native CLAP fixture is not available on %s", runtime.GOOS)
	}
	if _, err := clapfixture.Compiler(); err != nil {
		t.Skipf("C compiler not available: %v", err)
	}
	pluginPath, err := clapfixture.Build(clapfixture.Spec{Name: "gain", Source: "gain"})
	if err != nil {
		t.Fatalf("build gain fixture: %v", err)
	}
	cfg := config.DefaultPluginHostConfig()
	cfg.PluginPath = pluginPath
	p, err := StartProcess(context.Background(), ProcessOptions{
		Executable: builtPluginHostBinary(t),
		Config:     cfg,
	})
	if err != nil {
		t.Fatalf("StartProcess: %v", err)
	}
	defer p.Close()
	info, err := p.CreateInstance(context.Background())
	if err != nil {
		t.Fatalf("CreateInstance: %v", err)
	}
	if info.Name != "Gain" || info.Inputs != 2 || info.Outputs != 2 ||
		info.SampleRate != 48000 || info.FramesPerPacket != 128 || info.State != InstanceStateCreated {
		t.Fatalf("InstanceInfo = %+v", info)
	}
	if info.UDPEndpoint == nil || p.UDPEndpoint() == nil ||
		*info.UDPEndpoint != *p.UDPEndpoint() {
		t.Fatalf("InstanceInfo UDPEndpoint = %+v, Ready UDPEndpoint = %+v", info.UDPEndpoint, p.UDPEndpoint())
	}
	const streamID uint64 = 5
	opened, err := p.StreamOpen(context.Background(), &StreamOpen{
		StreamID:        streamID,
		Media:           "audio",
		Channels:        2,
		SampleRate:      48000,
		FramesPerPacket: 128,
	})
	if err != nil {
		t.Fatalf("StreamOpen: %v", err)
	}
	if opened.StreamID != streamID || opened.State != StreamStateCreated ||
		opened.UDPEndpoint == nil || *opened.UDPEndpoint != *info.UDPEndpoint {
		t.Fatalf("StreamOpen result = %+v", opened)
	}
	started, err := p.StreamStart(context.Background(), streamID)
	if err != nil {
		t.Fatalf("StreamStart: %v", err)
	}
	if started.StreamID != streamID || started.State != StreamStateStarted {
		t.Fatalf("StreamStart result = %+v", started)
	}
	closed, err := p.StreamClose(context.Background(), streamID)
	if err != nil {
		t.Fatalf("StreamClose: %v", err)
	}
	if closed.StreamID != streamID || closed.State != StreamStateStopped {
		t.Fatalf("StreamClose result = %+v", closed)
	}
	if _, err := p.CreateInstance(context.Background()); err == nil {
		t.Fatal("duplicate CreateInstance succeeded")
	} else if perr, ok := AsError(err); !ok || perr.Code != proto.ErrorCodeInvalidMessage {
		t.Fatalf("duplicate CreateInstance error = %v, want invalid_message", err)
	}
	destroyed, err := p.DestroyInstance(context.Background())
	if err != nil {
		t.Fatalf("DestroyInstance: %v", err)
	}
	if destroyed.State != InstanceStateStopped {
		t.Fatalf("InstanceDestroyed = %+v", destroyed)
	}
	if _, err := p.DestroyInstance(context.Background()); err == nil {
		t.Fatal("second DestroyInstance succeeded")
	} else if perr, ok := AsError(err); !ok || perr.Code != proto.ErrorCodeUnknownInstance {
		t.Fatalf("second DestroyInstance error = %v, want unknown_instance", err)
	}
	if _, err := p.CreateInstance(context.Background()); err != nil {
		t.Fatalf("CreateInstance after destroy: %v", err)
	}
	if err := p.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
}

func TestProcessCloseUsesStdinEOF(t *testing.T) {
	bin := builtPluginHostBinary(t)
	p, err := StartProcess(context.Background(), ProcessOptions{
		Executable:      bin,
		Config:          processTestConfig(t),
		ShutdownTimeout: 2 * time.Second,
	})
	if err != nil {
		t.Fatalf("StartProcess: %v", err)
	}
	if err := p.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	select {
	case <-p.Done():
	default:
		t.Fatal("Done is not closed after Close")
	}
}

func TestProcessEarlyExitIncludesStderr(t *testing.T) {
	script := filepath.Join(t.TempDir(), "fail-pluginhost.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho boom >&2\nexit 7\n"), 0o755); err != nil {
		t.Fatalf("write script: %v", err)
	}
	start := time.Now()
	_, err := StartProcess(context.Background(), ProcessOptions{
		Executable: script,
		Config:     config.PluginHostConfig{PluginPath: "/tmp/gain.clap", UDP: config.DefaultPluginHostUDPConfig(), Audio: config.DefaultAudioConfig()},
	})
	if err == nil {
		t.Fatal("StartProcess succeeded with failing pluginHost")
	}
	if !errors.Is(err, ErrProcessExited) {
		t.Fatalf("StartProcess error = %v, want ErrProcessExited", err)
	}
	if !strings.Contains(err.Error(), "boom") || !strings.Contains(err.Error(), "exit status 7") {
		t.Fatalf("error lacks stderr/status: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("early exit took %v", elapsed)
	}
}

func TestProcessKillReportsUnexpectedExit(t *testing.T) {
	bin := builtPluginHostBinary(t)
	p, err := StartProcess(context.Background(), ProcessOptions{
		Executable: bin,
		Config:     processTestConfig(t),
	})
	if err != nil {
		t.Fatalf("StartProcess: %v", err)
	}
	if err := p.Kill(); err != nil {
		t.Fatalf("Kill: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err = p.Wait(ctx)
	if !errors.Is(err, ErrProcessExited) {
		t.Fatalf("Wait error = %v, want ErrProcessExited", err)
	}
	if _, err := p.Ping(ctx); err == nil {
		t.Fatal("Ping after process exit succeeded")
	}
	if err := p.Close(); err == nil {
		t.Fatal("Close after abnormal exit succeeded")
	}
}

func TestProcessRequestTimeoutAndKillOnClose(t *testing.T) {
	script := filepath.Join(t.TempDir(), "hang-pluginhost.sh")
	content := "#!/bin/sh\nprintf '{\"v\":1,\"type\":\"ready\",\"id\":\"r1\",\"payload\":{\"pid\":%s,\"udpEndpoint\":{\"host\":\"127.0.0.1\",\"port\":20000}}}\\n' \"$$\"\nexec sleep 30\n"
	if err := os.WriteFile(script, []byte(content), 0o755); err != nil {
		t.Fatalf("write script: %v", err)
	}
	p, err := StartProcess(context.Background(), ProcessOptions{
		Executable:      script,
		Config:          config.PluginHostConfig{PluginPath: "/tmp/gain.clap", UDP: config.DefaultPluginHostUDPConfig(), Audio: config.DefaultAudioConfig()},
		ShutdownTimeout: 200 * time.Millisecond,
		RequestTimeout:  200 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("StartProcess: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err = p.Ping(ctx)
	if !errors.Is(err, ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Ping timeout error = %v, want ErrTimeout and DeadlineExceeded", err)
	}
	start := time.Now()
	err = p.Close()
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("Close error = %v, want ErrTimeout", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("Close took %v", elapsed)
	}
	select {
	case <-p.Done():
	default:
		t.Fatal("Done is not closed after forced Close")
	}
}

func TestProcessStartTimeout(t *testing.T) {
	script := filepath.Join(t.TempDir(), "silent-pluginhost.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatalf("write script: %v", err)
	}
	start := time.Now()
	_, err := StartProcess(context.Background(), ProcessOptions{
		Executable:   script,
		Config:       config.PluginHostConfig{PluginPath: "/tmp/gain.clap", UDP: config.DefaultPluginHostUDPConfig(), Audio: config.DefaultAudioConfig()},
		StartTimeout: 150 * time.Millisecond,
	})
	if !errors.Is(err, ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("StartProcess error = %v, want ErrTimeout and DeadlineExceeded", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("StartProcess timeout took %v", elapsed)
	}
}

func TestProcessGarbageStdoutIsProtocolError(t *testing.T) {
	script := filepath.Join(t.TempDir(), "garbage-pluginhost.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf 'not-json\\n'\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatalf("write script: %v", err)
	}
	start := time.Now()
	_, err := StartProcess(context.Background(), ProcessOptions{
		Executable: script,
		Config:     config.PluginHostConfig{PluginPath: "/tmp/gain.clap", UDP: config.DefaultPluginHostUDPConfig(), Audio: config.DefaultAudioConfig()},
	})
	if !errors.Is(err, ErrProtocol) {
		t.Fatalf("StartProcess error = %v, want ErrProtocol", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("garbage stdout detection took %v", elapsed)
	}
}

func TestProcessImmediateExitZeroBeforeReady(t *testing.T) {
	script := filepath.Join(t.TempDir(), "exit-zero.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("write script: %v", err)
	}
	_, err := StartProcess(context.Background(), ProcessOptions{
		Executable: script,
		Config:     config.PluginHostConfig{PluginPath: "/tmp/gain.clap", UDP: config.DefaultPluginHostUDPConfig(), Audio: config.DefaultAudioConfig()},
	})
	if !errors.Is(err, ErrProcessExited) {
		t.Fatalf("StartProcess error = %v, want ErrProcessExited", err)
	}
}

func TestProcessMissingExecutable(t *testing.T) {
	_, err := StartProcess(context.Background(), ProcessOptions{
		Executable: filepath.Join(t.TempDir(), "missing-pluginHost"),
		Config:     processTestConfig(t),
	})
	if err == nil {
		t.Fatal("StartProcess with missing executable succeeded")
	}
}

func TestProcessConcurrentPings(t *testing.T) {
	bin := builtPluginHostBinary(t)
	p, err := StartProcess(context.Background(), ProcessOptions{
		Executable: bin,
		Config:     processTestConfig(t),
	})
	if err != nil {
		t.Fatalf("StartProcess: %v", err)
	}
	defer p.Close()
	const pluginHosts = 16
	results := make(chan error, pluginHosts)
	for i := 0; i < pluginHosts; i++ {
		go func() {
			res, err := p.Ping(context.Background())
			if err == nil && (res == nil || res.PID != p.PID()) {
				err = errors.New("ping returned unexpected PID")
			}
			results <- err
		}()
	}
	for i := 0; i < pluginHosts; i++ {
		if err := <-results; err != nil {
			t.Fatalf("concurrent Ping %d: %v", i, err)
		}
	}
}

func TestRawIPCInvalidMessagesAndShutdown(t *testing.T) {
	bin := builtPluginHostBinary(t)
	cfg := processTestConfig(t)
	cmd := exec.Command(bin, pluginHostArgs(cfg)...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("StdinPipe: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe: %v", err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	reader := NewFrameReader(stdout, DefaultMaxFrameBytes)
	writer := NewFrameWriter(stdin, DefaultMaxFrameBytes)
	readMsg := func() *Message {
		t.Helper()
		type result struct {
			msg *Message
			err error
		}
		ch := make(chan result, 1)
		go func() {
			frame, err := reader.ReadFrame()
			if err != nil {
				ch <- result{err: err}
				return
			}
			msg, err := Decode(frame)
			ch <- result{msg: msg, err: err}
		}()
		select {
		case res := <-ch:
			if res.err != nil {
				t.Fatalf("read message: %v", res.err)
			}
			return res.msg
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for pluginHost message")
			return nil
		}
	}
	writeFrame := func(frame []byte) {
		t.Helper()
		done := make(chan error, 1)
		go func() { done <- writer.WriteFrame(frame) }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("WriteFrame: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("timed out writing pluginHost frame")
		}
	}

	ready := readMsg()
	if ready.Type != TypeReady {
		t.Fatalf("ready = %#v", ready)
	}
	if readyPayload, ok := ready.Payload.(*Ready); !ok || readyPayload.PID != cmd.Process.Pid {
		t.Fatalf("ready payload = %#v, cmd pid = %d", ready.Payload, cmd.Process.Pid)
	}

	writeFrame([]byte("{not json"))
	errMsg := readMsg()
	if errMsg.Type != TypeError || errMsg.Error == nil || errMsg.Error.Code != proto.ErrorCodeInvalidMessage || errMsg.ReplyTo != "" {
		t.Fatalf("invalid json error = %#v", errMsg)
	}

	writeFrame([]byte(`{"v":2,"type":"ping","id":"v2","payload":{}}`))
	errMsg = readMsg()
	if errMsg.Error == nil || errMsg.Error.Code != proto.ErrorCodeUnsupportedVersion || errMsg.ReplyTo != "v2" {
		t.Fatalf("version error = %#v", errMsg)
	}

	writeFrame([]byte(`{"v":1,"type":"future","id":"f1","payload":{}}`))
	errMsg = readMsg()
	if errMsg.Error == nil || errMsg.Error.Code != proto.ErrorCodeUnsupportedMessage || errMsg.ReplyTo != "f1" {
		t.Fatalf("unknown type error = %#v", errMsg)
	}

	writeFrame([]byte(`{"v":1,"type":"ping","id":"pbad","payload":[]}`))
	errMsg = readMsg()
	if errMsg.Error == nil || errMsg.Error.Code != proto.ErrorCodeInvalidMessage || errMsg.ReplyTo != "pbad" {
		t.Fatalf("payload error = %#v", errMsg)
	}

	writeFrame([]byte(`{"v":1,"type":"ping","id":"resp","replyTo":"x","ok":true,"result":{"pid":1}}`))
	errMsg = readMsg()
	if errMsg.Error == nil || errMsg.Error.Code != proto.ErrorCodeInvalidMessage || errMsg.ReplyTo != "resp" {
		t.Fatalf("response direction error = %#v", errMsg)
	}

	pingReq := mustRequest(t, "ping-1", TypePing, &Ping{})
	pingData, err := Encode(pingReq)
	if err != nil {
		t.Fatalf("Encode ping: %v", err)
	}
	writeFrame(pingData)
	pingResp := readMsg()
	if pingResp.Type != TypePing || pingResp.ReplyTo != "ping-1" || pingResp.Error != nil {
		t.Fatalf("ping response = %#v", pingResp)
	}
	if result, ok := pingResp.Result.(*PingResult); !ok || result.PID != cmd.Process.Pid {
		t.Fatalf("ping result = %#v", pingResp.Result)
	}

	shutdownReq := mustRequest(t, "shutdown-1", TypeShutdown, &Shutdown{})
	shutdownData, err := Encode(shutdownReq)
	if err != nil {
		t.Fatalf("Encode shutdown: %v", err)
	}
	writeFrame(shutdownData)
	shutdownResp := readMsg()
	if shutdownResp.Type != TypeShutdown || shutdownResp.ReplyTo != "shutdown-1" || shutdownResp.Error != nil {
		t.Fatalf("shutdown response = %#v", shutdownResp)
	}
	if result, ok := shutdownResp.Result.(*ShutdownResult); !ok || result.State != ShutdownStateStopped {
		t.Fatalf("shutdown result = %#v", shutdownResp.Result)
	}
	eofCh := make(chan error, 1)
	go func() {
		_, err := reader.ReadFrame()
		eofCh <- err
	}()
	select {
	case err := <-eofCh:
		if !errors.Is(err, io.EOF) {
			t.Fatalf("frame after shutdown = %v, want EOF", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for pluginHost stdout EOF")
	}
	waitCh := make(chan error, 1)
	go func() { waitCh <- cmd.Wait() }()
	select {
	case err := <-waitCh:
		if err != nil {
			t.Fatalf("pluginHost wait after shutdown: %v, stderr=%s", err, stderr.String())
		}
	case <-time.After(3 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("pluginHost did not exit after shutdown")
	}
}

func TestProcessCustomStderrCaptureBytes(t *testing.T) {
	script := filepath.Join(t.TempDir(), "long-stderr.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf 'prefix-0123456789-tail' >&2\nexit 3\n"), 0o755); err != nil {
		t.Fatalf("write script: %v", err)
	}
	_, err := StartProcess(context.Background(), ProcessOptions{
		Executable:         script,
		Config:             processTestConfig(t),
		StderrCaptureBytes: 8,
	})
	if err == nil || !errors.Is(err, ErrProcessExited) {
		t.Fatalf("StartProcess error = %v, want ErrProcessExited", err)
	}
	if !strings.Contains(err.Error(), "89-tail") || strings.Contains(err.Error(), "prefix") {
		t.Fatalf("error did not keep only the configured stderr tail: %v", err)
	}
}

func TestProcessRequestIDPrefix(t *testing.T) {
	bin := builtPluginHostBinary(t)
	p, err := StartProcess(context.Background(), ProcessOptions{
		Executable:      bin,
		Config:          processTestConfig(t),
		RequestIDPrefix: "custom-",
	})
	if err != nil {
		t.Fatalf("StartProcess: %v", err)
	}
	defer p.Close()
	msg, err := p.Request(context.Background(), TypePing, &Ping{})
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	if !strings.HasPrefix(msg.ReplyTo, "custom-") {
		t.Fatalf("ReplyTo = %q, want custom- prefix", msg.ReplyTo)
	}
}

func TestProcessDeliversPWN003EventsWithoutBlockingRequests(t *testing.T) {
	script := filepath.Join(t.TempDir(), "events-pluginhost.sh")
	content := `#!/bin/sh
printf '{"v":1,"type":"ready","id":"r1","payload":{"pid":%s,"udpEndpoint":{"host":"127.0.0.1","port":20001}}}\n' "$$"
printf '{"v":1,"type":"event.param_changed","id":"evt-1","payload":{"parameterId":"id:1","value":0.5,"index":0,"display":"-6 dB"}}\n'
IFS= read -r line
printf '{"v":1,"type":"ping","id":"p1","replyTo":"req-1","ok":true,"result":{"pid":%s}}\n' "$$"
while IFS= read -r _; do :; done
`
	if err := os.WriteFile(script, []byte(content), 0o755); err != nil {
		t.Fatalf("write script: %v", err)
	}
	for _, viaCallback := range []bool{false, true} {
		t.Run(map[bool]string{false: "events channel", true: "callback"}[viaCallback], func(t *testing.T) {
			events := make(chan *EventParamChanged, 1)
			opts := ProcessOptions{
				Executable: script,
				Config:     processTestConfig(t),
			}
			if viaCallback {
				opts.EventHandler = func(event *EventParamChanged) {
					events <- event
				}
			}
			p, err := StartProcess(context.Background(), opts)
			if err != nil {
				t.Fatalf("StartProcess: %v", err)
			}
			defer p.Close()
			if !viaCallback {
				go func() {
					select {
					case event := <-p.Events():
						if event != nil {
							events <- event
						}
					case <-time.After(2 * time.Second):
					}
				}()
			}
			select {
			case event := <-events:
				if event.ParameterID != "id:1" || event.Value != 0.5 ||
					event.Index == nil || *event.Index != 0 || event.Display != "-6 dB" {
					t.Fatalf("event = %#v", event)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("timed out waiting for event")
			}
			ping, err := p.Ping(context.Background())
			if err != nil {
				t.Fatalf("Ping after event: %v", err)
			}
			if ping.PID <= 0 {
				t.Fatalf("Ping PID = %d", ping.PID)
			}
			if err := p.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}
		})
	}
}

func TestProcessDropsEventsWithoutBlockingAndSkipsInvalidEvent(t *testing.T) {
	t.Run("buffer overflow", func(t *testing.T) {
		script := filepath.Join(t.TempDir(), "many-events.sh")
		content := `#!/bin/sh
printf '{"v":1,"type":"ready","id":"r1","payload":{"pid":%s,"udpEndpoint":{"host":"127.0.0.1","port":20001}}}\n' "$$"
printf '{"v":1,"type":"event.param_changed","id":"evt-1","payload":{"parameterId":"id:1","value":0.1}}\n'
printf '{"v":1,"type":"event.param_changed","id":"evt-2","payload":{"parameterId":"id:2","value":0.2}}\n'
printf '{"v":1,"type":"event.param_changed","id":"evt-3","payload":{"parameterId":"id:3","value":0.3}}\n'
IFS= read -r line
printf '{"v":1,"type":"ping","id":"p1","replyTo":"req-1","ok":true,"result":{"pid":%s}}\n' "$$"
while IFS= read -r _; do :; done
`
		if err := os.WriteFile(script, []byte(content), 0o755); err != nil {
			t.Fatalf("write script: %v", err)
		}
		p, err := StartProcess(context.Background(), ProcessOptions{
			Executable:  script,
			Config:      processTestConfig(t),
			EventBuffer: 1,
		})
		if err != nil {
			t.Fatalf("StartProcess: %v", err)
		}
		defer p.Close()
		deadline := time.Now().Add(2 * time.Second)
		for p.DroppedEvents() < 2 && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		if p.DroppedEvents() < 2 {
			t.Fatalf("DroppedEvents = %d, want at least 2", p.DroppedEvents())
		}
		if _, err := p.Ping(context.Background()); err != nil {
			t.Fatalf("Ping with full event queue: %v", err)
		}
		select {
		case event := <-p.Events():
			if event == nil || event.ParameterID != "id:1" {
				t.Fatalf("first queued event = %#v", event)
			}
		case <-time.After(time.Second):
			t.Fatal("timed out reading queued event")
		}
		if err := p.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})

	t.Run("invalid event", func(t *testing.T) {
		script := filepath.Join(t.TempDir(), "bad-event.sh")
		content := `#!/bin/sh
printf '{"v":1,"type":"ready","id":"r1","payload":{"pid":%s,"udpEndpoint":{"host":"127.0.0.1","port":20001}}}\n' "$$"
printf '{"v":1,"type":"event.param_changed","id":"evt-bad","payload":{"parameterId":"id:1"}}\n'
IFS= read -r line
printf '{"v":1,"type":"ping","id":"p1","replyTo":"req-1","ok":true,"result":{"pid":%s}}\n' "$$"
while IFS= read -r _; do :; done
`
		if err := os.WriteFile(script, []byte(content), 0o755); err != nil {
			t.Fatalf("write script: %v", err)
		}
		p, err := StartProcess(context.Background(), ProcessOptions{
			Executable: script,
			Config:     processTestConfig(t),
		})
		if err != nil {
			t.Fatalf("StartProcess: %v", err)
		}
		defer p.Close()
		if _, err := p.Ping(context.Background()); err != nil {
			t.Fatalf("Ping after invalid event: %v", err)
		}
		select {
		case event := <-p.Events():
			t.Fatalf("invalid event was delivered: %#v", event)
		default:
		}
		if err := p.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})
}

func TestProcessPWN003InstancePayloadAndParamAPI(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping native CLAP fixture in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native CLAP fixture is not available on %s", runtime.GOOS)
	}
	if _, err := clapfixture.Compiler(); err != nil {
		t.Skipf("C compiler not available: %v", err)
	}
	pluginPath, err := clapfixture.Build(clapfixture.Spec{Name: "gain", Source: "gain"})
	if err != nil {
		t.Fatalf("build gain fixture: %v", err)
	}
	cfg := config.DefaultPluginHostConfig()
	cfg.PluginPath = pluginPath
	p, err := StartProcess(context.Background(), ProcessOptions{
		Executable: builtPluginHostBinary(t),
		Config:     cfg,
	})
	if err != nil {
		t.Fatalf("StartProcess: %v", err)
	}
	defer p.Close()

	if _, err := p.ListParams(context.Background()); err == nil {
		t.Fatal("ListParams before instance.create succeeded")
	} else if perr, ok := AsError(err); !ok || perr.Code != proto.ErrorCodeUnknownInstance {
		t.Fatalf("ListParams before instance error = %v, want unknown_instance", err)
	}
	if _, err := p.CreateInstance(context.Background(), &InstanceCreate{
		Plugin: &PluginSelection{Format: PluginFormatVST3, Path: pluginPath},
	}); err == nil {
		t.Fatal("CreateInstance with mismatched format succeeded")
	} else if perr, ok := AsError(err); !ok || perr.Code != proto.ErrorCodeInvalidMessage {
		t.Fatalf("CreateInstance mismatch error = %v, want invalid_message", err)
	}

	info, err := p.CreateInstance(context.Background(), &InstanceCreate{
		Plugin:          &PluginSelection{Format: PluginFormatCLAP, Path: pluginPath, ID: "jp.nyarla.plugwith.gain"},
		SampleRate:      48000,
		FramesPerPacket: 128,
	})
	if err != nil {
		t.Fatalf("CreateInstance with payload: %v", err)
	}
	if info.Name != "Gain" || info.Format != PluginFormatCLAP ||
		info.PluginID != "jp.nyarla.plugwith.gain" ||
		info.Inputs != 2 || info.Outputs != 2 ||
		info.MidiIn != 1 || info.MidiOut != 1 ||
		info.SampleRate != 48000 || info.FramesPerPacket != 128 ||
		len(info.SampleFormats) == 0 || info.SampleFormats[0] != "float32" {
		t.Fatalf("InstanceInfo = %+v", info)
	}

	list, err := p.ListParams(context.Background())
	if err != nil {
		t.Fatalf("ListParams: %v", err)
	}
	if len(list.Parameters) == 0 {
		t.Fatal("ListParams returned no parameters")
	}
	if found := func() bool {
		for _, param := range list.Parameters {
			if param.ParameterID == "id:1" {
				return true
			}
		}
		return false
	}(); !found {
		t.Fatalf("ListParams missing id:1: %+v", list.Parameters)
	}
	indexZero := 0
	got, err := p.GetParam(context.Background(), &ParamGet{Index: &indexZero, ParameterID: "id:1"})
	if err != nil {
		t.Fatalf("GetParam: %v", err)
	}
	if got.ParameterID != "id:1" || got.Index != 0 {
		t.Fatalf("GetParam = %+v", got)
	}
	set, err := p.SetParam(context.Background(), &ParamSet{ParameterID: "id:1", Value: 0.5})
	if err != nil {
		t.Fatalf("SetParam: %v", err)
	}
	if set.ParameterID != "id:1" || set.Value < 0.49 || set.Value > 0.51 || set.Display == "" {
		t.Fatalf("SetParam = %+v", set)
	}
	badIndex := 999
	if _, err := p.GetParam(context.Background(), &ParamGet{Index: &badIndex}); err == nil {
		t.Fatal("GetParam with unknown index succeeded")
	} else if perr, ok := AsError(err); !ok || perr.Code != proto.ErrorCodeParameterNotFound {
		t.Fatalf("GetParam unknown index error = %v, want parameter_not_found", err)
	}
	if _, err := p.GetParam(context.Background(), &ParamGet{ParameterID: "id:999"}); err == nil {
		t.Fatal("GetParam with unknown parameterId succeeded")
	} else if perr, ok := AsError(err); !ok || perr.Code != proto.ErrorCodeParameterNotFound {
		t.Fatalf("GetParam unknown id error = %v, want parameter_not_found", err)
	}
	if _, err := p.GetParam(context.Background(), &ParamGet{Index: &indexZero, ParameterID: "index:0"}); err == nil {
		t.Fatal("GetParam with mismatched namespace id succeeded")
	} else if perr, ok := AsError(err); !ok || perr.Code != proto.ErrorCodeParameterNotFound {
		t.Fatalf("GetParam mismatched namespace error = %v, want parameter_not_found", err)
	}
	if _, err := p.DestroyInstance(context.Background()); err != nil {
		t.Fatalf("DestroyInstance: %v", err)
	}
	if _, err := p.ListParams(context.Background()); err == nil {
		t.Fatal("ListParams after destroy succeeded")
	} else if perr, ok := AsError(err); !ok || perr.Code != proto.ErrorCodeUnknownInstance {
		t.Fatalf("ListParams after destroy error = %v, want unknown_instance", err)
	}
	if err := p.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
}

func TestPluginHostArgsPWN003(t *testing.T) {
	cfg := processTestConfig(t)
	cfg.PluginFormat = "vst3"
	cfg.PluginID = "com.example.synth"
	args := pluginHostArgs(cfg)
	got := map[string]string{}
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "-plugin-format" || args[i] == "-plugin-id" {
			got[args[i]] = args[i+1]
		}
	}
	if got["-plugin-format"] != "vst3" || got["-plugin-id"] != "com.example.synth" {
		t.Fatalf("pluginHostArgs = %v, want plugin format/id", args)
	}
}

func TestProcessPWN003ConfigDefaultsAndFormatMismatch(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping native CLAP fixture in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native CLAP fixture is not available on %s", runtime.GOOS)
	}
	if _, err := clapfixture.Compiler(); err != nil {
		t.Skipf("C compiler not available: %v", err)
	}
	pluginPath, err := clapfixture.Build(clapfixture.Spec{Name: "gain", Source: "gain"})
	if err != nil {
		t.Fatalf("build gain fixture: %v", err)
	}
	bin := builtPluginHostBinary(t)
	t.Run("defaults", func(t *testing.T) {
		cfg := config.DefaultPluginHostConfig()
		cfg.PluginPath = pluginPath
		cfg.PluginFormat = "clap"
		cfg.PluginID = "jp.nyarla.plugwith.gain"
		p, err := StartProcess(context.Background(), ProcessOptions{Executable: bin, Config: cfg})
		if err != nil {
			t.Fatalf("StartProcess: %v", err)
		}
		defer p.Close()
		info, err := p.CreateInstance(context.Background())
		if err != nil {
			t.Fatalf("CreateInstance: %v", err)
		}
		if info.Format != "clap" || info.PluginID != "jp.nyarla.plugwith.gain" {
			t.Fatalf("InstanceInfo = %+v", info)
		}
		if err := p.Shutdown(context.Background()); err != nil {
			t.Fatalf("Shutdown: %v", err)
		}
	})
	t.Run("mismatch", func(t *testing.T) {
		cfg := config.DefaultPluginHostConfig()
		cfg.PluginPath = pluginPath
		cfg.PluginFormat = "vst3"
		cfg.PluginID = "some.id"
		p, err := StartProcess(context.Background(), ProcessOptions{Executable: bin, Config: cfg})
		if err != nil {
			t.Fatalf("StartProcess: %v", err)
		}
		defer p.Close()
		if _, err := p.CreateInstance(context.Background()); err == nil {
			t.Fatal("CreateInstance with mismatched configured format succeeded")
		} else if perr, ok := AsError(err); !ok || perr.Code != proto.ErrorCodeInvalidMessage {
			t.Fatalf("CreateInstance mismatch error = %v, want invalid_message", err)
		}
		if _, err := p.Ping(context.Background()); err != nil {
			t.Fatalf("Ping after mismatch: %v", err)
		}
		if err := p.Shutdown(context.Background()); err != nil {
			t.Fatalf("Shutdown: %v", err)
		}
	})
}

func TestProcessDeliversStreamStateEvents(t *testing.T) {
	script := filepath.Join(t.TempDir(), "stream-events-pluginhost.sh")
	content := `#!/bin/sh
printf '{"v":1,"type":"ready","id":"r1","payload":{"pid":%s,"udpEndpoint":{"host":"127.0.0.1","port":20001}}}\n' "$$"
printf '{"v":1,"type":"event.stream_state","id":"evt-stream-1","payload":{"streamId":9,"state":"failed","error":{"code":"plugin_load_failed","message":"process failed"}}}\n'
IFS= read -r line
printf '{"v":1,"type":"ping","id":"p1","replyTo":"req-1","ok":true,"result":{"pid":%s}}\n' "$$"
while IFS= read -r _; do :; done
`
	if err := os.WriteFile(script, []byte(content), 0o755); err != nil {
		t.Fatalf("write script: %v", err)
	}
	for _, viaCallback := range []bool{false, true} {
		t.Run(map[bool]string{false: "events channel", true: "callback"}[viaCallback], func(t *testing.T) {
			events := make(chan *EventStreamState, 1)
			opts := ProcessOptions{
				Executable: script,
				Config:     processTestConfig(t),
			}
			if viaCallback {
				opts.StreamEventHandler = func(event *EventStreamState) {
					events <- event
				}
			}
			p, err := StartProcess(context.Background(), opts)
			if err != nil {
				t.Fatalf("StartProcess: %v", err)
			}
			defer p.Close()
			if !viaCallback {
				go func() {
					select {
					case event := <-p.StreamEvents():
						if event != nil {
							events <- event
						}
					case <-time.After(2 * time.Second):
					}
				}()
			}
			select {
			case event := <-events:
				if event.StreamID != 9 || event.State != StreamStateFailed ||
					event.Error == nil || event.Error.Code != proto.ErrorCodePluginLoadFailed ||
					event.Error.Message != "process failed" {
					t.Fatalf("event = %#v", event)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("timed out waiting for stream state event")
			}
			ping, err := p.Ping(context.Background())
			if err != nil || ping.PID <= 0 {
				t.Fatalf("Ping after event = %+v, %v", ping, err)
			}
			if err := p.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}
		})
	}
}
