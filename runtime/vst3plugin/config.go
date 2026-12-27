package vst3plugin

import (
	"fmt"
	"io"
	"log"
	"os"
	"strings"

	"github.com/nyarla/plugwith/internal/wrapperconfig"
	"github.com/nyarla/plugwith/logging"
	"github.com/nyarla/plugwith/runtime/pluginhost"
)

// These variables can be set at build time with -ldflags -X so a wrapper
// shared library can carry its plugin selection without an environment
// variable or a sidecar file.
var (
	defaultPluginPath string
	defaultPluginID   string
	defaultName       string
	defaultVendor     string
)

// config selects the plugin hosted by the wrapper.
type config = pluginhost.Config

const (
	// envLogLevel and envLogFile are VST3-specific logging settings. They
	// take precedence over the common PLUGWITH_LOG_LEVEL / PLUGWITH_LOG_FILE
	// variables, which remain available when one shared harness sets them.
	envLogLevel = "PLUGWITH_VST3_LOG_LEVEL"
	envLogFile  = "PLUGWITH_VST3_LOG_FILE"
	// envDebug is the historical VST3 debug switch. It stays supported as
	// an alias for debug logging.
	envDebug = "PLUGWITH_VST3_DEBUG"
)

func newLogger() *logging.Logger {
	logger, err := newLoggerWith(pluginhost.Getenv, os.Stderr)
	if err == nil {
		return logger
	}
	fallback, fallbackErr := logging.New(logging.Config{Level: logging.LevelInfo, Output: os.Stderr})
	if fallbackErr != nil {
		return nil
	}
	fallback.Warnf("cannot configure logging: %v", err)
	return fallback
}

// newLoggerWith resolves the wrapper logging configuration from lookup and
// sends output to output unless PLUGWITH_VST3_LOG_FILE / PLUGWITH_LOG_FILE
// names a file. Tests use it without touching the process environment.
func newLoggerWith(lookup func(string) string, output io.Writer) (*logging.Logger, error) {
	cfg, err := logConfigFromEnv(lookup)
	if err != nil {
		return nil, err
	}
	if cfg.File == "" && output != nil {
		cfg.Output = output
	}
	return logging.New(cfg)
}

func logConfigFromEnv(lookup func(string) string) (logging.Config, error) {
	if lookup == nil {
		lookup = os.Getenv
	}
	cfg := logging.DefaultConfig()
	levelName := ""
	levelValue := strings.TrimSpace(lookup(envLogLevel))
	if levelValue != "" {
		levelName = envLogLevel
	} else if debugEnabledWith(lookup) {
		cfg.Level = logging.LevelDebug
	} else if value := strings.TrimSpace(lookup(logging.EnvLevel)); value != "" {
		levelName = logging.EnvLevel
		levelValue = value
	}
	if levelValue != "" {
		level, err := logging.ParseLevel(levelValue)
		if err != nil {
			return logging.Config{}, fmt.Errorf("%s: %w", levelName, err)
		}
		cfg.Level = level
	}
	if file := strings.TrimSpace(lookup(envLogFile)); file != "" {
		cfg.File = file
	} else if file := strings.TrimSpace(lookup(logging.EnvFile)); file != "" {
		cfg.File = file
	}
	return cfg, nil
}

func debugEnabled() bool {
	return debugEnabledWith(pluginhost.Getenv)
}

func debugEnabledWith(lookup func(string) string) bool {
	if lookup == nil {
		lookup = os.Getenv
	}
	value := strings.TrimSpace(lookup(envDebug))
	return value != "" && value != "0" && !strings.EqualFold(value, "false")
}

// loadConfig resolves the plugin selection with the shared wrapper config
// loader (X-10). See wrapperconfig.Load for the precedence rules.
func loadConfig(logger *log.Logger) config {
	return loadConfigWith(pluginhost.Getenv, findSidecarConfig, logger)
}

// loadConfigFor is loadConfig for the leveled wrapper logger. Config read
// problems are warnings because the wrapper keeps running with its defaults.
func loadConfigFor(logger *logging.Logger) config {
	return loadConfigWith(pluginhost.Getenv, findSidecarConfig, standardLogger(logger, logging.LevelWarn))
}

// loadConfigWith is loadConfig with injectable environment and sidecar
// lookups. Tests use it to avoid depending on the environment of the test
// binary and on a sidecar next to it.
func loadConfigWith(lookup func(string) string, sidecar func() string, logger *log.Logger) config {
	return wrapperconfig.Load(wrapperconfig.Options{
		Prefix: "PLUGWITH_VST3",
		Defaults: config{
			Plugin:   defaultPluginPath,
			PluginID: defaultPluginID,
			Name:     defaultName,
			Vendor:   defaultVendor,
		},
		Lookup:    lookup,
		Sidecar:   sidecar,
		Logger:    logger,
		Normalize: pluginhost.NormalizePluginPath,
	})
}

func findSidecarConfig() string {
	return wrapperconfig.FindSidecar(selfPath)
}

func readConfigFile(path string) (config, error) {
	return wrapperconfig.ReadFile(path)
}
