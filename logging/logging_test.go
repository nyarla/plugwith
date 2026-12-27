package logging

import (
	"bytes"
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestParseLevel(t *testing.T) {
	t.Parallel()
	tests := []struct {
		input string
		want  Level
	}{
		{"debug", LevelDebug},
		{"DEBUG", LevelDebug},
		{" info ", LevelInfo},
		{"Warn", LevelWarn},
		{"error", LevelError},
	}
	for _, tt := range tests {
		got, err := ParseLevel(tt.input)
		if err != nil {
			t.Fatalf("ParseLevel(%q) error = %v", tt.input, err)
		}
		if got != tt.want {
			t.Fatalf("ParseLevel(%q) = %v, want %v", tt.input, got, tt.want)
		}
	}

	for _, input := range []string{"", "trace", "warning", "fatal", "1"} {
		if _, err := ParseLevel(input); err == nil {
			t.Fatalf("ParseLevel(%q) error = nil, want error", input)
		}
	}
}

func TestLevelStringAndValid(t *testing.T) {
	t.Parallel()
	tests := []struct {
		level Level
		name  string
		valid bool
	}{
		{LevelDebug, "debug", true},
		{LevelInfo, "info", true},
		{LevelWarn, "warn", true},
		{LevelError, "error", true},
		{Level(-2), "level(-2)", false},
		{Level(3), "level(3)", false},
	}
	for _, tt := range tests {
		if got := tt.level.String(); got != tt.name {
			t.Fatalf("Level(%d).String() = %q, want %q", int(tt.level), got, tt.name)
		}
		if got := tt.level.Valid(); got != tt.valid {
			t.Fatalf("Level(%d).Valid() = %v, want %v", int(tt.level), got, tt.valid)
		}
	}
}

func TestDefaultConfig(t *testing.T) {
	t.Parallel()
	cfg := DefaultConfig()
	if cfg.Level != LevelInfo {
		t.Fatalf("DefaultConfig().Level = %v, want info", cfg.Level)
	}
	if cfg.File != "" {
		t.Fatalf("DefaultConfig().File = %q, want empty", cfg.File)
	}
	if cfg.Output != nil {
		t.Fatalf("DefaultConfig().Output = %v, want nil", cfg.Output)
	}
}

func TestConfigFromEnv(t *testing.T) {
	t.Parallel()
	cfg, err := ConfigFromEnv(func(key string) string {
		switch key {
		case EnvLevel:
			return " DEBUG "
		case EnvFile:
			return " /tmp/plugwith.log "
		default:
			return ""
		}
	})
	if err != nil {
		t.Fatalf("ConfigFromEnv() error = %v", err)
	}
	if cfg.Level != LevelDebug {
		t.Fatalf("ConfigFromEnv().Level = %v, want debug", cfg.Level)
	}
	if cfg.File != "/tmp/plugwith.log" {
		t.Fatalf("ConfigFromEnv().File = %q, want /tmp/plugwith.log", cfg.File)
	}
}

func TestConfigFromEnvEmptyValues(t *testing.T) {
	t.Parallel()
	cfg, err := ConfigFromEnv(func(string) string { return "  " })
	if err != nil {
		t.Fatalf("ConfigFromEnv() error = %v", err)
	}
	if cfg.Level != LevelInfo || cfg.File != "" {
		t.Fatalf("ConfigFromEnv() = %+v, want default config", cfg)
	}
}

func TestConfigFromEnvFileOnly(t *testing.T) {
	t.Parallel()
	cfg, err := ConfigFromEnv(func(key string) string {
		if key == EnvFile {
			return "/tmp/only.log"
		}
		return ""
	})
	if err != nil {
		t.Fatalf("ConfigFromEnv() error = %v", err)
	}
	if cfg.Level != LevelInfo || cfg.File != "/tmp/only.log" {
		t.Fatalf("ConfigFromEnv() = %+v, want info level and /tmp/only.log", cfg)
	}
}

func TestConfigFromEnvInvalidLevel(t *testing.T) {
	t.Parallel()
	cfg, err := ConfigFromEnv(func(key string) string {
		if key == EnvLevel {
			return "verbose"
		}
		return ""
	})
	if err == nil {
		t.Fatal("ConfigFromEnv() error = nil, want error")
	}
	if !strings.Contains(err.Error(), EnvLevel) || !strings.Contains(err.Error(), "verbose") {
		t.Fatalf("ConfigFromEnv() error = %q, want env name and value", err)
	}
	if cfg.Level != 0 || cfg.File != "" || cfg.Output != nil {
		t.Fatalf("ConfigFromEnv() on error = %+v, want zero config", cfg)
	}
}

func TestEnvNames(t *testing.T) {
	t.Parallel()
	if EnvPrefix != "PLUGWITH" || EnvLevel != "PLUGWITH_LOG_LEVEL" || EnvFile != "PLUGWITH_LOG_FILE" {
		t.Fatalf("common env names = %q/%q/%q", EnvPrefix, EnvLevel, EnvFile)
	}
	if got := EnvLevelName("PWNET_AGENT"); got != "PWNET_AGENT_LOG_LEVEL" {
		t.Fatalf("EnvLevelName = %q", got)
	}
	if got := EnvFileName("PWNET_AGENT"); got != "PWNET_AGENT_LOG_FILE" {
		t.Fatalf("EnvFileName = %q", got)
	}
}

func TestConfigFromEnvForPrecedence(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		env       map[string]string
		prefixes  []string
		level     Level
		file      string
		wantError string
	}{
		{
			name:     "defaults",
			prefixes: []string{"PWNET_AGENT", "PWNET", "PLUGWITH"},
			level:    LevelInfo,
		},
		{
			name: "command specific wins",
			env: map[string]string{
				"PWNET_AGENT_LOG_LEVEL": " debug ",
				"PWNET_AGENT_LOG_FILE":  " /tmp/agent.log ",
				"PWNET_LOG_LEVEL":       "warn",
				"PWNET_LOG_FILE":        "/tmp/group.log",
				"PLUGWITH_LOG_LEVEL":    "error",
				"PLUGWITH_LOG_FILE":     "/tmp/common.log",
			},
			prefixes: []string{"PWNET_AGENT", "PWNET", "PLUGWITH"},
			level:    LevelDebug,
			file:     "/tmp/agent.log",
		},
		{
			name: "group fallback",
			env: map[string]string{
				"PWNET_LOG_LEVEL":    "warn",
				"PWNET_LOG_FILE":     "/tmp/group.log",
				"PLUGWITH_LOG_LEVEL": "error",
				"PLUGWITH_LOG_FILE":  "/tmp/common.log",
			},
			prefixes: []string{"PWNET_AGENT", "PWNET", "PLUGWITH"},
			level:    LevelWarn,
			file:     "/tmp/group.log",
		},
		{
			name: "common fallback",
			env: map[string]string{
				"PLUGWITH_LOG_LEVEL": "error",
				"PLUGWITH_LOG_FILE":  "/tmp/common.log",
			},
			prefixes: []string{"PWNET_AGENT", "PWNET", "PLUGWITH"},
			level:    LevelError,
			file:     "/tmp/common.log",
		},
		{
			name: "level and file resolve independently",
			env: map[string]string{
				"PWNET_AGENT_LOG_LEVEL": "debug",
				"PWNET_LOG_FILE":        "/tmp/group.log",
			},
			prefixes: []string{"PWNET_AGENT", "PWNET", "PLUGWITH"},
			level:    LevelDebug,
			file:     "/tmp/group.log",
		},
		{
			name: "empty primary falls back",
			env: map[string]string{
				"PWNET_AGENT_LOG_LEVEL": "  ",
				"PWNET_LOG_LEVEL":       "warn",
				"PWNET_AGENT_LOG_FILE":  "",
				"PWNET_LOG_FILE":        "/tmp/group.log",
			},
			prefixes: []string{"PWNET_AGENT", "PWNET", "PLUGWITH"},
			level:    LevelWarn,
			file:     "/tmp/group.log",
		},
		{
			name: "invalid primary still resolves file",
			env: map[string]string{
				"PWNET_AGENT_LOG_LEVEL": "verbose",
				"PWNET_AGENT_LOG_FILE":  "/tmp/agent.log",
			},
			prefixes:  []string{"PWNET_AGENT", "PWNET", "PLUGWITH"},
			level:     LevelInfo,
			file:      "/tmp/agent.log",
			wantError: "PWNET_AGENT_LOG_LEVEL",
		},
		{
			name: "valid primary ignores invalid fallback",
			env: map[string]string{
				"PWNET_AGENT_LOG_LEVEL": "debug",
				"PWNET_LOG_LEVEL":       "verbose",
			},
			prefixes: []string{"PWNET_AGENT", "PWNET", "PLUGWITH"},
			level:    LevelDebug,
		},
	}
	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			cfg, err := ConfigFromEnvFor(func(key string) string { return test.env[key] }, test.prefixes...)
			if test.wantError != "" {
				if err == nil {
					t.Fatal("ConfigFromEnvFor accepted an invalid level")
				}
				if !strings.Contains(err.Error(), test.wantError) || !strings.Contains(err.Error(), "verbose") {
					t.Fatalf("error = %q, want variable and value", err)
				}
			} else if err != nil {
				t.Fatalf("ConfigFromEnvFor: %v", err)
			}
			if cfg.Level != test.level || cfg.File != test.file {
				t.Fatalf("config = %+v, want level %v file %q", cfg, test.level, test.file)
			}
		})
	}
}

