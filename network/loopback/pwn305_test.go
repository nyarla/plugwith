package loopback_test

import (
	"context"
	"errors"
	"math"
	"net"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nyarla/plugwith/network/audio"
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/ctl"
	"github.com/nyarla/plugwith/network/fixture"
	"github.com/nyarla/plugwith/network/loopback"
	"github.com/nyarla/plugwith/network/proto"
	"github.com/nyarla/plugwith/network/transport"
)

type pwn305Env struct {
	bins           loopback.Binaries
	fixture        loopback.PluginFixture
	runDir         string
	pidFile        string
	daemon         *loopback.Process
	agent          *loopback.Process
	daemonAddr     string
	daemonURL      string
	pluginHostPort uint16
	ctlPort        uint16
}

func startPWN305Env(t *testing.T, fx loopback.PluginFixture) *pwn305Env {
	t.Helper()
	requireLoopbackEnvironment(t)
	bins := requireHarness(t)
	runDir := t.TempDir()
	pidFile := filepath.Join(runDir, "plugin-host.pid")
	wrapper := writePluginHostWrapper(t, bins.PluginHost, pidFile)
	ports, err := loopback.ReserveUDPPorts(2)
	if err != nil {
		t.Fatalf("reserve UDP ports: %v", err)
	}
	pluginHostPort, ctlPort := ports[0], ports[1]
	daemon, daemonAddr, daemonURL := startLoopbackDaemon(t, bins, runDir)
	agentProc := startLoopbackAgent(t, bins, runDir, daemonURL, "agent-poc", wrapper, []string{fx.Path}, pluginHostPort)
	waitAgentControlConnected(t, daemon, agentProc)
	return &pwn305Env{
		bins:           bins,
		fixture:        fx,
		runDir:         runDir,
		pidFile:        pidFile,
		daemon:         daemon,
		agent:          agentProc,
		daemonAddr:     daemonAddr,
		daemonURL:      daemonURL,
		pluginHostPort: pluginHostPort,
		ctlPort:        ctlPort,
	}
}

