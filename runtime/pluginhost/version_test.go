package pluginhost

import (
	"testing"
)

func TestVersionNumberPacksEachComponent(t *testing.T) {
	t.Parallel()
	cases := []struct {
		version string
		want    int32
	}{
		{"1.2.13", 0x01020d00},
		{"1.3.3", 0x01030300},
		{"1.2.3", 0x01020300},
		{"1.2", 0x01020000},
		{"1", 0x01000000},
		{"1.2.13.4", 0x01020d04},
		{"127.0.0.0", 0x7f000000},
		{"01.02.03", 0x01020300},
		{" 1.2.3 ", 0x01020300},
	}
	for _, tc := range cases {
		if got := VersionNumber(tc.version); got != tc.want {
			t.Errorf("VersionNumber(%q) = 0x%08x, want 0x%08x", tc.version, uint32(got), uint32(tc.want))
		}
	}
}

func TestVersionNumberZeroIsLeftToTheWrapper(t *testing.T) {
	t.Parallel()
	// 0 is a real numeric version; wrappers turn a zero vendor version into
	// their own default instead of treating it as a hash collision.
	if got := VersionNumber("0.0.0"); got != 0 {
		t.Errorf("VersionNumber(0.0.0) = 0x%08x, want 0", uint32(got))
	}
	if got := VersionNumber("0"); got != 0 {
		t.Errorf("VersionNumber(0) = 0x%08x, want 0", uint32(got))
	}
}

func TestVersionNumberTreatsMissingComponentsAsZero(t *testing.T) {
	t.Parallel()
	if VersionNumber("1.2") != VersionNumber("1.2.0") {
		t.Error("VersionNumber(1.2) and VersionNumber(1.2.0) differ")
	}
	if VersionNumber("1.2.3") != VersionNumber("1.2.3.0") {
		t.Error("VersionNumber(1.2.3) and VersionNumber(1.2.3.0) differ")
	}
}

func TestVersionNumberDoesNotCollide(t *testing.T) {
	t.Parallel()
	pairs := [][2]string{
		{"1.2.13", "1.3.3"},
		{"1.2.13", "1.2.130"},
		{"1.2.3", "1.2.3-beta"},
		{"127.0.0.0", "128.0.0.0"},
	}
	for _, pair := range pairs {
		left := VersionNumber(pair[0])
		right := VersionNumber(pair[1])
		if left == right {
			t.Errorf("VersionNumber(%q) == VersionNumber(%q) == 0x%08x", pair[0], pair[1], uint32(left))
		}
	}
}

func TestVersionNumberFallsBackToStableHash(t *testing.T) {
	t.Parallel()
	for _, version := range []string{"", "   ", "unknown", "1.2.3-beta", "1.2.3.4.5", "1.256.0", "2024.1.0", "128.0.0.0", "1..3", "1.2.3.", "+1.2.3", "99999999999999999999.1"} {
		first := VersionNumber(version)
		second := VersionNumber(version)
		if first != second {
			t.Errorf("VersionNumber(%q) is not stable: 0x%08x != 0x%08x", version, uint32(first), uint32(second))
		}
		if first == 0 {
			t.Errorf("VersionNumber(%q) = 0, want a non-zero fallback", version)
		}
	}
}

func TestUniqueIDForIsStableAndNonZero(t *testing.T) {
	t.Parallel()
	if got := UniqueIDFor("id", "name"); got != UniqueIDFor("id", "name") {
		t.Fatal("UniqueIDFor is not stable")
	}
	if got := UniqueIDFor("id", "name"); got == 0 {
		t.Fatal("UniqueIDFor returned 0")
	}
	if UniqueIDFor("id", "name") == UniqueIDFor("id", "other") {
		t.Fatal("UniqueIDFor collided for different identities")
	}
	if got := UniqueIDFor(); got == 0 || got != UniqueIDFor() {
		t.Fatalf("UniqueIDFor() = %d, want a stable non-zero value", got)
	}
	if UniqueIDFor("a", "") == UniqueIDFor("a") {
		t.Fatal("UniqueIDFor ignored an empty part boundary")
	}
}

