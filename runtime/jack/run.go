// Package jack implements the plugwith-jack-client runtime.
//
// The plugin's VST2 type is detected from its category and flags. Instruments
// get a MIDI input port and effects get the audio ports the plugin declares;
// plugins that can exchange MIDI events with their host get the matching MIDI
// ports as well. With -gui, the plugin editor is shown in an X11 window.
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

	vst2host "github.com/nyarla/plugwith/format/vst2"
	"github.com/nyarla/plugwith/gui/x11"
	jacklib "github.com/xthexder/go-jack"
)

// Version is reported by "plugwith-jack-client -version". It can be
// overridden at build time with
// -ldflags "-X github.com/nyarla/plugwith/runtime/jack.Version=...".
var Version = "0.1.0-dev"

const usageText = `plugwith-jack-client - run a VST2 plugin as a JACK client

Usage:
  plugwith-jack-client [options] <plugin>

Options:
  -name <name>   JACK client name (default: the plugin name)
  -gui           show the plugin editor in an X11 window
  -debug         print plugin dispatches and host callbacks
  -version       print the version
  -h, -help      print this message

The plugin type reported by VST2 decides which ports are created:

  instrument     MIDI input, plus the audio inputs/outputs the plugin declares
  effect         audio inputs/outputs the plugin declares
  generator      audio outputs, usually without audio inputs
  other          audio inputs/outputs the plugin declares

MIDI output ports are created only for plugins that can send events to their
host. Connect the ports with a JACK patchbay or with jack_connect(1).
`

type config struct {
	name    string
	gui     bool
	debug   bool
	version bool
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
	fs.BoolVar(&cfg.gui, "gui", false, "show the plugin editor in an X11 window")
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
	return runClient(fs.Arg(0), cfg)
}

func runClient(path string, cfg config) error {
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

	var editor *x11.Editor
	if cfg.gui {
		if !inst.Info.HasEditor {
			return fmt.Errorf("plugin %s does not provide an editor", pluginName(inst.Info))
		}
		editor = x11.NewEditor(inst, logger, cfg.debug)
		// Set this before the plugin is resumed so sizeWindow requests made
		// from the audio thread can not race with a later assignment.
		inst.Host().SizeWindow = editor.RequestSize
	}

	plan, err := makePortPlan(inst.Info)
	if err != nil {
		return err
	}

	client, status := jacklib.ClientOpen(clientName(cfg.name, inst.Info), jacklib.NoStartServer)
	if client == nil {
		if err := jacklib.StrError(status); err != nil {
			return fmt.Errorf("cannot connect to JACK: %w", err)
		}
		return errors.New("cannot connect to JACK")
	}

	r, err := newRuntime(inst, plan, client, logger)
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

	fmt.Printf("Plugin: %s (%s)\n", pluginName(inst.Info), inst.Info.Kind)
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

func pluginName(info *vst2host.Info) string {
	if info.PluginName != "" {
		return info.PluginName
	}
	return info.FileName
}

func clientName(requested string, info *vst2host.Info) string {
	name := requested
	if name == "" {
		name = info.PluginName
	}
	if name == "" {
		name = strings.TrimSuffix(info.FileName, filepath.Ext(info.FileName))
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
