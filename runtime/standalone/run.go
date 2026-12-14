// Package standalone implements the plugwith standalone CLI.
//
// It currently inspects plugins: it loads them, asks them for their
// identity and reports what they expose to a host.
package standalone

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/nyarla/plugwith/format"
	"github.com/nyarla/plugwith/lib/vst2"
)

// Version is the version reported by "plugwith version". It can be
// overridden at build time with
// -ldflags "-X github.com/nyarla/plugwith/runtime/standalone.Version=...".
var Version = "0.1.0-dev"

const usageText = `plugwith - a small VST2, VST3 and CLAP plugin host

Usage:
  plugwith <command> [options] [arguments]

Commands:
  info <plugin>...   show information about VST2, VST3 and CLAP plugins
  scan [path]...     find and inspect VST2, VST3 and CLAP plugins in
                     directories or explicit plugin paths
                     (default: the platform VST2 directories)
  paths              print the platform VST2 directories
  version            print the plugwith version
  help               print this message

"plugwith <plugin>..." is a shortcut for "plugwith info <plugin>...".

Options for info and scan:
  -json              print machine readable JSON (always an array)
  -short             omit the parameter, program, capability and bus lists
  -debug             print plugin dispatches and host callbacks
  -timeout <dur>     give up on a plugin after this duration (default 30s)
                     0 disables the timeout

The format is detected from the .clap / .vst3 extension, or from the
VST2 / CLAP / VST3 entry points in that order for other paths. scan walks
directories recursively and treats a .vst3 bundle as one plugin. Missing
paths are reported and skipped so the other paths are still scanned.

Every plugin is inspected in a separate process, so a plugin that crashes
or hangs is reported as an error instead of taking plugwith down.
`

// Main runs the standalone CLI and returns the process exit code.
func Main(args []string) int {
	if err := Run(args); err != nil {
		fmt.Fprintf(os.Stderr, "plugwith: %v\n", err)
		return 1
	}
	return 0
}

// Run executes the standalone CLI.
func Run(args []string) error {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usageText)
		return errors.New("no command or plugin given")
	}
	switch args[0] {
	case "info":
		return runInfo(args[1:])
	case "scan":
		return runScan(args[1:])
	case "paths":
		return runPaths()
	case probeCommand:
		return runProbeChild(args[1:])
	case "version":
		fmt.Println(Version)
		return nil
	case "help", "-h", "-help", "--help":
		fmt.Print(usageText)
		return nil
	}
	// Shorthand: everything is a plugin path.
	return runInfo(args)
}

type options struct {
	json    bool
	short   bool
	debug   bool
	timeout time.Duration
}

func (o *options) register(fs *flag.FlagSet) {
	fs.BoolVar(&o.json, "json", false, "print JSON")
	fs.BoolVar(&o.short, "short", false, "omit detailed lists")
	fs.BoolVar(&o.debug, "debug", false, "log plugin dispatches and host callbacks")
	fs.DurationVar(&o.timeout, "timeout", defaultProbeTimeout, "per plugin probe timeout")
}

// pluginProber inspects one plugin. It is a function type so that the output
// and counting rules can be tested without loading native plugins.
type pluginProber func(path string, opts options) ([]pluginInfo, error)

// pluginDiscoverer returns the candidate plugin paths for scan. It is a
// function type for the same reason as pluginProber.
type pluginDiscoverer func(roots []string) ([]string, []format.ScanWarning)

// reportEntry is one line of info or scan output. Info is set for a
// successfully inspected plugin and Err is set when the path could not be
// inspected or only partly inspected.
type reportEntry struct {
	Path string
	Info pluginInfo
	Err  error
}

func runInfo(args []string) error {
	return runInfoWith(probePlugin, args, os.Stdout, os.Stderr)
}

