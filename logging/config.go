package logging

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

// Config selects the log level and destination.
type Config struct {
	// Level is the minimum severity that is emitted. The zero value is
	// LevelInfo.
	Level Level
	// File is the path of the log file. When non-empty, logs are appended to
	// this file instead of standard output.
	File string
	// Output overrides standard output when File is empty. It is primarily
	// useful for tests and embedding.
	Output io.Writer
}

// DefaultConfig returns the default logging configuration: info level and
// standard output.
func DefaultConfig() Config {
	return Config{Level: LevelInfo}
}

// ConfigFromEnv returns the default configuration with PLUGWITH_LOG_LEVEL and
// PLUGWITH_LOG_FILE applied. Empty environment values are ignored. lookup may
// be nil to use os.Getenv.
func ConfigFromEnv(lookup func(string) string) (Config, error) {
	if lookup == nil {
		lookup = os.Getenv
	}
	cfg := DefaultConfig()
	if value := strings.TrimSpace(lookup(EnvLevel)); value != "" {
		level, err := ParseLevel(value)
		if err != nil {
			return Config{}, fmt.Errorf("%s: %w", EnvLevel, err)
		}
		cfg.Level = level
	}
	if value := strings.TrimSpace(lookup(EnvFile)); value != "" {
		cfg.File = value
	}
	return cfg, nil
}

// RegisterFlags adds -log-level and -log-file to fs. The current values of cfg
// are used as defaults, so a configuration loaded from the environment can be
// overridden on the command line.
func RegisterFlags(fs *flag.FlagSet, cfg *Config) {
	if fs == nil || cfg == nil {
		return
	}
	fs.Var(&levelValue{target: &cfg.Level}, FlagLevel, "log level: debug, info, warn, or error")
	fs.StringVar(&cfg.File, FlagFile, cfg.File, "write logs to this file instead of standard output")
}

type levelValue struct {
	target *Level
}

func (v *levelValue) String() string {
	if v == nil || v.target == nil {
		return ""
	}
	return v.target.String()
}

func (v *levelValue) Set(value string) error {
	level, err := ParseLevel(value)
	if err != nil {
		return err
	}
	if v == nil || v.target == nil {
		return fmt.Errorf("log level target is nil")
	}
	*v.target = level
	return nil
}
