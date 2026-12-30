// Package loopback provides the subprocess harness used by the network PoC
// loopback integration tests. It builds the four PoC executables, allocates
// loopback endpoints, starts and stops separate OS processes, and observes
// their process/PID state through Linux /proc.
package loopback

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/nyarla/plugwith/internal/clapfixture"
	"github.com/nyarla/plugwith/internal/vst2fixture"
	"github.com/nyarla/plugwith/internal/vst3fixture"
)

// ErrTimeout reports that a harness wait operation exceeded its deadline.
var ErrTimeout = errors.New("loopback: timeout")

// Binaries holds the built paths of the four PoC process executables.
type Binaries struct {
	Daemon     string
	Agent      string
	PluginHost string
	Ctl        string
}

// FixtureFormat identifies a native plugin format that loopback tests can
// build from the repository fixture sources.
type FixtureFormat string

const (
	// FixtureFormatCLAP builds a CLAP fixture from lib/clap/testdata.
	FixtureFormatCLAP FixtureFormat = "clap"
	// FixtureFormatVST2 builds a VST2 fixture from lib/vst2/testdata or
	// format/vst2/testdata.
	FixtureFormatVST2 FixtureFormat = "vst2"
	// FixtureFormatVST3 builds a VST3 fixture from lib/vst3/testdata.
	FixtureFormatVST3 FixtureFormat = "vst3"
)

// PluginFixture is one native fixture selected for loopback execution.
type PluginFixture struct {
	Format  FixtureFormat
	Variant string
	Path    string
}

// BuildPluginFixture compiles or reuses the named fixture for format. Empty
// variants select the default processing fixture for the format: "gain" for
// CLAP and VST3, and "plugin" for VST2. For VST2, the special variant "gain"
// selects the minimal format/vst2 inspection fixture.
func BuildPluginFixture(format FixtureFormat, variant string) (PluginFixture, error) {
	var (
		path string
		err  error
	)
	switch format {
	case FixtureFormatCLAP:
		if variant == "" {
			variant = "gain"
		}
		path, err = clapfixture.BuildVariant(variant)
	case FixtureFormatVST3:
		if variant == "" {
			variant = "gain"
		}
		path, err = vst3fixture.BuildVariant(variant)
	case FixtureFormatVST2:
		if variant == "" {
			variant = "plugin"
		}
		if variant == "gain" {
			path, err = vst2fixture.Gain()
		} else {
			path, err = vst2fixture.BuildVariant(variant)
		}
	default:
		return PluginFixture{}, fmt.Errorf("loopback: unknown fixture format %q", format)
	}
	if err != nil {
		return PluginFixture{}, fmt.Errorf("loopback: build %s fixture %q: %w", format, variant, err)
	}
	return PluginFixture{Format: format, Variant: variant, Path: path}, nil
}

// BuildBinaries builds the daemon, agent, plugin-host, and control-client
// executables into dir.
func BuildBinaries(dir string) (Binaries, error) {
	if strings.TrimSpace(dir) == "" {
		return Binaries{}, errors.New("loopback: binary output directory is required")
	}
	root, err := moduleRoot()
	if err != nil {
		return Binaries{}, err
	}
	goTool, err := goCommand()
	if err != nil {
		return Binaries{}, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Binaries{}, fmt.Errorf("loopback: create binary directory: %w", err)
	}
	targets := []struct {
		path string
		pkg  string
	}{
		{path: "pwnet-daemon", pkg: "./cmd/pwnet-daemon"},
		{path: "pwnet-agent", pkg: "./cmd/pwnet-agent"},
		{path: "pwnet-plugin-host", pkg: "./cmd/pwnet-plugin-host"},
		{path: "pwnetctl", pkg: "./cmd/pwnetctl"},
	}
	built := make([]string, len(targets))
	errs := make([]error, len(targets))
	var wg sync.WaitGroup
	for index, target := range targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out := filepath.Join(dir, target.path)
			cmd := exec.Command(goTool, "build", "-o", out, target.pkg)
			cmd.Dir = root
			if output, err := cmd.CombinedOutput(); err != nil {
				errs[index] = fmt.Errorf("loopback: build %s: %w\n%s", target.pkg, err, output)
				return
			}
			built[index] = out
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return Binaries{}, err
		}
	}
	return Binaries{
		Daemon:     built[0],
		Agent:      built[1],
		PluginHost: built[2],
		Ctl:        built[3],
	}, nil
}