func runInfoWith(probe pluginProber, args []string, stdout, stderr io.Writer) error {
	var opts options
	fs := newFlagSet("info", &opts)
	if err := fs.Parse(reorderArgs(args)); err != nil {
		return err
	}
	paths := fs.Args()
	if len(paths) == 0 {
		return errors.New("info: at least one plugin path is required")
	}

	entries := make([]reportEntry, 0, len(paths))
	var probeErrs []error
	for _, path := range paths {
		infos, err := probe(path, opts)
		if len(infos) == 0 {
			if err == nil {
				err = errors.New("plugin could not be inspected")
			}
			entries = append(entries, reportEntry{Path: path, Err: err})
			probeErrs = append(probeErrs, fmt.Errorf("%s: %w", path, err))
			continue
		}
		for _, info := range infos {
			entries = append(entries, reportEntry{Path: path, Info: info})
		}
		if err != nil {
			// A bundled library can report some usable plugins and some
			// broken ones. Keep the usable info entries, add an error entry
			// so the JSON form records the partial failure too, and count the
			// failure once for this path.
			entries = append(entries, reportEntry{Path: path, Err: err})
			probeErrs = append(probeErrs, fmt.Errorf("%s: %w", path, err))
		}
	}

	if err := writeReport(stdout, entries, opts); err != nil {
		return err
	}
	if len(probeErrs) == 0 {
		return nil
	}
	if len(paths) == 1 {
		return probeErrs[0]
	}
	for _, err := range probeErrs {
		fmt.Fprintf(stderr, "plugwith: %v\n", err)
	}
	// The denominator is the number of requested plugin paths. Counting
	// entries would inflate it for a bundled library that exports several
	// plugins.
	return fmt.Errorf("%d of %d plugins could not be inspected", len(probeErrs), len(paths))
}

// writeReport prints info results as text or JSON. The JSON form is always an
// array so a consumer does not have to guess the shape from the number of
// entries.
func writeReport(w io.Writer, entries []reportEntry, opts options) error {
	if opts.json {
		values := make([]jsonEntry, 0, len(entries))
		for _, entry := range entries {
			values = append(values, entry.json(opts.short))
		}
		return writeJSON(w, values)
	}

	printed := 0
	for _, entry := range entries {
		info := entry.Info
		if info.VST2 == nil && info.VST3 == nil && info.CLAP == nil {
			continue
		}
		if printed > 0 {
			fmt.Fprintln(w)
		}
		printed++
		switch {
		case info.VST2 != nil:
			writeVST2Info(w, info.VST2, opts.short)
		case info.VST3 != nil:
			writeVST3Info(w, info.VST3, opts.short)
		case info.CLAP != nil:
			writeCLAPInfo(w, info.CLAP, opts.short)
		}
	}
	return nil
}

func runPaths() error {
	for _, path := range vst2.ScanPaths() {
		fmt.Println(path)
	}
	return nil
}

func newFlagSet(name string, opts *options) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	opts.register(fs)
	return fs
}

// reorderArgs moves options before positional arguments, so that both
// "plugwith info -json x.so" and "plugwith info x.so -json" work. The flag
// package stops at the first non-flag argument, and remembering to put
// options first is an easy mistake to make.
func reorderArgs(args []string) []string {
	var opts, rest []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			rest = append(rest, args[i:]...)
			break
		}
		if len(arg) < 2 || arg[0] != '-' {
			rest = append(rest, arg)
			continue
		}
		opts = append(opts, arg)
		// -timeout is the only option that takes a separate value.
		if (arg == "-timeout" || arg == "--timeout") && i+1 < len(args) {
			i++
			opts = append(opts, args[i])
		}
	}
	return append(opts, rest...)
}

// jsonEntry is the JSON representation of a probe result. Info is either
// a *vst2host.Info (VST2), a *vst3host.Info (VST3) or a *clap.Info (CLAP).
// Format is repeated at the entry level so a mixed-format scan is readable
// without inspecting the info fields.
type jsonEntry struct {
	Path   string `json:"path"`
	Format string `json:"format,omitempty"`
	Info   any    `json:"info,omitempty"`
	Error  string `json:"error,omitempty"`
}

func (e reportEntry) json(short bool) jsonEntry {
	entry := jsonEntry{Path: e.Path}
	if name := e.Info.formatName(); name != "" {
		entry.Format = name
	}
	if e.Err != nil {
		entry.Error = e.Err.Error()
	}
	if info := e.Info.jsonValue(short); info != nil {
		entry.Info = info
	}
	return entry
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}