func (e *pwn305Env) newCtl(t *testing.T, opts ctl.Options) *ctl.Client {
	t.Helper()
	cfg := config.DefaultCtlConfig()
	cfg.DaemonURL = e.daemonURL
	cfg.NodeID = "ctl-pwn305"
	cfg.PluginPath = e.fixture.Path
	cfg.UDP = config.UDPConfig{BindHost: "127.0.0.1", PortMin: e.ctlPort, PortMax: e.ctlPort}
	if opts.RequestTimeout == 0 {
		opts.RequestTimeout = 3 * time.Second
	}
	if opts.ConnectTimeout == 0 {
		opts.ConnectTimeout = 3 * time.Second
	}
	if opts.CleanupTimeout == 0 {
		opts.CleanupTimeout = 3 * time.Second
	}
	c, err := ctl.Start(context.Background(), cfg, opts)
	if err != nil {
		t.Fatalf("ctl.Start: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func pwn305CreateInstance(t *testing.T, c *ctl.Client, fx loopback.PluginFixture, wantIn, wantOut int) *proto.InstanceInfo {
	t.Helper()
	if _, err := c.CreateSession(context.Background(), "pwn305"); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	info := createInstanceWithRetry(t, c, proto.PluginSelection{
		Format: proto.PluginFormat(fx.Format),
		Path:   fx.Path,
	}, &proto.InstanceTarget{NodeID: "agent-poc"})
	if info.Format != proto.PluginFormat(fx.Format) {
		t.Fatalf("InstanceInfo.Format = %q, want %q", info.Format, fx.Format)
	}
	if info.Ports.AudioIn != wantIn || info.Ports.AudioOut != wantOut {
		t.Fatalf("InstanceInfo ports = %+v, want audio %d/%d", info.Ports, wantIn, wantOut)
	}
	return info
}

func pwn305WaitPluginHostPID(t *testing.T, env *pwn305Env) int {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if pid := readPositivePID(env.pidFile); pid > 0 {
			return pid
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for plugin host PID file")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func pwn305RemoveConnection(t *testing.T, env *pwn305Env, c *ctl.Client, pluginHostPID int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := c.RemoveConnection(ctx); err != nil {
		t.Fatalf("RemoveConnection mid-stream: %v", err)
	}
	if c.ActiveStreamID() != 0 || c.Connection() != nil {
		t.Fatalf("connection state remained after remove: stream=%d connection=%+v", c.ActiveStreamID(), c.Connection())
	}
	if n, err := c.WriteAudio([]float32{1}); !errors.Is(err, ctl.ErrStreamClosed) || n != 0 {
		t.Fatalf("WriteAudio after mid-stream stop = (%d, %v), want ErrStreamClosed", n, err)
	}
	if n, err := c.ReadAudio(make([]float32, 1)); !errors.Is(err, ctl.ErrStreamClosed) || n != 0 {
		t.Fatalf("ReadAudio after mid-stream stop = (%d, %v), want ErrStreamClosed", n, err)
	}
	if err := loopback.WaitUDPPortFree(env.pluginHostPort, 3*time.Second); err != nil {
		t.Fatalf("plugin host UDP port remained bound after mid-stream stop: %v", err)
	}
	if err := loopback.WaitUDPPortFree(env.ctlPort, 3*time.Second); err != nil {
		t.Fatalf("control client UDP port remained bound after mid-stream stop: %v", err)
	}
	if !loopback.ProcessAlive(pluginHostPID) {
		t.Fatalf("plugin host %d exited after mid-stream stop", pluginHostPID)
	}
	if !env.daemon.Alive() || !env.agent.Alive() {
		t.Fatalf("daemon/agent exited after mid-stream stop: daemon=%v agent=%v", env.daemon.Alive(), env.agent.Alive())
	}
}

func pwn305AssertAgentCleanup(t *testing.T, env *pwn305Env, pluginHostPID int) {
	t.Helper()
	if err := loopback.WaitProcessGone(pluginHostPID, 3*time.Second); err != nil {
		t.Fatalf("plugin host process remained: %v", err)
	}
	if err := loopback.WaitProcessChild(env.agent.PID(), 0, 0, 3*time.Second); err != nil {
		t.Fatalf("agent child remained: %v", err)
	}
	if err := loopback.WaitUDPPortFree(env.pluginHostPort, 3*time.Second); err != nil {
		t.Fatalf("plugin host UDP port remained: %v", err)
	}
	if err := loopback.WaitUDPPortFree(env.ctlPort, 3*time.Second); err != nil {
		t.Fatalf("control client UDP port remained: %v", err)
	}
	if !env.daemon.Alive() || !env.agent.Alive() {
		t.Fatalf("daemon/agent exited prematurely: daemon=%v agent=%v", env.daemon.Alive(), env.agent.Alive())
	}
	assertRunDirEntries(t, env.runDir, "plugin-host.pid")
}

func pwn305TerminateEnv(t *testing.T, env *pwn305Env) {
	t.Helper()
	terminateLoopbackProcesses(t, env.agent, env.daemon)
	for name, pid := range map[string]int{"daemon": env.daemon.PID(), "agent": env.agent.PID()} {
		if err := loopback.WaitProcessGone(pid, 3*time.Second); err != nil {
			t.Fatalf("%s process remained after shutdown: %v", name, err)
		}
	}
	if !loopback.TCPAddressFree(env.daemonAddr) {
		t.Fatalf("daemon TCP address %s remained bound after shutdown", env.daemonAddr)
	}
	if err := loopback.WaitUDPPortFree(env.pluginHostPort, 3*time.Second); err != nil {
		t.Fatalf("plugin host UDP port remained after shutdown: %v", err)
	}
	if err := loopback.WaitUDPPortFree(env.ctlPort, 3*time.Second); err != nil {
		t.Fatalf("control client UDP port remained after shutdown: %v", err)
	}
	assertRunDirEntries(t, env.runDir, "plugin-host.pid")
}

func pwn305CloseSessionAndCleanup(t *testing.T, env *pwn305Env, c *ctl.Client, pluginHostPID int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := c.CloseSession(ctx, "pwn305 done"); err != nil {
		t.Fatalf("CloseSession: %v", err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("control client Close: %v", err)
	}
	pwn305AssertAgentCleanup(t, env, pluginHostPID)
	pwn305TerminateEnv(t, env)
}

func pwn305WaitOutputConstant(t *testing.T, c *ctl.Client, in, out int, frames uint16, input []float32, gain float64, timeout time.Duration) {
	t.Helper()
	expected := make([]float32, out)
	for ch := 0; ch < out; ch++ {
		var base float64
		switch {
		case in == 0:
			base = 0.25
		case ch < in:
			base = float64(input[ch])
		default:
			base = 0
		}
		expected[ch] = float32(base * gain)
	}
	stride := int(frames)
	dst := make([]float32, out*stride)
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		n, err := c.ReadAudio(dst)
		if err != nil {
			t.Fatalf("ReadAudio while waiting for output: %v", err)
		}
		if n == 0 {
			time.Sleep(time.Millisecond)
			continue
		}
		if n != stride {
			continue
		}
		match := true
		for ch := 0; ch < out && match; ch++ {
			for i := 0; i < stride; i++ {
				got := dst[ch*stride+i]
				if math.Abs(float64(got)-float64(expected[ch])) > 1e-5 {
					match = false
					break
				}
			}
		}
		if match {
			return
		}
	}
	t.Fatalf("timed out waiting for output %v; stats=%+v", expected, c.AudioStreamStats())
}

type pwn305MatrixCase struct {
	name       string
	format     loopback.FixtureFormat
	variant    string
	in, out    int
	frames     uint16
	paramID    string
	paramValue float64
	gain       float64
	input      []float32
}

func TestPWN305LoopbackFormatAsymmetricAndContinuousStreams(t *testing.T) {
	requireLoopbackEnvironment(t)
	clapMinus6DB := math.Pow(10, -6.0/20.0)
	cases := []pwn305MatrixCase{
		{
			name: "clap-2in-2out", format: loopback.FixtureFormatCLAP, variant: "gain",
			in: 2, out: 2, frames: 128, paramID: "id:1", paramValue: 0.35, gain: clapMinus6DB,
			input: []float32{1, -0.5},
		},
		{
			name: "vst3-2in-2out", format: loopback.FixtureFormatVST3, variant: "gain",
			in: 2, out: 2, frames: 128, paramID: "id:0", paramValue: 0.5, gain: 0.5,
			input: []float32{1, -0.5},
		},
		{
			name: "vst2-2in-2out", format: loopback.FixtureFormatVST2, variant: "plugin",
			in: 2, out: 2, frames: 128, paramID: "index:0", paramValue: 0.25, gain: 0.25,
			input: []float32{1, -0.5},
		},
		{
			name: "clap-asym-1in-2out-frames-144", format: loopback.FixtureFormatCLAP, variant: "gain-asym-1in-2out",
			in: 1, out: 2, frames: 144, paramID: "id:1", paramValue: 0.35, gain: clapMinus6DB,
			input: []float32{1},
		},
		{
			name: "clap-asym-2in-1out", format: loopback.FixtureFormatCLAP, variant: "gain-asym-2in-1out",
			in: 2, out: 1, frames: 128, paramID: "id:1", paramValue: 0.35, gain: clapMinus6DB,
			input: []float32{1, -0.5},
		},
		{
			name: "clap-generator-0in-2out", format: loopback.FixtureFormatCLAP, variant: "gain-asym-0in-2out",
			in: 0, out: 2, frames: 128, paramID: "id:1", paramValue: 0.35, gain: clapMinus6DB,
		},
		{
			name: "clap-sink-2in-0out", format: loopback.FixtureFormatCLAP, variant: "gain-asym-2in-0out",
			in: 2, out: 0, frames: 128, paramID: "id:1", paramValue: 0.35, gain: clapMinus6DB,
			input: []float32{1, -0.5},
		},
		{
			name: "vst3-asym-1in-2out", format: loopback.FixtureFormatVST3, variant: "gain-asym-1in-2out",
			in: 1, out: 2, frames: 128, paramID: "id:0", paramValue: 0.5, gain: 0.5,
			input: []float32{1},
		},
		{
			name: "vst2-asym-2in-1out", format: loopback.FixtureFormatVST2, variant: "plugin-asym-2in-1out",
			in: 2, out: 1, frames: 128, paramID: "index:0", paramValue: 0.25, gain: 0.25,
			input: []float32{1, -0.5},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx, err := loopback.BuildPluginFixture(tc.format, tc.variant)
			if err != nil {
				t.Fatalf("BuildPluginFixture: %v", err)
			}
			env := startPWN305Env(t, fx)
			c := env.newCtl(t, ctl.Options{})
			pwn305CreateInstance(t, c, fx, tc.in, tc.out)
			if _, err := c.SetParam(context.Background(), nil, tc.paramID, tc.paramValue); err != nil {
				t.Fatalf("SetParam(%s=%v): %v", tc.paramID, tc.paramValue, err)
			}
			streamCfg := ctl.StreamConfig{
				AudioIn:          uint16(tc.in),
				AudioOut:         uint16(tc.out),
				FramesPerPacket:  tc.frames,
				SampleRate:       fixture.SampleRate,
				InputRingFrames:  int(tc.frames) * 64,
				OutputRingFrames: int(tc.frames) * 64,
			}
			if _, err := c.CreateConnection(context.Background(), streamCfg); err != nil {
				t.Fatalf("CreateConnection: %v", err)
			}
			pluginHostPID := pwn305WaitPluginHostPID(t, env)
			if err := loopback.WaitUDPPortBound(env.pluginHostPort, 3*time.Second); err != nil {
				t.Fatalf("plugin host UDP port not bound while active: %v", err)
			}
			if err := loopback.WaitUDPPortBound(env.ctlPort, 3*time.Second); err != nil {
				t.Fatalf("control client UDP port not bound while active: %v", err)
			}
			if tc.in > 0 {
				const blocksToWrite = 16
				flat := make([]float32, tc.in*int(tc.frames)*blocksToWrite)
				stride := int(tc.frames) * blocksToWrite
				for ch := 0; ch < tc.in; ch++ {
					for i := 0; i < stride; i++ {
						flat[ch*stride+i] = float32(tc.input[ch])
					}
				}
				if n, err := c.WriteAudio(flat); err != nil || n != stride {
					t.Fatalf("WriteAudio = (%d, %v), want (%d, nil)", n, err, stride)
				}
			}
			if tc.out > 0 {
				pwn305WaitOutputConstant(t, c, tc.in, tc.out, tc.frames, tc.input, tc.gain, 3*time.Second)
				stats := c.AudioStreamStats()
				if (tc.in > 0 && stats.SentPackets == 0) ||
					(tc.in == 0 && stats.AcceptedPackets == 0) ||
					stats.SendErrors != 0 {
					t.Fatalf("stream stats = %+v, want direction traffic and no send errors", stats)
				}
			} else {
				if n, err := c.ReadAudio([]float32{1}); !errors.Is(err, ctl.ErrAudioStreamNoOutput) || n != 0 {
					t.Fatalf("outputless ReadAudio = (%d, %v), want ErrAudioStreamNoOutput", n, err)
				}
				deadline := time.Now().Add(3 * time.Second)
				for {
					stats := c.AudioStreamStats()
					if stats.SentPackets >= 4 && stats.SendErrors == 0 {
						break
					}
					if time.Now().After(deadline) {
						t.Fatalf("timed out waiting for outputless stream processing; stats=%+v", stats)
					}
					time.Sleep(2 * time.Millisecond)
				}
			}
			pwn305RemoveConnection(t, env, c, pluginHostPID)
			if got, err := c.GetParam(context.Background(), nil, tc.paramID); err != nil ||
				math.Abs(got.Value-tc.paramValue) > 1e-5 {
				t.Fatalf("GetParam after mid-stream stop = %+v, %v", got, err)
			}
			pwn305CloseSessionAndCleanup(t, env, c, pluginHostPID)
		})
	}
}

func TestPWN305LoopbackParameterChangeAffectsOutput(t *testing.T) {
	requireLoopbackEnvironment(t)
	cases := []struct {
		name        string
		format      loopback.FixtureFormat
		variant     string
		paramID     string
		firstValue  float64
		secondValue float64
		firstGain   float64
		secondGain  float64
	}{
		{
			name: "clap-generator", format: loopback.FixtureFormatCLAP, variant: "gain-asym-0in-2out",
			paramID: "id:1", firstValue: 0.25, secondValue: 0.5,
			firstGain: math.Pow(10, -10.0/20.0), secondGain: 1,
		},
		{
			name: "vst3-generator", format: loopback.FixtureFormatVST3, variant: "gain-asym-0in-2out",
			paramID: "id:0", firstValue: 0.25, secondValue: 0.5,
			firstGain: 0.25, secondGain: 0.5,
		},
		{
			name: "vst2-generator", format: loopback.FixtureFormatVST2, variant: "plugin-asym-0in-2out",
			paramID: "index:0", firstValue: 0.25, secondValue: 0.5,
			firstGain: 0.25, secondGain: 0.5,
		},
	}
	const frames = uint16(128)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx, err := loopback.BuildPluginFixture(tc.format, tc.variant)
			if err != nil {
				t.Fatalf("BuildPluginFixture: %v", err)
			}
			env := startPWN305Env(t, fx)
			c := env.newCtl(t, ctl.Options{})
			pwn305CreateInstance(t, c, fx, 0, 2)
			if _, err := c.SetParam(context.Background(), nil, tc.paramID, tc.firstValue); err != nil {
				t.Fatalf("SetParam first: %v", err)
			}
			if _, err := c.CreateConnection(context.Background(), ctl.StreamConfig{
				AudioIn:          0,
				AudioOut:         2,
				FramesPerPacket:  frames,
				SampleRate:       fixture.SampleRate,
				OutputRingFrames: int(frames) * 64,
			}); err != nil {
				t.Fatalf("CreateConnection: %v", err)
			}
			pluginHostPID := pwn305WaitPluginHostPID(t, env)
			pwn305WaitOutputConstant(t, c, 0, 2, frames, nil, tc.firstGain, 3*time.Second)
			set, err := c.SetParam(context.Background(), nil, tc.paramID, tc.secondValue)
			if err != nil {
				t.Fatalf("SetParam second: %v", err)
			}
			if math.Abs(set.Value-tc.secondValue) > 1e-5 {
				t.Fatalf("SetParam second returned %+v, want value %v", set, tc.secondValue)
			}
			pwn305WaitOutputConstant(t, c, 0, 2, frames, nil, tc.secondGain, 3*time.Second)
			pwn305RemoveConnection(t, env, c, pluginHostPID)
			pwn305CloseSessionAndCleanup(t, env, c, pluginHostPID)
		})
	}
}

