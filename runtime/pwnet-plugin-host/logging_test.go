package pwnetpluginhost

import (
	"bytes"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nyarla/plugwith/logging"
	"github.com/nyarla/plugwith/network/audio"
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/fixture"
	"github.com/nyarla/plugwith/network/pluginhost"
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

func newPluginHostTestLogger(t *testing.T, level logging.Level, output *lockedBuffer) *logging.Logger {
	t.Helper()
	logger, err := logging.New(logging.Config{Level: level, Output: output})
	if err != nil {
		t.Fatalf("logging.New: %v", err)
	}
	return logger
}

func waitForPluginHostLog(t *testing.T, output *lockedBuffer, want string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if strings.Contains(output.String(), want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for log %q:\n%s", want, output.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestRunLogsLifecycleAndRequestsByLevel(t *testing.T) {
	requireNativeFixture(t)
	cfg := pluginTestConfig(t, gainModule)
	var input bytes.Buffer
	input.Write(frameLine(t, mustRequest(t, "ping-1", pluginhost.TypePing, &pluginhost.Ping{})))
	input.WriteString("{not json\n")
	input.Write(frameLine(t, mustRequest(t, "create-1", pluginhost.TypeInstanceCreate, &pluginhost.InstanceCreate{})))
	input.Write(frameLine(t, mustRequest(t, "create-2", pluginhost.TypeInstanceCreate, &pluginhost.InstanceCreate{})))
	input.Write(frameLine(t, mustRequest(t, "open-1", pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{StreamID: 11})))
	input.Write(frameLine(t, mustRequest(t, "start-1", pluginhost.TypeStreamStart, &pluginhost.StreamStart{StreamID: 11})))
	input.Write(frameLine(t, mustRequest(t, "close-1", pluginhost.TypeStreamClose, &pluginhost.StreamClose{StreamID: 11, Reason: "done"})))
	input.Write(frameLine(t, mustRequest(t, "destroy-1", pluginhost.TypeInstanceDestroy, &pluginhost.InstanceDestroy{})))
	input.Write(frameLine(t, mustRequest(t, "shutdown-1", pluginhost.TypeShutdown, &pluginhost.Shutdown{Reason: "test done"})))

	var output lockedBuffer
	logger := newPluginHostTestLogger(t, logging.LevelDebug, &output)
	var out bytes.Buffer
	if err := Run(cfg, &input, &out, Options{Logger: logger}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	got := output.String()
	for _, want := range []string{
		"[DEBUG] starting pluginHost: plugin=" + gainModule,
		"[DEBUG] pluginHost options: max-frame-bytes=65536 id-prefix=plugin-host-",
		"[INFO] pluginHost UDP socket bound: 127.0.0.1:",
		"[INFO] pluginHost ready: pid=",
		"[DEBUG] request received: type=ping id=ping-1",
		"[WARN] local IPC message rejected: code=invalid_message",
		"[DEBUG] instance.create: loading plugin=" + gainModule,
		"[INFO] plugin instance created: name=\"Gain\"",
		"[WARN] instance.create rejected: plugin instance already exists",
		"[DEBUG] opening stream: id=11",
		"[INFO] stream opened: id=11",
		"[DEBUG] starting stream: id=11",
		"[INFO] stream started: id=11",
		"[DEBUG] stream.close requested: id=11 reason=\"done\"",
		"[INFO] stream closed: id=11",
		"[INFO] plugin instance destroyed: name=\"Gain\"",
		"[INFO] pluginHost shutdown requested: id=shutdown-1 reason=\"test done\"",
		"[INFO] pluginHost stopped: shutdown",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("pluginHost log does not contain %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "[ERROR]") {
		t.Errorf("successful lifecycle logged an error:\n%s", got)
	}
}

func TestRunLogsWarningsOnlyAtWarnLevel(t *testing.T) {
	cfg := testPluginHostConfig(t)
	var input bytes.Buffer
	input.WriteString("{not json\n")
	input.Write(frameLine(t, mustRequest(t, "shutdown-1", pluginhost.TypeShutdown, &pluginhost.Shutdown{Reason: "test done"})))
	var output lockedBuffer
	logger := newPluginHostTestLogger(t, logging.LevelWarn, &output)
	var out bytes.Buffer
	if err := Run(cfg, &input, &out, Options{Logger: logger}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	got := output.String()
	if !strings.Contains(got, "[WARN] local IPC message rejected: code=invalid_message") {
		t.Fatalf("warn log missing invalid message warning:\n%s", got)
	}
	for _, unwanted := range []string{"[DEBUG]", "[INFO]", "[ERROR]"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("warn level log contains %s:\n%s", unwanted, got)
		}
	}
}

func TestRunLogsStartupAndReadFailuresAtError(t *testing.T) {
	t.Run("invalid config", func(t *testing.T) {
		var output lockedBuffer
		logger := newPluginHostTestLogger(t, logging.LevelError, &output)
		cfg := config.DefaultPluginHostConfig()
		var out bytes.Buffer
		if err := Run(cfg, strings.NewReader(""), &out, Options{Logger: logger}); err == nil {
			t.Fatal("Run with invalid config succeeded")
		}
		got := output.String()
		if !strings.Contains(got, "[ERROR] cannot start pluginHost:") {
			t.Fatalf("error log missing config failure:\n%s", got)
		}
		for _, unwanted := range []string{"[DEBUG]", "[INFO]", "[WARN]"} {
			if strings.Contains(got, unwanted) {
				t.Errorf("error level log contains %s:\n%s", unwanted, got)
			}
		}
	})

	t.Run("bind failure", func(t *testing.T) {
		reserved, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
		if err != nil {
			t.Fatalf("ListenUDP: %v", err)
		}
		defer reserved.Close()
		port := uint16(reserved.LocalAddr().(*net.UDPAddr).Port)
		cfg := testPluginHostConfig(t)
		cfg.UDP = config.UDPConfig{BindHost: "127.0.0.1", PortMin: port, PortMax: port}

		var output lockedBuffer
		logger := newPluginHostTestLogger(t, logging.LevelError, &output)
		var out bytes.Buffer
		if err := Run(cfg, strings.NewReader(""), &out, Options{Logger: logger}); err == nil {
			t.Fatal("Run on an occupied UDP port succeeded")
		}
		got := output.String()
		if !strings.Contains(got, "[ERROR] cannot start pluginHost:") || !strings.Contains(got, "UDP") {
			t.Fatalf("error log missing bind failure:\n%s", got)
		}
		for _, unwanted := range []string{"[DEBUG]", "[INFO]", "[WARN]"} {
			if strings.Contains(got, unwanted) {
				t.Errorf("error level log contains %s:\n%s", unwanted, got)
			}
		}
	})

	t.Run("truncated frame", func(t *testing.T) {
		var output lockedBuffer
		logger := newPluginHostTestLogger(t, logging.LevelError, &output)
		var out bytes.Buffer
		if err := Run(testPluginHostConfig(t), strings.NewReader(`{"v":1`), &out, Options{Logger: logger}); err == nil {
			t.Fatal("Run with truncated frame succeeded")
		}
		got := output.String()
		if !strings.Contains(got, "[ERROR] local IPC read failed:") || !strings.Contains(got, "truncated") {
			t.Fatalf("error log missing truncated frame failure:\n%s", got)
		}
		for _, unwanted := range []string{"[DEBUG]", "[INFO]", "[WARN]"} {
			if strings.Contains(got, unwanted) {
				t.Errorf("error level log contains %s:\n%s", unwanted, got)
			}
		}
	})
}

func TestRunLogsAudioPacketProcessingByLevel(t *testing.T) {
	requireNativeFixture(t)
	cfg := pluginTestConfig(t, gainModule)
	var output lockedBuffer
	logger := newPluginHostTestLogger(t, logging.LevelDebug, &output)
	session, _ := startPluginHostTestSessionWithOptions(t, cfg, Options{
		PID:                4242,
		Logger:             logger,
		streamReorderDelay: 100 * time.Millisecond,
	})

	session.expectSuccess(pluginhost.TypeInstanceCreate, &pluginhost.InstanceCreate{})
	const streamID uint64 = 42
	openMsg := session.expectSuccess(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{
		StreamID:        streamID,
		Media:           "audio",
		Channels:        uint16(fixture.Channels),
		SampleRate:      fixture.SampleRate,
		FramesPerPacket: uint16(fixture.FramesPerPacket),
	})
	opened, ok := openMsg.Result.(*pluginhost.StreamOpenResult)
	if !ok || opened == nil || opened.UDPEndpoint == nil {
		t.Fatalf("stream.open result = %#v", openMsg.Result)
	}
	session.expectSuccess(pluginhost.TypeStreamStart, &pluginhost.StreamStart{StreamID: streamID})

	peer := newTestUDPPeer(t)
	addr := pluginHostUDPAddr(t, opened.UDPEndpoint)
	if _, err := peer.WriteToUDP([]byte("bad"), addr); err != nil {
		t.Fatalf("write invalid audio packet: %v", err)
	}
	waitForPluginHostLog(t, &output, "[WARN] dropping invalid audio packet: stream=42")

	codec := audio.DefaultCodec()
	input, err := fixture.InputBlock(0)
	if err != nil {
		t.Fatalf("InputBlock: %v", err)
	}
	encoded, err := codec.EncodeAudio(audio.AudioPacket{
		StreamID:  streamID,
		Sequence:  0,
		SamplePos: 0,
		Frames:    uint16(fixture.FramesPerPacket),
		Samples:   input,
	})
	if err != nil {
		t.Fatalf("EncodeAudio: %v", err)
	}
	if _, err := peer.WriteToUDP(encoded, addr); err != nil {
		t.Fatalf("write audio packet: %v", err)
	}
	if err := peer.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatalf("SetDeadline: %v", err)
	}
	readBuf := make([]byte, audio.MaxPacketSize+64)
	if _, _, err := peer.ReadFromUDP(readBuf); err != nil {
		t.Fatalf("read audio response: %v", err)
	}

	session.expectSuccess(pluginhost.TypeStreamClose, &pluginhost.StreamClose{StreamID: streamID})
	session.expectSuccess(pluginhost.TypeInstanceDestroy, &pluginhost.InstanceDestroy{})
	session.expectSuccess(pluginhost.TypeShutdown, &pluginhost.Shutdown{})
	if err := session.waitExit(); err != nil {
		t.Fatalf("Run after shutdown: %v", err)
	}

	got := output.String()
	for _, want := range []string{
		"[DEBUG] stream receive loop starting: id=42",
		"[DEBUG] stream receive loop stopped: id=42",
		"[DEBUG] stream stats: id=42 received=2",
		"[INFO] stream closed: id=42",
		"[INFO] plugin instance destroyed: name=\"Gain\"",
		"[INFO] pluginHost stopped: shutdown",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("pluginHost log does not contain %q:\n%s", want, got)
		}
	}
	if !strings.Contains(got, "dropped=1") {
		t.Errorf("pluginHost log does not record dropped=1:\n%s", got)
	}
}

func TestRunCLILogsToStderrAndKeepsStdoutProtocol(t *testing.T) {
	cfg := testPluginHostConfig(t)
	var input bytes.Buffer
	input.Write(frameLine(t, mustRequest(t, "shutdown-1", pluginhost.TypeShutdown, &pluginhost.Shutdown{Reason: "cli test"})))
	var stdout, stderr bytes.Buffer
	code := runCLI([]string{"-plugin", cfg.PluginPath, "-log-level", "debug"}, &input, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("runCLI code = %d, stderr = %s", code, stderr.String())
	}
	msgs := readAllMessages(t, stdout.Bytes())
	if len(msgs) != 2 || msgs[0].Type != pluginhost.TypeReady || msgs[1].Type != pluginhost.TypeShutdown {
		t.Fatalf("stdout messages = %#v, want ready and shutdown", msgs)
	}
	got := stderr.String()
	for _, want := range []string{
		"[DEBUG] starting pluginHost: plugin=" + cfg.PluginPath,
		"[INFO] pluginHost UDP socket bound: 127.0.0.1:",
		"[INFO] pluginHost ready: pid=",
		"[INFO] pluginHost stopped: shutdown",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("stderr log does not contain %q:\n%s", want, got)
		}
	}
}

func TestRunCLILogFileAndInvalidLoggingOptions(t *testing.T) {
	cfg := testPluginHostConfig(t)
	shutdownInput := frameLine(t, mustRequest(t, "shutdown-1", pluginhost.TypeShutdown, &pluginhost.Shutdown{}))
	logPath := filepath.Join(t.TempDir(), "plugin-host.log")

	var stdout, stderr bytes.Buffer
	code := runCLI([]string{
		"-plugin", cfg.PluginPath,
		"-log-level", "debug",
		"-log-file", logPath,
	}, bytes.NewReader(shutdownInput), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("runCLI code = %d, stderr = %s", code, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty when -log-file is set", stderr.String())
	}
	msgs := readAllMessages(t, stdout.Bytes())
	if len(msgs) != 2 || msgs[0].Type != pluginhost.TypeReady || msgs[1].Type != pluginhost.TypeShutdown {
		t.Fatalf("stdout messages = %#v, want ready and shutdown", msgs)
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	got := string(data)
	for _, want := range []string{
		"[DEBUG] starting pluginHost: plugin=" + cfg.PluginPath,
		"[INFO] pluginHost ready: pid=",
		"[INFO] pluginHost stopped: shutdown",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("log file does not contain %q:\n%s", want, got)
		}
	}

	var stdout2, stderr2 bytes.Buffer
	if code := runCLI([]string{"-plugin", cfg.PluginPath, "-log-level", "verbose"}, bytes.NewReader(nil), &stdout2, &stderr2); code != 2 {
		t.Fatalf("invalid log level code = %d, want 2 (stderr %s)", code, stderr2.String())
	}
	if !strings.Contains(stderr2.String(), "invalid log level") {
		t.Fatalf("stderr = %q, want invalid log level error", stderr2.String())
	}

	badFile := t.TempDir()
	var stdout3, stderr3 bytes.Buffer
	if code := runCLI([]string{"-plugin", cfg.PluginPath, "-log-file", badFile}, bytes.NewReader(nil), &stdout3, &stderr3); code != 2 {
		t.Fatalf("unusable log file code = %d, want 2 (stderr %s)", code, stderr3.String())
	}
	if stdout3.Len() != 0 {
		t.Fatalf("unusable log file wrote stdout: %q", stdout3.String())
	}
	if !strings.Contains(stderr3.String(), "open log file") {
		t.Fatalf("stderr = %q, want open log file error", stderr3.String())
	}
}

func TestRunCLILogsFatalErrorFromEnvironment(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "error.log")
	t.Setenv("PWNET_PLUGIN_HOST_LOG_LEVEL", "error")
	t.Setenv("PWNET_PLUGIN_HOST_LOG_FILE", logPath)
	cfg := testPluginHostConfig(t)
	var stdout, stderr bytes.Buffer
	code := runCLI([]string{"-plugin", cfg.PluginPath}, strings.NewReader(`{"v":1`), &stdout, &stderr)
	if code != 1 {
		t.Fatalf("runCLI code = %d, want 1 (stderr %s)", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "pwnet-plugin-host:") {
		t.Fatalf("stderr = %q, want pwnet-plugin-host error", stderr.String())
	}
	msgs := readAllMessages(t, stdout.Bytes())
	if len(msgs) != 2 || msgs[0].Type != pluginhost.TypeReady || msgs[1].Type != pluginhost.TypeError {
		t.Fatalf("stdout messages = %#v, want ready and error", msgs)
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	got := string(data)
	if !strings.Contains(got, "[ERROR]") || !strings.Contains(got, "truncated") {
		t.Fatalf("log file = %q, want truncated frame error", got)
	}
	for _, unwanted := range []string{"[DEBUG]", "[INFO]", "[WARN]"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("error level log contains %s:\n%s", unwanted, got)
		}
	}
}