func moduleRoot() (string, error) {
	if _, file, _, ok := runtime.Caller(0); ok && filepath.IsAbs(file) {
		root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
		if isModuleRoot(root) {
			return root, nil
		}
	}
	dir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("loopback: locate module root: %w", err)
	}
	for {
		if isModuleRoot(dir) {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", errors.New("loopback: cannot locate module root")
}

func isModuleRoot(dir string) bool {
	if _, err := os.Stat(filepath.Join(dir, "go.mod")); err != nil {
		return false
	}
	for _, pkg := range []string{
		"cmd/pwnet-daemon",
		"cmd/pwnet-agent",
		"cmd/pwnet-plugin-host",
		"cmd/pwnetctl",
	} {
		if info, err := os.Stat(filepath.Join(dir, pkg)); err != nil || !info.IsDir() {
			return false
		}
	}
	return true
}

func goCommand() (string, error) {
	tool := filepath.Join(runtime.GOROOT(), "bin", "go")
	if _, err := os.Stat(tool); err == nil {
		return tool, nil
	}
	path, err := exec.LookPath("go")
	if err != nil {
		return "", fmt.Errorf("loopback: locate go command: %w", err)
	}
	return path, nil
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// Process is one started OS process with captured output and wait state.
type Process struct {
	name       string
	cmd        *exec.Cmd
	pid        int
	stdout     *syncBuffer
	stderr     *syncBuffer
	done       chan struct{}
	waitErr    error
	cleanupRun sync.Once
}

// Start starts executable as a separate process in its own process group.
// When dir is non-empty it is used as the working directory.
func Start(name, executable string, args []string, dir string) (*Process, error) {
	if strings.TrimSpace(executable) == "" {
		return nil, errors.New("loopback: executable is required")
	}
	cmd := exec.Command(executable, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	p := &Process{
		name:   name,
		cmd:    cmd,
		stdout: &syncBuffer{},
		stderr: &syncBuffer{},
		done:   make(chan struct{}),
	}
	cmd.Stdout = p.stdout
	cmd.Stderr = p.stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("loopback: start %s: %w", name, err)
	}
	p.pid = cmd.Process.Pid
	go func() {
		p.waitErr = cmd.Wait()
		close(p.done)
	}()
	return p, nil
}

// Name returns the harness display name of the process.
func (p *Process) Name() string {
	if p == nil {
		return ""
	}
	return p.name
}

// PID returns the OS process ID.
func (p *Process) PID() int {
	if p == nil {
		return 0
	}
	return p.pid
}

// Done is closed after the process has exited and been reaped.
func (p *Process) Done() <-chan struct{} {
	if p == nil {
		ch := make(chan struct{})
		close(ch)
		return ch
	}
	return p.done
}

// Alive reports whether the process has not exited yet.
func (p *Process) Alive() bool {
	if p == nil {
		return false
	}
	select {
	case <-p.done:
		return false
	default:
		return true
	}
}

// Wait waits up to timeout for the process to exit and returns its wait
// error. It returns ErrTimeout if the process is still running.
func (p *Process) Wait(timeout time.Duration) error {
	if p == nil {
		return nil
	}
	if timeout <= 0 {
		timeout = time.Second
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-p.done:
		return p.waitErr
	case <-timer.C:
		return ErrTimeout
	}
}

// Terminate sends SIGTERM to the process and waits up to timeout for a clean
// exit, returning its wait error.
func (p *Process) Terminate(timeout time.Duration) error {
	if p == nil {
		return nil
	}
	select {
	case <-p.done:
		return p.waitErr
	default:
	}
	if err := p.cmd.Process.Signal(syscall.SIGTERM); err != nil &&
		!errors.Is(err, os.ErrProcessDone) && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("loopback: terminate %s: %w", p.name, err)
	}
	return p.Wait(timeout)
}

// Cleanup terminates the process if still running and force-kills its process
// group if it does not exit promptly. It is safe to call more than once.
func (p *Process) Cleanup() {
	if p == nil {
		return
	}
	p.cleanupRun.Do(func() {
		if !p.Alive() {
			return
		}
		_ = p.cmd.Process.Signal(syscall.SIGTERM)
		timer := time.NewTimer(2 * time.Second)
		select {
		case <-p.done:
			timer.Stop()
			return
		case <-timer.C:
		}
		_ = syscall.Kill(-p.pid, syscall.SIGKILL)
		_ = p.cmd.Process.Kill()
		timer = time.NewTimer(time.Second)
		defer timer.Stop()
		select {
		case <-p.done:
		case <-timer.C:
		}
	})
}

// Stderr returns the captured stderr text safely.
func (p *Process) Stderr() string {
	if p == nil {
		return ""
	}
	return p.stderr.String()
}

// Stdout returns the captured stdout text safely.
func (p *Process) Stdout() string {
	if p == nil {
		return ""
	}
	return p.stdout.String()
}

// ReserveTCPAddress reserves a free loopback TCP address and closes it before
// returning so a process can bind it.
func ReserveTCPAddress() (string, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", fmt.Errorf("loopback: reserve TCP address: %w", err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		return "", fmt.Errorf("loopback: release TCP address: %w", err)
	}
	return addr, nil
}

