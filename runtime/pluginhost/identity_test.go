package pluginhost

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNormalizePluginPath(t *testing.T) {
	t.Parallel()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", ""},
		{"whitespace only", " \t\n ", ""},
		{"absolute", "/usr/lib/vst/example.so", "/usr/lib/vst/example.so"},
		{"surrounding whitespace", "\t /usr/lib/vst/example.so \n", "/usr/lib/vst/example.so"},
		{"duplicate separators", "/usr/lib//vst/example.so", "/usr/lib/vst/example.so"},
		{"dot segment", "/usr/lib/./vst/example.so", "/usr/lib/vst/example.so"},
		{"parent segment", "/usr/lib/vst/../vst/example.so", "/usr/lib/vst/example.so"},
		{"relative", "example.so", filepath.Join(cwd, "example.so")},
		{"relative with segments", "./plugins/../example.so", filepath.Join(cwd, "example.so")},
		{"interior space", "/opt/my plugins/example.so", "/opt/my plugins/example.so"},
		// The wrappers expand "~" while reading their configuration. A
		// state path is not expanded, so it stays a literal relative path
		// and cannot silently resolve to a different home directory.
		{"home prefix is not expanded", "~/example.so", filepath.Join(cwd, "~", "example.so")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := NormalizePluginPath(tc.in); got != tc.want {
				t.Fatalf("NormalizePluginPath(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestSamePluginPath(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.so")
	b := filepath.Join(dir, "b.so")
	if err := os.WriteFile(a, []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b, []byte("b"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.so")
	if err := os.Symlink(a, link); err != nil {
		t.Skipf("symlinks are not available: %v", err)
	}
	subdir := filepath.Join(dir, "sub")
	if err := os.Mkdir(subdir, 0o755); err != nil {
		t.Fatal(err)
	}
	// A symlink to a directory resolves to the same target as the real
	// directory, which matters for .vst3 bundles.
	dirLink := filepath.Join(dir, "alias")
	if err := os.Symlink(subdir, dirLink); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		a    string
		b    string
		want bool
	}{
		{"identical", a, a, true},
		{"surrounding whitespace", "  " + a + "\n", a, true},
		{"redundant segments", filepath.Join(dir, ".", "a.so"), a, true},
		{"symlink to file", link, a, true},
		{"symlink to file reversed", a, link, true},
		{"symlink to directory", filepath.Join(dirLink, "x.so"), filepath.Join(subdir, "x.so"), true},
		{"different files", a, b, false},
		{"empty left", "", a, false},
		{"empty right", a, "", false},
		{"both empty", "", "", false},
		{"missing but equal", "/no/such/plugin.so", "/no/such/./plugin.so", true},
		{"missing but different", "/no/such/one.so", "/no/such/two.so", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := SamePluginPath(tc.a, tc.b); got != tc.want {
				t.Fatalf("SamePluginPath(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
			}
		})
	}

	t.Run("relative matches absolute", func(t *testing.T) {
		t.Chdir(dir)
		if !SamePluginPath("a.so", a) {
			t.Fatalf("SamePluginPath(%q, %q) = false, want true", "a.so", a)
		}
	})
}

func TestSamePluginID(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		a    string
		b    string
		want bool
	}{
		{"identical", "com.example.Gain", "com.example.Gain", true},
		{"case insensitive", "com.example.Gain", "COM.EXAMPLE.GAIN", true},
		{"surrounding whitespace", " abc ", "abc", true},
		{"different", "com.example.Gain", "com.example.Other", false},
		{"empty left", "", "abc", false},
		{"empty right", "abc", "", false},
		{"both empty", "", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := SamePluginID(tc.a, tc.b); got != tc.want {
				t.Fatalf("SamePluginID(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
			}
		})
	}
}

func TestSelectionMatches(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.vst3")
	b := filepath.Join(dir, "b.vst3")
	for _, path := range []string{a, b} {
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(dir, "link.vst3")
	if err := os.Symlink(a, link); err != nil {
		t.Skipf("symlinks are not available: %v", err)
	}

	cases := []struct {
		name       string
		recorded   PluginSelection
		configured PluginSelection
		want       bool
	}{
		{
			name:       "legacy state without a selection",
			recorded:   PluginSelection{},
			configured: PluginSelection{Path: a},
			want:       true,
		},
		{
			name:       "legacy state with an unconfigured wrapper",
			recorded:   PluginSelection{},
			configured: PluginSelection{},
			want:       true,
		},
		{
			name:       "same path",
			recorded:   PluginSelection{Path: a},
			configured: PluginSelection{Path: a},
			want:       true,
		},
		{
			name:       "same path spelled differently",
			recorded:   PluginSelection{Path: "  " + a + "/  "},
			configured: PluginSelection{Path: a},
			want:       true,
		},
		{
			name:       "same path through a symlink",
			recorded:   PluginSelection{Path: link},
			configured: PluginSelection{Path: a},
			want:       true,
		},
		{
			name:       "same path with the same ID",
			recorded:   PluginSelection{Path: a, ID: "com.example.Gain"},
			configured: PluginSelection{Path: a, ID: "com.example.Gain"},
			want:       true,
		},
		{
			name:       "same path with the same ID in another case",
			recorded:   PluginSelection{Path: a, ID: "COM.EXAMPLE.GAIN"},
			configured: PluginSelection{Path: a, ID: "com.example.Gain"},
			want:       true,
		},
		{
			name:       "recorded ID with an auto selected class",
			recorded:   PluginSelection{Path: a, ID: "com.example.Gain"},
			configured: PluginSelection{Path: a},
			want:       false,
		},
		{
			name:       "auto selected state with an explicit class",
			recorded:   PluginSelection{Path: a},
			configured: PluginSelection{Path: a, ID: "com.example.Gain"},
			want:       true,
		},
		{
			name:       "different paths",
			recorded:   PluginSelection{Path: b},
			configured: PluginSelection{Path: a},
			want:       false,
		},
		{
			name:       "different IDs on the same path",
			recorded:   PluginSelection{Path: a, ID: "com.example.Other"},
			configured: PluginSelection{Path: a, ID: "com.example.Gain"},
			want:       false,
		},
		{
			name:       "different IDs on different paths",
			recorded:   PluginSelection{Path: b, ID: "com.example.Gain"},
			configured: PluginSelection{Path: a, ID: "com.example.Gain"},
			want:       false,
		},
		{
			name:       "recorded path with an unconfigured wrapper",
			recorded:   PluginSelection{Path: b},
			configured: PluginSelection{},
			want:       false,
		},
		{
			name:       "recorded ID without a path",
			recorded:   PluginSelection{ID: "com.example.Gain"},
			configured: PluginSelection{Path: a, ID: "com.example.Gain"},
			want:       true,
		},
		{
			name:       "recorded ID without a configured ID",
			recorded:   PluginSelection{ID: "com.example.Gain"},
			configured: PluginSelection{Path: a},
			want:       false,
		},
		{
			name:       "parent segments return to the configured file",
			recorded:   PluginSelection{Path: filepath.Join(dir, "sub", "..", "a.vst3")},
			configured: PluginSelection{Path: a},
			want:       true,
		},
		{
			name:       "recorded path in the parent directory",
			recorded:   PluginSelection{Path: filepath.Join(dir, "sub", "..", "..", "a.vst3")},
			configured: PluginSelection{Path: a},
			want:       false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := SelectionMatches(tc.recorded, tc.configured); got != tc.want {
				t.Fatalf("SelectionMatches(%+v, %+v) = %v, want %v",
					tc.recorded, tc.configured, got, tc.want)
			}
		})
	}

	t.Run("relative recorded path", func(t *testing.T) {
		t.Chdir(dir)
		if !SelectionMatches(PluginSelection{Path: "a.vst3"}, PluginSelection{Path: a}) {
			t.Fatalf("a relative state path did not match the absolute configuration")
		}
		if SelectionMatches(PluginSelection{Path: "b.vst3"}, PluginSelection{Path: a}) {
			t.Fatalf("a relative state path for another file matched the configuration")
		}
	})
}
