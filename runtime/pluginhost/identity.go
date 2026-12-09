package pluginhost

import (
	"path/filepath"
	"strings"
)

// PluginSelection is the inner plugin a wrapper was configured to host, or
// the inner plugin recorded in a wrapper state chunk. A state chunk is stored
// in a host project file, so it is not a trusted source: the wrappers only
// apply it when it names the plugin they were configured with (X-14).
type PluginSelection struct {
	// Path is the plugin file or bundle path. It may be relative and may
	// contain "." or ".." segments; comparisons go through
	// NormalizePluginPath.
	Path string
	// ID is the VST3 class ID or CLAP plugin ID. It is empty for VST2 and
	// for wrappers that let the format pick the only class.
	ID string
}

// NormalizePluginPath returns the form of path used to compare plugin
// selections. It trims surrounding whitespace, collapses "." and ".."
// segments, and makes the path absolute. Symlinks are resolved by
// SamePluginPath when both paths exist.
func NormalizePluginPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	path = filepath.Clean(path)
	if filepath.IsAbs(path) {
		return path
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	return abs
}

// SamePluginPath reports whether a and b name the same file. Relative and
// absolute spellings of one path match, and so do symlinks that resolve to
// the same target. An empty path never matches.
func SamePluginPath(a, b string) bool {
	normalizedA := NormalizePluginPath(a)
	normalizedB := NormalizePluginPath(b)
	if normalizedA == "" || normalizedB == "" {
		return false
	}
	if normalizedA == normalizedB {
		return true
	}
	// Only resolve symlinks when the plain comparison fails. A failed
	// lookup must not turn two equal paths into a mismatch.
	resolvedA := resolvePluginPath(normalizedA)
	resolvedB := resolvePluginPath(normalizedB)
	if resolvedA == "" || resolvedB == "" {
		return false
	}
	return resolvedA == resolvedB
}

// resolvePluginPath returns path with symlinks in it resolved, or "" when
// neither the path nor its parent directory can be resolved. Resolving the
// parent handles a plugin file that is missing while the directory it lives in
// is a symlink, which is common for installed VST3 bundles.
func resolvePluginPath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return filepath.Clean(resolved)
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return ""
	}
	return filepath.Join(filepath.Clean(parent), filepath.Base(path))
}

// SamePluginID reports whether two class IDs name the same plugin. VST3 class
// IDs and CLAP IDs are case-insensitive ASCII strings. An empty ID never
// matches. EqualFold also folds a few non-ASCII look-alikes, which is
// harmless: the module path is compared separately, so an ID can never move
// the load to another library.
func SamePluginID(a, b string) bool {
	a = strings.TrimSpace(a)
	b = strings.TrimSpace(b)
	if a == "" || b == "" {
		return false
	}
	return strings.EqualFold(a, b)
}

// SelectionMatches reports whether a state chunk recorded for recorded may be
// applied to a wrapper configured with configured.
//
// The rule follows X-14: a state chunk must never change which inner plugin
// the wrapper hosts. The recorded selection has to name the configured
// plugin, otherwise the state is rejected. A state that records no selection
// at all is a legacy or buggy state: it cannot request a switch, so it is
// accepted as long as it is applied to the configured plugin.
//
// The empty cases are asymmetric on purpose. If the record has no path, the
// state does not identify a file and cannot have been produced by a wrapper
// that loaded something else. If the wrapper has no configured path, there is
// nothing to check the record against, so a record that names a plugin is
// rejected rather than trusted.
func SelectionMatches(recorded, configured PluginSelection) bool {
	recordedPath := strings.TrimSpace(recorded.Path)
	recordedID := strings.TrimSpace(recorded.ID)

	if recordedPath == "" && recordedID == "" {
		return true
	}
	if recordedPath != "" {
		if strings.TrimSpace(configured.Path) == "" {
			return false
		}
		if !SamePluginPath(recordedPath, configured.Path) {
			return false
		}
	}
	if recordedID != "" && !SamePluginID(recordedID, configured.ID) {
		return false
	}
	return true
}