func pwn305ContainsGolden(captured [][]float32, golden []float32, frames, channels int) bool {
	if len(captured) != channels || len(golden) != channels*frames {
		return false
	}
	for start := 0; start+frames <= len(captured[0]); start++ {
		match := true
		for ch := 0; ch < channels && match; ch++ {
			for i := 0; i < frames; i++ {
				got := float64(captured[ch][start+i])
				want := float64(golden[ch*frames+i])
				if math.Abs(got-want) > float64(fixture.Tolerance) {
					match = false
					break
				}
			}
		}
		if match {
			return true
		}
	}
	return false
}

func TestPWN305LoopbackGainGoldenThroughGenericStream(t *testing.T) {
	requireLoopbackEnvironment(t)
	fx, err := loopback.BuildPluginFixture(loopback.FixtureFormatCLAP, "gain")
	if err != nil {
		t.Fatalf("BuildPluginFixture: %v", err)
	}
	golden, err := fixture.LoadGolden()
	if err != nil {
		t.Fatalf("LoadGolden: %v", err)
	}
	env := startPWN305Env(t, fx)
	c := env.newCtl(t, ctl.Options{})
	pwn305CreateInstance(t, c, fx, fixture.Channels, fixture.Channels)
	if _, err := c.SetParam(context.Background(), nil, "id:1", 0.35); err != nil {
		t.Fatalf("SetParam: %v", err)
	}
	if _, err := c.CreateConnection(context.Background(), ctl.StreamConfig{
		AudioIn:          uint16(fixture.Channels),
		AudioOut:         uint16(fixture.Channels),
		FramesPerPacket:  uint16(fixture.FramesPerPacket),
		SampleRate:       fixture.SampleRate,
		InputRingFrames:  2048,
		OutputRingFrames: 16384,
	}); err != nil {
		t.Fatalf("CreateConnection: %v", err)
	}
	pluginHostPID := pwn305WaitPluginHostPID(t, env)
	input := fixture.InputSamples()
	if n, err := c.WriteAudio(input); err != nil || n != fixture.Frames {
		t.Fatalf("WriteAudio = (%d, %v), want (%d, nil)", n, err, fixture.Frames)
	}
	captured := make([][]float32, fixture.Channels)
	dst := make([]float32, fixture.Channels*fixture.FramesPerPacket)
	deadline := time.Now().Add(3 * time.Second)
	found := false
	for time.Now().Before(deadline) {
		n, err := c.ReadAudio(dst)
		if err != nil {
			t.Fatalf("ReadAudio: %v", err)
		}
		if n == 0 {
			time.Sleep(time.Millisecond)
			continue
		}
		if n != fixture.FramesPerPacket {
			continue
		}
		for ch := 0; ch < fixture.Channels; ch++ {
			start := ch * fixture.FramesPerPacket
			captured[ch] = append(captured[ch], dst[start:start+fixture.FramesPerPacket]...)
		}
		if pwn305ContainsGolden(captured, golden.Samples, fixture.Frames, fixture.Channels) {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("generic stream output did not contain golden frames (captured %d frames, stats=%+v)",
			len(captured[0]), c.AudioStreamStats())
	}
	if stats := c.AudioStreamStats(); stats.AcceptedPackets < fixture.Blocks || stats.SendErrors != 0 {
		t.Fatalf("generic stream stats = %+v, want at least %d accepted packets and no send errors",
			stats, fixture.Blocks)
	}
	pwn305RemoveConnection(t, env, c, pluginHostPID)
	pwn305CloseSessionAndCleanup(t, env, c, pluginHostPID)
}

type pwn305RawCtl struct {
	conn   *transport.Conn
	udp    *net.UDPConn
	nodeID string
}

func pwn305RawRequest(t *testing.T, conn *transport.Conn, typ proto.MessageType, sessionID string, payload any) *proto.Message {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	msg, err := conn.Request(ctx, typ, sessionID, payload)
	if err != nil {
		t.Fatalf("%s: %v", typ, err)
	}
	return msg
}

func pwn305StartRawCtl(t *testing.T, env *pwn305Env) *pwn305RawCtl {
	t.Helper()
	udp, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: int(env.ctlPort)})
	if err != nil {
		t.Fatalf("bind control client UDP port %d: %v", env.ctlPort, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := transport.Dial(ctx, env.daemonURL, transport.ClientOptions{
		Handler: func(_ context.Context, req *proto.Message) (any, *proto.Error) {
			switch req.Type {
			case proto.TypeStreamStart:
				payload, _ := req.Payload.(*proto.StreamStart)
				if payload == nil {
					return nil, &proto.Error{Code: proto.ErrorCodeInvalidMessage, Message: "stream.start payload is required"}
				}
				return &proto.StreamStartResult{StreamID: payload.StreamID, State: proto.StreamStarted}, nil
			case proto.TypeStreamClose:
				payload, _ := req.Payload.(*proto.StreamClose)
				if payload == nil {
					return nil, &proto.Error{Code: proto.ErrorCodeInvalidMessage, Message: "stream.close payload is required"}
				}
				return &proto.StreamCloseResult{StreamID: payload.StreamID, State: proto.StreamStopped}, nil
			default:
				return nil, &proto.Error{Code: proto.ErrorCodeUnsupportedMessage, Message: "unsupported"}
			}
		},
	})
	if err != nil {
		_ = udp.Close()
		t.Fatalf("dial daemon: %v", err)
	}
	raw := &pwn305RawCtl{conn: conn, udp: udp}
	msg := pwn305RawRequest(t, conn, proto.TypeHello, "", &proto.Hello{
		Role:        proto.RoleCtl,
		Name:        "ctl-pwn305-raw",
		UDPEndpoint: &proto.UDPEndpoint{Host: "127.0.0.1", Port: env.ctlPort},
	})
	welcome, ok := msg.Result.(*proto.Welcome)
	if !ok || welcome == nil || welcome.NodeID == "" {
		_ = conn.Close()
		_ = udp.Close()
		t.Fatalf("hello result = %#v", msg.Result)
	}
	raw.nodeID = welcome.NodeID
	return raw
}

func (r *pwn305RawCtl) close() {
	if r == nil {
		return
	}
	if r.conn != nil {
		_ = r.conn.Close()
	}
	if r.udp != nil {
		_ = r.udp.Close()
	}
}

func pwn305RawCreateInstance(t *testing.T, raw *pwn305RawCtl, sessionID string, fx loopback.PluginFixture) *proto.InstanceInfo {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var lastErr error
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		msg, err := raw.conn.Request(ctx, proto.TypeInstanceCreate, sessionID, &proto.InstanceCreate{
			Plugin: proto.PluginSelection{Format: proto.PluginFormat(fx.Format), Path: fx.Path},
			Target: &proto.InstanceTarget{NodeID: "agent-poc"},
		})
		cancel()
		if err == nil {
			info, ok := msg.Result.(*proto.InstanceInfo)
			if !ok || info == nil {
				t.Fatalf("instance.create result = %#v", msg.Result)
			}
			return info
		}
		lastErr = err
		var perr *proto.Error
		if errors.As(err, &perr) && perr != nil && perr.Code == proto.ErrorCodeNodeUnavailable && time.Now().Before(deadline) {
			time.Sleep(2 * time.Millisecond)
			continue
		}
		t.Fatalf("instance.create: %v", lastErr)
	}
}

