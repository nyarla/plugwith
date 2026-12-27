package jack

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync/atomic"
	"time"

	vst2host "github.com/nyarla/plugwith/format/vst2"
	"github.com/nyarla/plugwith/host"
	"github.com/nyarla/plugwith/logging"
	jacklib "github.com/xthexder/go-jack"
)

// runtimePorts is the JACK port set shared by the VST2, VST3 and CLAP
// runtimes. The per-runtime structs keep the fields promoted/inline so their
// tests can address them directly, while registration and cleanup live here.
type runtimePorts struct {
	audioIn   []*jacklib.Port
	audioOut  []*jacklib.Port
	midiIn    *jacklib.Port
	midiOut   *jacklib.Port
	portNames []string
}

// registerRuntimePorts creates the audio and MIDI ports described by plan.
func registerRuntimePorts(client *jacklib.Client, plan portPlan) (runtimePorts, error) {
	if client == nil {
		return runtimePorts{}, errors.New("JACK client is missing")
	}
	var ports runtimePorts
	for i := 1; i <= plan.audioIn; i++ {
		name := plan.audioInPortName(i)
		port := client.PortRegister(name, jacklib.DEFAULT_AUDIO_TYPE, jacklib.PortIsInput, 0)
		if port == nil {
			ports.Unregister(client)
			return runtimePorts{}, fmt.Errorf("cannot register JACK port %s", name)
		}
		ports.audioIn = append(ports.audioIn, port)
		ports.portNames = append(ports.portNames, name)
	}
	for i := 1; i <= plan.audioOut; i++ {
		name := fmt.Sprintf("audio_out_%d", i)
		port := client.PortRegister(name, jacklib.DEFAULT_AUDIO_TYPE, jacklib.PortIsOutput, 0)
		if port == nil {
			ports.Unregister(client)
			return runtimePorts{}, fmt.Errorf("cannot register JACK port %s", name)
		}
		ports.audioOut = append(ports.audioOut, port)
		ports.portNames = append(ports.portNames, name)
	}
	if plan.midiIn {
		port := client.PortRegister("midi_in", jacklib.DEFAULT_MIDI_TYPE, jacklib.PortIsInput, 0)
		if port == nil {
			ports.Unregister(client)
			return runtimePorts{}, errors.New("cannot register JACK port midi_in")
		}
		ports.midiIn = port
		ports.portNames = append(ports.portNames, "midi_in")
	}
	if plan.midiOut {
		port := client.PortRegister("midi_out", jacklib.DEFAULT_MIDI_TYPE, jacklib.PortIsOutput, 0)
		if port == nil {
			ports.Unregister(client)
			return runtimePorts{}, errors.New("cannot register JACK port midi_out")
		}
		ports.midiOut = port
		ports.portNames = append(ports.portNames, "midi_out")
	}
	return ports, nil
}

// Unregister removes every port previously registered for the runtime.
func (p runtimePorts) Unregister(client *jacklib.Client) {
	if client == nil {
		return
	}
	for _, port := range p.audioIn {
		client.PortUnregister(port)
	}
	for _, port := range p.audioOut {
		client.PortUnregister(port)
	}
	if p.midiIn != nil {
		client.PortUnregister(p.midiIn)
	}
	if p.midiOut != nil {
		client.PortUnregister(p.midiOut)
	}
}

// jackClientTiming returns the current JACK sample rate and buffer size with
// the shared plugin defaults for a disconnected or zero-valued client.
func jackClientTiming(client *jacklib.Client) (sampleRate, bufferSize int) {
	sampleRate = int(client.GetSampleRate())
	if sampleRate <= 0 {
		sampleRate = int(vst2host.DefaultSampleRate)
	}
	bufferSize = int(client.GetBufferSize())
	if bufferSize <= 0 {
		bufferSize = vst2host.DefaultBufferSize
	}
	return sampleRate, bufferSize
}

// configureJACKClient installs the process, size, sample-rate and shutdown
// callbacks and activates the JACK client. The three runtimes use the same
// callback order and error context.
func configureJACKClient(
	client *jacklib.Client,
	process func(uint32) int,
	bufferSizeChanged func(uint32) int,
	sampleRateChanged func(uint32) int,
	shutdown func(),
) error {
	return configureJACKClientWithLogger(client, nil, nil, process, bufferSizeChanged, sampleRateChanged, shutdown)
}

