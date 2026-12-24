// Package networkcentral implements the network PoC central-node process
// application, including its CLI entry point.
package networkcentral

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/nyarla/plugwith/network/central"
	"github.com/nyarla/plugwith/network/config"
)

// Options is re-exported so callers of Run can configure the central server
// without importing network/central separately.
type Options = central.Options

// Main parses central-node flags and runs the process until it terminates or
// receives an interrupt signal, returning the process exit code.
func Main(args []string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return runCLI(ctx, args, os.Stderr)
}

func runCLI(ctx context.Context, args []string, stderr io.Writer) int {
	return runCLIWithOptions(ctx, args, central.Options{}, stderr)
}

func runCLIWithOptions(ctx context.Context, args []string, opts central.Options, stderr io.Writer) int {
	if stderr == nil {
		stderr = io.Discard
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cfg, err := config.ParseCentral(args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintf(stderr, "plugwith-net-central: %v\n", err)
		return 2
	}
	if err := central.Run(ctx, cfg, opts); err != nil {
		fmt.Fprintf(stderr, "plugwith-net-central: %v\n", err)
		return 1
	}
	return 0
}

// Run parses the central-node CLI and runs the server with opts until ctx is
// cancelled, the listener fails, or the server stops.
func Run(ctx context.Context, args []string, opts Options, stderr io.Writer) error {
	if stderr == nil {
		stderr = io.Discard
	}
	cfg, err := config.ParseCentral(args, stderr)
	if err != nil {
		return err
	}
	return central.Run(ctx, cfg, opts)
}
