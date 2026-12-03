// Package jack implements the plugwith-jack-client runtime.
//
// VST2 and CLAP plugins are supported. The format is detected from the file
// before it is loaded; the two formats share the CLI and the JACK port
// layout, but keep separate implementations until their plugin APIs are
// abstracted.
//
// For VST2 the plugin type is detected from its category and flags. CLAP uses
// its audio and note port extensions. Instruments get a MIDI input port and
// effects get the audio ports the plugin declares; plugins that can exchange
// MIDI events with their host get the matching MIDI ports as well. With -gui,
// a VST2 or CLAP plugin editor is shown in an X11 window.
package jack

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/nyarla/plugwith/format/clap"
	vst2host "github.com/nyarla/plugwith/format/vst2"
	"github.com/nyarla/plugwith/gui/x11"
	jacklib "github.com/xthexder/go-jack"
)

// Version is reported by "plugwith-jack-client -version". It can be
// overridden at build time with
// -ldflags "-X github.com/nyarla/plugwith/runtime/jack.Version=...".
var Version = "0.1.0-dev"

const usageText = `plugwith-jack-client - run a VST2 or CLAP plugin as a JACK client

Usage:
  plugwith-jack-client [options] <plugin>

Options:
  -name <name>       JACK client name (default: the plugin name)
  -plugin-id <id>    select a plugin inside a bundled CLAP library
  -gui               show the plugin editor in an X11 window
  -gui-floating      use a floating CLAP GUI instead of an embedded one
  -gui-embedded      force an embedded CLAP GUI
  -debug             print plugin calls and host callbacks
  -version           print the version
  -h, -help          print this message

The plugin format is detected from the file. For VST2 the plugin type
reported by the plugin decides which ports are created:

  instrument     MIDI input, plus the audio inputs/outputs the plugin declares
  effect         audio inputs/outputs the plugin declares
  generator      audio outputs, usually without audio inputs
  other          audio inputs/outputs the plugin declares

For CLAP the audio-ports and note-ports extensions are used. Plugins without
the audio-ports extension get no audio ports.

MIDI output ports are created only for plugins that can send events to their
host. Connect the ports with a JACK patchbay or with jack_connect(1).
`

type config struct {
	name        string
	pluginID    string
	gui         bool
	guiFloating bool
	guiEmbedded bool
	debug       bool
	version     bool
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
	fs.StringVar(&cfg.pluginID, "plugin-id", "", "select a plugin inside a bundled CLAP library")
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
	default:
		if cfg.pluginID != "" {
			return errors.New("-plugin-id is only supported for CLAP plugins")
		}
		return runVST2Client(path, cfg)
	}
}

// pluginFormat is the plugin API detected from a plugin path.
type pluginFormat int

const (
	formatVST2 pluginFormat = iota
	formatCLAP
)

// detectFormat decides which loader to use. A .clap extension always means
// CLAP. Otherwise the VST2 entry point is checked first, because VST2 is the
// format the client supported first, and because Preflight is a no-op for
// non-shared-library paths on platforms without ELF support. A file that
// exports both entry points (which no reasonable plugin does) is treated as
// VST2.
func detectFormat(path string) (pluginFormat, error) {
	if strings.EqualFold(filepath.Ext(path), ".clap") {
		if err := clap.Preflight(path); err != nil {
			return 0, fmt.Errorf("CLAP plugin: %w", err)
		}
		return formatCLAP, nil
	}
	vst2Err := vst2host.Preflight(path)
	if vst2Err == nil {
		return formatVST2, nil
	}
	clapErr := clap.Preflight(path)
	if clapErr == nil {
		return formatCLAP, nil
	}
	return 0, fmt.Errorf("not a VST2 or CLAP plugin: %v; %v", vst2Err, clapErr)
}

func runVST2Client(path string, cfg config) error {
	logger := log.New(os.Stderr, "plugwith-jack-client: ", 0)

	ctx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	opts := vst2host.Options{
		// The final MIDI port plan is known only after the plugin has been
		// opened, but many plugins ask the host about MIDI in effOpen. Tell
		// them yes while loading; start() narrows this to the ports that
		// were actually created.
		ConfigureHost: func(h *vst2host.Host) {
			h.SendEvents = true
			h.ReceiveEvents = true
		},
	}
	if cfg.debug {
		opts.Debug = func(line string) { logger.Printf("debug: %s", line) }
	}
	inst, err := vst2host.Open(path, opts)
	if err != nil {
		return err
	}
	defer inst.Close()

	var editor *x11.VST2Editor
	if cfg.gui {
		if !inst.Info.HasEditor {
			return fmt.Errorf("plugin %s does not provide an editor", vst2PluginName(inst.Info))
		}
		editor = x11.NewVST2Editor(inst, logger, cfg.debug)
		// Set this before the plugin is resumed so sizeWindow requests made
		// from the audio thread can not race with a later assignment.
		inst.Host().SizeWindow = editor.RequestSize
	}

	plan, err := makeVST2PortPlan(inst.Info)
	if err != nil {
		return err
	}

	client, status := jacklib.ClientOpen(vst2ClientName(cfg.name, inst.Info), jacklib.NoStartServer)
	if client == nil {
		if err := jacklib.StrError(status); err != nil {
			return fmt.Errorf("cannot connect to JACK: %w", err)
		}
		return errors.New("cannot connect to JACK")
	}

	r, err := newVST2Runtime(inst, plan, client, logger)
	if err != nil {
		client.Close()
		return err
	}
	defer r.stop()

	if err := r.start(); err != nil {
		return err
	}
	if editor != nil {
		if err := editor.Start(ctx); err != nil {
			return err
		}
		defer editor.Close()
	}

	fmt.Printf("Plugin: %s (%s)\n", vst2PluginName(inst.Info), inst.Info.Kind)
	if vendor := inst.Info.Vendor; vendor != "" {
		fmt.Printf("Vendor: %s\n", vendor)
	}
	fmt.Printf("Client: %s\n", client.GetName())
	fmt.Printf("Ports:  %s\n", strings.Join(r.portNames, ", "))
	if editor != nil {
		fmt.Println("Editor: X11 window opened")
	}
	logger.Printf("active; press Ctrl-C to quit")

	var editorDone <-chan struct{}
	if editor != nil {
		editorDone = editor.Done()
	}
	select {
	case <-ctx.Done():
		logger.Printf("shutting down")
	case <-r.done:
		logger.Printf("JACK server shut down")
	case <-editorDone:
		logger.Printf("editor closed, shutting down")
	}
	return nil
}

func vst2PluginName(info *vst2host.Info) string {
	if info.PluginName != "" {
		return info.PluginName
	}
	return info.FileName
}

func vst2ClientName(requested string, info *vst2host.Info) string {
	return composeClientName(requested, info.PluginName, info.FileName)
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