// configureJACKClientWithLogger installs the shared JACK callbacks and
// activates the client. The logging callbacks report routing and port events
// at info/debug level and xruns as warnings.
func configureJACKClientWithLogger(
	client *jacklib.Client,
	logger *logging.Logger,
	xruns *atomic.Uint64,
	process func(uint32) int,
	bufferSizeChanged func(uint32) int,
	sampleRateChanged func(uint32) int,
	shutdown func(),
) error {
	if client == nil {
		return errors.New("JACK client is missing")
	}
	if code := client.SetProcessCallback(process); code != 0 {
		return fmt.Errorf("cannot set the JACK process callback: %w", jacklib.StrError(code))
	}
	if code := client.SetBufferSizeCallback(bufferSizeChanged); code != 0 {
		return fmt.Errorf("cannot set the JACK buffer size callback: %w", jacklib.StrError(code))
	}
	if code := client.SetSampleRateCallback(sampleRateChanged); code != 0 {
		return fmt.Errorf("cannot set the JACK sample rate callback: %w", jacklib.StrError(code))
	}
	if code := client.SetXRunCallback(newXRunCallback(logger, xruns)); code != 0 {
		return fmt.Errorf("cannot set the JACK xrun callback: %w", jacklib.StrError(code))
	}
	if code := client.SetPortConnectCallback(newPortConnectCallback(client, logger)); code != 0 {
		return fmt.Errorf("cannot set the JACK port connect callback: %w", jacklib.StrError(code))
	}
	if code := client.SetPortRegistrationCallback(newPortRegistrationCallback(client, logger)); code != 0 {
		return fmt.Errorf("cannot set the JACK port registration callback: %w", jacklib.StrError(code))
	}
	if code := client.SetPortRenameCallback(newPortRenameCallback(logger)); code != 0 {
		return fmt.Errorf("cannot set the JACK port rename callback: %w", jacklib.StrError(code))
	}
	client.OnShutdown(shutdown)
	if code := client.Activate(); code != 0 {
		return fmt.Errorf("cannot activate the JACK client: %w", jacklib.StrError(code))
	}
	return nil
}

// newXRunCallback counts JACK xruns and reports them as warnings.
func newXRunCallback(logger *logging.Logger, xruns *atomic.Uint64) jacklib.XRunCallback {
	return func() int {
		var total uint64
		if xruns != nil {
			total = xruns.Add(1)
		}
		if logger != nil {
			if total > 0 {
				logger.Warnf("JACK xrun detected (total=%d)", total)
			} else {
				logger.Warn("JACK xrun detected")
			}
		}
		return 0
	}
}

// jackPortDisplayName resolves a port id for callbacks. JACK may already have
// removed a disconnected port, so the numeric id is used as a fallback.
func jackPortDisplayName(client *jacklib.Client, id jacklib.PortId) string {
	if client != nil {
		if port := client.GetPortById(id); port != nil {
			if name := port.GetName(); name != "" {
				return name
			}
		}
	}
	return fmt.Sprintf("port#%d", uint32(id))
}

// newPortConnectCallback reports JACK routing changes at info level.
func newPortConnectCallback(client *jacklib.Client, logger *logging.Logger) jacklib.PortConnectCallback {
	return func(source, destination jacklib.PortId, connected bool) {
		if logger == nil || !logger.Enabled(logging.LevelInfo) {
			return
		}
		action := "disconnected"
		if connected {
			action = "connected"
		}
		logger.Infof("JACK routing changed: %s %s -> %s",
			action, jackPortDisplayName(client, source), jackPortDisplayName(client, destination))
	}
}

// newPortRegistrationCallback reports port registration changes at debug
// level.
func newPortRegistrationCallback(client *jacklib.Client, logger *logging.Logger) jacklib.PortRegistrationCallback {
	return func(id jacklib.PortId, registered bool) {
		if logger == nil || !logger.Enabled(logging.LevelDebug) {
			return
		}
		action := "unregistered"
		if registered {
			action = "registered"
		}
		logger.Debugf("JACK port %s: %s", action, jackPortDisplayName(client, id))
	}
}

