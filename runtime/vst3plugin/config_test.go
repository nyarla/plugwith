package vst3plugin

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"testing"
)

func TestReadConfigFile(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "wrapper.conf")
	content := "# comment\nplugin = \"/tmp/Inner.vst3\"\nplugin-id='abc'\nname=Example\nvendor=Vendor\nproduct=Product\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := readConfigFile(path)
	if err != nil {
		t.Fatalf("readConfigFile: %v", err)
	}
	if cfg.Plugin != "/tmp/Inner.vst3" || cfg.PluginID != "abc" ||
		cfg.Name != "Example" || cfg.Vendor != "Vendor" || cfg.Product != "Product" {
		t.Fatalf("config = %+v", cfg)
	}
}

func TestReadConfigFileRejectsUnknownKey(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "wrapper.conf")
	if err := os.WriteFile(path, []byte("oops=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readConfigFile(path); err == nil {
		t.Fatal("readConfigFile accepted an unknown key")
	}
}

func TestLoadConfigPrecedence(t *testing.T) {
	oldPlugin, oldID, oldName, oldVendor := defaultPluginPath, defaultPluginID, defaultName, defaultVendor
	t.Cleanup(func() {
		defaultPluginPath, defaultPluginID, defaultName, defaultVendor = oldPlugin, oldID, oldName, oldVendor
	})
	defaultPluginPath = "/default/plugin.so"
	defaultPluginID = "default-id"
	defaultName = "Default"

	path := filepath.Join(t.TempDir(), "wrapper.conf")
	if err := os.WriteFile(path, []byte("plugin=/file/plugin.so\nplugin-id=file-id\nvendor=FileVendor\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PLUGWITH_VST3_CONFIG", path)
	t.Setenv("PLUGWITH_VST3_PLUGIN", "/env/plugin.so")
	t.Setenv("PLUGWITH_VST3_PLUGIN_ID", "env-id")
	t.Setenv("PLUGWITH_VST3_NAME", "EnvName")

	cfg := loadConfig(log.New(io.Discard, "", 0))
	if cfg.Plugin != "/env/plugin.so" || cfg.PluginID != "env-id" || cfg.Name != "EnvName" {
		t.Fatalf("env config = %+v", cfg)
	}
	if cfg.Vendor != "FileVendor" {
		t.Errorf("vendor = %q, want the file value", cfg.Vendor)
	}
}

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "wrapper.conf")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadConfigReadsSidecarWhenEnvironmentSetsPlugin(t *testing.T) {
	t.Parallel()
	sidecar := writeConfig(t, "name=Sidecar Name\nvendor=Sidecar Vendor\nproduct=Sidecar Product\nplugin=/sidecar/plugin.so\n")
	lookup := func(key string) string {
		switch key {
		case "PLUGWITH_VST3_PLUGIN":
			return "/env/plugin.so"
		case "PLUGWITH_VST3_PLUGIN_ID":
			return "env-id"
		default:
			return ""
		}
	}
	cfg := loadConfigWith(lookup, func() string { return sidecar }, log.New(io.Discard, "", 0))
	if cfg.Plugin != "/env/plugin.so" {
		t.Errorf("plugin = %q, want the environment value", cfg.Plugin)
	}
	if cfg.PluginID != "env-id" {
		t.Errorf("plugin id = %q, want the environment value", cfg.PluginID)
	}
	if cfg.Name != "Sidecar Name" || cfg.Vendor != "Sidecar Vendor" || cfg.Product != "Sidecar Product" {
		t.Errorf("sidecar fields were not merged: %+v", cfg)
	}
}

func TestLoadConfigExplicitFileSkipsSidecar(t *testing.T) {
	t.Parallel()
	explicit := writeConfig(t, "name=Explicit Name\nvendor=Explicit Vendor\n")
	sidecar := writeConfig(t, "name=Sidecar Name\nvendor=Sidecar Vendor\n")
	lookup := func(key string) string {
		switch key {
		case "PLUGWITH_VST3_CONFIG":
			return explicit
		case "PLUGWITH_VST3_PLUGIN":
			return "/env/plugin.so"
		default:
			return ""
		}
	}
	sidecarCalls := 0
	cfg := loadConfigWith(lookup, func() string {
		sidecarCalls++
		return sidecar
	}, log.New(io.Discard, "", 0))
	if sidecarCalls != 0 {
		t.Errorf("sidecar was read %d time(s) although PLUGWITH_*_CONFIG was set", sidecarCalls)
	}
	if cfg.Name != "Explicit Name" || cfg.Vendor != "Explicit Vendor" {
		t.Errorf("explicit config fields = %+v, want the explicit file", cfg)
	}
}

func TestLoadConfigNormalizesPluginPath(t *testing.T) {
	t.Parallel()
	relative := filepath.Join(".", "plugins", "..", "plugins", "gain.vst3")
	lookup := func(key string) string {
		if key == "PLUGWITH_VST3_PLUGIN" {
			return relative
		}
		return ""
	}
	cfg := loadConfigWith(lookup, func() string { return "" }, log.New(io.Discard, "", 0))
	want, err := filepath.Abs(relative)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Plugin != filepath.Clean(want) {
		t.Errorf("plugin = %q, want %q", cfg.Plugin, filepath.Clean(want))
	}
}
