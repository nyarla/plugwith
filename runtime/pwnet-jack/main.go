// Package pwnetjack implements the pwnet-jack JACK bridge client CLI and
// control-plane startup sequence.
package pwnetjack

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/nyarla/plugwith/format"
	"github.com/nyarla/plugwith/logging"
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/ctl"
	"github.com/nyarla/plugwith/network/proto"
)

// Version is reported by "pwnet-jack -version". It can be overridden at
// build time with
// -ldflags "-X github.com/nyarla/plugwith/runtime/pwnet-jack.Version=...".
var Version = "0.1.0-dev"

// Options configures the pwnet-jack runtime and test hooks.
type Options struct {
	// Logger receives leveled runtime logs. Nil uses cfg.Logging.
	Logger *logging.Logger
	// CtlOptions is passed to the control client (timeouts and event hooks).
	CtlOptions ctl.Options
	// OpenJack overrides JACK client creation for tests. Nil opens the real
	// JACK server through go-jack.
	OpenJack func(name string) (Jack, error)
	// Stdout receives -version output. Nil uses os.Stdout.
	Stdout io.Writer
}

// Main parses pwnet-jack flags and runs the client until it terminates or
// receives SIGINT/SIGTERM, returning the process exit code.
func Main(args []string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return runCLI(ctx, args, os.Stderr)
}

func runCLI(ctx context.Context, args []string, stderr io.Writer) int {
	return runCLIWithOptions(ctx, args, Options{}, stderr)
}

