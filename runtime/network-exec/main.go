// Package networkexec implements the network PoC execution-node supervisor
// process application, including its CLI entry point.
package networkexec

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/exec"
)

// Options is re-exported so callers of Run can configure the supervisor
// without importing network/exec separately.
type Options = exec.Options

// Main parses execution-node supervisor flags and runs the process until it
// terminates or receives an interrupt signal, returning the process exit code.
func Main(args []string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return runCLI(ctx, args, os.Stderr)
}

func runCLI(ctx context.Context, args []string, stderr io.Writer) int {
	return runCLIWithOptions(ctx, args, exec.Options{}, stderr)
}

func runCLIWithOptions(ctx context.Context, args []string, opts exec.Options, stderr io.Writer) int {
	if stderr == nil {
		stderr = io.Discard
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cfg, err := config.ParseExec(args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintf(stderr, "plugwith-net-exec: %v\n", err)
		return 2
	}
	if err := exec.Run(ctx, cfg, opts); err != nil {
		fmt.Fprintf(stderr, "plugwith-net-exec: %v\n", err)
		return 1
	}
	return 0
}

// Run parses the execution-node CLI and runs the supervisor with opts until
// ctx is cancelled or the connection terminates.
func Run(ctx context.Context, args []string, opts Options, stderr io.Writer) error {
	if stderr == nil {
		stderr = io.Discard
	}
	cfg, err := config.ParseExec(args, stderr)
	if err != nil {
		return err
	}
	return exec.Run(ctx, cfg, opts)
}
