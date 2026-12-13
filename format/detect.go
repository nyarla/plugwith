// Package format identifies the plugin API of a path for every runtime.
//
// The standalone CLI, the JACK client and the wrapper host all have to decide
// whether a path is a VST2, VST3 or CLAP plugin before they load it. Detection
// lives here so that the extension rules, the VST3 bundle layout, the ELF
// entry-point checks and the fallback priority cannot drift between runtimes.
package format

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nyarla/plugwith/format/clap"
	"github.com/nyarla/plugwith/format/vst2"
	"github.com/nyarla/plugwith/format/vst3"
)

// Format is a plugin API.
type Format int

const (
	// Unknown means no supported format was detected.
	Unknown Format = iota
	// VST2 is the VST 2.4 plugin API.
	VST2
	// VST3 is the VST 3 plugin API.
	VST3
	// CLAP is the CLever Audio Plugin API.
	CLAP
)

// String returns the name used by reports and JSON output.
func (f Format) String() string {
	switch f {
	case VST2:
		return "VST2"
	case VST3:
		return "VST3"
	case CLAP:
		return "CLAP"
	default:
		return "unknown"
	}
}

// Evidence explains why Detect selected a format.
type Evidence int

const (
	// EvidenceNone is the zero value; it is never returned by Detect.
	EvidenceNone Evidence = iota
	// EvidenceExtension means the file extension named the format.
	EvidenceExtension
	// EvidenceBundle means path is a VST3 bundle directory.
	EvidenceBundle
	// EvidenceEntryPoint means the shared library exports the format's
	// entry point.
	EvidenceEntryPoint
)

// String returns a short name for the evidence.
func (e Evidence) String() string {
	switch e {
	case EvidenceExtension:
		return "extension"
	case EvidenceBundle:
		return "bundle"
	case EvidenceEntryPoint:
		return "entry-point"
	default:
		return "none"
	}
}

// Result is the outcome of Detect. Format and Evidence describe how the path
// was classified; Detail carries the concrete value behind the evidence: the
// lower-case extension, the VST3 bundle path or the entry point symbol.
type Result struct {
	Format   Format
	Evidence Evidence
	Detail   string
}

// ErrNotPlugin is returned (wrapped) when a path does not look like any
// supported plugin.
var ErrNotPlugin = errors.New("not a VST2, VST3 or CLAP plugin")

// probe is one fallback check for a path without a format extension.
type probe struct {
	format     Format
	preflight  func(string) error
	entryPoint string
}

// probeOrder is the fallback order for paths whose extension does not name a
// format. VST2 comes first because a bare Linux .so is most often a VST2
// plugin. CLAP comes next because its loader requires the clap_entry symbol.
// VST3 is last because a VST3 module is normally reached through a .vst3
// bundle directory, which the extension rule already handles.
var probeOrder = []probe{
	{format: VST2, preflight: vst2.Preflight, entryPoint: "VSTPluginMain"},
	{format: CLAP, preflight: clap.Preflight, entryPoint: "clap_entry"},
	{format: VST3, preflight: vst3.Preflight, entryPoint: "GetPluginFactory"},
}

// Detect identifies the plugin format of path.
//
// A .clap or .vst3 extension is authoritative: such a path is reported as
// that format without running a preflight, and the format-specific loader
// reports a missing or malformed plugin with its own error. A trailing path
// separator does not hide the extension. For every other path Detect checks
// the VST2, CLAP and VST3 entry points in that fixed order, so the standalone
// CLI, JACK and the wrappers always agree on the same file.
//
// Detect returns ErrNotPlugin when no format matches. The returned error
// lists the reason each fallback check failed.
func Detect(path string) (Result, error) {
	if path == "" {
		return Result{}, fmt.Errorf("%w: empty path", ErrNotPlugin)
	}

	ext := strings.ToLower(filepath.Ext(filepath.Clean(path)))
	switch ext {
	case ".clap":
		return Result{Format: CLAP, Evidence: EvidenceExtension, Detail: ext}, nil
	case ".vst3":
		return Result{Format: VST3, Evidence: EvidenceExtension, Detail: ext}, nil
	}

	reasons := make([]string, 0, len(probeOrder))
	for _, p := range probeOrder {
		if err := p.preflight(path); err != nil {
			reasons = append(reasons, fmt.Sprintf("%s: %v", p.format, err))
			continue
		}
		result := Result{
			Format:   p.format,
			Evidence: EvidenceEntryPoint,
			Detail:   p.entryPoint,
		}
		if p.format == VST3 {
			// A directory without the .vst3 extension is still a VST3
			// bundle when it contains a loadable module, which is what
			// vst3.Preflight accepted above.
			if st, err := os.Stat(path); err == nil && st.IsDir() {
				result.Evidence = EvidenceBundle
				result.Detail = path
			}
		}
		return result, nil
	}
	return Result{}, fmt.Errorf("%w: %s", ErrNotPlugin, strings.Join(reasons, "; "))
}