func TestFlagProvided(t *testing.T) {
	t.Parallel()
	cfg := DefaultConfig()
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	RegisterFlags(fs, &cfg)
	if FlagProvided(fs, FlagLevel) {
		t.Fatal("FlagProvided before Parse = true")
	}
	if err := fs.Parse([]string{"-log-file", "/tmp/test.log"}); err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if FlagProvided(fs, FlagLevel) {
		t.Fatal("FlagProvided(log-level) = true when only log-file was set")
	}
	if !FlagProvided(fs, FlagFile) {
		t.Fatal("FlagProvided(log-file) = false after setting it")
	}
	if FlagProvided(nil, FlagLevel) {
		t.Fatal("FlagProvided(nil) = true")
	}
}

func TestConfigFromEnvNilLookup(t *testing.T) {
	t.Setenv(EnvLevel, "warn")
	t.Setenv(EnvFile, "/tmp/from-env.log")
	cfg, err := ConfigFromEnv(nil)
	if err != nil {
		t.Fatalf("ConfigFromEnv(nil) error = %v", err)
	}
	if cfg.Level != LevelWarn || cfg.File != "/tmp/from-env.log" {
		t.Fatalf("ConfigFromEnv(nil) = %+v, want warn and /tmp/from-env.log", cfg)
	}
}