func pwn305EncodeStreamBlock(t *testing.T, codec *audio.Codec, streamID uint64, frames uint16, sequence uint32, samplePos uint64, samples []float32) []byte {
	t.Helper()
	data, err := codec.EncodeAudio(audio.AudioPacket{
		StreamID:  streamID,
		Sequence:  sequence,
		SamplePos: samplePos,
		Frames:    frames,
		Samples:   samples,
	})
	if err != nil {
		t.Fatalf("EncodeAudio seq=%d samplePos=%d: %v", sequence, samplePos, err)
	}
	return data
}

func pwn305ReadPacket(t *testing.T, udp *net.UDPConn, codec *audio.Codec, streamID uint64, timeout time.Duration) audio.AudioPacket {
	t.Helper()
	if err := udp.SetReadDeadline(time.Now().Add(timeout)); err != nil {
		t.Fatalf("SetReadDeadline: %v", err)
	}
	buf := make([]byte, audio.MaxPacketSize+64)
	n, _, err := udp.ReadFromUDP(buf)
	if err != nil {
		t.Fatalf("read stream output: %v", err)
	}
	packet, err := codec.DecodeAudio(buf[:n], streamID)
	if err != nil {
		t.Fatalf("DecodeAudio output: %v", err)
	}
	return packet
}

