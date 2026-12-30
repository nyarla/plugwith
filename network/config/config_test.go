package config

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestDefaultConfigs(t *testing.T) {
	if DefaultControlPath != "/v1/control" {
		t.Fatalf("DefaultControlPath = %q", DefaultControlPath)
	}
	if DefaultDaemonListenAddr != "127.0.0.1:7070" {
		t.Fatalf("DefaultDaemonListenAddr = %q", DefaultDaemonListenAddr)
	}
	if DefaultDaemonURL != "ws://127.0.0.1:7070/v1/control" {
		t.Fatalf("DefaultDaemonURL = %q", DefaultDaemonURL)
	}
	wantAudio := AudioConfig{SampleRate: 48000, Channels: 2, FramesPerPacket: 128}
	if got := DefaultAudioConfig(); got != wantAudio {
		t.Fatalf("DefaultAudioConfig() = %+v, want %+v", got, wantAudio)
	}
	if DefaultSampleRate != 48000 || DefaultChannels != 2 || DefaultFramesPerPacket != 128 {
		t.Fatalf("audio defaults = %d/%d/%d", DefaultSampleRate, DefaultChannels, DefaultFramesPerPacket)
	}
	wantPluginHostUDP := UDPConfig{BindHost: "127.0.0.1", PortMin: 20000, PortMax: 20099}
	if got := DefaultPluginHostUDPConfig(); got != wantPluginHostUDP {
		t.Fatalf("DefaultPluginHostUDPConfig() = %+v, want %+v", got, wantPluginHostUDP)
	}
	wantCtlUDP := UDPConfig{BindHost: "127.0.0.1", PortMin: 20100, PortMax: 20199}
	if got := DefaultCtlUDPConfig(); got != wantCtlUDP {
		t.Fatalf("DefaultCtlUDPConfig() = %+v, want %+v", got, wantCtlUDP)
	}

	daemon := DefaultDaemonConfig()
	if daemon.ListenAddr != DefaultDaemonListenAddr || daemon.Audio != wantAudio {
		t.Fatalf("DefaultDaemonConfig() = %+v", daemon)
	}
	if err := daemon.Validate(); err != nil {
		t.Fatalf("DefaultDaemonConfig().Validate() = %v", err)
	}

	agent := DefaultAgentConfig()
	if agent.DaemonURL != DefaultDaemonURL || agent.NodeID != DefaultAgentNodeID ||
		agent.PluginHostPath != DefaultPluginHostPath || agent.UDP != wantPluginHostUDP ||
		agent.Audio != wantAudio || len(agent.PluginPaths) != 0 {
		t.Fatalf("DefaultAgentConfig() = %+v", agent)
	}
	if err := agent.Validate(); !errors.Is(err, ErrMissingField) {
		t.Fatalf("DefaultAgentConfig().Validate() = %v, want ErrMissingField", err)
	}
	agent.PluginPaths = []string{"/plugins/gain.so"}
	if err := agent.Validate(); err != nil {
		t.Fatalf("agent with plugin Validate() = %v", err)
	}

	pluginHost := DefaultPluginHostConfig()
	if pluginHost.PluginPath != "" || pluginHost.UDP != wantPluginHostUDP || pluginHost.Audio != wantAudio {
		t.Fatalf("DefaultPluginHostConfig() = %+v", pluginHost)
	}
	if err := pluginHost.Validate(); !errors.Is(err, ErrMissingField) {
		t.Fatalf("DefaultPluginHostConfig().Validate() = %v, want ErrMissingField", err)
	}
	pluginHost.PluginPath = "/plugins/gain.so"
	if err := pluginHost.Validate(); err != nil {
		t.Fatalf("pluginHost with plugin Validate() = %v", err)
	}

	ctl := DefaultCtlConfig()
	if ctl.DaemonURL != DefaultDaemonURL || ctl.NodeID != DefaultCtlNodeID ||
		ctl.UDP != wantCtlUDP || ctl.Audio != wantAudio {
		t.Fatalf("DefaultCtlConfig() = %+v", ctl)
	}
	if err := ctl.Validate(); err != nil {
		t.Fatalf("DefaultCtlConfig().Validate() = %v", err)
	}
}

func TestAudioConfigValidate(t *testing.T) {
	valid := []AudioConfig{
		DefaultAudioConfig(),
		{SampleRate: 44100, Channels: 1, FramesPerPacket: 64},
		{SampleRate: 48000, Channels: 2, FramesPerPacket: 146},
	}
	for _, cfg := range valid {
		if err := cfg.Validate(); err != nil {
			t.Errorf("AudioConfig%+v.Validate() = %v", cfg, err)
		}
	}

	invalid := []AudioConfig{
		{SampleRate: 0, Channels: 2, FramesPerPacket: 128},
		{SampleRate: 48000, Channels: 0, FramesPerPacket: 128},
		{SampleRate: 48000, Channels: 2, FramesPerPacket: 0},
		{SampleRate: 48000, Channels: 2, FramesPerPacket: 147},
		{SampleRate: 48000, Channels: 65535, FramesPerPacket: 65535},
	}
	for _, cfg := range invalid {
		if err := cfg.Validate(); !errors.Is(err, ErrInvalidAudio) {
			t.Errorf("AudioConfig%+v.Validate() = %v, want ErrInvalidAudio", cfg, err)
		}
	}
}