// newPortRenameCallback reports port renames at info level because the new
// name changes how routing rules refer to the port.
func newPortRenameCallback(logger *logging.Logger) jacklib.PortRenameCallback {
	return func(_ jacklib.PortId, oldName, newName string) {
		if logger == nil || !logger.Enabled(logging.LevelInfo) {
			return
		}
		logger.Infof("JACK port renamed: %s -> %s", oldName, newName)
	}
}

// openJACKClient connects to the already running JACK server.
func openJACKClient(name string) (*jacklib.Client, error) {
	client, status := jacklib.ClientOpen(name, jacklib.NoStartServer)
	if client == nil {
		if err := jacklib.StrError(status); err != nil {
			return nil, fmt.Errorf("cannot connect to JACK: %w", err)
		}
		return nil, errors.New("cannot connect to JACK")
	}
	return client, nil
}

// loadSessionState reads and applies one JACK session state file. All formats
// use the same error context so callers do not duplicate it.
func loadSessionState(path, format string, apply func([]jackStatePart) error) error {
	parts, err := readJACKState(path, format)
	if err != nil {
		return fmt.Errorf("cannot load plugin state %s: %w", path, err)
	}
	if err := apply(parts); err != nil {
		return fmt.Errorf("cannot apply plugin state %s: %w", path, err)
	}
	return nil
}

// saveSessionState snapshots and writes one JACK session state file.
func saveSessionState(path, format string, snapshot func() ([]jackStatePart, error), logger *logging.Logger) {
	logger = orDiscardLogger(logger)
	parts, err := snapshot()
	if err != nil {
		logger.Warnf("cannot save plugin state: %v", err)
		return
	}
	if err := writeJACKState(path, format, parts); err != nil {
		logger.Warnf("cannot write plugin state %s: %v", path, err)
		return
	}
	logger.Infof("saved plugin state to %s", path)
}

// printSessionInfo prints the startup summary shared by all three runtimes.
// format is empty for VST2, which historically only prints its plugin,
// vendor, client and ports.
func printSessionInfo(plugin string, kind host.Kind, vendor, format, client string, ports []string, latency, tail *uint32, editor bool) {
	printSessionInfoTo(os.Stdout, plugin, kind, vendor, format, client, ports, latency, tail, editor)
}

func printSessionInfoTo(w io.Writer, plugin string, kind host.Kind, vendor, format, client string, ports []string, latency, tail *uint32, editor bool) {
	fmt.Fprintf(w, "Plugin: %s (%s)\n", plugin, kind)
	if vendor != "" {
		fmt.Fprintf(w, "Vendor: %s\n", vendor)
	}
	if format != "" {
		fmt.Fprintf(w, "Format: %s\n", format)
	}
	fmt.Fprintf(w, "Client: %s\n", client)
	fmt.Fprintf(w, "Ports:  %s\n", strings.Join(ports, ", "))
	for _, line := range latencyTailLines(latency, tail) {
		fmt.Fprintln(w, line)
	}
	if editor {
		fmt.Fprintln(w, "Editor: X11 window opened")
	}
}

// clientLoop describes the shared main-thread run loop of a JACK client.
type clientLoop struct {
	ctx        context.Context
	logger     *logging.Logger
	done       <-chan struct{}
	fatal      func() error
	service    func()
	tick       func() (stop bool, err error)
	editorDone <-chan struct{}
}

// runClientLoop services the client on a 16ms tick until the context ends,
// the JACK server shuts down, the editor closes or a callback returns an
// error.
func runClientLoop(loop clientLoop) error {
	logger := orDiscardLogger(loop.logger)
	ticker := time.NewTicker(16 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-loop.ctx.Done():
			if loop.fatal != nil {
				if err := loop.fatal(); err != nil {
					return err
				}
			}
			logger.Info("shutting down")
			return nil
		case <-loop.done:
			if loop.fatal != nil {
				if err := loop.fatal(); err != nil {
					return err
				}
			}
			logger.Info("JACK server shut down")
			return nil
		case <-loop.editorDone:
			if loop.fatal != nil {
				if err := loop.fatal(); err != nil {
					return err
				}
			}
			logger.Info("editor closed, shutting down")
			return nil
		case <-ticker.C:
			if loop.service != nil {
				loop.service()
			}
			if loop.tick != nil {
				stop, err := loop.tick()
				if err != nil {
					return err
				}
				if stop {
					if loop.fatal != nil {
						if err := loop.fatal(); err != nil {
							return err
						}
					}
					return nil
				}
			}
		}
	}
}