func TestPWN305LoopbackInvalidDuplicateReorderMissingPackets(t *testing.T) {
	requireLoopbackEnvironment(t)
	fx, err := loopback.BuildPluginFixture(loopback.FixtureFormatCLAP, "gain")
	if err != nil {
		t.Fatalf("BuildPluginFixture: %v", err)
	}
	golden, err := fixture.LoadGolden()
	if err != nil {
		t.Fatalf("LoadGolden: %v", err)
	}
	env := startPWN305Env(t, fx)
	raw := pwn305StartRawCtl(t, env)
	defer raw.close()
	session := pwn305RawRequest(t, raw.conn, proto.TypeSessionCreate, "", &proto.SessionCreate{
		SampleRate: fixture.SampleRate,
		Name:       "pwn305-packets",
	}).Result.(*proto.SessionCreated)
	info := pwn305RawCreateInstance(t, raw, session.SessionID, fx)
	if info.Ports.AudioIn != 2 || info.Ports.AudioOut != 2 {
		t.Fatalf("instance ports = %+v, want 2/2", info.Ports)
	}
	paramMsg := pwn305RawRequest(t, raw.conn, proto.TypeParamSet, session.SessionID, &proto.ParamSet{
		InstanceID: info.InstanceID, ParameterID: "id:1", Value: 0.35,
	})
	if _, ok := paramMsg.Result.(*proto.ParamValue); !ok {
		t.Fatalf("param.set result = %#v, want *proto.ParamValue", paramMsg.Result)
	}
	connInfo := pwn305RawRequest(t, raw.conn, proto.TypeConnectionCreate, session.SessionID, &proto.ConnectionCreate{
		Source:          proto.EndpointRef{NodeID: raw.nodeID},
		Destination:     proto.EndpointRef{InstanceID: info.InstanceID},
		Media:           proto.MediaAudio,
		SampleRate:      fixture.SampleRate,
		FramesPerPacket: uint16(fixture.FramesPerPacket),
	}).Result.(*proto.ConnectionInfo)
	pluginHostPID := pwn305WaitPluginHostPID(t, env)
	pluginAddr := &net.UDPAddr{
		IP:   net.ParseIP(info.UDPEndpoint.Host),
		Port: int(info.UDPEndpoint.Port),
	}
	codec := audio.DefaultCodec()
	const frames = uint16(fixture.FramesPerPacket)
	block := func(block int, valueOverride *float32) []float32 {
		if valueOverride != nil {
			samples := make([]float32, fixture.Channels*fixture.FramesPerPacket)
			for i := range samples {
				samples[i] = *valueOverride
			}
			return samples
		}
		samples, err := fixture.InputBlock(block % fixture.Blocks)
		if err != nil {
			t.Fatalf("InputBlock: %v", err)
		}
		return samples
	}

	// A valid packet from an unannounced source must be dropped.
	rogue, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("bind rogue UDP peer: %v", err)
	}
	rogueValue := float32(0.75)
	roguePacket := pwn305EncodeStreamBlock(t, codec, connInfo.StreamID, frames, 0, 0,
		block(0, &rogueValue))
	if _, err := rogue.WriteToUDP(roguePacket, pluginAddr); err != nil {
		_ = rogue.Close()
		t.Fatalf("write rogue packet: %v", err)
	}
	_ = rogue.Close()

	// Malformed payload and unknown-stream packet must not disturb the stream.
	if _, err := raw.udp.WriteToUDP([]byte("not an audio packet"), pluginAddr); err != nil {
		t.Fatalf("write malformed packet: %v", err)
	}
	wrongStreamPacket := pwn305EncodeStreamBlock(t, codec, connInfo.StreamID+100, frames, 0, 0, block(0, &rogueValue))
	if _, err := raw.udp.WriteToUDP(wrongStreamPacket, pluginAddr); err != nil {
		t.Fatalf("write unknown-stream packet: %v", err)
	}

	// Reordered initial blocks, a duplicate, and a gap (blocks 4/5 missing)
	// with block 6 queued ahead of the pump.
	sendBlock := func(seq uint32, samples []float32) {
		packet := pwn305EncodeStreamBlock(t, codec, connInfo.StreamID, frames, seq, uint64(seq)*uint64(frames), samples)
		if _, err := raw.udp.WriteToUDP(packet, pluginAddr); err != nil {
			t.Fatalf("write input block %d: %v", seq, err)
		}
	}
	sendBlock(2, block(2, nil))
	sendBlock(0, block(0, nil))
	sendBlock(1, block(1, nil))
	sendBlock(2, block(2, nil))
	sendBlock(3, block(3, nil))
	const gapBlock = 6
	gapValue := float32(0.5)
	sendBlock(gapBlock, block(gapBlock, &gapValue))

	for seq := uint32(0); seq <= gapBlock; seq++ {
		packet := pwn305ReadPacket(t, raw.udp, codec, connInfo.StreamID, 3*time.Second)
		if packet.Sequence != seq || packet.SamplePos != uint64(seq)*uint64(frames) || packet.Frames != frames {
			t.Fatalf("output %d header = %+v, want seq=%d samplePos=%d frames=%d",
				seq, packet, seq, uint64(seq)*uint64(frames), frames)
		}
		switch {
		case seq < 4:
			want, err := golden.Block(int(seq))
			if err != nil {
				t.Fatalf("golden.Block(%d): %v", seq, err)
			}
			if err := fixture.CompareSamples(packet.Samples, want); err != nil {
				t.Fatalf("output block %d: %v", seq, err)
			}
		case seq == 4 || seq == 5:
			if packet.Flags&audio.FlagSilence == 0 || packet.Flags&audio.FlagDiscontinuity == 0 {
				t.Fatalf("missing block %d flags = %v, want silence|discontinuity", seq, packet.Flags)
			}
			for i, sample := range packet.Samples {
				if sample != 0 {
					t.Fatalf("missing block %d sample[%d] = %v, want 0", seq, i, sample)
				}
			}
		default:
			wantValue := float32(float64(gapValue) * math.Pow(10, -6.0/20.0))
			for i, sample := range packet.Samples {
				if math.Abs(float64(sample-wantValue)) > 1e-5 {
					t.Fatalf("block %d sample[%d] = %v, want %v", seq, i, sample, wantValue)
				}
			}
		}
	}

	// A stale duplicate of block 0 must be discarded; the continuous pump
	// emits a later silent block rather than replaying it.
	sendBlock(0, block(0, nil))
	next := pwn305ReadPacket(t, raw.udp, codec, connInfo.StreamID, 3*time.Second)
	if next.Sequence <= gapBlock || next.SamplePos != uint64(next.Sequence)*uint64(frames) {
		t.Fatalf("output after stale packet = %+v, want continuous sequence > %d", next, gapBlock)
	}
	if next.Flags&audio.FlagSilence == 0 {
		t.Fatalf("output after stale packet flags = %v, want silence", next.Flags)
	}
	for i, sample := range next.Samples {
		if sample != 0 {
			t.Fatalf("output after stale packet sample[%d] = %v, want 0", i, sample)
		}
	}

	pwn305RawRequest(t, raw.conn, proto.TypeConnectionRemove, session.SessionID, &proto.ConnectionRemove{ConnectionID: connInfo.ConnectionID})
	pwn305RawRequest(t, raw.conn, proto.TypeInstanceDestroy, session.SessionID, &proto.InstanceDestroy{InstanceID: info.InstanceID})
	pwn305RawRequest(t, raw.conn, proto.TypeSessionClose, session.SessionID, &proto.SessionClose{Reason: "pwn305 done"})
	raw.close()
	pwn305AssertAgentCleanup(t, env, pluginHostPID)
	pwn305TerminateEnv(t, env)
}

