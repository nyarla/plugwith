package vst2plugin

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nyarla/plugwith/logging"
)

func newVST2TestLogger(t *testing.T, level logging.Level, output *bytes.Buffer) *logging.Logger {
	t.Helper()
	logger, err := logging.New(logging.Config{Level: level, Output: output})
	if err != nil {
		t.Fatalf("logging.New: %v", err)
	}
	return logger
}

func TestLogConfigFromEnvPrecedence(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		env   map[string]string
		level logging.Level
		file  string
	}{
		{
			name:  "defaults",
			env:   map[string]string{},
			level: logging.LevelInfo,
		},
		{
			name: "common variables",
			env: map[string]string{
				logging.EnvLevel: " warn ",
				logging.EnvFile:  " /tmp/common.log ",
			},
			level: logging.LevelWarn,
			file:  "/tmp/common.log",
		},
		{
			name: "vst2 variables override common",
			env: map[string]string{
				logging.EnvLevel: "debug",
				logging.EnvFile:  "/tmp/common.log",
				envLogLevel:      " error ",
				envLogFile:       " /tmp/vst2.log ",
			},
			level: logging.LevelError,
			file:  "/tmp/vst2.log",
		},
		{
			name: "legacy debug alias",
			env: map[string]string{
				envDebug:   "1",
				envLogFile: "/tmp/debug.log",
			},
			level: logging.LevelDebug,
			file:  "/tmp/debug.log",
		},
		{
			name: "explicit vst2 level wins over legacy debug",
			env: map[string]string{
				envDebug:    "1",
				envLogLevel: "warn",
			},
			level: logging.LevelWarn,
		},
		{
			name: "legacy debug overrides common level",
			env: map[string]string{
				envDebug:         "true",
				logging.EnvLevel: "warn",
			},
			level: logging.LevelDebug,
		},
		{
			name: "false legacy debug ignored",
			env: map[string]string{
				envDebug: "false",
			},
			level: logging.LevelInfo,
		},
	}
	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			cfg, err := logConfigFromEnv(func(key string) string { return test.env[key] })
			if err != nil {
				t.Fatalf("logConfigFromEnv: %v", err)
			}
			if cfg.Level != test.level || cfg.File != test.file {
				t.Fatalf("config = %+v, want level %v file %q", cfg, test.level, test.file)
			}
		})
	}
}

func TestLogConfigFromEnvRejectsInvalidLevels(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		env  map[string]string
		want string
	}{
		{
			name: "vst2",
			env:  map[string]string{envLogLevel: "verbose"},
			want: envLogLevel,
		},
		{
			name: "common",
			env:  map[string]string{logging.EnvLevel: "trace"},
			want: logging.EnvLevel,
		},
	}
	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			_, err := logConfigFromEnv(func(key string) string { return test.env[key] })
			if err == nil {
				t.Fatal("logConfigFromEnv accepted an invalid level")
			}
			if !strings.Contains(err.Error(), test.want) || !strings.Contains(err.Error(), "verbose") && !strings.Contains(err.Error(), "trace") {
				t.Fatalf("error = %q, want env name and value", err)
			}
		})
	}
}

func TestNewLoggerWithWritesConfiguredFile(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "wrapper.log")
	lookup := func(key string) string {
		switch key {
		case envLogLevel:
			return "debug"
		case envLogFile:
			return path
		default:
			return ""
		}
	}
	logger, err := newLoggerWith(lookup, &bytes.Buffer{})
	if err != nil {
		t.Fatalf("newLoggerWith: %v", err)
	}
	logger.Debug("debug message")
	logger.Infof("info message %d", 7)
	logger.Warn("warn message")
	logger.Error("error message")
	if err := logger.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	text := string(data)
	for _, want := range []string{
		"[DEBUG] debug message",
		"[INFO] info message 7",
		"[WARN] warn message",
		"[ERROR] error message",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("log file = %q, missing %q", text, want)
		}
	}
}

func TestPluginLogLevels(t *testing.T) {
	t.Parallel()
	tests := []struct {
		level logging.Level
		want  []string
		deny  []string
	}{
		{logging.LevelDebug, []string{"[DEBUG] debug", "[INFO] info", "[WARN] warn", "[ERROR] error"}, nil},
		{logging.LevelInfo, []string{"[INFO] info", "[WARN] warn", "[ERROR] error"}, []string{"[DEBUG] debug"}},
		{logging.LevelWarn, []string{"[WARN] warn", "[ERROR] error"}, []string{"[DEBUG] debug", "[INFO] info"}},
		{logging.LevelError, []string{"[ERROR] error"}, []string{"[DEBUG] debug", "[INFO] info", "[WARN] warn"}},
	}
	for _, test := range tests {
		test := test
		t.Run(test.level.String(), func(t *testing.T) {
			t.Parallel()
			var output bytes.Buffer
			logger := newVST2TestLogger(t, test.level, &output)
			defer logger.Close()
			p := &Plugin{logger: logger}
			p.logDebugf("debug message")
			p.logInfof("info message")
			p.reportWarn("warn message")
			p.reportError("error message")
			got := output.String()
			for _, want := range test.want {
				if !strings.Contains(got, want) {
					t.Errorf("logs = %q, missing %q", got, want)
				}
			}
			for _, deny := range test.deny {
				if strings.Contains(got, deny) {
					t.Errorf("logs = %q, contains %q at level %v", got, deny, test.level)
				}
			}
		})
	}
}

