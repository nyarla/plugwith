package pathutil

import (
	"path/filepath"
	"testing"
)

func TestExpandHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, tc := range []struct {
		in   string
		want string
	}{
		{"", ""},
		{"relative/path", "relative/path"},
		{"/absolute/path", "/absolute/path"},
		{"~", home},
		{"~/plugins", filepath.Join(home, "plugins")},
		{"~/", home},
		{"~other/path", "~other/path"},
	} {
		if got := ExpandHome(tc.in); got != tc.want {
			t.Errorf("ExpandHome(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
