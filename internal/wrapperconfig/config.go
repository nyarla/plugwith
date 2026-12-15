// Package wrapperconfig loads the VST2 and VST3 wrapper plugin selection from
// the environment, a config file or sidecar, and build-time defaults.
package wrapperconfig

import (
	"bufio"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/nyarla/plugwith/internal/pathutil"
)

// Config selects the plugin hosted by a wrapper.
type Config struct {
	Plugin   string
	PluginID string
	Name     string
	Vendor   string
	Product  string
}

// Options configures Load. Prefix is the environment variable prefix without
// the trailing underscore, for example "PLUGWITH_VST2".
type Options struct {
	Prefix    string
	Defaults  Config
	Lookup    func(string) string
	Sidecar   func() string
	Logger    *log.Logger
	Normalize func(string) string
}

// Load resolves the plugin selection. Precedence is:
//
//  1. <PREFIX>_PLUGIN / <PREFIX>_PLUGIN_ID and the other <PREFIX>_* fields
//  2. <PREFIX>_CONFIG (an explicit config file)
//  3. a sidecar file next to the loaded .so
//  4. Defaults embedded with -ldflags -X
//
// The sidecar is read whenever <PREFIX>_CONFIG is empty, including when
// <PREFIX>_PLUGIN is set. Merging is field by field, so the environment still
// wins for every field it sets while the sidecar fills the rest (X-18).
func Load(opts Options) Config {
	lookup := opts.Lookup
	if lookup == nil {
		lookup = func(string) string { return "" }
	}
	logger := opts.Logger
	if logger == nil {
		logger = log.Default()
	}
	prefix := strings.TrimSuffix(opts.Prefix, "_")
	env := func(name string) string {
		return strings.TrimSpace(lookup(prefix + "_" + name))
	}
	cfg := Config{
		Plugin:   env("PLUGIN"),
		PluginID: env("PLUGIN_ID"),
		Name:     env("NAME"),
		Vendor:   env("VENDOR"),
		Product:  env("PRODUCT"),
	}

	path := pathutil.ExpandHome(strings.TrimSpace(lookup(prefix + "_CONFIG")))
	if path == "" && opts.Sidecar != nil {
		path = opts.Sidecar()
	}
	if path != "" {
		fileCfg, err := ReadFile(path)
		if err != nil {
			logger.Printf("cannot read config %s: %v", path, err)
		} else {
			Merge(&cfg, fileCfg)
		}
	}
	Merge(&cfg, opts.Defaults)

	cfg.Plugin = pathutil.ExpandHome(strings.TrimSpace(cfg.Plugin))
	if opts.Normalize != nil {
		cfg.Plugin = opts.Normalize(cfg.Plugin)
	}
	return cfg
}

// Merge fills empty fields of dst from src. Fields already set in dst win.
func Merge(dst *Config, src Config) {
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

// FindSidecar returns the first existing sidecar next to the wrapper shared
// library: <so>.conf, then <stem>.conf. It returns "" when neither exists.
func FindSidecar(selfPath func() (string, bool)) string {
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

// ReadFile parses a key=value wrapper configuration file.
func ReadFile(path string) (Config, error) {
	file, err := os.Open(path)
	if err != nil {
		return Config{}, err
	}
	defer file.Close()

	var cfg Config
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
		value = Unquote(strings.TrimSpace(value))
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

// Unquote removes one matching pair of single or double quotes around value.
func Unquote(value string) string {
	if len(value) >= 2 {
		if (value[0] == '"' && value[len(value)-1] == '"') ||
			(value[0] == '\'' && value[len(value)-1] == '\'') {
			return value[1 : len(value)-1]
		}
	}
	return value
}