func TestUDPConfigValidate(t *testing.T) {
	valid := []UDPConfig{
		DefaultPluginHostUDPConfig(),
		DefaultCtlUDPConfig(),
		{BindHost: "127.0.0.1", PortMin: 20000, PortMax: 20000},
		{BindHost: "::1", PortMin: 30000, PortMax: 30010},
		{BindHost: "localhost", PortMin: 30000, PortMax: 30010},
		{BindHost: "0.0.0.0", PortMin: 1, PortMax: 65535},
	}
	for _, cfg := range valid {
		if err := cfg.Validate(); err != nil {
			t.Errorf("UDPConfig%+v.Validate() = %v", cfg, err)
		}
	}

	tests := []struct {
		name string
		cfg  UDPConfig
		want error
	}{
		{name: "empty host", cfg: UDPConfig{BindHost: "", PortMin: 20000, PortMax: 20010}, want: ErrMissingField},
		{name: "whitespace host", cfg: UDPConfig{BindHost: "   ", PortMin: 20000, PortMax: 20010}, want: ErrMissingField},
		{name: "host trailing space", cfg: UDPConfig{BindHost: "127.0.0.1 ", PortMin: 20000, PortMax: 20010}, want: ErrInvalidAddress},
		{name: "host NUL", cfg: UDPConfig{BindHost: "127.0.0.1\x00", PortMin: 20000, PortMax: 20010}, want: ErrInvalidAddress},
		{name: "host newline", cfg: UDPConfig{BindHost: "127.0.0.1\n", PortMin: 20000, PortMax: 20010}, want: ErrInvalidAddress},
		{name: "unresolvable host", cfg: UDPConfig{BindHost: "bad host", PortMin: 20000, PortMax: 20010}, want: ErrInvalidAddress},
		{name: "min zero", cfg: UDPConfig{BindHost: "127.0.0.1", PortMin: 0, PortMax: 20010}, want: ErrInvalidPortRange},
		{name: "max zero", cfg: UDPConfig{BindHost: "127.0.0.1", PortMin: 20000, PortMax: 0}, want: ErrInvalidPortRange},
		{name: "reversed range", cfg: UDPConfig{BindHost: "127.0.0.1", PortMin: 20011, PortMax: 20010}, want: ErrInvalidPortRange},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.cfg.Validate(); !errors.Is(err, tt.want) {
				t.Fatalf("Validate() = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestDaemonConfigValidate(t *testing.T) {
	valid := []DaemonConfig{
		DefaultDaemonConfig(),
		{ListenAddr: "[::1]:8080", Audio: DefaultAudioConfig()},
		{ListenAddr: "localhost:7070", Audio: DefaultAudioConfig()},
		{ListenAddr: "0.0.0.0:7070", Audio: DefaultAudioConfig()},
	}
	for _, cfg := range valid {
		if err := cfg.Validate(); err != nil {
			t.Errorf("DaemonConfig%+v.Validate() = %v", cfg, err)
		}
	}

	tests := []struct {
		name string
		cfg  DaemonConfig
		want error
	}{
		{name: "empty listen", cfg: DaemonConfig{Audio: DefaultAudioConfig()}, want: ErrMissingField},
		{name: "whitespace listen", cfg: DaemonConfig{ListenAddr: "  ", Audio: DefaultAudioConfig()}, want: ErrMissingField},
		{name: "leading whitespace", cfg: DaemonConfig{ListenAddr: " 127.0.0.1:7070", Audio: DefaultAudioConfig()}, want: ErrInvalidAddress},
		{name: "missing port", cfg: DaemonConfig{ListenAddr: "127.0.0.1", Audio: DefaultAudioConfig()}, want: ErrInvalidAddress},
		{name: "empty host", cfg: DaemonConfig{ListenAddr: ":7070", Audio: DefaultAudioConfig()}, want: ErrInvalidAddress},
		{name: "port zero", cfg: DaemonConfig{ListenAddr: "127.0.0.1:0", Audio: DefaultAudioConfig()}, want: ErrInvalidAddress},
		{name: "port too high", cfg: DaemonConfig{ListenAddr: "127.0.0.1:65536", Audio: DefaultAudioConfig()}, want: ErrInvalidAddress},
		{name: "nonnumeric port", cfg: DaemonConfig{ListenAddr: "127.0.0.1:http", Audio: DefaultAudioConfig()}, want: ErrInvalidAddress},
		{name: "unresolvable host", cfg: DaemonConfig{ListenAddr: "bad host:7070", Audio: DefaultAudioConfig()}, want: ErrInvalidAddress},
		{name: "invalid audio", cfg: DaemonConfig{ListenAddr: "127.0.0.1:7070", Audio: AudioConfig{SampleRate: 0, Channels: 2, FramesPerPacket: 128}}, want: ErrInvalidAudio},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.cfg.Validate(); !errors.Is(err, tt.want) {
				t.Fatalf("Validate() = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestControlURLValidation(t *testing.T) {
	agent := func(raw string) error {
		cfg := DefaultAgentConfig()
		cfg.DaemonURL = raw
		cfg.PluginPaths = []string{"/plugins/gain.so"}
		return cfg.Validate()
	}
	ctl := func(raw string) error {
		cfg := DefaultCtlConfig()
		cfg.DaemonURL = raw
		return cfg.Validate()
	}
	valid := []string{
		"ws://127.0.0.1:7070/v1/control",
		"wss://localhost:443/v1/control",
		"ws://[::1]:7070/v1/control",
	}
	for _, raw := range valid {
		if err := agent(raw); err != nil {
			t.Errorf("agent URL %q: %v", raw, err)
		}
		if err := ctl(raw); err != nil {
			t.Errorf("ctl URL %q: %v", raw, err)
		}
	}

	tests := []struct {
		name string
		raw  string
		want error
	}{
		{name: "empty", raw: "", want: ErrMissingField},
		{name: "whitespace", raw: "  ", want: ErrMissingField},
		{name: "leading space", raw: " ws://127.0.0.1:7070/v1/control", want: ErrInvalidAddress},
		{name: "http scheme", raw: "http://127.0.0.1:7070/v1/control", want: ErrInvalidAddress},
		{name: "missing scheme", raw: "127.0.0.1:7070/v1/control", want: ErrInvalidAddress},
		{name: "missing host", raw: "ws:///v1/control", want: ErrInvalidAddress},
		{name: "missing port", raw: "ws://127.0.0.1/v1/control", want: ErrInvalidAddress},
		{name: "port zero", raw: "ws://127.0.0.1:0/v1/control", want: ErrInvalidAddress},
		{name: "port too high", raw: "ws://127.0.0.1:70000/v1/control", want: ErrInvalidAddress},
		{name: "wrong path", raw: "ws://127.0.0.1:7070/control", want: ErrInvalidAddress},
		{name: "missing path", raw: "ws://127.0.0.1:7070", want: ErrInvalidAddress},
		{name: "query", raw: "ws://127.0.0.1:7070/v1/control?x=1", want: ErrInvalidAddress},
		{name: "fragment", raw: "ws://127.0.0.1:7070/v1/control#frag", want: ErrInvalidAddress},
		{name: "user info", raw: "ws://user@127.0.0.1:7070/v1/control", want: ErrInvalidAddress},
		{name: "bad URL", raw: "ws://[::1:7070/v1/control", want: ErrInvalidAddress},
		{name: "unresolvable host", raw: "ws://bad%20host:7070/v1/control", want: ErrInvalidAddress},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := agent(tt.raw); !errors.Is(err, tt.want) {
				t.Errorf("agent Validate() = %v, want %v", err, tt.want)
			}
			if err := ctl(tt.raw); !errors.Is(err, tt.want) {
				t.Errorf("ctl Validate() = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestAgentConfigValidate(t *testing.T) {
	base := func() AgentConfig {
		cfg := DefaultAgentConfig()
		cfg.PluginPaths = []string{"/plugins/gain.so"}
		return cfg
	}
	tests := []struct {
		name   string
		mutate func(*AgentConfig)
		want   error
	}{
		{name: "empty node id", mutate: func(c *AgentConfig) { c.NodeID = "" }, want: ErrMissingField},
		{name: "whitespace node id", mutate: func(c *AgentConfig) { c.NodeID = "  " }, want: ErrMissingField},
		{name: "node id newline", mutate: func(c *AgentConfig) { c.NodeID = "agent\n1" }, want: ErrInvalidConfig},
		{name: "empty pluginHost path", mutate: func(c *AgentConfig) { c.PluginHostPath = "" }, want: ErrMissingField},
		{name: "whitespace pluginHost path", mutate: func(c *AgentConfig) { c.PluginHostPath = "   " }, want: ErrMissingField},
		{name: "pluginHost path NUL", mutate: func(c *AgentConfig) { c.PluginHostPath = "/bin/pluginHost\x00" }, want: ErrInvalidConfig},
		{name: "no plugins", mutate: func(c *AgentConfig) { c.PluginPaths = nil }, want: ErrMissingField},
		{name: "empty plugin list entry", mutate: func(c *AgentConfig) { c.PluginPaths = []string{""} }, want: ErrMissingField},
		{name: "empty plugin later entry", mutate: func(c *AgentConfig) { c.PluginPaths = []string{"/a", " "} }, want: ErrMissingField},
		{name: "plugin path NUL", mutate: func(c *AgentConfig) { c.PluginPaths = []string{"/a\x00"} }, want: ErrInvalidConfig},
		{name: "bad UDP range", mutate: func(c *AgentConfig) { c.UDP.PortMin = 0 }, want: ErrInvalidPortRange},
		{name: "bad audio", mutate: func(c *AgentConfig) { c.Audio.Channels = 0 }, want: ErrInvalidAudio},
	}
	if err := base().Validate(); err != nil {
		t.Fatalf("base Validate() = %v", err)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := base()
			tt.mutate(&cfg)
			if err := cfg.Validate(); !errors.Is(err, tt.want) {
				t.Fatalf("Validate() = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestPluginHostConfigValidate(t *testing.T) {
	base := func() PluginHostConfig {
		cfg := DefaultPluginHostConfig()
		cfg.PluginPath = "/plugins/gain.so"
		return cfg
	}
	tests := []struct {
		name   string
		mutate func(*PluginHostConfig)
		want   error
	}{
		{name: "empty plugin", mutate: func(c *PluginHostConfig) { c.PluginPath = "" }, want: ErrMissingField},
		{name: "whitespace plugin", mutate: func(c *PluginHostConfig) { c.PluginPath = "  " }, want: ErrMissingField},
		{name: "plugin NUL", mutate: func(c *PluginHostConfig) { c.PluginPath = "/a\x00" }, want: ErrInvalidConfig},
		{name: "bad UDP host", mutate: func(c *PluginHostConfig) { c.UDP.BindHost = "" }, want: ErrMissingField},
		{name: "bad UDP range", mutate: func(c *PluginHostConfig) { c.UDP.PortMax = 0 }, want: ErrInvalidPortRange},
		{name: "bad audio", mutate: func(c *PluginHostConfig) { c.Audio.FramesPerPacket = 0 }, want: ErrInvalidAudio},
	}
	if err := base().Validate(); err != nil {
		t.Fatalf("base Validate() = %v", err)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := base()
			tt.mutate(&cfg)
			if err := cfg.Validate(); !errors.Is(err, tt.want) {
				t.Fatalf("Validate() = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestCtlConfigValidate(t *testing.T) {
	base := DefaultCtlConfig
	tests := []struct {
		name   string
		mutate func(*CtlConfig)
		want   error
	}{
		{name: "empty node id", mutate: func(c *CtlConfig) { c.NodeID = "" }, want: ErrMissingField},
		{name: "node id newline", mutate: func(c *CtlConfig) { c.NodeID = "ctl\n1" }, want: ErrInvalidConfig},
		{name: "bad UDP host", mutate: func(c *CtlConfig) { c.UDP.BindHost = "bad host" }, want: ErrInvalidAddress},
		{name: "bad UDP range", mutate: func(c *CtlConfig) { c.UDP.PortMin = 30000; c.UDP.PortMax = 29999 }, want: ErrInvalidPortRange},
		{name: "bad audio", mutate: func(c *CtlConfig) { c.Audio.SampleRate = 0 }, want: ErrInvalidAudio},
	}
	if err := base().Validate(); err != nil {
		t.Fatalf("base Validate() = %v", err)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := base()
			tt.mutate(&cfg)
			if err := cfg.Validate(); !errors.Is(err, tt.want) {
				t.Fatalf("Validate() = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestParseDefaults(t *testing.T) {
	daemon, err := ParseDaemon(nil, io.Discard)
	if err != nil {
		t.Fatalf("ParseDaemon(nil) = %v", err)
	}
	if !reflect.DeepEqual(daemon, DefaultDaemonConfig()) {
		t.Fatalf("ParseDaemon(nil) = %+v, want %+v", daemon, DefaultDaemonConfig())
	}

	ctl, err := ParseCtl(nil, nil)
	if err != nil {
		t.Fatalf("ParseCtl(nil) = %v", err)
	}
	if !reflect.DeepEqual(ctl, DefaultCtlConfig()) {
		t.Fatalf("ParseCtl(nil) = %+v, want %+v", ctl, DefaultCtlConfig())
	}

	agent, err := ParseAgent([]string{"-plugin", "/plugins/gain.so"}, io.Discard)
	if err != nil {
		t.Fatalf("ParseAgent(default plugin) = %v", err)
	}
	wantExec := DefaultAgentConfig()
	wantExec.PluginPaths = []string{"/plugins/gain.so"}
	if !reflect.DeepEqual(agent, wantExec) {
		t.Fatalf("ParseAgent() = %+v, want %+v", agent, wantExec)
	}

	pluginHost, err := ParsePluginHost([]string{"-plugin", "/plugins/gain.so"}, io.Discard)
	if err != nil {
		t.Fatalf("ParsePluginHost(default plugin) = %v", err)
	}
	wantPluginHost := DefaultPluginHostConfig()
	wantPluginHost.PluginPath = "/plugins/gain.so"
	if !reflect.DeepEqual(pluginHost, wantPluginHost) {
		t.Fatalf("ParsePluginHost() = %+v, want %+v", pluginHost, wantPluginHost)
	}

	if _, err := ParseAgent(nil, io.Discard); !errors.Is(err, ErrMissingField) {
		t.Fatalf("ParseAgent(nil) = %v, want ErrMissingField", err)
	}
	if _, err := ParsePluginHost(nil, io.Discard); !errors.Is(err, ErrMissingField) {
		t.Fatalf("ParsePluginHost(nil) = %v, want ErrMissingField", err)
	}
}

func TestParseCustomFlags(t *testing.T) {
	daemon, err := ParseDaemon([]string{
		"-listen", "127.0.0.1:18080",
		"-sample-rate", "44100",
		"-channels", "1",
		"-frames-per-packet", "64",
	}, io.Discard)
	if err != nil {
		t.Fatalf("ParseDaemon(custom) = %v", err)
	}
	if daemon.ListenAddr != "127.0.0.1:18080" ||
		daemon.Audio != (AudioConfig{SampleRate: 44100, Channels: 1, FramesPerPacket: 64}) {
		t.Fatalf("ParseDaemon(custom) = %+v", daemon)
	}

	agent, err := ParseAgent([]string{
		"-daemon-url", "ws://localhost:18080/v1/control",
		"-node-id", "agent-test",
		"-plugin-host", "/opt/pwnet-plugin-host",
		"-plugin", "/plugins/a.clap",
		"-plugin", "/plugins/b.so",
		"-udp-host", "127.0.0.1",
		"-udp-port-min", "21000",
		"-udp-port-max", "21009",
		"-sample-rate", "48000",
		"-channels", "2",
		"-frames-per-packet", "64",
	}, io.Discard)
	if err != nil {
		t.Fatalf("ParseAgent(custom) = %v", err)
	}
	if agent.DaemonURL != "ws://localhost:18080/v1/control" ||
		agent.NodeID != "agent-test" ||
		agent.PluginHostPath != "/opt/pwnet-plugin-host" ||
		!reflect.DeepEqual(agent.PluginPaths, []string{"/plugins/a.clap", "/plugins/b.so"}) ||
		agent.UDP != (UDPConfig{BindHost: "127.0.0.1", PortMin: 21000, PortMax: 21009}) ||
		agent.Audio != (AudioConfig{SampleRate: 48000, Channels: 2, FramesPerPacket: 64}) {
		t.Fatalf("ParseAgent(custom) = %+v", agent)
	}

	pluginHost, err := ParsePluginHost([]string{
		"--plugin=/plugins/gain.so",
		"-udp-host=127.0.0.1",
		"-udp-port-min=22000",
		"-udp-port-max=22000",
		"-sample-rate=96000",
		"-channels=1",
		"-frames-per-packet=32",
	}, io.Discard)
	if err != nil {
		t.Fatalf("ParsePluginHost(custom) = %v", err)
	}
	if pluginHost.PluginPath != "/plugins/gain.so" ||
		pluginHost.UDP != (UDPConfig{BindHost: "127.0.0.1", PortMin: 22000, PortMax: 22000}) ||
		pluginHost.Audio != (AudioConfig{SampleRate: 96000, Channels: 1, FramesPerPacket: 32}) {
		t.Fatalf("ParsePluginHost(custom) = %+v", pluginHost)
	}

	ctl, err := ParseCtl([]string{
		"-daemon-url", "ws://127.0.0.1:19090/v1/control",
		"-node-id", "ctl-test",
		"-udp-host", "::1",
		"-udp-port-min", "23000",
		"-udp-port-max", "23010",
		"-sample-rate", "44100",
		"-channels", "2",
		"-frames-per-packet", "128",
	}, io.Discard)
	if err != nil {
		t.Fatalf("ParseCtl(custom) = %v", err)
	}
	if ctl.DaemonURL != "ws://127.0.0.1:19090/v1/control" ||
		ctl.NodeID != "ctl-test" ||
		ctl.UDP != (UDPConfig{BindHost: "::1", PortMin: 23000, PortMax: 23010}) ||
		ctl.Audio != (AudioConfig{SampleRate: 44100, Channels: 2, FramesPerPacket: 128}) {
		t.Fatalf("ParseCtl(custom) = %+v", ctl)
	}
}

func TestParseErrors(t *testing.T) {
	tests := []struct {
		name  string
		parse func(io.Writer) error
		want  error
	}{
		{
			name: "daemon unexpected arg",
			parse: func(out io.Writer) error {
				_, err := ParseDaemon([]string{"extra"}, out)
				return err
			},
			want: ErrUnexpectedArgs,
		},
		{
			name: "agent unexpected arg",
			parse: func(out io.Writer) error {
				_, err := ParseAgent([]string{"-plugin", "/a", "extra"}, out)
				return err
			},
			want: ErrUnexpectedArgs,
		},
		{
			name: "pluginHost unexpected arg",
			parse: func(out io.Writer) error {
				_, err := ParsePluginHost([]string{"-plugin", "/a", "extra"}, out)
				return err
			},
			want: ErrUnexpectedArgs,
		},
		{
			name: "ctl unexpected arg",
			parse: func(out io.Writer) error {
				_, err := ParseCtl([]string{"extra"}, out)
				return err
			},
			want: ErrUnexpectedArgs,
		},
		{
			name: "daemon invalid listen",
			parse: func(out io.Writer) error {
				_, err := ParseDaemon([]string{"-listen", "127.0.0.1"}, out)
				return err
			},
			want: ErrInvalidAddress,
		},
		{
			name: "daemon sample-rate overflow",
			parse: func(out io.Writer) error {
				_, err := ParseDaemon([]string{"-sample-rate", "4294967296"}, out)
				return err
			},
			want: ErrInvalidAudio,
		},
		{
			name: "daemon channels overflow",
			parse: func(out io.Writer) error {
				_, err := ParseDaemon([]string{"-channels", "65536"}, out)
				return err
			},
			want: ErrInvalidAudio,
		},
		{
			name: "agent missing plugin",
			parse: func(out io.Writer) error {
				_, err := ParseAgent(nil, out)
				return err
			},
			want: ErrMissingField,
		},
		{
			name: "agent port overflow",
			parse: func(out io.Writer) error {
				_, err := ParseAgent([]string{"-plugin", "/a", "-udp-port-min", "65536"}, out)
				return err
			},
			want: ErrInvalidPortRange,
		},
		{
			name: "agent port range reversed",
			parse: func(out io.Writer) error {
				_, err := ParseAgent([]string{"-plugin", "/a", "-udp-port-min", "30000", "-udp-port-max", "29999"}, out)
				return err
			},
			want: ErrInvalidPortRange,
		},
		{
			name: "pluginHost missing plugin",
			parse: func(out io.Writer) error {
				_, err := ParsePluginHost(nil, out)
				return err
			},
			want: ErrMissingField,
		},
		{
			name: "pluginHost frames overflow",
			parse: func(out io.Writer) error {
				_, err := ParsePluginHost([]string{"-plugin", "/a", "-frames-per-packet", "65536"}, out)
				return err
			},
			want: ErrInvalidAudio,
		},
		{
			name: "ctl invalid URL",
			parse: func(out io.Writer) error {
				_, err := ParseCtl([]string{"-daemon-url", "http://127.0.0.1:7070/v1/control"}, out)
				return err
			},
			want: ErrInvalidAddress,
		},
		{
			name: "ctl empty node id",
			parse: func(out io.Writer) error {
				_, err := ParseCtl([]string{"-node-id", "  "}, out)
				return err
			},
			want: ErrMissingField,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			err := tt.parse(&buf)
			if !errors.Is(err, tt.want) {
				t.Fatalf("parse error = %v, want %v", err, tt.want)
			}
		})
	}

	var zeroCentral DaemonConfig
	cfg, err := ParseDaemon([]string{"-unknown"}, io.Discard)
	if err == nil || !reflect.DeepEqual(cfg, zeroCentral) {
		t.Fatalf("ParseDaemon(unknown) = %+v, %v; want zero, error", cfg, err)
	}
	if _, err := ParseDaemon([]string{"-sample-rate", "not-a-number"}, io.Discard); err == nil {
		t.Fatal("ParseDaemon(invalid int) succeeded")
	}
	if _, err := ParseDaemon([]string{"-channels=-1"}, io.Discard); err == nil {
		t.Fatal("ParseDaemon(negative channel) succeeded")
	}
}

func TestParseHelp(t *testing.T) {
	tests := []struct {
		name  string
		parse func(io.Writer) error
		want  string
	}{
		{
			name: "daemon",
			parse: func(out io.Writer) error {
				_, err := ParseDaemon([]string{"-h"}, out)
				return err
			},
			want: "-listen",
		},
		{
			name: "agent",
			parse: func(out io.Writer) error {
				_, err := ParseAgent([]string{"--help"}, out)
				return err
			},
			want: "-plugin",
		},
		{
			name: "pluginHost",
			parse: func(out io.Writer) error {
				_, err := ParsePluginHost([]string{"-h"}, out)
				return err
			},
			want: "-udp-port-min",
		},
		{
			name: "ctl",
			parse: func(out io.Writer) error {
				_, err := ParseCtl([]string{"-h"}, out)
				return err
			},
			want: "-daemon-url",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			err := tt.parse(&buf)
			if !errors.Is(err, flag.ErrHelp) {
				t.Fatalf("parse help error = %v, want flag.ErrHelp", err)
			}
			if !strings.Contains(buf.String(), tt.want) {
				t.Fatalf("help output %q does not contain %q", buf.String(), tt.want)
			}
		})
	}

	var buf bytes.Buffer
	if _, err := ParseDaemon([]string{"-unknown"}, &buf); err == nil {
		t.Fatal("ParseDaemon(-unknown) succeeded")
	}
	if !strings.Contains(buf.String(), "flag provided but not defined") {
		t.Fatalf("unknown flag output %q", buf.String())
	}
}

func TestAudioConfigOptionalCodecFields(t *testing.T) {
	cfg := DefaultAudioConfig()
	cfg.MaxPacketSize = 2048
	cfg.Version = 2
	cfg.Magic = "TEST"
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() = %v", err)
	}

	missingMagic := DefaultAudioConfig()
	missingMagic.Magic = "BAD"
	if err := missingMagic.Validate(); !errors.Is(err, ErrInvalidAudio) {
		t.Fatalf("bad magic Validate() = %v, want ErrInvalidAudio", err)
	}
	negative := DefaultAudioConfig()
	negative.MaxPacketSize = -1
	if err := negative.Validate(); !errors.Is(err, ErrInvalidAudio) {
		t.Fatalf("negative max packet size Validate() = %v, want ErrInvalidAudio", err)
	}
	tooSmall := DefaultAudioConfig()
	tooSmall.MaxPacketSize = 16
	if err := tooSmall.Validate(); !errors.Is(err, ErrInvalidAudio) {
		t.Fatalf("small max packet size Validate() = %v, want ErrInvalidAudio", err)
	}
}

func TestParseOptionalAudioAndPluginHostFrameFlags(t *testing.T) {
	pluginHost, err := ParsePluginHost([]string{
		"-plugin", "/plugins/gain.clap",
		"-max-packet-size", "2048",
		"-packet-version", "2",
		"-magic", "TEST",
		"-max-frame-bytes", "4096",
	}, io.Discard)
	if err != nil {
		t.Fatalf("ParsePluginHost(custom) = %v", err)
	}
	if pluginHost.Audio.MaxPacketSize != 2048 || pluginHost.Audio.Version != 2 || pluginHost.Audio.Magic != "TEST" {
		t.Fatalf("pluginHost audio = %+v", pluginHost.Audio)
	}
	if pluginHost.MaxFrameBytes != 4096 {
		t.Fatalf("pluginHost MaxFrameBytes = %d, want 4096", pluginHost.MaxFrameBytes)
	}

	for _, parse := range []struct {
		name string
		fn   func([]string, io.Writer) error
	}{
		{
			name: "daemon",
			fn: func(args []string, out io.Writer) error {
				cfg, err := ParseDaemon(args, out)
				if err == nil {
					if cfg.Audio.MaxPacketSize != 2048 || cfg.Audio.Version != 2 || cfg.Audio.Magic != "TEST" {
						return fmt.Errorf("daemon audio = %+v", cfg.Audio)
					}
				}
				return err
			},
		},
		{
			name: "ctl",
			fn: func(args []string, out io.Writer) error {
				cfg, err := ParseCtl(args, out)
				if err == nil {
					if cfg.Audio.MaxPacketSize != 2048 || cfg.Audio.Version != 2 || cfg.Audio.Magic != "TEST" {
						return fmt.Errorf("ctl audio = %+v", cfg.Audio)
					}
				}
				return err
			},
		},
	} {
		t.Run("parse "+parse.name+" audio", func(t *testing.T) {
			if err := parse.fn([]string{"-max-packet-size", "2048", "-packet-version", "2", "-magic", "TEST"}, io.Discard); err != nil {
				t.Fatalf("Parse%s: %v", parse.name, err)
			}
		})
	}

	tests := []struct {
		name string
		args []string
		want error
	}{
		{name: "bad magic", args: []string{"-plugin", "/a", "-magic", "BAD"}, want: ErrInvalidAudio},
		{name: "version overflow", args: []string{"-plugin", "/a", "-packet-version", "256"}, want: ErrInvalidAudio},
		{name: "packet size overflow", args: []string{"-plugin", "/a", "-max-packet-size", "18446744073709551615"}, want: ErrInvalidAudio},
		{name: "frame bytes overflow", args: []string{"-plugin", "/a", "-max-frame-bytes", "18446744073709551615"}, want: ErrInvalidConfig},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := ParsePluginHost(tt.args, io.Discard); !errors.Is(err, tt.want) {
				t.Fatalf("ParsePluginHost error = %v, want %v", err, tt.want)
			}
		})
	}

	bad := DefaultPluginHostConfig()
	bad.PluginPath = "/a"
	bad.MaxFrameBytes = -1
	if err := bad.Validate(); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("negative MaxFrameBytes Validate() = %v, want ErrInvalidConfig", err)
	}
}

func TestCtlParamFlagsAndValidation(t *testing.T) {
	cfg, err := ParseCtl([]string{
		"-plugin", "/plugins/gain.clap",
		"-param", "id:1=0.35",
		"-param", "index:0=0.5",
	}, io.Discard)
	if err != nil {
		t.Fatalf("ParseCtl(param): %v", err)
	}
	if len(cfg.Params) != 2 {
		t.Fatalf("Params = %+v, want 2", cfg.Params)
	}
	if cfg.Params[0].ParameterID != "id:1" || cfg.Params[0].Index != nil || cfg.Params[0].Value != 0.35 {
		t.Fatalf("Params[0] = %+v", cfg.Params[0])
	}
	if cfg.Params[1].ParameterID != "" || cfg.Params[1].Index == nil || *cfg.Params[1].Index != 0 ||
		cfg.Params[1].Value != 0.5 {
		t.Fatalf("Params[1] = %+v", cfg.Params[1])
	}
	for _, raw := range []string{"", "id:1", "id:1=", "=0.5", "bad=0.5", "id:01=0.5", "id:1=1.5", "id:1=-0.1", "id:1=NaN", "index:-1=0.5"} {
		if _, err := ParseCtl([]string{"-plugin", "/plugins/gain.clap", "-param", raw}, io.Discard); !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("ParseCtl(-param %q) error = %v, want ErrInvalidConfig", raw, err)
		}
	}
}

func TestCtlFormatAndListParamsFlags(t *testing.T) {
	cfg, err := ParseCtl([]string{
		"-plugin", "/plugins/test.vst3",
		"-plugin-id", "com.example.test",
		"-format", "vst3",
		"-list-params",
		"-log-param-changes",
	}, io.Discard)
	if err != nil {
		t.Fatalf("ParseCtl(format/list): %v", err)
	}
	if cfg.PluginFormat != "vst3" || cfg.PluginID != "com.example.test" ||
		!cfg.ListParams || !cfg.LogParamChanges {
		t.Fatalf("ParseCtl(format/list) = %+v", cfg)
	}
	for _, args := range [][]string{
		{"-plugin", "/a.clap", "-format", "au"},
		{"-plugin", "/a.so", "-format", "vst2", "-plugin-id", "x"},
	} {
		if _, err := ParseCtl(args, io.Discard); !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("ParseCtl(%q) error = %v, want ErrInvalidConfig", args, err)
		}
	}
	bad := DefaultCtlConfig()
	bad.PluginFormat = "au"
	if err := bad.Validate(); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("Validate() with bad format = %v, want ErrInvalidConfig", err)
	}
}

func TestCtlControlFlagsAndValidation(t *testing.T) {
	cfg, err := ParseCtl([]string{
		"-plugin", "/plugins/gain.clap",
		"-plugin-id", "jp.nyarla.plugwith.gain",
		"-target-node-id", "agent-1",
		"-duration", "250ms",
		"-output", "/tmp/plugwith-output.json",
	}, io.Discard)
	if err != nil {
		t.Fatalf("ParseCtl(control flags) = %v", err)
	}
	if cfg.PluginPath != "/plugins/gain.clap" ||
		cfg.PluginID != "jp.nyarla.plugwith.gain" ||
		cfg.TargetNodeID != "agent-1" ||
		cfg.Duration != 250*time.Millisecond ||
		cfg.OutputPath != "/tmp/plugwith-output.json" {
		t.Fatalf("ParseCtl(control flags) = %+v", cfg)
	}

	tests := []struct {
		name   string
		mutate func(*CtlConfig)
		want   error
	}{
		{name: "blank plugin path", mutate: func(c *CtlConfig) { c.PluginPath = "  " }, want: ErrMissingField},
		{name: "plugin path NUL", mutate: func(c *CtlConfig) { c.PluginPath = "/a\x00" }, want: ErrInvalidConfig},
		{name: "blank plugin id", mutate: func(c *CtlConfig) { c.PluginID = "  " }, want: ErrMissingField},
		{name: "plugin id newline", mutate: func(c *CtlConfig) { c.PluginID = "a\nb" }, want: ErrInvalidConfig},
		{name: "blank target node", mutate: func(c *CtlConfig) { c.TargetNodeID = "  " }, want: ErrMissingField},
		{name: "target node newline", mutate: func(c *CtlConfig) { c.TargetNodeID = "a\nb" }, want: ErrInvalidConfig},
		{name: "negative duration", mutate: func(c *CtlConfig) { c.Duration = -time.Second }, want: ErrInvalidConfig},
		{name: "blank output path", mutate: func(c *CtlConfig) { c.OutputPath = "  " }, want: ErrMissingField},
		{name: "output path NUL", mutate: func(c *CtlConfig) { c.OutputPath = "/tmp/a\x00b" }, want: ErrInvalidConfig},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := DefaultCtlConfig()
			tt.mutate(&cfg)
			if err := cfg.Validate(); !errors.Is(err, tt.want) {
				t.Fatalf("Validate() = %v, want %v", err, tt.want)
			}
		})
	}
	if _, err := ParseCtl([]string{"-plugin", "/a", "-duration", "-1s"}, io.Discard); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("ParseCtl(negative duration) = %v, want ErrInvalidConfig", err)
	}
}

func TestPluginHostPluginSelectionConfig(t *testing.T) {
	cfg, err := ParsePluginHost([]string{
		"-plugin", "/plugins/gain.clap",
		"-plugin-format", "clap",
		"-plugin-id", "jp.nyarla.plugwith.gain",
	}, io.Discard)
	if err != nil {
		t.Fatalf("ParsePluginHost(plugin selection): %v", err)
	}
	if cfg.PluginPath != "/plugins/gain.clap" || cfg.PluginFormat != "clap" ||
		cfg.PluginID != "jp.nyarla.plugwith.gain" {
		t.Fatalf("ParsePluginHost(plugin selection) = %+v", cfg)
	}

	base := func() PluginHostConfig {
		cfg := DefaultPluginHostConfig()
		cfg.PluginPath = "/plugins/gain.clap"
		return cfg
	}
	tests := []struct {
		name   string
		mutate func(*PluginHostConfig)
		want   error
	}{
		{name: "bad format", mutate: func(c *PluginHostConfig) { c.PluginFormat = "au" }, want: ErrInvalidConfig},
		{name: "vst2 with id", mutate: func(c *PluginHostConfig) {
			c.PluginFormat = "vst2"
			c.PluginID = "x"
		}, want: ErrInvalidConfig},
		{name: "blank id", mutate: func(c *PluginHostConfig) { c.PluginID = "  " }, want: ErrMissingField},
		{name: "newline id", mutate: func(c *PluginHostConfig) { c.PluginID = "a\nb" }, want: ErrInvalidConfig},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := base()
			tt.mutate(&cfg)
			if err := cfg.Validate(); !errors.Is(err, tt.want) {
				t.Fatalf("Validate() = %v, want %v", err, tt.want)
			}
		})
	}
	if _, err := ParsePluginHost([]string{"-plugin", "/a", "-plugin-format", "au"}, io.Discard); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("ParsePluginHost bad format = %v, want ErrInvalidConfig", err)
	}
}
