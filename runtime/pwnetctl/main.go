// Package pwnetctl implements the network PoC pwnetctl control client CLI control
// sequence application.
package pwnetctl

import (
	"context"
	"encoding/json"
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
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/ctl"
	"github.com/nyarla/plugwith/network/proto"
)

// Options is re-exported so callers of Run can configure the client control
// connection without importing network/ctl separately.
type Options = ctl.Options

// Main parses client flags, runs the PoC control sequence, and returns the
// process exit code.
func Main(args []string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return runCLI(ctx, args, os.Stderr)
}

func runCLI(ctx context.Context, args []string, stderr io.Writer) int {
	return runCLIWithOptions(ctx, args, ctl.Options{}, stderr)
}

func runCLIWithOptions(ctx context.Context, args []string, opts ctl.Options, stderr io.Writer) int {
	return runCLIWithWriters(ctx, args, opts, os.Stdout, stderr)
}

func runCLIWithWriters(ctx context.Context, args []string, opts ctl.Options, stdout, stderr io.Writer) int {
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cfg, err := config.ParseCtl(args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintf(stderr, "pwnetctl: %v\n", err)
		return 2
	}
	if err := validateRunConfig(cfg); err != nil {
		fmt.Fprintf(stderr, "pwnetctl: %v\n", err)
		return 2
	}
	if err := run(ctx, cfg, opts, stdout, stderr); err != nil {
		fmt.Fprintf(stderr, "pwnetctl: %v\n", err)
		return 1
	}
	return 0
}

// Run parses the pwnetctl control client CLI, executes the PoC control sequence, and leaves
// the connection and session cleaned up on both normal and error exits. A
// clean parent context cancellation returns nil after cleanup.
func Run(ctx context.Context, args []string, opts Options, stderr io.Writer) error {
	if stderr == nil {
		stderr = io.Discard
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cfg, err := config.ParseCtl(args, stderr)
	if err != nil {
		return err
	}
	if err := validateRunConfig(cfg); err != nil {
		return err
	}
	return run(ctx, cfg, opts, os.Stdout, stderr)
}

func validateRunConfig(cfg config.CtlConfig) error {
	if strings.TrimSpace(cfg.PluginPath) == "" && strings.TrimSpace(cfg.PluginID) == "" {
		return fmt.Errorf("%w: -plugin or -plugin-id is required", config.ErrMissingField)
	}
	if cfg.PluginPath != "" && strings.TrimSpace(cfg.PluginPath) == "" {
		return fmt.Errorf("%w: -plugin must not be blank", config.ErrInvalidConfig)
	}
	if cfg.PluginID != "" && strings.TrimSpace(cfg.PluginID) == "" {
		return fmt.Errorf("%w: -plugin-id must not be blank", config.ErrInvalidConfig)
	}
	if cfg.TargetNodeID != "" && strings.TrimSpace(cfg.TargetNodeID) == "" {
		return fmt.Errorf("%w: -target-node-id must not be blank", config.ErrInvalidConfig)
	}
	return nil
}

func resolveSelection(cfg config.CtlConfig) proto.PluginSelection {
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

func parameterSelector(index *int, parameterID string) string {
	if parameterID != "" {
		return parameterID
	}
	if index != nil {
		return fmt.Sprintf("index:%d", *index)
	}
	return "<unknown>"
}

func run(ctx context.Context, cfg config.CtlConfig, opts ctl.Options, stdout, stderr io.Writer) (retErr error) {
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	selection := resolveSelection(cfg)
	if selection.Format == proto.FormatVST2 && selection.ID != "" {
		return fmt.Errorf("%w: plugin-id is not allowed for vst2", config.ErrInvalidConfig)
	}
	var target *proto.InstanceTarget
	if strings.TrimSpace(cfg.TargetNodeID) != "" {
		target = &proto.InstanceTarget{NodeID: cfg.TargetNodeID}
	}

	c, err := ctl.Start(ctx, cfg, opts)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	defer func() { _ = c.Close() }()
	defer func() {
		if strings.TrimSpace(cfg.OutputPath) == "" {
			return
		}
		if writeErr := writePseudoOutput(cfg.OutputPath, c.PseudoOutput()); writeErr != nil {
			if retErr == nil {
				retErr = fmt.Errorf("output: %w", writeErr)
			} else {
				retErr = errors.Join(retErr, fmt.Errorf("output: %w", writeErr))
			}
		}
	}()
	defer func() {
		if cleanupErr := c.Cleanup(); cleanupErr != nil {
			if retErr == nil {
				retErr = fmt.Errorf("cleanup: %w", cleanupErr)
			} else {
				retErr = errors.Join(retErr, fmt.Errorf("cleanup: %w", cleanupErr))
			}
		}
	}()

	if _, err := c.CreateSession(ctx, cfg.NodeID); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("session.create: %w", err)
	}
	if _, err := c.CreateInstance(ctx, selection, target); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("instance.create: %w", err)
	}
	if cfg.ListParams {
		list, err := c.ListParams(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("param.list: %w", err)
		}
		if err := writeParamList(stdout, list.Parameters); err != nil {
			return fmt.Errorf("param.list: %w", err)
		}
	}
	for _, param := range cfg.Params {
		if _, err := c.SetParam(ctx, param.Index, param.ParameterID, param.Value); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("param.set %s: %w", parameterSelector(param.Index, param.ParameterID), err)
		}
	}
	if _, err := c.CreateConnection(ctx); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("connection.create: %w", err)
	}

	if cfg.Duration > 0 {
		if err := waitActiveStream(ctx, c, cfg.Duration, stderr, cfg.LogParamChanges); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
	}
	if ctx.Err() != nil {
		return nil
	}

	if _, err := c.RemoveConnection(ctx); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("connection.remove: %w", err)
	}
	if _, err := c.CloseSession(ctx, "ctl finished"); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("session.close: %w", err)
	}
	return nil
}

func writeParamList(w io.Writer, parameters []proto.ParamInfo) error {
	if w == nil {
		w = io.Discard
	}
	if parameters == nil {
		parameters = []proto.ParamInfo{}
	}
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(parameters); err != nil {
		return fmt.Errorf("encode parameter list: %w", err)
	}
	return nil
}

func writePseudoOutput(path string, out ctl.PseudoOutput) error {
	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return fmt.Errorf("encode pseudo output: %w", err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("write %q: %w", path, err)
	}
	return nil
}

func waitActiveStream(ctx context.Context, c *ctl.Client, duration time.Duration, stderr io.Writer, logParamChanges bool) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return nil
		case err := <-c.Failures():
			return fmt.Errorf("stream: %w", err)
		case <-c.Done():
			if err := c.Err(); err != nil {
				return fmt.Errorf("ctl connection: %w", err)
			}
			return fmt.Errorf("ctl connection: %w", context.Canceled)
		case event := <-c.ParamChanges():
			if event == nil || !logParamChanges {
				continue
			}
			index := ""
			if event.Index != nil {
				index = fmt.Sprintf(" index=%d", *event.Index)
			}
			if stderr != nil {
				fmt.Fprintf(stderr, "pwnetctl: param_changed id=%s%s value=%g display=%q\n",
					event.ParameterID, index, event.Value, event.Display)
			}
		}
	}
}