func TestApplyConfigUniqueIDIgnoresPathWhenPluginIDIsSet(t *testing.T) {
	t.Parallel()
	first := ApplyConfig(Description{Name: "Gain"}, Config{
		Plugin:   "/a/Gain.clap",
		PluginID: "jp.example.gain",
	})
	second := ApplyConfig(Description{Name: "Gain"}, Config{
		Plugin:   "/b/Gain.clap",
		PluginID: "jp.example.gain",
	})
	if first.UniqueID != second.UniqueID {
		t.Errorf("UniqueID changed with the plugin path: %d != %d", first.UniqueID, second.UniqueID)
	}
}

func TestApplyConfigUniqueIDIgnoresPathWhenNameIsKnown(t *testing.T) {
	t.Parallel()
	first := ApplyConfig(Description{Name: "Gain"}, Config{Plugin: "/a/Gain.so"})
	second := ApplyConfig(Description{Name: "Gain"}, Config{Plugin: "/b/Gain.so"})
	if first.UniqueID != second.UniqueID {
		t.Errorf("UniqueID changed with the plugin path: %d != %d", first.UniqueID, second.UniqueID)
	}
}

func TestApplyConfigDefaultsAndBounds(t *testing.T) {
	t.Parallel()
	got := ApplyConfig(Description{Inputs: -2, Outputs: -3}, Config{})
	if got.Name != "plugwith" || got.Product != "plugwith" || got.Vendor != "nyarla" {
		t.Errorf("defaults = %q/%q/%q, want plugwith/plugwith/nyarla", got.Name, got.Product, got.Vendor)
	}
	if got.UniqueID == 0 {
		t.Error("default UniqueID = 0")
	}
	if got.Version != 1000 {
		t.Errorf("default Version = %d, want 1000", got.Version)
	}
	if got.Inputs != 0 || got.Outputs != 0 {
		t.Errorf("negative I/O = %d/%d, want 0/0", got.Inputs, got.Outputs)
	}

	overridden := ApplyConfig(Description{
		Name:     "Inner",
		Vendor:   "Inner Vendor",
		Product:  "Inner Product",
		Version:  0x01020304,
		UniqueID: 123,
	}, Config{
		Name:    "Configured",
		Vendor:  "Configured Vendor",
		Product: "Configured Product",
	})
	if overridden.Name != "Configured" || overridden.Vendor != "Configured Vendor" || overridden.Product != "Configured Product" {
		t.Errorf("overrides = %+v", overridden)
	}
	if overridden.Version != 0x01020304 || overridden.UniqueID != 123 {
		t.Errorf("explicit version/id = %#x/%d, want preserved", uint32(overridden.Version), overridden.UniqueID)
	}

	partial := ApplyConfig(Description{Name: "Inner"}, Config{Vendor: "Configured Vendor"})
	if partial.Name != "Inner" || partial.Product != "Inner" || partial.Vendor != "Configured Vendor" {
		t.Errorf("partial override = %+v", partial)
	}
}

func TestGetenvReadsLibcEnvironment(t *testing.T) {
	t.Setenv("PLUGWITH_TEST_GETENV", "value")
	if got := Getenv("PLUGWITH_TEST_GETENV"); got != "value" {
		t.Errorf("Getenv = %q, want value", got)
	}
	if got := Getenv("PLUGWITH_TEST_GETENV_MISSING"); got != "" {
		t.Errorf("Getenv of a missing variable = %q, want empty", got)
	}
}

func TestFallbackUniqueIDUsesPathOnlyAsLastResort(t *testing.T) {
	t.Parallel()
	if FallbackUniqueID("id", "name", "/a/plugin.so") != FallbackUniqueID("id", "name", "/b/plugin.so") {
		t.Error("FallbackUniqueID changed with the path although a stable ID was present")
	}
	if FallbackUniqueID("", "name", "/a/plugin.so") != FallbackUniqueID("", "name", "/b/plugin.so") {
		t.Error("FallbackUniqueID changed with the path although a name was present")
	}
	if FallbackUniqueID("", "", "/a/plugin.so") == FallbackUniqueID("", "", "/b/plugin.so") {
		t.Error("FallbackUniqueID did not use the path when no other identity was present")
	}
}

func TestNormalizeHashAvoidsZero(t *testing.T) {
	t.Parallel()
	if got := normalizeHash(0); got == 0 {
		t.Error("normalizeHash(0) = 0, want the FNV offset basis")
	}
	value := uint32(0xdeadbeef)
	if got := normalizeHash(value); got != int32(value) {
		t.Errorf("normalizeHash changed a non-zero value: 0x%08x", uint32(got))
	}
}
