package vst2

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/nyarla/plugwith/lib/vst2"
)

// Result is a single plugin found (or not probed) by Scan.
type Result struct {
	Path string
	Info *Info
	Err  error
}

// PluginPaths walks dirs and returns the paths that may contain a VST2
// plugin for the current platform. macOS plugin bundles are directories, so
// entries whose name ends with the platform extension are accepted whether
// they are files or directories. Non existing paths are reported as errors.
func PluginPaths(dirs []string) ([]string, error) {
	ext := vst2.FileExtension
	seen := make(map[string]bool)
	var paths []string
	add := func(path string) {
		if seen[path] {
			return
		}
		seen[path] = true
		paths = append(paths, path)
	}

	for _, dir := range dirs {
		dir = expandHome(dir)
		st, err := os.Stat(dir)
		if err != nil {
			return nil, err
		}
		if !st.IsDir() {
			add(dir)
			continue
		}
		err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				if d != nil && d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if !strings.EqualFold(filepath.Ext(path), ext) {
				return nil
			}
			add(path)
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("scan %s: %w", dir, err)
		}
	}
	sort.Strings(paths)
	return paths, nil
}

// Scan probes every plugin found in dirs in the current process. Plugins
// that fail to load or to report their information are returned with Err
// set; they do not abort the scan, because plugin directories usually
// contain unrelated libraries.
//
// Probing loads native code into the calling process. Use a child process
// (as cmd/plugwith does) when the plugins are not trusted, since a plugin
// may crash or hang the whole program.
func Scan(dirs []string, opts Options) ([]Result, error) {
	paths, err := PluginPaths(dirs)
	if err != nil {
		return nil, err
	}
	results := make([]Result, 0, len(paths))
	for _, path := range paths {
		info, err := ProbeWith(path, opts)
		results = append(results, Result{Path: path, Info: info, Err: err})
	}
	return results, nil
}

// ExistingDirs returns the entries of dirs that exist. The platform default
// plugin directories are often missing, so scanning them should not fail.
func ExistingDirs(dirs []string) []string {
	existing := make([]string, 0, len(dirs))
	for _, dir := range dirs {
		if _, err := os.Stat(expandHome(dir)); err == nil {
			existing = append(existing, dir)
		}
	}
	return existing
}

func expandHome(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(path, "~"))
		}
	}
	return path
}
