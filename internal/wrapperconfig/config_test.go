package wrapperconfig

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"testing"
)

func TestReadFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wrapper.conf")
	content := "# comment\n; other\nplugin = \"/tmp/Inner.vst3\"\nplugin-id='abc'\nname=Example\nvendor=Vendor\nproduct=Product\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if cfg.Plugin != "/tmp/Inner.vst3" || cfg.PluginID != "abc" ||
		cfg.Name != "Example" || cfg.Vendor != "Vendor" || cfg.Product != "Product" {
		t.Fatalf("config = %+v", cfg)
	}
}

func TestReadFileErrors(t *testing.T) {
	for _, content := range []string{"oops=1\n", "missing equals\n"} {
		path := filepath.Join(t.TempDir(), "wrapper.conf")
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadFile(path); err == nil {
			t.Errorf("ReadFile(%q) returned no error", content)
		}
	}
	if _, err := ReadFile(filepath.Join(t.TempDir(), "missing.conf")); err == nil {
		t.Error("ReadFile accepted a missing file")
	}
}

func TestFindSidecarOrder(t *testing.T) {
	dir := t.TempDir()
	self := filepath.Join(dir, "wrapper.so")
	first := self + ".conf"
	second := filepath.Join(dir, "wrapper.conf")
	if err := os.WriteFile(first, []byte("name=first\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(second, []byte("name=second\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	selfFn := func() (string, bool) { return self, true }
	if got := FindSidecar(selfFn); got != first {
		t.Errorf("FindSidecar = %q, want %q", got, first)
	}
	if err := os.Remove(first); err != nil {
		t.Fatal(err)
	}
	if got := FindSidecar(selfFn); got != second {
		t.Errorf("FindSidecar after removing first = %q, want %q", got, second)
	}
	if got := FindSidecar(func() (string, bool) { return "", false }); got != "" {
		t.Errorf("FindSidecar without self = %q", got)
	}
	if got := FindSidecar(func() (string, bool) { return filepath.Join(dir, "none.so"), true }); got != "" {
		t.Errorf("FindSidecar without files = %q", got)
	}
}

func TestLoadPrecedenceAndSidecar(t *testing.T) {
	sidecar := filepath.Join(t.TempDir(), "sidecar.conf")
	if err := os.WriteFile(sidecar, []byte("plugin=/sidecar/plugin.so\nplugin-id=sidecar-id\nvendor=Sidecar\nproduct=SidecarProduct\nname=SidecarName\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lookup := func(key string) string {
		switch key {
		case "PLUGWITH_TEST_PLUGIN":
			return "/env/plugin.so"
		case "PLUGWITH_TEST_NAME":
			return "EnvName"
		default:
			return ""
		}
	}
	cfg := Load(Options{
		Prefix:  "PLUGWITH_TEST",
		Lookup:  lookup,
		Sidecar: func() string { return sidecar },
		Logger:  log.New(io.Discard, "", 0),
		Defaults: Config{
			Plugin:  "/default/plugin.so",
			Vendor:  "DefaultVendor",
			Product: "DefaultProduct",
		},
		Normalize: func(path string) string { return "norm:" + path },
	})
	if cfg.Plugin != "norm:/env/plugin.so" {
		t.Errorf("plugin = %q, want environment value normalized", cfg.Plugin)
	}
	if cfg.PluginID != "sidecar-id" || cfg.Vendor != "Sidecar" ||
		cfg.Product != "SidecarProduct" || cfg.Name != "EnvName" {
		t.Errorf("merged config = %+v", cfg)
	}
}

func TestLoadExplicitFileSkipsSidecar(t *testing.T) {
	explicit := filepath.Join(t.TempDir(), "explicit.conf")
	if err := os.WriteFile(explicit, []byte("name=Explicit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sidecarCalls := 0
	lookup := func(key string) string {
		switch key {
		case "PLUGWITH_TEST_CONFIG":
			return explicit
		case "PLUGWITH_TEST_PLUGIN":
			return "/env/plugin.so"
		default:
			return ""
		}
	}
	cfg := Load(Options{
		Prefix: "PLUGWITH_TEST",
		Lookup: lookup,
		Sidecar: func() string {
			sidecarCalls++
			return "/sidecar.conf"
		},
		Logger: log.New(io.Discard, "", 0),
	})
	if sidecarCalls != 0 {
		t.Errorf("sidecar called %d times", sidecarCalls)
	}
	if cfg.Name != "Explicit" || cfg.Plugin != "/env/plugin.so" {
		t.Errorf("config = %+v", cfg)
	}
}

func TestLoadDefaultsAndInvalidConfigContinues(t *testing.T) {
	cfg := Load(Options{
		Prefix: "PLUGWITH_TEST",
		Lookup: func(key string) string {
			if key == "PLUGWITH_TEST_CONFIG" {
				return filepath.Join(t.TempDir(), "missing.conf")
			}
			return ""
		},
		Logger:   log.New(io.Discard, "", 0),
		Defaults: Config{Plugin: "/default/plugin.so", Name: "Default"},
	})
	if cfg.Plugin != "/default/plugin.so" || cfg.Name != "Default" {
		t.Errorf("config after invalid file = %+v", cfg)
	}
}
