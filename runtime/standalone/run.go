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
	"strings"
	"time"

	"github.com/nyarla/plugwith/format/clap"
	vst2host "github.com/nyarla/plugwith/format/vst2"
	"pipelined.dev/audio/vst2"
)

// Version is the version reported by "plugwith version". It can be
// overridden at build time with
// -ldflags "-X github.com/nyarla/plugwith/runtime/standalone.Version=...".
var Version = "0.1.0-dev"

const usageText = `plugwith - a small VST2 and CLAP plugin host

Usage:
  plugwith <command> [options] [arguments]

Commands:
  info <plugin>...   show information about VST2 and CLAP plugins
  scan [dir]...      find and inspect VST2 plugins in directories
                     (default: the platform VST2 directories)
  paths              print the platform VST2 directories
  version            print the plugwith version
  help               print this message

"plugwith <plugin>..." is a shortcut for "plugwith info <plugin>...".

Options for info and scan:
  -json              print machine readable JSON
  -short             omit the parameter, program and capability lists
  -debug             print plugin dispatches and host callbacks
  -timeout <dur>     give up on a plugin after this duration (default 30s)

CLAP plugins are recognized by their .clap extension. Scanning directories
for CLAP plugins is not implemented yet.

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

func (o *options) vst2Options() vst2host.Options {
	opts := vst2host.Options{}
	if o.debug {
		opts.Debug = func(line string) { fmt.Fprintf(os.Stderr, "debug: %s\n", line) }
	}
	return opts
}

func (o *options) clapOptions() clap.Options {
	opts := clap.Options{}
	if o.debug {
		opts.Debug = func(line string) { fmt.Fprintf(os.Stderr, "debug: %s\n", line) }
	}
	return opts
}

func runInfo(args []string) error {
	var opts options
	fs := newFlagSet("info", &opts)
	if err := fs.Parse(reorderArgs(args)); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return errors.New("info: at least one plugin path is required")
	}

	entries := make([]jsonEntry, 0, fs.NArg())
	var probeErrs []error
	for _, path := range fs.Args() {
		infos, err := probePlugin(path, opts)
		if len(infos) == 0 {
			if err == nil {
				err = errors.New("plugin could not be inspected")
			}
			entries = append(entries, jsonEntry{Path: path, Error: err.Error()})
			probeErrs = append(probeErrs, fmt.Errorf("%s: %w", path, err))
			continue
		}
		for _, info := range infos {
			entries = append(entries, jsonEntry{Path: path, Info: info.value()})
		}
		if err != nil {
			probeErrs = append(probeErrs, fmt.Errorf("%s: %w", path, err))
		}
	}

	if opts.json {
		// A single plugin is printed as an object, several as an array.
		if len(entries) == 1 {
			if err := writeJSON(os.Stdout, entries[0]); err != nil {
				return err
			}
		} else if err := writeJSON(os.Stdout, entries); err != nil {
			return err
		}
	} else {
		for idx, entry := range entries {
			if entry.Info == nil {
				continue
			}
			if idx > 0 {
				fmt.Println()
			}
			switch info := entry.Info.(type) {
			case *vst2host.Info:
				writeVST2Info(os.Stdout, info, opts.short)
			case *clap.Info:
				writeCLAPInfo(os.Stdout, info, opts.short)
			}
		}
	}
	if len(probeErrs) > 0 {
		if len(entries) > 1 {
			for _, err := range probeErrs {
				fmt.Fprintf(os.Stderr, "plugwith: %v\n", err)
			}
			return fmt.Errorf("%d of %d plugins could not be inspected", len(probeErrs), len(entries))
		}
		return probeErrs[0]
	}
	return nil
}

func runScan(args []string) error {
	var opts options
	fs := newFlagSet("scan", &opts)
	if err := fs.Parse(reorderArgs(args)); err != nil {
		return err
	}
	dirs := fs.Args()
	if len(dirs) == 0 {
		// The platform directories are often missing; skip them instead of
		// failing the scan.
		dirs = vst2host.ExistingDirs(vst2.ScanPaths())
		if len(dirs) == 0 {
			return fmt.Errorf("no VST2 directories found (checked %s)", strings.Join(vst2.ScanPaths(), ", "))
		}
	}

	paths, err := vst2host.PluginPaths(dirs)
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		return fmt.Errorf("no VST2 plugins found in %v", dirs)
	}
	results := make([]vst2host.Result, 0, len(paths))
	for _, path := range paths {
		infos, err := probePlugin(path, opts)
		if len(infos) == 0 {
			if err == nil {
				err = errors.New("plugin could not be inspected")
			}
			results = append(results, vst2host.Result{Path: path, Err: err})
			continue
		}
		if infos[0].VST2 == nil {
			// Directory scanning only looks for VST2 plugins for now.
			if isCLAPPath(path) {
				results = append(results, vst2host.Result{Path: path, Err: errors.New("CLAP scanning is not implemented yet")})
				continue
			}
		}
		for _, info := range infos {
			if info.VST2 == nil {
				continue
			}
			results = append(results, vst2host.Result{Path: path, Info: info.VST2, Err: err})
		}
	}

	if opts.json {
		entries := make([]jsonEntry, 0, len(results))
		for _, r := range results {
			entry := jsonEntry{Path: r.Path, Info: r.Info}
			if r.Err != nil {
				entry.Error = r.Err.Error()
			}
			entries = append(entries, entry)
		}
		return writeJSON(os.Stdout, entries)
	}

	writeVST2Scan(os.Stdout, results, opts.short)
	for _, r := range results {
		if r.Err != nil {
			fmt.Fprintf(os.Stderr, "plugwith: %s: %v\n", r.Path, r.Err)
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
// a *vst2host.Info (VST2) or a *clap.Info (CLAP).
type jsonEntry struct {
	Path  string `json:"path"`
	Info  any    `json:"info,omitempty"`
	Error string `json:"error,omitempty"`
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}