func TestPWN305LoopbackClientDisconnectCleansUpActiveStream(t *testing.T) {
	requireLoopbackEnvironment(t)
	fx, err := loopback.BuildPluginFixture(loopback.FixtureFormatCLAP, "gain")
	if err != nil {
		t.Fatalf("BuildPluginFixture: %v", err)
	}
	env := startPWN305Env(t, fx)
	raw := pwn305StartRawCtl(t, env)
	session := pwn305RawRequest(t, raw.conn, proto.TypeSessionCreate, "", &proto.SessionCreate{
		SampleRate: fixture.SampleRate,
		Name:       "pwn305-disconnect",
	}).Result.(*proto.SessionCreated)
	info := pwn305RawCreateInstance(t, raw, session.SessionID, fx)
	_ = pwn305RawRequest(t, raw.conn, proto.TypeConnectionCreate, session.SessionID, &proto.ConnectionCreate{
		Source:          proto.EndpointRef{NodeID: raw.nodeID},
		Destination:     proto.EndpointRef{InstanceID: info.InstanceID},
		Media:           proto.MediaAudio,
		SampleRate:      fixture.SampleRate,
		FramesPerPacket: uint16(fixture.FramesPerPacket),
	})
	pluginHostPID := pwn305WaitPluginHostPID(t, env)
	if err := loopback.WaitUDPPortBound(env.pluginHostPort, 3*time.Second); err != nil {
		t.Fatalf("plugin host UDP port not bound before disconnect: %v", err)
	}
	// Abruptly close both the control connection and UDP socket without
	// sending connection.remove/session.close.
	_ = raw.udp.Close()
	_ = raw.conn.Close()
	if err := loopback.WaitProcessGone(pluginHostPID, 5*time.Second); err != nil {
		t.Fatalf("plugin host remained after client disconnect: %v", err)
	}
	pwn305AssertAgentCleanup(t, env, pluginHostPID)
	pwn305TerminateEnv(t, env)
}