func TestStreamSnapshotIncludesDetailedState(t *testing.T) {
	t.Parallel()
	var output bytes.Buffer
	logger := newVST2TestLogger(t, logging.LevelDebug, &output)
	defer logger.Close()
	p := &Plugin{
		logger:          logger,
		cfg:             config{Plugin: "/plugins/inner.so"},
		name:            "Gain",
		sampleRate:      48000,
		blockSize:       128,
		inputs:          2,
		outputs:         2,
		active:          true,
		editorOpen:      true,
		numParams:       2,
		paramsKnown:     true,
		tailSamples:     321,
		tailKnown:       true,
		tailLoaded:      true,
		latencySamples:  42,
		latencyKnown:    true,
		canReceiveMIDI:  true,
		canSendMIDI:     true,
		midiKnown:       true,
		debug:           true,
		lastPrecision:   "float64",
		blocks:          4,
		lastFrames:      128,
		midiInEvents:    2,
		midiOutEvents:   3,
		processFailures: 1,
		pendingEvents:   []MIDIEvent{{Frame: 1}},
	}
	p.timeInfoSupported.Store(true)
	p.logStreamState(true)
	got := output.String()
	for _, want := range []string{
		"[DEBUG] stream state:",
		"format=VST2",
		`plugin="/plugins/inner.so"`,
		`name="Gain"`,
		"active=true",
		"editor_open=true",
		"mode=float64",
		"sample_rate=48000",
		"buffer_size=128",
		"channels=2/2",
		"params=2",
		"latency=42",
		"latency_known=true",
		"tail=321",
		"midi_receive=true",
		"midi_send=true",
		"time_info=true",
		"blocks=4",
		"frames=128",
		"midi_in_events=2",
		"midi_out_events=3",
		"pending_events=1",
		"process_failures=1",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("stream log = %q, missing %q", got, want)
		}
	}

	// A second snapshot within the interval is suppressed unless forced.
	output.Reset()
	p.logStreamState(false)
	if output.Len() != 0 {
		t.Fatalf("throttled stream log = %q, want empty", output.String())
	}
	p.logStreamState(true)
	if !strings.Contains(output.String(), "stream state:") {
		t.Fatalf("forced stream log = %q, want snapshot", output.String())
	}
}

func clearWrapperLogEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		envLogLevel, envLogFile, envDebug,
		logging.EnvLevel, logging.EnvFile,
		"PLUGWITH_VST2_PLUGIN", "PLUGWITH_VST2_PLUGIN_ID",
		"PLUGWITH_VST2_CONFIG", "PLUGWITH_VST2_NAME",
		"PLUGWITH_VST2_VENDOR", "PLUGWITH_VST2_PRODUCT",
	} {
		t.Setenv(key, "")
	}
}

func TestCreatePluginWritesLoggingFileFromEnvironment(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping native plugin test in short mode")
	}
	pluginPath := buildVST2Fixture(t)
	clearWrapperLogEnv(t)
	logPath := filepath.Join(t.TempDir(), "debug.log")
	t.Setenv("PLUGWITH_VST2_PLUGIN", pluginPath)
	t.Setenv(envLogLevel, "debug")
	t.Setenv(envLogFile, logPath)

	pointer := createPlugin(0)
	if pointer == nil {
		t.Fatal("createPlugin returned nil")
	}
	value, ok := pluginMap.Load(uintptr(pointer))
	if !ok {
		t.Fatal("createPlugin did not register the plugin")
	}
	plugin := value.(*Plugin)
	plugin.dispatch(opSetSampleRate, 0, 0, nil, 48000)
	plugin.dispatch(opMainsChanged, 0, 1, nil, 0)
	plugin.dispatch(opIdle, 0, 0, nil, 0)
	plugin.dispatch(opClose, 0, 0, nil, 0)

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	got := string(data)
	for _, want := range []string{
		"[INFO] loaded plugin",
		"[DEBUG] stream state:",
		"format=VST2",
		"sample_rate=48000",
		"[INFO] sample rate changed: 44100 -> 48000 Hz",
		"[INFO] plugin activated",
		"[DEBUG] VST2 dispatch:",
		"[INFO] closing plugin",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("debug log = %q, missing %q", got, want)
		}
	}
}

func TestCreatePluginFiltersAndLogsErrorsFromEnvironment(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping native plugin test in short mode")
	}
	clearWrapperLogEnv(t)
	logPath := filepath.Join(t.TempDir(), "error.log")
	missing := filepath.Join(t.TempDir(), "missing.so")
	t.Setenv("PLUGWITH_VST2_PLUGIN", missing)
	t.Setenv(logging.EnvLevel, "error")
	t.Setenv(logging.EnvFile, logPath)

	pointer := createPlugin(0)
	if pointer == nil {
		t.Fatal("createPlugin returned nil")
	}
	value, ok := pluginMap.Load(uintptr(pointer))
	if !ok {
		t.Fatal("createPlugin did not register the plugin")
	}
	plugin := value.(*Plugin)
	plugin.dispatch(opClose, 0, 0, nil, 0)

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	got := string(data)
	if !strings.Contains(got, "[ERROR] cannot load "+missing) {
		t.Errorf("error log = %q, want the load failure", got)
	}
	for _, deny := range []string{"[DEBUG]", "[INFO]", "[WARN]"} {
		if strings.Contains(got, deny) {
			t.Errorf("error level log = %q, contains %q", got, deny)
		}
	}
}
