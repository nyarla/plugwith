package vst3plugin

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"testing"
)

func TestReadConfigFile(t *testing.T) {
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