func runCLIWithOptions(ctx context.Context, args []string, opts Options, stderr io.Writer) int {
	if stderr == nil {
		stderr = io.Discard
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cfg, err := config.ParseJack(args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintf(stderr, "pwnet-jack: %v\n", err)
		return 2
	}
	if cfg.Version {
		fmt.Fprintln(stdoutWriter(opts), Version)
		return 0
	}
	logger, err := resolveLogger(cfg, opts)
	if err != nil {
		fmt.Fprintf(stderr, "pwnet-jack: %v\n", err)
		return 2
	}
	if opts.Logger == nil {
		defer logger.Close()
	}
	opts.Logger = logger
	if err := run(ctx, cfg, opts); err != nil {
		fmt.Fprintf(stderr, "pwnet-jack: %v\n", err)
		return 1
	}
	return 0
}

// Run parses the pwnet-jack CLI and executes the control sequence until ctx
// is cancelled, the JACK server shuts down, the control connection ends, or a
// failure event arrives. Cleanup is always attempted before returning.
func Run(ctx context.Context, args []string, opts Options, stderr io.Writer) error {
	if stderr == nil {
		stderr = io.Discard
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cfg, err := config.ParseJack(args, stderr)
	if err != nil {
		return err
	}
	if cfg.Version {
		_, err := fmt.Fprintln(stdoutWriter(opts), Version)
		return err
	}
	logger, err := resolveLogger(cfg, opts)
	if err != nil {
		return err
	}
	if opts.Logger == nil {
		defer logger.Close()
	}
	opts.Logger = logger
	return run(ctx, cfg, opts)
}

func stdoutWriter(opts Options) io.Writer {
	if opts.Stdout != nil {
		return opts.Stdout
	}
	return os.Stdout
}

func resolveLogger(cfg config.JackConfig, opts Options) (*logging.Logger, error) {
	if opts.Logger != nil {
		return opts.Logger, nil
	}
	return logging.New(cfg.Logging)
}

func resolveSelection(cfg config.JackConfig) proto.PluginSelection {
	selection := proto.PluginSelection{
		Format: proto.PluginFormat(cfg.PluginFormat),
		Path:   cfg.PluginPath,
		ID:     cfg.PluginID,
	}
	if selection.Format != "" || selection.Path == "" {
		return selection
	}
	// Resolve omitted formats from local file information when available.
	// Remote paths that cannot be inspected locally are left empty so the
	// daemon resolves them from the agent catalog.
	detected, err := format.Detect(selection.Path)
	if err != nil {
		return selection
	}
	switch detected.Format {
	case format.VST2:
		selection.Format = proto.FormatVST2
	case format.VST3:
		selection.Format = proto.FormatVST3
	case format.CLAP:
		selection.Format = proto.FormatCLAP
	}
	return selection
}

func run(ctx context.Context, cfg config.JackConfig, opts Options) (retErr error) {
	logger := opts.Logger
	if cfg.Version {
		return nil
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	selection := resolveSelection(cfg)
	if strings.TrimSpace(selection.Path) == "" && strings.TrimSpace(selection.ID) == "" {
		return fmt.Errorf("%w: plugin or plugin-id is required", config.ErrMissingField)
	}
	if selection.Format == proto.FormatVST2 && selection.ID != "" {
		return fmt.Errorf("%w: plugin-id is not allowed for vst2", config.ErrInvalidConfig)
	}

	openJack := opts.OpenJack
	if openJack == nil {
		openJack = openRealJack
	}
	jack, err := openJack(cfg.Name)
	if err != nil {
		return fmt.Errorf("JACK connect: %w", err)
	}
	var registered jackPorts
	activated := false
	defer func() {
		if activated {
			if deactivateErr := jack.Deactivate(); deactivateErr != nil {
				logger.Warnf("cannot deactivate JACK client: %v", deactivateErr)
			}
		}
		if unregErr := registered.unregister(jack); unregErr != nil {
			logger.Warnf("cannot unregister JACK ports: %v", unregErr)
		}
		if closeErr := jack.Close(); closeErr != nil {
			logger.Warnf("cannot close JACK client: %v", closeErr)
		}
	}()

	sampleRate := jack.SampleRate()
	if sampleRate == 0 {
		return errors.New("JACK sample rate is unavailable")
	}
	logger.Infof("JACK client ready: name=%s sample-rate=%d buffer-size=%d", cfg.Name, sampleRate, jack.BufferSize())

	ctlCfg := buildCtlConfig(cfg, sampleRate)
	// Keep the control client lifetime independent of the parent context so
	// cleanup requests are not raced by the client's own monitor. Parent
	// cancellation still aborts the initial connect/hello handshake.
	ctlCtx, ctlCancel := context.WithCancel(context.Background())
	defer ctlCancel()
	stopParent := context.AfterFunc(ctx, ctlCancel)
	c, err := ctl.Start(ctlCtx, ctlCfg, opts.CtlOptions)
	stopParent()
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("control client: %w", err)
	}
	defer c.Close()
	defer func() {
		cleanupErr := cleanupClient(c, opts)
		if cleanupErr == nil {
			return
		}
		if retErr == nil {
			retErr = fmt.Errorf("cleanup: %w", cleanupErr)
		} else {
			logger.Warnf("cleanup failed: %v", cleanupErr)
		}
	}()

	if _, err := c.CreateSession(ctx, cfg.NodeID); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("session.create: %w", err)
	}
	var target *proto.InstanceTarget
	if strings.TrimSpace(cfg.TargetNodeID) != "" {
		target = &proto.InstanceTarget{NodeID: cfg.TargetNodeID}
	}
	info, err := c.CreateInstanceWithFramesPerPacket(ctx, selection, target, cfg.FramesPerPacket)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("instance.create: %w", err)
	}
	if err := validateInstanceInfo(info, sampleRate, cfg.FramesPerPacket); err != nil {
		return fmt.Errorf("instance.create: %w", err)
	}
	if err := validateInstanceStreamConfigs(info, sampleRate, cfg.FramesPerPacket); err != nil {
		return err
	}
	plan, err := planPorts(info)
	if err != nil {
		return err
	}
	logger.Infof("instance created: id=%s name=%s format=%s ports=audio:%d/%d midi:%d/%d latency=%s tail=%s",
		info.InstanceID, info.Name, info.Format, info.Ports.AudioIn, info.Ports.AudioOut,
		info.Ports.MidiIn, info.Ports.MidiOut, formatOptionalInt(info.LatencySamples), formatOptionalInt(info.TailSamples))

	params, err := c.ListParams(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("param.list: %w", err)
	}
	paramLog := newParameterLog(logger)
	paramLog.observeList(params.Parameters)
	for _, param := range cfg.Params {
		value, err := c.SetParam(ctx, param.Index, param.ParameterID, param.Value)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("param.set %s: %w", parameterSelector(param.Index, param.ParameterID), err)
		}
		paramLog.recordSet(value)
	}
	ports, err := registerJackPorts(jack, plan)
	if err != nil {
		return err
	}
	registered = ports
	streamConfigs := buildStreamConfigs(info, sampleRate, cfg.FramesPerPacket)
	bridge, err := newBridge(jack, ctlStreamBackend{client: c}, bridgeConfig{
		sampleRate:      sampleRate,
		framesPerPacket: cfg.FramesPerPacket,
		audioIn:         plan.audioIn,
		audioOut:        plan.audioOut,
		midiIn:          plan.midiIn,
		midiOut:         plan.midiOut,
		ports:           ports,
		logger:          logger,
		latencySamples:  info.LatencySamples,
		tailSamples:     info.TailSamples,
	})
	if err != nil {
		return fmt.Errorf("JACK bridge: %w", err)
	}
	defer func() {
		bridge.Stop()
		logger.Infof("bridge stats: %s", bridge.Stats().String())
	}()
	if err := jack.SetCallbacks(bridge.Callbacks()); err != nil {
		return fmt.Errorf("JACK callbacks: %w", err)
	}
	if err := jack.Activate(); err != nil {
		return fmt.Errorf("JACK activate: %w", err)
	}
	activated = true

	var audioStartPos, midiStartPos uint64
	for _, streamCfg := range streamConfigs {
		if ctx.Err() != nil {
			break
		}
		// Let an in-flight create finish so a connection the daemon already
		// created is registered and removed by cleanup when cancellation races
		// the response.
		conn, err := c.CreateConnection(context.WithoutCancel(ctx), streamCfg)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("connection.create (%s): %w", streamCfg.Media, err)
		}
		if ctx.Err() != nil {
			break
		}
		if streamCfg.Media == proto.MediaMIDI {
			midiStartPos = conn.StartSamplePos
		} else {
			audioStartPos = conn.StartSamplePos
		}
		logger.Infof("connection created: id=%s stream=%d media=%s sample-rate=%d frames=%d start-sample-pos=%d",
			conn.ConnectionID, conn.StreamID, streamCfg.Media, streamCfg.SampleRate, streamCfg.FramesPerPacket, conn.StartSamplePos)
	}
	bridge.Start(audioStartPos, midiStartPos)

	statsTicker := time.NewTicker(5 * time.Second)
	defer statsTicker.Stop()
	for {
		select {
		case <-ctx.Done():
			logger.Info("shutting down")
			return nil
		case <-jack.Shutdown():
			logger.Info("JACK server shut down")
			return nil
		case <-c.Done():
			if ctx.Err() != nil {
				return nil
			}
			if err := c.Err(); err != nil {
				return fmt.Errorf("control connection: %w", err)
			}
			return errors.New("control connection closed")
		case err := <-c.Failures():
			if err == nil {
				return errors.New("control connection failure")
			}
			return fmt.Errorf("control event: %w", err)
		case err := <-bridge.Failures():
			if err == nil {
				return errors.New("JACK bridge failure")
			}
			if errors.Is(err, errJACKSampleRateChanged) {
				return fmt.Errorf("%w from %d to %d", err, sampleRate, bridge.sampleRateChange.Load())
			}
			return fmt.Errorf("JACK bridge: %w", err)
		case event := <-c.ParamChanges():
			paramLog.observeChange(ctx, c, event)
		case <-statsTicker.C:
			logger.Infof("bridge stats: %s", bridge.Stats().String())
		}
	}
}

func buildCtlConfig(cfg config.JackConfig, sampleRate uint32) config.CtlConfig {
	return config.CtlConfig{
		DaemonURL: cfg.DaemonURL,
		NodeID:    cfg.NodeID,
		UDP:       cfg.UDP,
		Audio: config.AudioConfig{
			SampleRate:      sampleRate,
			Channels:        1,
			FramesPerPacket: cfg.FramesPerPacket,
		},
	}
}

func formatOptionalInt(value *int) string {
	if value == nil {
		return "unknown"
	}
	if *value < 0 {
		return "infinite"
	}
	return fmt.Sprintf("%d", *value)
}