func TestRegisterFlags(t *testing.T) {
	t.Parallel()
	cfg := DefaultConfig()
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	RegisterFlags(fs, &cfg)
	if err := fs.Parse([]string{"-log-level", "debug", "-log-file", "/tmp/flags.log"}); err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if cfg.Level != LevelDebug {
		t.Fatalf("cfg.Level = %v, want debug", cfg.Level)
	}
	if cfg.File != "/tmp/flags.log" {
		t.Fatalf("cfg.File = %q, want /tmp/flags.log", cfg.File)
	}
}

func TestRegisterFlagsUsesConfigDefaults(t *testing.T) {
	t.Parallel()
	cfg := Config{Level: LevelWarn, File: "/tmp/default.log"}
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	RegisterFlags(fs, &cfg)
	if err := fs.Parse(nil); err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if cfg.Level != LevelWarn || cfg.File != "/tmp/default.log" {
		t.Fatalf("cfg = %+v, want defaults preserved", cfg)
	}
}

func TestRegisterFlagsOverridesEnvironmentDefaults(t *testing.T) {
	t.Parallel()
	cfg, err := ConfigFromEnv(func(key string) string {
		switch key {
		case EnvLevel:
			return "debug"
		case EnvFile:
			return "/tmp/env.log"
		default:
			return ""
		}
	})
	if err != nil {
		t.Fatalf("ConfigFromEnv() error = %v", err)
	}
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	RegisterFlags(fs, &cfg)
	if err := fs.Parse([]string{"-log-level", "error"}); err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if cfg.Level != LevelError {
		t.Fatalf("cfg.Level = %v, want error", cfg.Level)
	}
	if cfg.File != "/tmp/env.log" {
		t.Fatalf("cfg.File = %q, want /tmp/env.log", cfg.File)
	}
}

