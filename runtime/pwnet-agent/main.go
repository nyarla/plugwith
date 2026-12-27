// Package pwnetagent implements the network PoC agent supervisor
// process application, including its CLI entry point.
package pwnetagent

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/nyarla/plugwith/logging"
	"github.com/nyarla/plugwith/network/agent"
	"github.com/nyarla/plugwith/network/config"
)

// Options is re-exported so callers of Run can configure the supervisor
// without importing network/agent separately.
type Options = agent.Options

// Main parses agent supervisor flags and runs the process until it
// terminates or receives an interrupt signal, returning the process exit code.
func Main(args []string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return runCLI(ctx, args, os.Stderr)
}

func runCLI(ctx context.Context, args []string, stderr io.Writer) int {
	return runCLIWithOptions(ctx, args, agent.Options{}, stderr)
}

func runCLIWithOptions(ctx context.Context, args []string, opts agent.Options, stderr io.Writer) int {
	if stderr == nil {
		stderr = io.Discard
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cfg, err := config.ParseAgent(args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintf(stderr, "pwnet-agent: %v\n", err)
		return 2
	}
	logger := opts.Logger
	if logger == nil {
		logger, err = logging.New(cfg.Logging)
		if err != nil {
			fmt.Fprintf(stderr, "pwnet-agent: %v\n", err)
			return 2
		}
		defer logger.Close()
	}
	opts.Logger = logger
	if err := agent.Run(ctx, cfg, opts); err != nil {
		fmt.Fprintf(stderr, "pwnet-agent: %v\n", err)
		return 1
	}
	return 0
}

// Run parses the agent CLI and runs the supervisor with opts until
// ctx is cancelled or the connection terminates.
func Run(ctx context.Context, args []string, opts Options, stderr io.Writer) error {
	if stderr == nil {
		stderr = io.Discard
	}
	cfg, err := config.ParseAgent(args, stderr)
	if err != nil {
		return err
	}
	if opts.Logger == nil {
		logger, err := logging.New(cfg.Logging)
		if err != nil {
			return err
		}
		defer logger.Close()
		opts.Logger = logger
	}
	return agent.Run(ctx, cfg, opts)
}
