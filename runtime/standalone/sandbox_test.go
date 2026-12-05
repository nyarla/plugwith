package standalone

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Probe fixtures are native VST2 shared libraries. They are built once per
// test run. The valid fixture comes from format/vst2 so that the standalone
// probe and the format adapter are exercised with the same AEffect. The
// hanging fixture makes VSTPluginMain never return.
var probeFixtures struct {
	dir     string
	valid   string
	hanging string
	err     error
	skip    string
}

func TestMain(m *testing.M) {
	// probePlugin re-executes this test binary with the hidden probe
	// command. Handle that mode before the testing package parses its flags
	// or runs any tests, so the child behaves exactly like the real
	// plugwith binary.
	if len(os.Args) > 1 && os.Args[1] == probeCommand {
		if err := runProbeChild(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "probe child: %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	}

	flag.Parse()
	if testing.Short() {
		probeFixtures.skip = "short mode"
	} else if err := buildProbeFixtures(); err != nil {
		probeFixtures.err = err
	}

	code := m.Run()
	if probeFixtures.dir != "" {
		_ = os.RemoveAll(probeFixtures.dir)
	}
	os.Exit(code)
}

func buildProbeFixtures() error {
	if runtime.GOOS != "linux" {
		probeFixtures.skip = "native probe fixtures are only built on linux"
		return nil
	}
	cc := os.Getenv("CC")
	if cc == "" {
		cc = "cc"
	}
	ccPath, err := exec.LookPath(cc)
	if err != nil {
		probeFixtures.skip = "C compiler not available"
		return nil
	}
	dir, err := os.MkdirTemp("", "plugwith-standalone-probe-")
	if err != nil {
		return err
	}
	probeFixtures.dir = dir

	build := func(name, source string) (string, error) {
		out := filepath.Join(dir, name+".so")
		cmd := exec.Command(ccPath, "-std=c11", "-shared", "-fPIC", "-O0", "-o", out, source)
		if output, buildErr := cmd.CombinedOutput(); buildErr != nil {
			return "", fmt.Errorf("build %s: %w\n%s", source, buildErr, output)
		}
		return out, nil
	}

	if probeFixtures.valid, err = build("gain", filepath.Join("..", "..", "format", "vst2", "testdata", "gain.c")); err != nil {
		return err
	}
	if probeFixtures.hanging, err = build("hang", filepath.Join("testdata", "hang.c")); err != nil {
		return err
	}
	return nil
}

func requireProbeFixture(t *testing.T, path string) string {
	t.Helper()
	if probeFixtures.skip != "" {
		t.Skip(probeFixtures.skip)
	}
	if probeFixtures.err != nil {
		t.Fatal(probeFixtures.err)
	}
	if path == "" {
		t.Fatal("probe fixture was not built")
	}
	return path
}

func TestProbeTimeoutsDefaults(t *testing.T) {
	if defaultProbeTimeouts.waitDelay != probeWaitDelay {
		t.Errorf("default wait delay = %s, want %s", defaultProbeTimeouts.waitDelay, probeWaitDelay)
	}
	if defaultProbeTimeouts.drainTimeout != probeDrainTimeout {
		t.Errorf("default drain timeout = %s, want %s", defaultProbeTimeouts.drainTimeout, probeDrainTimeout)
	}
	if defaultProbeTimeout != 30*time.Second {
		t.Errorf("default probe timeout = %s, want 30s", defaultProbeTimeout)
	}
	if got := (probeTimeouts{}).withDefaults(); got != defaultProbeTimeouts {
		t.Errorf("zero timeouts = %+v, want %+v", got, defaultProbeTimeouts)
	}
	custom := probeTimeouts{waitDelay: time.Second, drainTimeout: 2 * time.Second}
	if got := custom.withDefaults(); got != custom {
		t.Errorf("custom timeouts changed: %+v, want %+v", got, custom)
	}
}

func TestProbePluginValidVST2(t *testing.T) {
	path := requireProbeFixture(t, probeFixtures.valid)

	infos, err := probePlugin(path, options{timeout: 10 * time.Second})
	if err != nil {
		t.Fatalf("probePlugin: %v", err)
	}
	if len(infos) != 1 {
		t.Fatalf("got %d probe results, want 1", len(infos))
	}
	info := infos[0].VST2
	if info == nil {
		t.Fatalf("probe result is not VST2: %+v", infos[0])
	}
	if info.PluginName != "Gain" {
		t.Errorf("plugin name = %q, want Gain", info.PluginName)
	}
	if info.Path != path {
		t.Errorf("path = %q, want %q", info.Path, path)
	}
	if !info.HeaderAvailable {
		t.Error("header is not available for the valid fixture")
	}
	if info.Inputs != 2 || info.Outputs != 2 {
		t.Errorf("I/O = %d/%d, want 2/2", info.Inputs, info.Outputs)
	}
}

func TestProbePluginMissingPluginIsReported(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.so")
	infos, err := probePlugin(missing, options{timeout: 5 * time.Second})
	if err == nil {
		t.Fatal("probePlugin succeeded for a missing plugin")
	}
	if len(infos) != 0 {
		t.Fatalf("got %d results for a missing plugin", len(infos))
	}
	if !strings.Contains(err.Error(), missing) {
		t.Errorf("error %q does not mention %q", err, missing)
	}
}

func TestProbePluginTimeoutKillsHangingPlugin(t *testing.T) {
	path := requireProbeFixture(t, probeFixtures.hanging)

	start := time.Now()
	infos, err := probePlugin(path, options{timeout: 250 * time.Millisecond})
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("probePlugin succeeded for a hanging plugin")
	}
	if len(infos) != 0 {
		t.Fatalf("got %d results for a hanging plugin", len(infos))
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error does not wrap context.DeadlineExceeded: %v", err)
	}
	if !strings.Contains(err.Error(), "timed out") {
		t.Errorf("error = %q, want a timeout explanation", err)
	}
	// The timeout is 250ms. A few seconds of slack covers process startup
	// and a loaded CI machine, while still failing if the process or pipe
	// wait is unbounded.
	if elapsed > 5*time.Second {
		t.Errorf("probe took %s, want less than 5s", elapsed)
	}
}

// TestRunProbeChildRejectsDirectExecution makes sure the hidden command no
// longer writes results to stdout. It can only run as a child of plugwith,
// where fd 3 is the private result pipe.
func TestRunProbeChildRejectsDirectExecution(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	cmd := exec.Command(exe, probeCommand, "unused-plugin-path")
	// Use an empty environment so the test is independent of the environment
	// that launched the test binary.
	cmd.Env = []string{}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	runErr := cmd.Run()
	if runErr == nil {
		t.Fatal("hidden probe command succeeded when run directly")
	}
	if stdout.Len() != 0 {
		t.Errorf("hidden probe wrote to stdout when run directly: %q", stdout.String())
	}
	if !strings.Contains(stderr.String(), "must be started by plugwith") {
		t.Errorf("stderr does not explain the internal command: %q", stderr.String())
	}
}

// TestRunProbeChildWritesResultToFD3 runs the real hidden command with a
// private result file and checks the wire format. It also verifies that the
// plugin produces no output on stdout.
func TestRunProbeChildWritesResultToFD3(t *testing.T) {
	path := requireProbeFixture(t, probeFixtures.valid)
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}

	result, err := os.CreateTemp(t.TempDir(), "probe-result-*.json")
	if err != nil {
		t.Fatalf("CreateTemp: %v", err)
	}
	defer result.Close()

	cmd := exec.Command(exe, probeCommand, path)
	cmd.ExtraFiles = []*os.File{result}
	cmd.Env = probeChildEnvironment()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("probe child: %v\nstderr: %s", err, stderr.String())
	}
	if stdout.Len() != 0 {
		t.Errorf("probe child wrote to stdout: %q", stdout.String())
	}

	data, err := os.ReadFile(result.Name())
	if err != nil {
		t.Fatalf("read probe result: %v", err)
	}
	var responses []probeResponse
	if err := json.Unmarshal(bytes.TrimSpace(data), &responses); err != nil {
		t.Fatalf("decode probe result %q: %v", data, err)
	}
	if len(responses) != 1 {
		t.Fatalf("got %d probe responses, want 1", len(responses))
	}
	if responses[0].Format != vst2Format {
		t.Errorf("format = %q, want %q", responses[0].Format, vst2Format)
	}
	if responses[0].Error != "" {
		t.Errorf("probe response error = %q", responses[0].Error)
	}
	if len(responses[0].Info) == 0 {
		t.Fatal("probe response has no info")
	}

	infos, err := decodeProbeResponses(responses)
	if err != nil {
		t.Fatalf("decodeProbeResponses: %v", err)
	}
	if len(infos) != 1 || infos[0].VST2 == nil || infos[0].VST2.PluginName != "Gain" {
		t.Errorf("decoded responses = %+v", infos)
	}
}

func TestProbeChildEnvironmentHasSingleMarker(t *testing.T) {
	t.Setenv(probeChildEnv, "0")
	env := probeChildEnvironment()
	marker := probeChildEnv + "=1"
	found := 0
	for _, entry := range env {
		if strings.HasPrefix(entry, probeChildEnv+"=") {
			found++
			if entry != marker {
				t.Errorf("marker entry = %q, want %q", entry, marker)
			}
		}
	}
	if found != 1 {
		t.Errorf("found %d probe child markers, want 1", found)
	}
}