// ReserveUDPPorts reserves count distinct free loopback UDP ports at the same
// time and closes them before returning so processes can bind them.
func ReserveUDPPorts(count int) ([]uint16, error) {
	if count <= 0 {
		return nil, errors.New("loopback: UDP port count must be positive")
	}
	conns := make([]*net.UDPConn, 0, count)
	defer func() {
		for _, conn := range conns {
			_ = conn.Close()
		}
	}()
	for len(conns) < count {
		conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
		if err != nil {
			return nil, fmt.Errorf("loopback: reserve UDP port: %w", err)
		}
		conns = append(conns, conn)
	}
	ports := make([]uint16, len(conns))
	for index, conn := range conns {
		local := conn.LocalAddr().(*net.UDPAddr)
		if local.Port <= 0 || local.Port > 65535 {
			return nil, fmt.Errorf("loopback: reserved invalid UDP port %d", local.Port)
		}
		ports[index] = uint16(local.Port)
	}
	return ports, nil
}

// UDPPortFree reports whether the loopback UDP port can be bound.
func UDPPortFree(port uint16) bool {
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: int(port)})
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// WaitUDPPortFree waits until the loopback UDP port can be bound.
func WaitUDPPortFree(port uint16, timeout time.Duration) error {
	return WaitFor(fmt.Sprintf("UDP port %d free", port), timeout, func() bool {
		return UDPPortFree(port)
	})
}

// WaitUDPPortBound waits until the loopback UDP port is no longer bindable.
func WaitUDPPortBound(port uint16, timeout time.Duration) error {
	return WaitFor(fmt.Sprintf("UDP port %d bound", port), timeout, func() bool {
		return !UDPPortFree(port)
	})
}

// TCPAddressFree reports whether a TCP listener can bind addr.
func TCPAddressFree(addr string) bool {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}

