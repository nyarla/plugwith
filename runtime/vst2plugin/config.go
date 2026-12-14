package vst2plugin

import (
	"bufio"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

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
type config struct {
	Plugin   string
	PluginID string
	Name     string
	Vendor   string
	Product  string
}

func newLogger() *log.Logger {
	return log.New(os.Stderr, "plugwith-vst2: ", 0)
}

func debugEnabled() bool {
	value := strings.TrimSpace(pluginhost.Getenv("PLUGWITH_VST2_DEBUG"))
	return value != "" && value != "0" && !strings.EqualFold(value, "false")
}

// loadConfig resolves the plugin selection. Precedence is:
//
//  1. PLUGWITH_VST2_PLUGIN / PLUGWITH_VST2_PLUGIN_ID and the other
//     PLUGWITH_VST2_* fields
//  2. PLUGWITH_VST2_CONFIG (an explicit config file)
//  3. a sidecar file next to the loaded .so
//  4. defaults embedded with -ldflags -X
//
// The sidecar is read whenever PLUGWITH_VST2_CONFIG is empty, including when
// PLUGWITH_VST2_PLUGIN is set. Merging is field by field, so the environment
// still wins for every field it sets while the sidecar fills the rest (X-18).
func loadConfig(logger *log.Logger) config {
	return loadConfigWith(pluginhost.Getenv, findSidecarConfig, logger)
}

// loadConfigWith is loadConfig with injectable environment and sidecar
// lookups. Tests use it to avoid depending on the environment of the test
// binary and on a sidecar next to it.
func loadConfigWith(lookup func(string) string, sidecar func() string, logger *log.Logger) config {
	cfg := config{
		Plugin:   strings.TrimSpace(lookup("PLUGWITH_VST2_PLUGIN")),
		PluginID: strings.TrimSpace(lookup("PLUGWITH_VST2_PLUGIN_ID")),
		Name:     strings.TrimSpace(lookup("PLUGWITH_VST2_NAME")),
		Vendor:   strings.TrimSpace(lookup("PLUGWITH_VST2_VENDOR")),
		Product:  strings.TrimSpace(lookup("PLUGWITH_VST2_PRODUCT")),
	}

	path := expandHome(strings.TrimSpace(lookup("PLUGWITH_VST2_CONFIG")))
	if path == "" {
		path = sidecar()
	}
	if path != "" {
		fileCfg, err := readConfigFile(path)
		if err != nil {
			logger.Printf("cannot read config %s: %v", path, err)
		} else {
			mergeConfig(&cfg, fileCfg)
		}
	}

	mergeConfig(&cfg, config{
		Plugin:   defaultPluginPath,
		PluginID: defaultPluginID,
		Name:     defaultName,
		Vendor:   defaultVendor,
	})
	cfg.Plugin = pluginhost.NormalizePluginPath(expandHome(strings.TrimSpace(cfg.Plugin)))
	return cfg
}

func mergeConfig(dst *config, src config) {
	if dst.Plugin == "" {
		dst.Plugin = strings.TrimSpace(src.Plugin)
	}
	if dst.PluginID == "" {
		dst.PluginID = strings.TrimSpace(src.PluginID)
	}
	if dst.Name == "" {
		dst.Name = strings.TrimSpace(src.Name)
	}
	if dst.Vendor == "" {
		dst.Vendor = strings.TrimSpace(src.Vendor)
	}
	if dst.Product == "" {
		dst.Product = strings.TrimSpace(src.Product)
	}
}

func findSidecarConfig() string {
	self, ok := selfPath()
	if !ok {
		return ""
	}
	candidates := []string{
		self + ".conf",
		strings.TrimSuffix(self, filepath.Ext(self)) + ".conf",
	}
	for _, path := range candidates {
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path
		}
	}
	return ""
}

func readConfigFile(path string) (config, error) {
	file, err := os.Open(path)
	if err != nil {
		return config{}, err
	}
	defer file.Close()

	var cfg config
	scanner := bufio.NewScanner(file)
	for line := 1; scanner.Scan(); line++ {
		text := strings.TrimSpace(scanner.Text())
		if text == "" || strings.HasPrefix(text, "#") || strings.HasPrefix(text, ";") {
			continue
		}
		key, value, ok := strings.Cut(text, "=")
		if !ok {
			return cfg, fmt.Errorf("line %d: expected key=value", line)
		}
		key = strings.ToLower(strings.TrimSpace(key))
		value = unquote(strings.TrimSpace(value))
		switch key {
		case "plugin", "path":
			cfg.Plugin = value
		case "plugin-id", "plugin_id", "id":
			cfg.PluginID = value
		case "name":
			cfg.Name = value
		case "vendor":
			cfg.Vendor = value
		case "product":
			cfg.Product = value
		default:
			return cfg, fmt.Errorf("line %d: unknown key %q", line, key)
		}
	}
	if err := scanner.Err(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func unquote(value string) string {
	if len(value) >= 2 {
		if (value[0] == '"' && value[len(value)-1] == '"') ||
			(value[0] == '\'' && value[len(value)-1] == '\'') {
			return value[1 : len(value)-1]
		}
	}
	return value
}

func expandHome(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err == nil {
			if path == "~" {
				return home
			}
			return filepath.Join(home, path[2:])
		}
	}
	return path
}
