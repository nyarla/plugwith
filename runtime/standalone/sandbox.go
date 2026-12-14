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
	"strings"
	"time"

	"github.com/nyarla/plugwith/format"
	"github.com/nyarla/plugwith/format/clap"
	vst2host "github.com/nyarla/plugwith/format/vst2"
	vst3host "github.com/nyarla/plugwith/format/vst3"
)

// probeCommand is the hidden subcommand that inspects one plugin. The
// parent process re-executes itself with it for every plugin it probes.
const probeCommand = "__probe"

// probeChildEnv marks a process as a probe child started by probePlugin.
// The hidden command must not be usable on its own: fd 3 can be an unrelated
// descriptor (the Go runtime itself uses the lowest free descriptors), and a
// direct invocation would otherwise write the result wherever fd 3 points.
const probeChildEnv = "PLUGWITH_PROBE_CHILD"

// defaultProbeTimeout bounds a single plugin probe.
const defaultProbeTimeout = 30 * time.Second

// probeWaitDelay bounds how long the probe waits for the child's stdout and
// stderr pipes after the child has exited. A plugin may start helper
// processes that inherit those descriptors and keep them open. Without a
// bound, cmd.Wait would wait forever even though the plugin child itself is
// already gone.
const probeWaitDelay = 2 * time.Second

// probeDrainTimeout bounds how long the probe waits for the result pipe (fd
// 3) after the child has exited. The pipe is not owned by os/exec, so
// Cmd.WaitDelay does not cover it. A grandchild that inherited fd 3 can keep
// the write end open indefinitely.
const probeDrainTimeout = 500 * time.Millisecond

// probeTimeouts lets tests use short bounds for the two pipes without
// changing the production limits.
type probeTimeouts struct {
	waitDelay    time.Duration
	drainTimeout time.Duration
}

func (t probeTimeouts) withDefaults() probeTimeouts {
	if t.waitDelay <= 0 {
		t.waitDelay = probeWaitDelay
	}
	if t.drainTimeout <= 0 {
		t.drainTimeout = probeDrainTimeout
	}
	return t
}

var defaultProbeTimeouts = probeTimeouts{
	waitDelay:    probeWaitDelay,
	drainTimeout: probeDrainTimeout,
}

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

	out, closeOut, err := probeResultWriter()
	if err != nil {
		return err
	}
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
// probe child; probePlugin always runs it in a separate process so that a
// crashing or hanging plugin cannot take the host down. The format is chosen
// by the shared format.Detect, so the probe and the runtimes agree on what a
// path contains.
func probeInProcess(path string, opts options) []probeResponse {
	detected, err := format.Detect(path)
	if err != nil {
		return []probeResponse{{
			Path:   path,
			Format: detected.Format.String(),
			Error:  err.Error(),
		}}
	}
	var responses []probeResponse
	switch detected.Format {
	case format.CLAP:
		responses = probeCLAPInProcess(path, opts)
	case format.VST3:
		responses = probeVST3InProcess(path, opts)
	default:
		responses = probeVST2InProcess(path, opts)
	}
	if len(responses) == 0 {
		responses = append(responses, probeResponse{
			Path:   path,
			Format: detected.Format.String(),
			Error:  "probe returned no information",
		})
	}
	return responses
}

func newProbeResponse(path, formatName string, info any) probeResponse {
	raw, err := json.Marshal(info)
	if err != nil {
		return probeResponse{Path: path, Format: formatName, Error: err.Error()}
	}
	return probeResponse{Path: path, Format: formatName, Info: raw}
}

// probeResultWriter returns the writer for the probe result. The result is
// only accepted on fd 3 in a process started by probeWithExecutable. Writing
// to stdout instead would let anything the plugin prints corrupt the JSON,
// and a direct invocation of the hidden command has no way to frame the
// result.
func probeResultWriter() (io.Writer, func() error, error) {
	if os.Getenv(probeChildEnv) != "1" {
		return nil, nil, fmt.Errorf("%s is an internal command and must be started by plugwith", probeCommand)
	}
	f := os.NewFile(3, "probe-result")
	if f == nil {
		return nil, nil, errors.New("probe result descriptor 3 is not available")
	}
	if _, err := f.Stat(); err != nil {
		_ = f.Close()
		return nil, nil, fmt.Errorf("probe result descriptor 3 is not usable: %w", err)
	}
	return f, f.Close, nil
}

// pluginInfo is a probe result of one format. Format is the wire format name
// and exactly one of the VST2, VST3 and CLAP fields is set.
type pluginInfo struct {
	Format string
	VST2   *vst2host.Info
	VST3   *vst3host.Info
	CLAP   *clap.Info
}

// formatName returns the format name carried by the probe response. The
// concrete field is used as a fallback for results built without a wire
// response, for example by tests.
func (p pluginInfo) formatName() string {
	if p.Format != "" {
		return p.Format
	}
	switch {
	case p.CLAP != nil:
		return clap.Format
	case p.VST3 != nil:
		return vst3host.Format
	case p.VST2 != nil:
		return vst2Format
	default:
		return ""
	}
}