// WaitTCPReady waits until a TCP connection to addr succeeds.
func WaitTCPReady(addr string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	var lastErr error
	for {
		conn, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		lastErr = err
		if time.Now().After(deadline) {
			return fmt.Errorf("loopback: timeout waiting for TCP %s: %w", addr, lastErr)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// WaitFor polls cond until it returns true or timeout elapses.
func WaitFor(what string, timeout time.Duration, cond func() bool) error {
	deadline := time.Now().Add(timeout)
	for {
		if cond() {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("loopback: timeout waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// ProcessAlive reports whether pid refers to a live (or unreaped) process.
func ProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// WaitProcessGone waits until syscall.Kill(pid, 0) returns ESRCH.
func WaitProcessGone(pid int, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		if !ProcessAlive(pid) {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("loopback: process %d is still alive", pid)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// ProcessParent returns the parent PID of pid from /proc.
func ProcessParent(pid int) (int, error) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		return 0, fmt.Errorf("loopback: read /proc/%d/status: %w", pid, err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "PPid:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			break
		}
		ppid, err := strconv.Atoi(fields[1])
		if err != nil {
			return 0, fmt.Errorf("loopback: parse PPid for %d: %w", pid, err)
		}
		return ppid, nil
	}
	return 0, fmt.Errorf("loopback: PPid not found for %d", pid)
}

// ProcessChildren returns the direct child PIDs of pid from /proc. Go starts
// child processes from arbitrary runtime threads, so children files are
// aggregated across all tasks of the process.
func ProcessChildren(pid int) ([]int, error) {
	taskDir := fmt.Sprintf("/proc/%d/task", pid)
	tasks, err := os.ReadDir(taskDir)
	if err != nil {
		return nil, fmt.Errorf("loopback: read %s: %w", taskDir, err)
	}
	seen := make(map[int]struct{})
	var children []int
	for _, task := range tasks {
		path := filepath.Join(taskDir, task.Name(), "children")
		data, err := os.ReadFile(path)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("loopback: read %s: %w", path, err)
		}
		for _, field := range strings.Fields(string(data)) {
			child, err := strconv.Atoi(field)
			if err != nil {
				return nil, fmt.Errorf("loopback: parse child PID %q: %w", field, err)
			}
			if _, ok := seen[child]; ok {
				continue
			}
			seen[child] = struct{}{}
			children = append(children, child)
		}
	}
	sort.Ints(children)
	return children, nil
}

// WaitProcessChild waits until pid has want children and, when want is one
// and childPID is positive, that the sole child equals childPID.
func WaitProcessChild(pid, childPID, want int, timeout time.Duration) error {
	var lastChildren []int
	var lastErr error
	err := WaitFor(fmt.Sprintf("process %d to have %d children", pid, want), timeout, func() bool {
		children, err := ProcessChildren(pid)
		if err != nil {
			lastErr = err
			return false
		}
		lastChildren = children
		if len(children) != want {
			return false
		}
		if want == 1 && childPID > 0 {
			return children[0] == childPID
		}
		return true
	})
	if err != nil {
		if lastErr != nil {
			return fmt.Errorf("%w (last error: %v)", err, lastErr)
		}
		return fmt.Errorf("%w (last children: %v)", err, lastChildren)
	}
	return nil
}

// SocketFDCount returns the number of socket file descriptors open in pid.
func SocketFDCount(pid int) (int, error) {
	dir := fmt.Sprintf("/proc/%d/fd", pid)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, fmt.Errorf("loopback: read %s: %w", dir, err)
	}
	count := 0
	for _, entry := range entries {
		target, err := os.Readlink(filepath.Join(dir, entry.Name()))
		if err != nil {
			continue
		}
		if strings.HasPrefix(target, "socket:[") {
			count++
		}
	}
	return count, nil
}

// WaitForSocketFDS waits until pid has at least want socket file descriptors.
func WaitForSocketFDS(pid, want int, timeout time.Duration) error {
	var lastCount int
	var lastErr error
	err := WaitFor(fmt.Sprintf("process %d to open %d sockets", pid, want), timeout, func() bool {
		count, err := SocketFDCount(pid)
		if err != nil {
			lastErr = err
			return false
		}
		lastCount = count
		return count >= want
	})
	if err != nil {
		if lastErr != nil {
			return fmt.Errorf("%w (last error: %v)", err, lastErr)
		}
		return fmt.Errorf("%w (last socket count: %d)", err, lastCount)
	}
	return nil
}
