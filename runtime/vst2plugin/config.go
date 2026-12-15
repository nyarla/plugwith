package vst2plugin

import (
	"log"
	"os"
	"strings"

	"github.com/nyarla/plugwith/internal/wrapperconfig"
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

func newLogger() *log.Logger {
	return log.New(os.Stderr, "plugwith-vst2: ", 0)
}

func debugEnabled() bool {
	value := strings.TrimSpace(pluginhost.Getenv("PLUGWITH_VST2_DEBUG"))
	return value != "" && value != "0" && !strings.EqualFold(value, "false")
}

// loadConfig resolves the plugin selection with the shared wrapper config
// loader (X-10). See wrapperconfig.Load for the precedence rules.
func loadConfig(logger *log.Logger) config {
	return loadConfigWith(pluginhost.Getenv, findSidecarConfig, logger)
}

// loadConfigWith is loadConfig with injectable environment and sidecar
// lookups. Tests use it to avoid depending on the environment of the test
// binary and on a sidecar next to it.
func loadConfigWith(lookup func(string) string, sidecar func() string, logger *log.Logger) config {
	return wrapperconfig.Load(wrapperconfig.Options{
		Prefix: "PLUGWITH_VST2",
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
