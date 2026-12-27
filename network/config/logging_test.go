package config

import (
	"errors"
	"io"
	"testing"

	"github.com/nyarla/plugwith/logging"
)

func TestParseDaemonLoggingFlagsOverrideEnvironment(t *testing.T) {
	t.Setenv(logging.EnvLevel, "warn")
	t.Setenv(logging.EnvFile, "env.log")
	cfg, err := ParseDaemon([]string{
		"-listen", "127.0.0.1:18080",
		"-log-level", "debug",
		"-log-file", "cli.log",
	}, io.Discard)
	if err != nil {
		t.Fatalf("ParseDaemon: %v", err)
	}
	if cfg.Logging.Level != logging.LevelDebug || cfg.Logging.File != "cli.log" {
		t.Fatalf("Logging = %+v, want debug/cli.log", cfg.Logging)
	}
}

func TestParseDaemonLoggingEnvironment(t *testing.T) {
	t.Setenv(logging.EnvLevel, "warn")
	t.Setenv(logging.EnvFile, "env.log")
	cfg, err := ParseDaemon(nil, io.Discard)
	if err != nil {
		t.Fatalf("ParseDaemon: %v", err)
	}
	if cfg.Logging.Level != logging.LevelWarn || cfg.Logging.File != "env.log" {
		t.Fatalf("Logging = %+v, want warn/env.log", cfg.Logging)
	}
}

func TestParseDaemonRejectsInvalidLogLevel(t *testing.T) {
	if _, err := ParseDaemon([]string{"-log-level", "verbose"}, io.Discard); err == nil {
		t.Fatal("ParseDaemon accepted an invalid log level")
	}
}

func TestParseDaemonRejectsInvalidEnvironmentLogLevel(t *testing.T) {
	t.Setenv(logging.EnvLevel, "verbose")
	if _, err := ParseDaemon(nil, io.Discard); err == nil {
		t.Fatal("ParseDaemon accepted an invalid environment log level")
	}
}

func TestDefaultAgentConfigUsesDefaultLogging(t *testing.T) {
	cfg := DefaultAgentConfig()
	if cfg.Logging.Level != logging.LevelInfo || cfg.Logging.File != "" || cfg.Logging.Output != nil {
		t.Fatalf("Logging = %+v, want default info logging", cfg.Logging)
	}
}

func TestAgentConfigValidateRejectsInvalidLogLevel(t *testing.T) {
	cfg := DefaultAgentConfig()
	cfg.PluginPaths = []string{"/plugins/gain.clap"}
	cfg.Logging.Level = logging.Level(99)
	if err := cfg.Validate(); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("Validate() = %v, want ErrInvalidConfig", err)
	}
}

func TestParseAgentLoggingFlagsOverrideEnvironment(t *testing.T) {
	t.Setenv(logging.EnvLevel, "warn")
	t.Setenv(logging.EnvFile, "env.log")
	cfg, err := ParseAgent([]string{
		"-plugin", "/plugins/gain.clap",
		"-log-level", "debug",
		"-log-file", "cli.log",
	}, io.Discard)
	if err != nil {
		t.Fatalf("ParseAgent: %v", err)
	}
	if cfg.Logging.Level != logging.LevelDebug || cfg.Logging.File != "cli.log" {
		t.Fatalf("Logging = %+v, want debug/cli.log", cfg.Logging)
	}
}

func TestParseAgentLoggingEnvironment(t *testing.T) {
	t.Setenv(logging.EnvLevel, "warn")
	t.Setenv(logging.EnvFile, "env.log")
	cfg, err := ParseAgent([]string{"-plugin", "/plugins/gain.clap"}, io.Discard)
	if err != nil {
		t.Fatalf("ParseAgent: %v", err)
	}
	if cfg.Logging.Level != logging.LevelWarn || cfg.Logging.File != "env.log" {
		t.Fatalf("Logging = %+v, want warn/env.log", cfg.Logging)
	}
}

func TestParseAgentRejectsInvalidLogLevel(t *testing.T) {
	if _, err := ParseAgent([]string{"-plugin", "/plugins/gain.clap", "-log-level", "verbose"}, io.Discard); err == nil {
		t.Fatal("ParseAgent accepted an invalid log level")
	}
}

func TestParseAgentRejectsInvalidEnvironmentLogLevel(t *testing.T) {
	t.Setenv(logging.EnvLevel, "verbose")
	if _, err := ParseAgent([]string{"-plugin", "/plugins/gain.clap"}, io.Discard); err == nil {
		t.Fatal("ParseAgent accepted an invalid environment log level")
	}
}

func TestDefaultPluginHostConfigUsesDefaultLogging(t *testing.T) {
	cfg := DefaultPluginHostConfig()
	if cfg.Logging.Level != logging.LevelInfo || cfg.Logging.File != "" || cfg.Logging.Output != nil {
		t.Fatalf("Logging = %+v, want default info logging", cfg.Logging)
	}
}

func TestPluginHostConfigValidateRejectsInvalidLogLevel(t *testing.T) {
	cfg := DefaultPluginHostConfig()
	cfg.PluginPath = "/plugins/gain.clap"
	cfg.Logging.Level = logging.Level(99)
	if err := cfg.Validate(); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("Validate() = %v, want ErrInvalidConfig", err)
	}
}

func TestParsePluginHostLoggingFlagsOverrideEnvironment(t *testing.T) {
	t.Setenv(logging.EnvLevel, "warn")
	t.Setenv(logging.EnvFile, "env.log")
	cfg, err := ParsePluginHost([]string{
		"-plugin", "/plugins/gain.clap",
		"-log-level", "debug",
		"-log-file", "cli.log",
	}, io.Discard)
	if err != nil {
		t.Fatalf("ParsePluginHost: %v", err)
	}
	if cfg.Logging.Level != logging.LevelDebug || cfg.Logging.File != "cli.log" {
		t.Fatalf("Logging = %+v, want debug/cli.log", cfg.Logging)
	}
}

func TestParsePluginHostLoggingEnvironment(t *testing.T) {
	t.Setenv(logging.EnvLevel, "warn")
	t.Setenv(logging.EnvFile, "env.log")
	cfg, err := ParsePluginHost([]string{"-plugin", "/plugins/gain.clap"}, io.Discard)
	if err != nil {
		t.Fatalf("ParsePluginHost: %v", err)
	}
	if cfg.Logging.Level != logging.LevelWarn || cfg.Logging.File != "env.log" {
		t.Fatalf("Logging = %+v, want warn/env.log", cfg.Logging)
	}
}

func TestParsePluginHostRejectsInvalidLogLevel(t *testing.T) {
	if _, err := ParsePluginHost([]string{"-plugin", "/plugins/gain.clap", "-log-level", "verbose"}, io.Discard); err == nil {
		t.Fatal("ParsePluginHost accepted an invalid log level")
	}
}

func TestParsePluginHostRejectsInvalidEnvironmentLogLevel(t *testing.T) {
	t.Setenv(logging.EnvLevel, "verbose")
	if _, err := ParsePluginHost([]string{"-plugin", "/plugins/gain.clap"}, io.Discard); err == nil {
		t.Fatal("ParsePluginHost accepted an invalid environment log level")
	}
}
