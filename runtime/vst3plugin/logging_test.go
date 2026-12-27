package vst3plugin

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nyarla/plugwith/logging"
	"github.com/nyarla/plugwith/runtime/pluginhost"
)

func newVST3TestLogger(t *testing.T, level logging.Level, output *bytes.Buffer) *logging.Logger {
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
			name: "vst3 variables override common",
			env: map[string]string{
				logging.EnvLevel: "debug",
				logging.EnvFile:  "/tmp/common.log",
				envLogLevel:      " error ",
				envLogFile:       " /tmp/vst3.log ",
			},
			level: logging.LevelError,
			file:  "/tmp/vst3.log",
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
			name: "explicit vst3 level wins over legacy debug",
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
			name: "vst3",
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

func TestBridgeLogLevels(t *testing.T) {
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
			logger := newVST3TestLogger(t, test.level, &output)
			defer logger.Close()
			b := &Bridge{logger: logger}
			b.logDebugf("debug message")
			b.logInfof("info message")
			b.reportWarn("warn message")
			b.reportError("error message")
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

func TestBridgeShimDebugLog(t *testing.T) {
	t.Parallel()
	var output bytes.Buffer
	logger := newVST3TestLogger(t, logging.LevelDebug, &output)
	defer logger.Close()
	b := &Bridge{logger: logger}
	b.logShimDebug("editor attached before setFrame")
	if got := output.String(); !strings.Contains(got, "[DEBUG] shim: editor attached before setFrame") {
		t.Fatalf("shim log = %q, want the debug message", got)
	}
	output.Reset()
	infoLogger := newVST3TestLogger(t, logging.LevelInfo, &output)
	defer infoLogger.Close()
	b.logger = infoLogger
	b.logShimDebug("hidden")
	if got := output.String(); got != "" {
		t.Fatalf("shim log at info level = %q, want empty", got)
	}
}

func TestStreamSnapshotIncludesDetailedState(t *testing.T) {
	t.Parallel()
	var output bytes.Buffer
	logger := newVST3TestLogger(t, logging.LevelDebug, &output)
	defer logger.Close()
	b := &Bridge{
		logger:           logger,
		cfg:              config{Plugin: "/plugins/inner.vst3"},
		name:             "Gain",
		sampleRate:       48000,
		blockSize:        128,
		inputs:           2,
		outputs:          2,
		active:           true,
		editorOpen:       true,
		width:            640,
		height:           480,
		paramIDs:         []uint32{10, 11},
		numPrograms:      4,
		latencySamples:   42,
		latencyKnown:     true,
		tailSamples:      321,
		tailKnown:        true,
		canReceiveMIDI:   true,
		canSendMIDI:      true,
		timeInfo:         true,
		debug:            true,
		lastPrecision:    "float64",
		blocks:           4,
		lastFrames:       128,
		midiInEvents:     2,
		midiOutEvents:    3,
		processFailures:  1,
		lastEvents:       []pluginhost.MIDIEvent{{Frame: 1}},
		lastParamChanges: []pluginhost.ParamChange{{Index: 0, Value: 0.5}},
		pendingResize:    true,
	}
	b.automationEdits.push(editEvent{kind: editAutomate, param: 0, value: 0.5})
	b.controlEdits.push(editEvent{kind: editBeginEdit, param: 0})
	b.mu.Lock()
	b.logStreamStateLocked(true)
	b.mu.Unlock()
	got := output.String()
	for _, want := range []string{
		"[DEBUG] stream state:",
		"format=VST3",
		`plugin="/plugins/inner.vst3"`,
		`name="Gain"`,
		"active=true",
		"editor_open=true",
		"closed=false",
		"mode=float64",
		"sample_rate=48000",
		"buffer_size=128",
		"channels=2/2",
		"params=2",
		"programs=4",
		"latency=42",
		"latency_known=true",
		"tail=321",
		"tail_known=true",
		"midi_receive=true",
		"midi_send=true",
		"time_info=true",
		"debug=true",
		"editor_size=640x480",
		"blocks=4",
		"frames=128",
		"midi_in_events=2",
		"midi_out_events=3",
		"pending_events=1",
		"pending_param_changes=1",
		"automation_pending=1",
		"automation_dropped=0",
		"control_pending=1",
		"control_dropped=0",
		"pending_resize=true",
		"process_failures=1",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("stream log = %q, missing %q", got, want)
		}
	}

	// A second snapshot within the interval is suppressed unless forced.
	output.Reset()
	b.mu.Lock()
	b.logStreamStateLocked(false)
	b.mu.Unlock()
	if output.Len() != 0 {
		t.Fatalf("throttled stream log = %q, want empty", output.String())
	}
	b.mu.Lock()
	b.logStreamStateLocked(true)
	b.mu.Unlock()
	if !strings.Contains(output.String(), "stream state:") {
		t.Fatalf("forced stream log = %q, want snapshot", output.String())
	}
	if !strings.Contains(b.streamStateString(), "format=VST3") {
		t.Fatalf("streamStateString = %q, want the VST3 state", b.streamStateString())
	}
}

func TestBridgeReportDeduplicates(t *testing.T) {
	t.Parallel()
	var output bytes.Buffer
	logger := newVST3TestLogger(t, logging.LevelDebug, &output)
	defer logger.Close()
	b := &Bridge{logger: logger}
	b.reportWarn("same warning")
	b.reportWarn("same warning")
	if got := strings.Count(output.String(), "same warning"); got != 1 {
		t.Fatalf("deduplicated warnings = %d, want 1\n%s", got, output.String())
	}
	b.reportWarn("different warning")
	if got := strings.Count(output.String(), "different warning"); got != 1 {
		t.Fatalf("new warning = %d, want 1\n%s", got, output.String())
	}
}

func clearVST3LogEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		envLogLevel, envLogFile, envDebug,
		logging.EnvLevel, logging.EnvFile,
		"PLUGWITH_VST3_PLUGIN", "PLUGWITH_VST3_PLUGIN_ID",
		"PLUGWITH_VST3_CONFIG", "PLUGWITH_VST3_NAME",
		"PLUGWITH_VST3_VENDOR", "PLUGWITH_VST3_PRODUCT",
	} {
		t.Setenv(key, "")
	}
}

