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

	"github.com/nyarla/plugwith/format"
	"github.com/nyarla/plugwith/logging"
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
  -double            use 64-bit audio for CLAP plugins that support it
  -state <file>      load plugin state from a file before starting
  -save-state <file> save plugin state to a file on exit
  -log-level <level> minimum log level: debug, info, warn, or error (default info)
  -log-file <file>   append logs to this file instead of standard output
  -debug             enable debug logging (alias for -log-level debug)
  -version           print the version
  -h, -help          print this message

The -gui-floating and -gui-embedded options only apply to CLAP plugins.
The -double option only applies to CLAP plugins; CLAP otherwise uses 32-bit
audio, which every CLAP plugin supports.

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

The log level and destination can also be set with
PLUGWITH_JACK_CLIENT_LOG_LEVEL and PLUGWITH_JACK_CLIENT_LOG_FILE, falling back
to PLUGWITH_LOG_LEVEL and PLUGWITH_LOG_FILE. Command-line options take
precedence over environment variables. Log levels are debug (detailed plugin
calls and stream state), info (routing and lifecycle events), warn (recoverable
problems), and error (failures that stop the JACK client).
`

const logEnvPrefix = "PLUGWITH_JACK_CLIENT"

type config struct {
	name          string
	pluginID      string
	statePath     string
	saveStatePath string
	gui           bool
	guiFloating   bool
	guiEmbedded   bool
	double        bool
	debug         bool
	version       bool
	logger        *logging.Logger
}

type loggedError struct {
	err error
}

func (e *loggedError) Error() string { return e.err.Error() }
func (e *loggedError) Unwrap() error { return e.err }

// debugEnabled reports whether plugin callbacks and editor diagnostics should
// emit debug output.
func (c config) debugEnabled() bool {
	return c.debug || c.logger.Enabled(logging.LevelDebug)
}

// Main runs the JACK client CLI and returns the process exit code.
func Main(args []string) int {
	if err := Run(args); err != nil {
		var logged *loggedError
		if !errors.As(err, &logged) {
			fmt.Fprintf(os.Stderr, "plugwith-jack-client: %v\n", err)
		}
		return 1
	}
	return 0
}

// Run executes the JACK client CLI.
func Run(args []string) error {
	var cfg config
	logConfig, envErr := logging.ConfigFromEnvFor(nil, logEnvPrefix, logging.EnvPrefix)
	fs := flag.NewFlagSet("plugwith-jack-client", flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprint(fs.Output(), usageText) }
	fs.StringVar(&cfg.name, "name", "", "JACK client name")
	fs.StringVar(&cfg.pluginID, "plugin-id", "", "select a bundled CLAP plugin or VST3 class")
	fs.StringVar(&cfg.statePath, "state", "", "load plugin state from a file")
	fs.StringVar(&cfg.saveStatePath, "save-state", "", "save plugin state to a file on exit")
	fs.BoolVar(&cfg.gui, "gui", false, "show the plugin editor in an X11 window")
	fs.BoolVar(&cfg.guiFloating, "gui-floating", false, "use a floating CLAP GUI")
	fs.BoolVar(&cfg.guiEmbedded, "gui-embedded", false, "force an embedded CLAP GUI")
	fs.BoolVar(&cfg.double, "double", false, "use 64-bit audio for CLAP plugins that support it")
	fs.BoolVar(&cfg.debug, "debug", false, "enable debug logging")
	fs.BoolVar(&cfg.version, "version", false, "print the version")
	logging.RegisterFlags(fs, &logConfig)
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
	if envErr != nil && !logging.FlagProvided(fs, logging.FlagLevel) && !cfg.debug {
		return envErr
	}
	if cfg.debug {
		logConfig.Level = logging.LevelDebug
	}
	logger, err := logging.New(logConfig)
	if err != nil {
		return err
	}
	defer logger.Close()
	cfg.logger = logger

	fail := func(err error) error {
		if err == nil {
			return nil
		}
		logger.Error(err.Error())
		return &loggedError{err: err}
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return fail(errors.New("exactly one plugin path is required"))
	}
	path := fs.Arg(0)
	detected, err := format.Detect(path)
	if err != nil {
		return fail(err)
	}
	if cfg.double && detected.Format != format.CLAP {
		return fail(errors.New("-double is only supported for CLAP plugins"))
	}
	switch detected.Format {
	case format.CLAP:
		return fail(runCLAPClient(path, cfg))
	case format.VST3:
		return fail(runVST3Client(path, cfg))
	default:
		if cfg.pluginID != "" {
			return fail(errors.New("-plugin-id is only supported for CLAP and VST3 plugins"))
		}
		return fail(runVST2Client(path, cfg))
	}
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
