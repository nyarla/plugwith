package config

import (
	"errors"
	"io"
	"strings"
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

func TestParsePwnetLoggingEnvironmentPrecedence(t *testing.T) {
	tests := []struct {
		name   string
		prefix string
		parse  func([]string) (logging.Config, error)
		args   []string
	}{
		{
			name:   "daemon",
			prefix: "PWNET_DAEMON",
			parse: func(args []string) (logging.Config, error) {
				cfg, err := ParseDaemon(args, io.Discard)
				return cfg.Logging, err
			},
		},
		{
			name:   "agent",
			prefix: "PWNET_AGENT",
			parse: func(args []string) (logging.Config, error) {
				cfg, err := ParseAgent(append([]string{"-plugin", "/plugins/gain.clap"}, args...), io.Discard)
				return cfg.Logging, err
			},
		},
		{
			name:   "plugin host",
			prefix: "PWNET_PLUGIN_HOST",
			parse: func(args []string) (logging.Config, error) {
				cfg, err := ParsePluginHost(append([]string{"-plugin", "/plugins/gain.clap"}, args...), io.Discard)
				return cfg.Logging, err
			},
		},
	}
	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			specificLevel := logging.EnvLevelName(test.prefix)
			specificFile := logging.EnvFileName(test.prefix)
			t.Run("command specific wins", func(t *testing.T) {
				t.Setenv("PWNET_LOG_LEVEL", "warn")
				t.Setenv("PWNET_LOG_FILE", "group.log")
				t.Setenv(logging.EnvLevel, "error")
				t.Setenv(logging.EnvFile, "common.log")
				t.Setenv(specificLevel, " debug ")
				t.Setenv(specificFile, " command.log ")
				cfg, err := test.parse(test.args)
				if err != nil {
					t.Fatalf("parse: %v", err)
				}
				if cfg.Level != logging.LevelDebug || cfg.File != "command.log" {
					t.Fatalf("Logging = %+v, want debug/command.log", cfg)
				}
			})
			t.Run("group fallback", func(t *testing.T) {
				t.Setenv(logging.EnvLevel, "error")
				t.Setenv(logging.EnvFile, "common.log")
				t.Setenv("PWNET_LOG_LEVEL", "warn")
				t.Setenv("PWNET_LOG_FILE", "group.log")
				cfg, err := test.parse(test.args)
				if err != nil {
					t.Fatalf("parse: %v", err)
				}
				if cfg.Level != logging.LevelWarn || cfg.File != "group.log" {
					t.Fatalf("Logging = %+v, want warn/group.log", cfg)
				}
			})
			t.Run("common fallback", func(t *testing.T) {
				t.Setenv(logging.EnvLevel, "error")
				t.Setenv(logging.EnvFile, "common.log")
				cfg, err := test.parse(test.args)
				if err != nil {
					t.Fatalf("parse: %v", err)
				}
				if cfg.Level != logging.LevelError || cfg.File != "common.log" {
					t.Fatalf("Logging = %+v, want error/common.log", cfg)
				}
			})
			t.Run("flags override invalid environment", func(t *testing.T) {
				t.Setenv(specificLevel, "verbose")
				t.Setenv(specificFile, "env.log")
				cfg, err := test.parse(append(test.args, "-log-level", "debug", "-log-file", "cli.log"))
				if err != nil {
					t.Fatalf("parse: %v", err)
				}
				if cfg.Level != logging.LevelDebug || cfg.File != "cli.log" {
					t.Fatalf("Logging = %+v, want debug/cli.log", cfg)
				}
			})
			t.Run("invalid environment without flag is rejected", func(t *testing.T) {
				t.Setenv(specificLevel, "verbose")
				if _, err := test.parse(test.args); err == nil {
					t.Fatal("parse accepted invalid command-specific log level")
				} else if !strings.Contains(err.Error(), specificLevel) {
					t.Fatalf("error = %v, want variable %s", err, specificLevel)
				}
			})
			t.Run("invalid group fallback without flag is rejected", func(t *testing.T) {
				t.Setenv("PWNET_LOG_LEVEL", "verbose")
				if _, err := test.parse(test.args); err == nil {
					t.Fatal("parse accepted invalid group log level")
				}
			})
		})
	}
}