func TestBridgeWritesLoggingFileFromEnvironment(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping native plugin test in short mode")
	}
	pluginPath := buildVST3StateFixture(t)
	clearVST3LogEnv(t)
	logPath := filepath.Join(t.TempDir(), "debug.log")
	t.Setenv("PLUGWITH_VST3_PLUGIN", pluginPath)
	t.Setenv(envLogLevel, "debug")
	t.Setenv(envLogFile, logPath)

	id := newBridge()
	b := lookupBridge(id)
	if b == nil {
		t.Fatal("newBridge did not register the bridge")
	}
	t.Cleanup(func() { releaseBridge(id) })
	if !b.Initialize() {
		t.Fatal("Initialize failed for the VST3 fixture")
	}
	b.SetSampleRate(48000)
	b.SetBlockSize(128)
	if !b.SetActive(true) {
		t.Fatal("SetActive(true) failed")
	}
	b.SetActive(false)
	b.Close()
	if b.logEnabled(logging.LevelError) {
		t.Error("logger is still enabled after Close")
	}
	if b.templateLogger != nil {
		t.Error("template logger was not released by Close")
	}

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	got := string(data)
	for _, want := range []string{
		"[INFO] loaded plugin",
		"[DEBUG] stream state:",
		"format=VST3",
		`plugin="` + pluginPath + `"`,
		"sample_rate=48000",
		"[INFO] sample rate changed: 44100 -> 48000 Hz",
		"[INFO] buffer size changed: 512 -> 128 frames",
		"[INFO] plugin activated",
		"[INFO] plugin deactivated",
		"[INFO] closing plugin",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("debug log = %q, missing %q", got, want)
		}
	}
}

func TestBridgeFiltersAndLogsErrorsFromEnvironment(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping native plugin test in short mode")
	}
	clearVST3LogEnv(t)
	logPath := filepath.Join(t.TempDir(), "error.log")
	missing := filepath.Join(t.TempDir(), "missing.vst3")
	t.Setenv("PLUGWITH_VST3_PLUGIN", missing)
	t.Setenv(logging.EnvLevel, "error")
	t.Setenv(logging.EnvFile, logPath)

	id := newBridge()
	b := lookupBridge(id)
	if b == nil {
		t.Fatal("newBridge did not register the bridge")
	}
	t.Cleanup(func() { releaseBridge(id) })
	if b.Initialize() {
		t.Fatal("Initialize reported success for a missing inner plugin")
	}
	b.Close()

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

func TestBridgeConcurrentSetStateDuringInitialize(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping native plugin test in short mode")
	}
	pluginPath := buildVST3StateFixture(t)
	clearVST3LogEnv(t)
	logPath := filepath.Join(t.TempDir(), "race.log")
	t.Setenv("PLUGWITH_VST3_PLUGIN", pluginPath)
	t.Setenv(envLogLevel, "debug")
	t.Setenv(envLogFile, logPath)

	id := newBridge()
	b := lookupBridge(id)
	if b == nil {
		t.Fatal("newBridge did not register the bridge")
	}
	t.Cleanup(func() { releaseBridge(id) })

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 100; i++ {
			b.SetState([]byte("not a wrapper state"))
		}
	}()
	if !b.Initialize() {
		t.Fatal("Initialize failed for the VST3 fixture")
	}
	<-done
	b.Close()
}