func TestRegisterFlagsInvalidLevel(t *testing.T) {
	t.Parallel()
	cfg := DefaultConfig()
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	RegisterFlags(fs, &cfg)
	if err := fs.Parse([]string{"-log-level", "verbose"}); err == nil {
		t.Fatal("Parse() error = nil, want error")
	}
	if cfg.Level != LevelInfo {
		t.Fatalf("cfg.Level = %v, want unchanged info", cfg.Level)
	}
}

func TestRegisterFlagsNil(t *testing.T) {
	t.Parallel()
	RegisterFlags(nil, nil)
	RegisterFlags(nil, &Config{})
	RegisterFlags(flag.NewFlagSet("test", flag.ContinueOnError), nil)
}

func TestLevelValueNil(t *testing.T) {
	t.Parallel()
	var v *levelValue
	if got := v.String(); got != "" {
		t.Fatalf("nil levelValue.String() = %q, want empty", got)
	}
	if err := v.Set("debug"); err == nil {
		t.Fatal("nil levelValue.Set() error = nil, want error")
	}
}

func TestNewDefaultUsesStdout(t *testing.T) {
	t.Parallel()
	logger, err := New(DefaultConfig())
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	defer logger.Close()
	if logger.out != os.Stdout {
		t.Fatalf("logger.out = %v, want os.Stdout", logger.out)
	}
	if logger.file != nil {
		t.Fatalf("logger.file = %v, want nil", logger.file)
	}
	if logger.level != LevelInfo {
		t.Fatalf("logger.level = %v, want info", logger.level)
	}
}

func TestNewUsesOutput(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	logger, err := New(Config{Level: LevelInfo, Output: &buf})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	defer logger.Close()
	logger.Info("to buffer")
	if !strings.Contains(buf.String(), "[INFO] to buffer") {
		t.Fatalf("output = %q, want info line", buf.String())
	}
}

func TestNewFileOutput(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "plugwith.log")
	logger, err := New(Config{Level: LevelDebug, File: path})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	logger.Infof("hello %s", "file")
	if err := logger.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if !strings.Contains(string(data), "[INFO] hello file") {
		t.Fatalf("file contents = %q, want info line", string(data))
	}
}

func TestNewFileAppends(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "plugwith.log")
	if err := os.WriteFile(path, []byte("existing\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	logger, err := New(Config{Level: LevelInfo, File: path})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	logger.Info("appended")
	if err := logger.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if !strings.HasPrefix(string(data), "existing\n") {
		t.Fatalf("file contents = %q, want existing prefix", string(data))
	}
	if !strings.Contains(string(data), "[INFO] appended") {
		t.Fatalf("file contents = %q, want appended line", string(data))
	}
}

func TestNewFileTakesPrecedenceOverOutput(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "plugwith.log")
	var buf bytes.Buffer
	logger, err := New(Config{Level: LevelInfo, File: path, Output: &buf})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	logger.Info("file wins")
	if err := logger.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if buf.Len() != 0 {
		t.Fatalf("Output buffer = %q, want empty", buf.String())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if !strings.Contains(string(data), "[INFO] file wins") {
		t.Fatalf("file contents = %q, want info line", string(data))
	}
}

func TestNewInvalidLevel(t *testing.T) {
	t.Parallel()
	for _, level := range []Level{Level(-2), Level(3)} {
		if _, err := New(Config{Level: level}); err == nil {
			t.Fatalf("New(Level(%d)) error = nil, want error", int(level))
		}
	}
}

func TestNewFileError(t *testing.T) {
	t.Parallel()
	path := t.TempDir()
	if _, err := New(Config{Level: LevelInfo, File: path}); err == nil {
		t.Fatal("New() error = nil, want error for directory path")
	} else if !strings.Contains(err.Error(), path) {
		t.Fatalf("New() error = %q, want path %q", err, path)
	}
}

func TestNewFileMissingParent(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "missing", "plugwith.log")
	if _, err := New(Config{Level: LevelInfo, File: path}); err == nil {
		t.Fatal("New() error = nil, want error for missing parent directory")
	} else if !strings.Contains(err.Error(), path) {
		t.Fatalf("New() error = %q, want path %q", err, path)
	}
}

