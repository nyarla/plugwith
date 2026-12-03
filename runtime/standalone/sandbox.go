package standalone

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
	"path/filepath"
	"strings"
	"time"

	"github.com/nyarla/plugwith/format/clap"
	vst2host "github.com/nyarla/plugwith/format/vst2"
	vst3host "github.com/nyarla/plugwith/format/vst3"
)

// probeCommand is the hidden subcommand that inspects one plugin. The
// parent process re-executes itself with it for every plugin it probes.
const probeCommand = "__probe"

// defaultProbeTimeout bounds a single plugin probe.
const defaultProbeTimeout = 30 * time.Second

// runProbeChild implements the hidden probe subcommand. The results are
// written as JSON to the file descriptor the parent passed (fd 3) so that
// anything the plugin prints can not corrupt them. A bundled CLAP library
// produces one response per plugin.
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

	out, closeOut := probeResultWriter()
	defer closeOut()
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(probeInProcess(path, opts)); err != nil {
		return err
	}
	return nil
}

// probeResponse is one plugin result on the wire between the probe child
// and its parent. The format is carried explicitly so the parent does not
// have to infer it from the path.
type probeResponse struct {
	Path   string          `json:"path"`
	Format string          `json:"format"`
	Info   json.RawMessage `json:"info,omitempty"`
	Error  string          `json:"error,omitempty"`
}

// probeInProcess inspects path in the current process. It is used by the
// probe child, and directly when re-execution is impossible.
func probeInProcess(path string, opts options) []probeResponse {
	var responses []probeResponse
	switch {
	case isCLAPPath(path):
		responses = probeCLAPInProcess(path, opts)
	case isVST3Path(path):
		responses = probeVST3InProcess(path, opts)
	default:
		responses = probeVST2InProcess(path, opts)
	}
	if len(responses) == 0 {
		responses = append(responses, probeResponse{
			Path:   path,
			Format: formatOf(path),
			Error:  "probe returned no information",
		})
	}
	return responses
}

func newProbeResponse(path, format string, info any) probeResponse {
	raw, err := json.Marshal(info)
	if err != nil {
		return probeResponse{Path: path, Format: format, Error: err.Error()}
	}
	return probeResponse{Path: path, Format: format, Info: raw}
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

// pluginInfo is a probe result of one format. Exactly one of the fields is
// set.
type pluginInfo struct {
	VST2 *vst2host.Info
	VST3 *vst3host.Info
	CLAP *clap.Info
}

// jsonValue returns the underlying information in a form that json can encode.
func (p pluginInfo) jsonValue() any {
	switch {
	case p.CLAP != nil:
		return p.CLAP
	case p.VST3 != nil:
		return p.VST3
	default:
		return p.VST2
	}
}

// probePlugin inspects one plugin in a child process. Plugins are native
// code that may crash or hang, and a broken plugin must not take the whole
// host down, so probing always happens out of process.
//
// A CLAP library may contain several plugins; in that case all of them are
// returned. The error reports partial failures (a broken entry of a bundled
// library) while the successful results are still returned.
func probePlugin(path string, opts options) ([]pluginInfo, error) {
	exe, err := os.Executable()
	if err != nil {
		// Re-executing is not possible; fall back to an in process probe.
		return decodeProbeResponses(probeInProcess(path, opts))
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

	var responses []probeResponse
	if err := json.Unmarshal(bytes.TrimSpace(result.Bytes()), &responses); err != nil {
		if runErr != nil {
			return nil, fmt.Errorf("probe process failed: %v", runErr)
		}
		return nil, fmt.Errorf("invalid probe result: %w", err)
	}
	return decodeProbeResponses(responses)
}

// decodeProbeResponses turns wire responses into typed information.
func decodeProbeResponses(responses []probeResponse) ([]pluginInfo, error) {
	infos := make([]pluginInfo, 0, len(responses))
	var errs []error
	for _, response := range responses {
		if response.Error != "" {
			errs = append(errs, errors.New(response.Error))
			continue
		}
		switch response.Format {
		case clap.Format:
			var info clap.Info
			if err := json.Unmarshal(response.Info, &info); err != nil {
				errs = append(errs, fmt.Errorf("invalid CLAP probe result: %w", err))
				continue
			}
			infos = append(infos, pluginInfo{CLAP: &info})
		case vst3host.Format:
			var info vst3host.Info
			if err := json.Unmarshal(response.Info, &info); err != nil {
				errs = append(errs, fmt.Errorf("invalid VST3 probe result: %w", err))
				continue
			}
			infos = append(infos, pluginInfo{VST3: &info})
		default:
			var info vst2host.Info
			if err := json.Unmarshal(response.Info, &info); err != nil {
				errs = append(errs, fmt.Errorf("invalid VST2 probe result: %w", err))
				continue
			}
			infos = append(infos, pluginInfo{VST2: &info})
		}
	}
	if len(infos) == 0 {
		if err := errors.Join(errs...); err != nil {
			return nil, err
		}
		return nil, errors.New("probe returned no information")
	}
	return infos, errors.Join(errs...)
}

// isCLAPPath reports whether path is meant to be a CLAP plugin. CLAP
// libraries always end in .clap on Linux.
func isCLAPPath(path string) bool {
	return strings.EqualFold(filepath.Ext(path), ".clap")
}

// isVST3Path reports whether path is a VST3 bundle or module. The extension
// is not always enough because the shared library inside a .vst3 bundle is
// an ordinary .so, so the format package also checks for the VST3 entry
// point.
func isVST3Path(path string) bool {
	return vst3host.LooksLikeVST3(path)
}

func formatOf(path string) string {
	switch {
	case isCLAPPath(path):
		return clap.Format
	case isVST3Path(path):
		return vst3host.Format
	default:
		return vst2Format
	}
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
