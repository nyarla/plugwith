// Package jack implements the plugwith-jack-client runtime.
//
// VST2, VST3 and CLAP plugins are supported. The format is detected from the
// file before it is loaded; the formats share the CLI and the JACK port
// layout, but keep separate implementations until their plugin APIs are
// abstracted.
//
// For VST2 the plugin type is detected from its category and flags. VST3 uses
// its audio and event buses, and CLAP uses its audio and note port
// extensions. Instruments get a MIDI input port and effects get the audio
// ports the plugin declares; plugins that can exchange MIDI events with their
// host get the matching MIDI ports as well. With -gui, a VST2, VST3 or CLAP
// plugin editor is shown in an X11 window.
package jack

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nyarla/plugwith/format/clap"
	vst2host "github.com/nyarla/plugwith/format/vst2"
	vst3host "github.com/nyarla/plugwith/format/vst3"
	jacklib "github.com/xthexder/go-jack"
)

// Version is reported by "plugwith-jack-client -version". It can be
// overridden at build time with
// -ldflags "-X github.com/nyarla/plugwith/runtime/jack.Version=...".
var Version = "0.1.0-dev"

const usageText = `plugwith-jack-client - run a VST2, VST3 or CLAP plugin as a JACK client

Usage:
  plugwith-jack-client [options] <plugin>

Options:
  -name <name>       JACK client name (default: the plugin name)
  -plugin-id <id>    select a bundled CLAP plugin or VST3 class by unique ID
  -gui               show the plugin editor in an X11 window
  -gui-floating      use a floating CLAP GUI instead of an embedded one
  -gui-embedded      force an embedded CLAP GUI
  -state <file>      load plugin state from a file before starting
  -save-state <file> save plugin state to a file on exit
  -debug             print plugin calls and host callbacks
  -version           print the version
  -h, -help          print this message

The -gui-floating and -gui-embedded options only apply to CLAP plugins.

The plugin format is detected from the file. For VST2 the plugin type
reported by the plugin decides which ports are created:

  instrument     MIDI input, plus the audio inputs/outputs the plugin declares
  effect         audio inputs/outputs the plugin declares
  generator      audio outputs, usually without audio inputs
  other          audio inputs/outputs the plugin declares

For VST3 the audio and event buses declared by the component decide the
ports. Auxiliary (sidechain) audio inputs get sidechain_in_* ports instead of
audio_in_*. A component without audio buses or event buses gets no matching
ports.

For CLAP the audio-ports and note-ports extensions are used. Plugins without
the audio-ports extension get no audio ports.

MIDI output ports are created only for plugins that can send events to their
host. Connect the ports with a JACK patchbay or with jack_connect(1).
`

type config struct {
	name          string
	pluginID      string
	statePath     string
	saveStatePath string
	gui           bool
	guiFloating   bool
	guiEmbedded   bool
	debug         bool
	version       bool
}

// Main runs the JACK client CLI and returns the process exit code.
func Main(args []string) int {
	if err := Run(args); err != nil {
		fmt.Fprintf(os.Stderr, "plugwith-jack-client: %v\n", err)
		return 1
	}
	return 0
}

// Run executes the JACK client CLI.
func Run(args []string) error {
	var cfg config
	fs := flag.NewFlagSet("plugwith-jack-client", flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprint(fs.Output(), usageText) }
	fs.StringVar(&cfg.name, "name", "", "JACK client name")
	fs.StringVar(&cfg.pluginID, "plugin-id", "", "select a bundled CLAP plugin or VST3 class")
	fs.StringVar(&cfg.statePath, "state", "", "load plugin state from a file")
	fs.StringVar(&cfg.saveStatePath, "save-state", "", "save plugin state to a file on exit")
	fs.BoolVar(&cfg.gui, "gui", false, "show the plugin editor in an X11 window")
	fs.BoolVar(&cfg.guiFloating, "gui-floating", false, "use a floating CLAP GUI")
	fs.BoolVar(&cfg.guiEmbedded, "gui-embedded", false, "force an embedded CLAP GUI")
	fs.BoolVar(&cfg.debug, "debug", false, "log plugin dispatches and host callbacks")
	fs.BoolVar(&cfg.version, "version", false, "print the version")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if cfg.version {
		fmt.Println(Version)
		return nil
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return errors.New("exactly one plugin path is required")
	}
	path := fs.Arg(0)
	format, err := detectFormat(path)
	if err != nil {
		return err
	}
	switch format {
	case formatCLAP:
		return runCLAPClient(path, cfg)
	case formatVST3:
		return runVST3Client(path, cfg)
	default:
		if cfg.pluginID != "" {
			return errors.New("-plugin-id is only supported for CLAP and VST3 plugins")
		}
		return runVST2Client(path, cfg)
	}
}

// pluginFormat is the plugin API detected from a plugin path.
type pluginFormat int

const (
	formatVST2 pluginFormat = iota
	formatVST3
	formatCLAP
)

// detectFormat decides which loader to use. A .clap extension always means
// CLAP and a .vst3 extension always means VST3. For other paths the VST2
// entry point is checked first, because VST2 is the format the client
// supported first, and because Preflight is a no-op for non-shared-library
// paths on platforms without ELF support. A file that exports several entry
// points (which no reasonable plugin does) is treated as VST2, then CLAP,
// then VST3.
func detectFormat(path string) (pluginFormat, error) {
	ext := strings.ToLower(filepath.Ext(path))
	if ext == ".clap" {
		if err := clap.Preflight(path); err != nil {
			return 0, fmt.Errorf("CLAP plugin: %w", err)
		}
		return formatCLAP, nil
	}
	if ext == ".vst3" {
		if err := vst3host.Preflight(path); err != nil {
			return 0, fmt.Errorf("VST3 plugin: %w", err)
		}
		return formatVST3, nil
	}
	vst2Err := vst2host.Preflight(path)
	if vst2Err == nil {
		return formatVST2, nil
	}
	clapErr := clap.Preflight(path)
	if clapErr == nil {
		return formatCLAP, nil
	}
	vst3Err := vst3host.Preflight(path)
	if vst3Err == nil {
		return formatVST3, nil
	}
	return 0, fmt.Errorf("not a VST2, VST3 or CLAP plugin: %v; %v; %v",
		vst2Err, clapErr, vst3Err)
}

// composeClientName picks the JACK client name from the requested name or the
// plugin name, falling back to the file name.
func composeClientName(requested, pluginName, fileName string) string {
	name := requested
	if name == "" {
		name = pluginName
	}
	if name == "" {
		name = strings.TrimSuffix(fileName, filepath.Ext(fileName))
	}
	name = sanitizeClientName(name)
	if name == "" {
		name = "plugwith"
	}
	if limit := jacklib.ClientNameSize() - 1; limit > 0 && len(name) > limit {
		name = name[:limit]
	}
	return name
}

// sanitizeClientName replaces characters that JACK reserves or that make
// port names awkward (notably ':') and keeps the result ASCII printable.
func sanitizeClientName(name string) string {
	var b strings.Builder
	b.Grow(len(name))
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c >= 'a' && c <= 'z',
			c >= 'A' && c <= 'Z',
			c >= '0' && c <= '9',
			c == '_', c == '-', c == '.':
			b.WriteByte(c)
		default:
			b.WriteByte('_')
		}
	}
	return strings.Trim(b.String(), "_")
}
