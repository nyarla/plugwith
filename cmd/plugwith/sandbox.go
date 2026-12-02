package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"

	"github.com/nyarla/plugwith/host"
)

// probeCommand is the hidden subcommand that inspects one plugin. The
// parent process re-executes itself with it for every plugin it probes.
const probeCommand = "__probe"

// defaultProbeTimeout bounds a single plugin probe.
const defaultProbeTimeout = 30 * time.Second

// runProbeChild implements the hidden probe subcommand. The result is
// written as JSON to the file descriptor the parent passed (fd 3) so that
// anything the plugin prints can not corrupt it.
func runProbeChild(args []string) error {
	var opts options
	fs := flag.NewFlagSet(probeCommand, flag.ContinueOnError)
	fs.BoolVar(&opts.debug, "debug", false, "log plugin dispatches and host callbacks")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("%s: exactly one plugin path is required", probeCommand)
	}
	path := fs.Arg(0)

	entry := jsonEntry{Path: path}
	info, err := host.ProbeWith(path, opts.probeOptions())
	if err != nil {
		entry.Error = err.Error()
	} else {
		entry.Info = info
	}

	out, closeOut := probeResultWriter()
	defer closeOut()
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(entry); err != nil {
		return err
	}
	if entry.Error != "" {
		os.Exit(2)
	}
	return nil
}

// probeResultWriter returns the writer for the probe result. It uses fd 3
// when the process was started by probePlugin, and stdout otherwise.
func probeResultWriter() (io.Writer, func() error) {
	if f := os.NewFile(3, "probe-result"); f != nil {
		if _, err := f.Stat(); err == nil {
			return f, f.Close
		}
	}
	return os.Stdout, func() error { return nil }
}

// probePlugin inspects one plugin in a child process. Plugins are native
// code that may crash or hang, and a broken plugin must not take the whole
// host down, so probing always happens out of process.
func probePlugin(path string, opts options) (*host.Info, error) {
	exe, err := os.Executable()
	if err != nil {
		// Re-executing is not possible; fall back to an in process probe.
		return host.ProbeWith(path, opts.probeOptions())
	}

	ctx := context.Background()
	if opts.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, opts.timeout)
		defer cancel()
	}

	pr, pw, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer pr.Close()

	args := []string{probeCommand}
	if opts.debug {
		args = append(args, "-debug")
	}
	args = append(args, path)

	cmd := exec.CommandContext(ctx, exe, args...)
	// Anything the plugin prints, including a crash traceback of the child,
	// must not end up in the result. It is shown live only with -debug.
	var noise *limitWriter
	if opts.debug {
		cmd.Stdout = os.Stderr
		cmd.Stderr = os.Stderr
	} else {
		noise = &limitWriter{max: 4096}
		cmd.Stdout = noise
		cmd.Stderr = noise
	}
	cmd.ExtraFiles = []*os.File{pw}

	var result bytes.Buffer
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		io.Copy(&result, pr)
	}()

	runErr := cmd.Run()
	pw.Close()
	<-readDone

	if ctx.Err() == context.DeadlineExceeded {
		return nil, fmt.Errorf("timed out after %s, the plugin may be hanging", opts.timeout)
	}

	var entry jsonEntry
	if err := json.Unmarshal(bytes.TrimSpace(result.Bytes()), &entry); err != nil {
		if runErr != nil {
			return nil, fmt.Errorf("probe process failed: %v", runErr)
		}
		return nil, fmt.Errorf("invalid probe result: %w", err)
	}
	if entry.Error != "" {
		return nil, errors.New(entry.Error)
	}
	if entry.Info == nil {
		return nil, errors.New("probe returned no information")
	}
	return entry.Info, nil
}

// limitWriter keeps at most max bytes and discards the rest.
type limitWriter struct {
	buf bytes.Buffer
	max int
}

func (w *limitWriter) Write(p []byte) (int, error) {
	if room := w.max - w.buf.Len(); room > 0 {
		if len(p) > room {
			w.buf.Write(p[:room])
		} else {
			w.buf.Write(p)
		}
	}
	return len(p), nil
}