func TestPWN305LoopbackGenericStreamPluginHostCrash(t *testing.T) {
	requireLoopbackEnvironment(t)
	fx, err := loopback.BuildPluginFixture(loopback.FixtureFormatCLAP, "gain")
	if err != nil {
		t.Fatalf("BuildPluginFixture: %v", err)
	}
	env := startPWN305Env(t, fx)
	events := make(chan *proto.Message, 32)
	c := env.newCtl(t, ctl.Options{
		Events: func(msg *proto.Message) {
			select {
			case events <- msg:
			default:
			}
		},
	})
	info := pwn305CreateInstance(t, c, fx, 2, 2)
	connInfo, err := c.CreateConnection(context.Background(), ctl.StreamConfig{
		AudioIn:         2,
		AudioOut:        2,
		FramesPerPacket: uint16(fixture.FramesPerPacket),
		SampleRate:      fixture.SampleRate,
	})
	if err != nil {
		t.Fatalf("CreateConnection: %v", err)
	}
	pluginHostPID := pwn305WaitPluginHostPID(t, env)
	if err := loopback.WaitUDPPortBound(env.pluginHostPort, 3*time.Second); err != nil {
		t.Fatalf("plugin host UDP port not bound before crash: %v", err)
	}
	if err := syscall.Kill(pluginHostPID, syscall.SIGKILL); err != nil {
		t.Fatalf("kill plugin host %d: %v", pluginHostPID, err)
	}

	var streamFailed *proto.EventStreamState
	var instanceLost *proto.EventInstanceLost
	var failure error
	eventDeadline := time.After(5 * time.Second)
	for streamFailed == nil || instanceLost == nil || failure == nil {
		select {
		case msg := <-events:
			if msg == nil {
				continue
			}
			switch msg.Type {
			case proto.TypeEventStreamState:
				if payload, ok := msg.Payload.(*proto.EventStreamState); ok && payload != nil &&
					payload.StreamID == connInfo.StreamID && payload.State == proto.StreamFailed {
					streamFailed = payload
				}
			case proto.TypeEventInstanceLost:
				if payload, ok := msg.Payload.(*proto.EventInstanceLost); ok && payload != nil &&
					payload.InstanceID == info.InstanceID {
					instanceLost = payload
				}
			}
		case err := <-c.Failures():
			failure = err
		case <-eventDeadline:
			t.Fatalf("timed out waiting for crash events: stream=%v instance=%v failure=%v",
				streamFailed, instanceLost, failure)
		}
	}
	if streamFailed.Error == nil || streamFailed.Error.Code != proto.ErrorCodeNodeUnavailable {
		t.Fatalf("event.stream_state error = %#v, want node_unavailable", streamFailed.Error)
	}
	if instanceLost.Code != proto.ErrorCodeNodeUnavailable || strings.TrimSpace(instanceLost.Message) == "" {
		t.Fatalf("event.instance_lost = %#v, want node_unavailable with message", instanceLost)
	}
	var failureErr *proto.Error
	if !errors.As(failure, &failureErr) || failureErr == nil || failureErr.Code != proto.ErrorCodeNodeUnavailable {
		t.Fatalf("control client failure = %v, want node_unavailable", failure)
	}
	if err := loopback.WaitFor("control client stream cleared after crash", 3*time.Second, func() bool {
		return c.ActiveStreamID() == 0
	}); err != nil {
		t.Fatalf("control client stream after crash: %v", err)
	}
	if err := c.Cleanup(); err != nil {
		t.Fatalf("control client cleanup after crash: %v", err)
	}
	if c.SessionID() != "" || c.Instance() != nil || c.Connection() != nil || c.ActiveStreamID() != 0 {
		t.Fatalf("control client state remained after cleanup: session=%q instance=%v connection=%v stream=%d",
			c.SessionID(), c.Instance(), c.Connection(), c.ActiveStreamID())
	}
	if err := c.Close(); err != nil {
		t.Fatalf("control client close after crash: %v", err)
	}
	pwn305AssertAgentCleanup(t, env, pluginHostPID)
	pwn305TerminateEnv(t, env)
}