func TestLoggerLevelFiltering(t *testing.T) {
	t.Parallel()
	tests := []struct {
		level Level
		want  []string
	}{
		{LevelDebug, []string{"[DEBUG]", "[INFO]", "[WARN]", "[ERROR]"}},
		{LevelInfo, []string{"[INFO]", "[WARN]", "[ERROR]"}},
		{LevelWarn, []string{"[WARN]", "[ERROR]"}},
		{LevelError, []string{"[ERROR]"}},
	}
	for _, tt := range tests {
		var buf bytes.Buffer
		logger, err := New(Config{Level: tt.level, Output: &buf})
		if err != nil {
			t.Fatalf("New(%v) error = %v", tt.level, err)
		}
		logger.Debug("debug message")
		logger.Info("info message")
		logger.Warn("warn message")
		logger.Error("error message")
		lines := strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n")
		if len(lines) != len(tt.want) {
			t.Fatalf("level %v: got %d lines %q, want %d", tt.level, len(lines), buf.String(), len(tt.want))
		}
		for i, marker := range tt.want {
			if !strings.Contains(lines[i], marker) {
				t.Fatalf("level %v: line %d = %q, want marker %q", tt.level, i, lines[i], marker)
			}
		}
		if tt.level > LevelDebug && logger.Enabled(LevelDebug) {
			t.Fatalf("level %v: Enabled(debug) = true, want false", tt.level)
		}
		if tt.level <= LevelError && !logger.Enabled(LevelError) {
			t.Fatalf("level %v: Enabled(error) = false, want true", tt.level)
		}
	}
}

func TestLoggerFormatting(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	logger, err := New(Config{Level: LevelDebug, Output: &buf})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	logger.now = func() time.Time {
		return time.Date(2026, 12, 25, 10, 20, 30, 123456789, time.UTC)
	}
	logger.Infof("value=%d", 42)
	want := "2026-12-25T10:20:30.123Z [INFO] value=42\n"
	if got := buf.String(); got != want {
		t.Fatalf("output = %q, want %q", got, want)
	}
}

func TestLoggerTrailingNewline(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	logger, err := New(Config{Level: LevelInfo, Output: &buf})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	logger.Info("already has newline\n")
	if got := buf.String(); strings.HasSuffix(got, "\n\n") {
		t.Fatalf("output = %q, want a single trailing newline", got)
	}
	if !strings.HasSuffix(buf.String(), "[INFO] already has newline\n") {
		t.Fatalf("output = %q, want info line", buf.String())
	}
}

func TestLoggerEmptyMessage(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	logger, err := New(Config{Level: LevelInfo, Output: &buf})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	logger.now = func() time.Time {
		return time.Date(2026, 12, 25, 10, 20, 30, 123456789, time.UTC)
	}
	logger.Info("")
	want := "2026-12-25T10:20:30.123Z [INFO]\n"
	if got := buf.String(); got != want {
		t.Fatalf("output = %q, want %q", got, want)
	}
}

func TestLoggerLogAndLogf(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	logger, err := New(Config{Level: LevelDebug, Output: &buf})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	logger.Log(LevelWarn, "raw warning")
	logger.Logf(LevelError, "failure %d", 7)
	got := buf.String()
	if !strings.Contains(got, "[WARN] raw warning") {
		t.Fatalf("output = %q, want raw warning", got)
	}
	if !strings.Contains(got, "[ERROR] failure 7") {
		t.Fatalf("output = %q, want formatted error", got)
	}
}

func TestLoggerInvalidLevelIgnored(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	logger, err := New(Config{Level: LevelDebug, Output: &buf})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if logger.Enabled(Level(99)) {
		t.Fatal("Enabled(99) = true, want false")
	}
	logger.Log(Level(99), "ignored")
	logger.Logf(Level(-2), "ignored %d", 1)
	if buf.Len() != 0 {
		t.Fatalf("output = %q, want empty", buf.String())
	}
}

