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

// EnvLevelName returns the log-level environment variable name for prefix.
// The prefix must not include the _LOG_LEVEL suffix.
func EnvLevelName(prefix string) string {
	return prefix + "_LOG_LEVEL"
}

// EnvFileName returns the log-file environment variable name for prefix.
// The prefix must not include the _LOG_FILE suffix.
func EnvFileName(prefix string) string {
	return prefix + "_LOG_FILE"
}

// ConfigFromEnv returns the default configuration with PLUGWITH_LOG_LEVEL and
// PLUGWITH_LOG_FILE applied. Empty environment values are ignored. lookup may
// be nil to use os.Getenv.
func ConfigFromEnv(lookup func(string) string) (Config, error) {
	cfg, err := ConfigFromEnvFor(lookup, EnvPrefix)
	if err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// ConfigFromEnvFor returns the default configuration with environment values
// applied from prefixes in priority order. A prefix P maps to P_LOG_LEVEL and
// P_LOG_FILE; the first non-empty value for each setting wins, so level and
// file are resolved independently. Empty values are ignored and lookup may be
// nil to use os.Getenv.
//
// If a level is invalid, ConfigFromEnvFor returns the other resolved settings
// together with an error naming the variable. This lets callers parse command
// line flags and let an explicit -log-level override an invalid environment
// value.
func ConfigFromEnvFor(lookup func(string) string, prefixes ...string) (Config, error) {
	if lookup == nil {
		lookup = os.Getenv
	}
	cfg := DefaultConfig()
	var levelErr error
	for _, prefix := range prefixes {
		prefix = strings.TrimSpace(prefix)
		if prefix == "" {
			continue
		}
		name := EnvLevelName(prefix)
		value := strings.TrimSpace(lookup(name))
		if value == "" {
			continue
		}
		level, err := ParseLevel(value)
		if err != nil {
			levelErr = fmt.Errorf("%s: %w", name, err)
			break
		}
		cfg.Level = level
		break
	}
	for _, prefix := range prefixes {
		prefix = strings.TrimSpace(prefix)
		if prefix == "" {
			continue
		}
		name := EnvFileName(prefix)
		value := strings.TrimSpace(lookup(name))
		if value == "" {
			continue
		}
		cfg.File = value
		break
	}
	return cfg, levelErr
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

// FlagProvided reports whether name was explicitly set on fs.
func FlagProvided(fs *flag.FlagSet, name string) bool {
	if fs == nil {
		return false
	}
	provided := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			provided = true
		}
	})
	return provided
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