// jsonValue returns the underlying information in a form that json can
// encode. With short set, the detail lists that the text output omits are
// removed as well, so -json and text apply the same -short rule.
func (p pluginInfo) jsonValue(short bool) any {
	switch {
	case p.CLAP != nil:
		if !short {
			return p.CLAP
		}
		copy := *p.CLAP
		copy.Details.Description = ""
		copy.Details.URL = ""
		copy.Details.ManualURL = ""
		copy.Details.SupportURL = ""
		copy.Details.Features = nil
		return &copy
	case p.VST3 != nil:
		if !short {
			return p.VST3
		}
		copy := *p.VST3
		copy.Buses = nil
		copy.Parameters = nil
		copy.Programs = nil
		copy.ProgramLists = nil
		return &copy
	case p.VST2 != nil:
		if !short {
			return p.VST2
		}
		copy := *p.VST2
		copy.Parameters = nil
		copy.Programs = nil
		copy.Capabilities = nil
		return &copy
	default:
		return nil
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
		// Re-executing is the only way to make the probe bounded: an in
		// process probe cannot be killed when the plugin crashes or hangs.
		// Fail closed instead of risking the whole host.
		return nil, fmt.Errorf("cannot locate the plugwith executable for an isolated probe: %w", err)
	}
	return probeWithExecutable(exe, path, opts, defaultProbeTimeouts)
}

// probeWithExecutable runs one probe in a child process. It is separated
// from probePlugin so that tests can exercise the process and pipe handling
// with a script instead of a native plugin.
func probeWithExecutable(exe, path string, opts options, timeouts probeTimeouts) ([]pluginInfo, error) {
	timeouts = timeouts.withDefaults()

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
	cmd.Env = probeChildEnvironment()
	// A plugin may start helpers and exit, or it may ignore cancellation.
	// Put the probe in its own process group and kill the whole group on a
	// timeout or after the child is done.
	configureProbeProcess(cmd)
	cmd.Cancel = func() error { return killProbeProcess(cmd.Process) }
	// Bound the wait for stdout/stderr pipes that grandchildren inherited
	// from the probe child. Cmd.WaitDelay forcibly closes them after this.
	cmd.WaitDelay = timeouts.waitDelay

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

	readDone := make(chan probeRead, 1)
	go func() {
		data, readErr := io.ReadAll(pr)
		readDone <- probeRead{data: data, err: readErr}
	}()

	startErr := cmd.Start()
	// The child has its own copy of fd 3 now. Closing the parent's copy lets
	// the reader observe EOF as soon as every process holding the write end
	// has exited instead of waiting for the parent process to close it.
	_ = pw.Close()
	if startErr != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, fmt.Errorf("timed out after %s, the plugin may be hanging: %w", opts.timeout, context.DeadlineExceeded)
		}
		return nil, fmt.Errorf("start probe process: %w", startErr)
	}

	runErr := cmd.Wait()

	// Helper processes may still be alive after the probe child exits (or
	// was killed). They normally stay in the probe's process group, so kill
	// the group and do not leak background helpers. A helper that escapes
	// with setsid/setpgid is outside this reach; the pipe deadlines below
	// still guarantee that such a helper cannot hang the probe itself.
	_ = killProbeProcess(cmd.Process)

	result := readProbeResult(pr, readDone, timeouts.drainTimeout)

	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, fmt.Errorf("timed out after %s, the plugin may be hanging: %w", opts.timeout, context.DeadlineExceeded)
	}

	data := bytes.TrimSpace(result.data)
	if len(data) == 0 {
		if runErr != nil {
			return nil, fmt.Errorf("probe process failed: %w", runErr)
		}
		return nil, errors.New("invalid probe result: empty output")
	}

	var responses []probeResponse
	if err := json.Unmarshal(data, &responses); err != nil {
		if runErr != nil {
			return nil, fmt.Errorf("probe process failed: %w", runErr)
		}
		return nil, fmt.Errorf("invalid probe result: %w", err)
	}
	return decodeProbeResponses(responses)
}

// probeRead is one completed read of the probe result pipe.
type probeRead struct {
	data []byte
	err  error
}

// probeChildEnvironment returns the parent environment with exactly one
// probeChildEnv entry set. Duplicate entries would make os.Getenv's result
// depend on the order of the inherited environment.
func probeChildEnvironment() []string {
	env := os.Environ()
	filtered := make([]string, 0, len(env)+1)
	prefix := probeChildEnv + "="
	for _, entry := range env {
		if !strings.HasPrefix(entry, prefix) {
			filtered = append(filtered, entry)
		}
	}
	return append(filtered, prefix+"1")
}

// readProbeResult waits for the result pipe reader, but never waits for EOF
// forever: a process that inherited fd 3 can keep it open after the probe
// child is gone. A read deadline makes ReadAll return the bytes that are
// already buffered, which is all the probe child could have written.
func readProbeResult(pr *os.File, done <-chan probeRead, timeout time.Duration) probeRead {
	if err := pr.SetReadDeadline(time.Now().Add(timeout)); err == nil {
		return <-done
	}
	// Some platforms do not support deadlines on pipes. Closing the read end
	// is the only portable way to unblock the reader.
	select {
	case result := <-done:
		return result
	case <-time.After(timeout):
		_ = pr.Close()
		return <-done
	}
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
			infos = append(infos, pluginInfo{Format: response.Format, CLAP: &info})
		case vst3host.Format:
			var info vst3host.Info
			if err := json.Unmarshal(response.Info, &info); err != nil {
				errs = append(errs, fmt.Errorf("invalid VST3 probe result: %w", err))
				continue
			}
			infos = append(infos, pluginInfo{Format: response.Format, VST3: &info})
		case vst2Format:
			var info vst2host.Info
			if err := json.Unmarshal(response.Info, &info); err != nil {
				errs = append(errs, fmt.Errorf("invalid VST2 probe result: %w", err))
				continue
			}
			infos = append(infos, pluginInfo{Format: response.Format, VST2: &info})
		default:
			// The format is negotiated between the parent and the probe
			// child, so an unknown value means the wire data is corrupt or
			// comes from an incompatible child. Do not guess VST2.
			errs = append(errs, fmt.Errorf("unknown probe format %q", response.Format))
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