type panicStringer struct{}

func (panicStringer) String() string { panic("formatted disabled message") }

func TestLoggerDisabledDoesNotFormat(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	logger, err := New(Config{Level: LevelInfo, Output: &buf})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	logger.Debugf("%v", panicStringer{})
	logger.Logf(LevelDebug, "%v", panicStringer{})
	if buf.Len() != 0 {
		t.Fatalf("output = %q, want empty", buf.String())
	}
}

func TestLoggerClose(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	logger, err := New(Config{Level: LevelInfo, Output: &buf})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	logger.Info("before close")
	if err := logger.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	logger.Info("after close")
	if err := logger.Close(); err != nil {
		t.Fatalf("second Close() error = %v", err)
	}
	got := buf.String()
	if !strings.Contains(got, "[INFO] before close") {
		t.Fatalf("output = %q, want before close line", got)
	}
	if strings.Contains(got, "after close") {
		t.Fatalf("output = %q, want no line after close", got)
	}
	if logger.Enabled(LevelInfo) {
		t.Fatal("Enabled(info) = true after Close, want false")
	}
}

func TestLoggerCloseFile(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "plugwith.log")
	logger, err := New(Config{Level: LevelInfo, File: path})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	logger.Info("before close")
	if err := logger.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if err := logger.Close(); err != nil {
		t.Fatalf("second Close() error = %v", err)
	}
	logger.Info("after close")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if !strings.Contains(string(data), "[INFO] before close") {
		t.Fatalf("file contents = %q, want before close line", string(data))
	}
	if strings.Contains(string(data), "after close") {
		t.Fatalf("file contents = %q, want no line after close", string(data))
	}
}

func TestLoggerNil(t *testing.T) {
	t.Parallel()
	var logger *Logger
	if logger.Enabled(LevelError) {
		t.Fatal("nil logger Enabled(error) = true, want false")
	}
	logger.Debug("debug")
	logger.Debugf("debug %d", 1)
	logger.Info("info")
	logger.Infof("info %d", 1)
	logger.Warn("warn")
	logger.Warnf("warn %d", 1)
	logger.Error("error")
	logger.Errorf("error %d", 1)
	logger.Log(LevelError, "log")
	logger.Logf(LevelError, "log %d", 1)
	if err := logger.Close(); err != nil {
		t.Fatalf("nil logger Close() error = %v", err)
	}
}

func TestLoggerConcurrent(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	logger, err := New(Config{Level: LevelInfo, Output: &buf})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	const goroutines = 8
	const perGoroutine = 50
	var wg sync.WaitGroup
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < perGoroutine; j++ {
				logger.Infof("goroutine=%d message=%d", id, j)
			}
		}(i)
	}
	wg.Wait()
	if got, want := strings.Count(buf.String(), "\n"), goroutines*perGoroutine; got != want {
		t.Fatalf("line count = %d, want %d", got, want)
	}
}

func TestLoggerConcurrentFile(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "concurrent.log")
	if err := os.WriteFile(path, []byte("existing\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	logger, err := New(Config{Level: LevelInfo, File: path})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	const goroutines = 4
	const perGoroutine = 25
	var wg sync.WaitGroup
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < perGoroutine; j++ {
				logger.Infof("goroutine=%d message=%d", id, j)
			}
		}(i)
	}
	wg.Wait()
	if err := logger.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if !strings.HasPrefix(string(data), "existing\n") {
		t.Fatalf("file contents = %q, want existing prefix", string(data))
	}
	if got, want := strings.Count(string(data), "\n"), 1+goroutines*perGoroutine; got != want {
		t.Fatalf("line count = %d, want %d", got, want)
	}
}

func TestLoggerCloseConcurrent(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	logger, err := New(Config{Level: LevelInfo, Output: &buf})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				logger.Infof("goroutine=%d message=%d", id, j)
			}
		}(i)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = logger.Close()
	}()
	wg.Wait()
	if logger.Enabled(LevelInfo) {
		t.Fatal("Enabled(info) = true after Close, want false")
	}
}
