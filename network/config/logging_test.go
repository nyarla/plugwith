package config

import (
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
