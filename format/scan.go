package format

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/nyarla/plugwith/lib/vst2"
)

// ScanWarning reports a path that DiscoverPlugins could not walk. Discovery
// keeps going after a warning so that one missing or unreadable directory does
// not hide the plugins in the other directories.
type ScanWarning struct {
	Path string
	Err  error
}

// Error implements error.
func (w ScanWarning) Error() string {
	return fmt.Sprintf("%s: %v", w.Path, w.Err)
}

// Unwrap returns the underlying filesystem error.
func (w ScanWarning) Unwrap() error { return w.Err }

// DiscoverPlugins returns the candidate plugin paths under roots.
//
// Files with the .clap or .vst3 extension and files with the platform VST2
// extension are returned. A .vst3 bundle directory is returned as one plugin
// and is not descended into, so its Contents/*-linux module is not discovered
// a second time. A root that names an explicit plugin file is always returned,
// even when its extension is unusual, so that "scan plugin" can inspect a
// plugin whose name does not follow the extension rules.
//
// Missing or unreadable roots and directories are reported as ScanWarning
// values instead of aborting the walk. The returned paths are absolute when
// the input was absolute, sorted and de-duplicated.
func DiscoverPlugins(roots []string) ([]string, []ScanWarning) {
	seen := make(map[string]bool)
	warnings := make([]ScanWarning, 0)
	var paths []string
	add := func(path string) {
		if seen[path] {
			return
		}
		seen[path] = true
		paths = append(paths, path)
	}

	for _, root := range roots {
		root = expandHome(root)
		st, err := os.Stat(root)
		if err != nil {
			warnings = append(warnings, ScanWarning{Path: root, Err: err})
			continue
		}
		if !st.IsDir() {
			add(root)
			continue
		}
		if isPluginName(root) {
			// An explicit bundle directory (Foo.vst3) is one plugin. Do not
			// walk into it and report its internal module separately.
			add(root)
			continue
		}
		err = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				warnings = append(warnings, ScanWarning{Path: path, Err: walkErr})
				if d != nil && d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				if isPluginName(path) {
					add(path)
					return fs.SkipDir
				}
				return nil
			}
			if isPluginName(path) {
				add(path)
			}
			return nil
		})
		if err != nil {
			warnings = append(warnings, ScanWarning{Path: root, Err: err})
		}
	}

	sort.Strings(paths)
	return paths, warnings
}

// isPluginName reports whether path has an extension that scan recognizes.
// The comparison is case insensitive on every platform, matching Detect and
// the VST2 directory walker.
func isPluginName(path string) bool {
	ext := filepath.Ext(path)
	switch {
	case strings.EqualFold(ext, ".clap"), strings.EqualFold(ext, ".vst3"):
		return true
	default:
		return strings.EqualFold(ext, vst2.FileExtension)
	}
}

func expandHome(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(path, "~"))
		}
	}
	return path
}
