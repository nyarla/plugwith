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
	if DefaultCentralListenAddr != "127.0.0.1:7070" {
		t.Fatalf("DefaultCentralListenAddr = %q", DefaultCentralListenAddr)
	}
	if DefaultCentralURL != "ws://127.0.0.1:7070/v1/control" {
		t.Fatalf("DefaultCentralURL = %q", DefaultCentralURL)
	}
	wantAudio := AudioConfig{SampleRate: 48000, Channels: 2, FramesPerPacket: 128}
	if got := DefaultAudioConfig(); got != wantAudio {
		t.Fatalf("DefaultAudioConfig() = %+v, want %+v", got, wantAudio)
	}
	if DefaultSampleRate != 48000 || DefaultChannels != 2 || DefaultFramesPerPacket != 128 {
		t.Fatalf("audio defaults = %d/%d/%d", DefaultSampleRate, DefaultChannels, DefaultFramesPerPacket)
	}
	wantWorkerUDP := UDPConfig{BindHost: "127.0.0.1", PortMin: 20000, PortMax: 20099}
	if got := DefaultWorkerUDPConfig(); got != wantWorkerUDP {
		t.Fatalf("DefaultWorkerUDPConfig() = %+v, want %+v", got, wantWorkerUDP)
	}
	wantClientUDP := UDPConfig{BindHost: "127.0.0.1", PortMin: 20100, PortMax: 20199}
	if got := DefaultClientUDPConfig(); got != wantClientUDP {
		t.Fatalf("DefaultClientUDPConfig() = %+v, want %+v", got, wantClientUDP)
	}

	central := DefaultCentralConfig()
	if central.ListenAddr != DefaultCentralListenAddr || central.Audio != wantAudio {
		t.Fatalf("DefaultCentralConfig() = %+v", central)
	}
	if err := central.Validate(); err != nil {
		t.Fatalf("DefaultCentralConfig().Validate() = %v", err)
	}

	exec := DefaultExecConfig()
	if exec.CentralURL != DefaultCentralURL || exec.NodeID != DefaultExecNodeID ||
		exec.WorkerPath != DefaultWorkerPath || exec.UDP != wantWorkerUDP ||
		exec.Audio != wantAudio || len(exec.PluginPaths) != 0 {
		t.Fatalf("DefaultExecConfig() = %+v", exec)
	}
	if err := exec.Validate(); !errors.Is(err, ErrMissingField) {
		t.Fatalf("DefaultExecConfig().Validate() = %v, want ErrMissingField", err)
	}
	exec.PluginPaths = []string{"/plugins/gain.so"}
	if err := exec.Validate(); err != nil {
		t.Fatalf("exec with plugin Validate() = %v", err)
	}

	worker := DefaultWorkerConfig()
	if worker.PluginPath != "" || worker.UDP != wantWorkerUDP || worker.Audio != wantAudio {
		t.Fatalf("DefaultWorkerConfig() = %+v", worker)
	}
	if err := worker.Validate(); !errors.Is(err, ErrMissingField) {
		t.Fatalf("DefaultWorkerConfig().Validate() = %v, want ErrMissingField", err)
	}
	worker.PluginPath = "/plugins/gain.so"
	if err := worker.Validate(); err != nil {
		t.Fatalf("worker with plugin Validate() = %v", err)
	}

	client := DefaultClientConfig()
	if client.CentralURL != DefaultCentralURL || client.NodeID != DefaultClientNodeID ||
		client.UDP != wantClientUDP || client.Audio != wantAudio {
		t.Fatalf("DefaultClientConfig() = %+v", client)
	}
	if err := client.Validate(); err != nil {
		t.Fatalf("DefaultClientConfig().Validate() = %v", err)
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
		DefaultWorkerUDPConfig(),
		DefaultClientUDPConfig(),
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

func TestCentralConfigValidate(t *testing.T) {
	valid := []CentralConfig{
		DefaultCentralConfig(),
		{ListenAddr: "[::1]:8080", Audio: DefaultAudioConfig()},
		{ListenAddr: "localhost:7070", Audio: DefaultAudioConfig()},
		{ListenAddr: "0.0.0.0:7070", Audio: DefaultAudioConfig()},
	}
	for _, cfg := range valid {
		if err := cfg.Validate(); err != nil {
			t.Errorf("CentralConfig%+v.Validate() = %v", cfg, err)
		}
	}

	tests := []struct {
		name string
		cfg  CentralConfig
		want error
	}{
		{name: "empty listen", cfg: CentralConfig{Audio: DefaultAudioConfig()}, want: ErrMissingField},
		{name: "whitespace listen", cfg: CentralConfig{ListenAddr: "  ", Audio: DefaultAudioConfig()}, want: ErrMissingField},
		{name: "leading whitespace", cfg: CentralConfig{ListenAddr: " 127.0.0.1:7070", Audio: DefaultAudioConfig()}, want: ErrInvalidAddress},
		{name: "missing port", cfg: CentralConfig{ListenAddr: "127.0.0.1", Audio: DefaultAudioConfig()}, want: ErrInvalidAddress},
		{name: "empty host", cfg: CentralConfig{ListenAddr: ":7070", Audio: DefaultAudioConfig()}, want: ErrInvalidAddress},
		{name: "port zero", cfg: CentralConfig{ListenAddr: "127.0.0.1:0", Audio: DefaultAudioConfig()}, want: ErrInvalidAddress},
		{name: "port too high", cfg: CentralConfig{ListenAddr: "127.0.0.1:65536", Audio: DefaultAudioConfig()}, want: ErrInvalidAddress},
		{name: "nonnumeric port", cfg: CentralConfig{ListenAddr: "127.0.0.1:http", Audio: DefaultAudioConfig()}, want: ErrInvalidAddress},
		{name: "unresolvable host", cfg: CentralConfig{ListenAddr: "bad host:7070", Audio: DefaultAudioConfig()}, want: ErrInvalidAddress},
		{name: "invalid audio", cfg: CentralConfig{ListenAddr: "127.0.0.1:7070", Audio: AudioConfig{SampleRate: 0, Channels: 2, FramesPerPacket: 128}}, want: ErrInvalidAudio},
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
	exec := func(raw string) error {
		cfg := DefaultExecConfig()
		cfg.CentralURL = raw
		cfg.PluginPaths = []string{"/plugins/gain.so"}
		return cfg.Validate()
	}
	client := func(raw string) error {
		cfg := DefaultClientConfig()
		cfg.CentralURL = raw
		return cfg.Validate()
	}
	valid := []string{
		"ws://127.0.0.1:7070/v1/control",
		"wss://localhost:443/v1/control",
		"ws://[::1]:7070/v1/control",
	}
	for _, raw := range valid {
		if err := exec(raw); err != nil {
			t.Errorf("exec URL %q: %v", raw, err)
		}
		if err := client(raw); err != nil {
			t.Errorf("client URL %q: %v", raw, err)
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
			if err := exec(tt.raw); !errors.Is(err, tt.want) {
				t.Errorf("exec Validate() = %v, want %v", err, tt.want)
			}
			if err := client(tt.raw); !errors.Is(err, tt.want) {
				t.Errorf("client Validate() = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestExecConfigValidate(t *testing.T) {
	base := func() ExecConfig {
		cfg := DefaultExecConfig()
		cfg.PluginPaths = []string{"/plugins/gain.so"}
		return cfg
	}
	tests := []struct {
		name   string
		mutate func(*ExecConfig)
		want   error
	}{
		{name: "empty node id", mutate: func(c *ExecConfig) { c.NodeID = "" }, want: ErrMissingField},
		{name: "whitespace node id", mutate: func(c *ExecConfig) { c.NodeID = "  " }, want: ErrMissingField},
		{name: "node id newline", mutate: func(c *ExecConfig) { c.NodeID = "exec\n1" }, want: ErrInvalidConfig},
		{name: "empty worker path", mutate: func(c *ExecConfig) { c.WorkerPath = "" }, want: ErrMissingField},
		{name: "whitespace worker path", mutate: func(c *ExecConfig) { c.WorkerPath = "   " }, want: ErrMissingField},
		{name: "worker path NUL", mutate: func(c *ExecConfig) { c.WorkerPath = "/bin/worker\x00" }, want: ErrInvalidConfig},
		{name: "no plugins", mutate: func(c *ExecConfig) { c.PluginPaths = nil }, want: ErrMissingField},
		{name: "empty plugin list entry", mutate: func(c *ExecConfig) { c.PluginPaths = []string{""} }, want: ErrMissingField},
		{name: "empty plugin later entry", mutate: func(c *ExecConfig) { c.PluginPaths = []string{"/a", " "} }, want: ErrMissingField},
		{name: "plugin path NUL", mutate: func(c *ExecConfig) { c.PluginPaths = []string{"/a\x00"} }, want: ErrInvalidConfig},
		{name: "bad UDP range", mutate: func(c *ExecConfig) { c.UDP.PortMin = 0 }, want: ErrInvalidPortRange},
		{name: "bad audio", mutate: func(c *ExecConfig) { c.Audio.Channels = 0 }, want: ErrInvalidAudio},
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

func TestWorkerConfigValidate(t *testing.T) {
	base := func() WorkerConfig {
		cfg := DefaultWorkerConfig()
		cfg.PluginPath = "/plugins/gain.so"
		return cfg
	}
	tests := []struct {
		name   string
		mutate func(*WorkerConfig)
		want   error
	}{
		{name: "empty plugin", mutate: func(c *WorkerConfig) { c.PluginPath = "" }, want: ErrMissingField},
		{name: "whitespace plugin", mutate: func(c *WorkerConfig) { c.PluginPath = "  " }, want: ErrMissingField},
		{name: "plugin NUL", mutate: func(c *WorkerConfig) { c.PluginPath = "/a\x00" }, want: ErrInvalidConfig},
		{name: "bad UDP host", mutate: func(c *WorkerConfig) { c.UDP.BindHost = "" }, want: ErrMissingField},
		{name: "bad UDP range", mutate: func(c *WorkerConfig) { c.UDP.PortMax = 0 }, want: ErrInvalidPortRange},
		{name: "bad audio", mutate: func(c *WorkerConfig) { c.Audio.FramesPerPacket = 0 }, want: ErrInvalidAudio},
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

func TestClientConfigValidate(t *testing.T) {
	base := DefaultClientConfig
	tests := []struct {
		name   string
		mutate func(*ClientConfig)
		want   error
	}{
		{name: "empty node id", mutate: func(c *ClientConfig) { c.NodeID = "" }, want: ErrMissingField},
		{name: "node id newline", mutate: func(c *ClientConfig) { c.NodeID = "client\n1" }, want: ErrInvalidConfig},
		{name: "bad UDP host", mutate: func(c *ClientConfig) { c.UDP.BindHost = "bad host" }, want: ErrInvalidAddress},
		{name: "bad UDP range", mutate: func(c *ClientConfig) { c.UDP.PortMin = 30000; c.UDP.PortMax = 29999 }, want: ErrInvalidPortRange},
		{name: "bad audio", mutate: func(c *ClientConfig) { c.Audio.SampleRate = 0 }, want: ErrInvalidAudio},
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
	central, err := ParseCentral(nil, io.Discard)
	if err != nil {
		t.Fatalf("ParseCentral(nil) = %v", err)
	}
	if !reflect.DeepEqual(central, DefaultCentralConfig()) {
		t.Fatalf("ParseCentral(nil) = %+v, want %+v", central, DefaultCentralConfig())
	}

	client, err := ParseClient(nil, nil)
	if err != nil {
		t.Fatalf("ParseClient(nil) = %v", err)
	}
	if !reflect.DeepEqual(client, DefaultClientConfig()) {
		t.Fatalf("ParseClient(nil) = %+v, want %+v", client, DefaultClientConfig())
	}

	exec, err := ParseExec([]string{"-plugin", "/plugins/gain.so"}, io.Discard)
	if err != nil {
		t.Fatalf("ParseExec(default plugin) = %v", err)
	}
	wantExec := DefaultExecConfig()
	wantExec.PluginPaths = []string{"/plugins/gain.so"}
	if !reflect.DeepEqual(exec, wantExec) {
		t.Fatalf("ParseExec() = %+v, want %+v", exec, wantExec)
	}

	worker, err := ParseWorker([]string{"-plugin", "/plugins/gain.so"}, io.Discard)
	if err != nil {
		t.Fatalf("ParseWorker(default plugin) = %v", err)
	}
	wantWorker := DefaultWorkerConfig()
	wantWorker.PluginPath = "/plugins/gain.so"
	if !reflect.DeepEqual(worker, wantWorker) {
		t.Fatalf("ParseWorker() = %+v, want %+v", worker, wantWorker)
	}

	if _, err := ParseExec(nil, io.Discard); !errors.Is(err, ErrMissingField) {
		t.Fatalf("ParseExec(nil) = %v, want ErrMissingField", err)
	}
	if _, err := ParseWorker(nil, io.Discard); !errors.Is(err, ErrMissingField) {
		t.Fatalf("ParseWorker(nil) = %v, want ErrMissingField", err)
	}
}

func TestParseCustomFlags(t *testing.T) {
	central, err := ParseCentral([]string{
		"-listen", "127.0.0.1:18080",
		"-sample-rate", "44100",
		"-channels", "1",
		"-frames-per-packet", "64",
	}, io.Discard)
	if err != nil {
		t.Fatalf("ParseCentral(custom) = %v", err)
	}
	if central.ListenAddr != "127.0.0.1:18080" ||
		central.Audio != (AudioConfig{SampleRate: 44100, Channels: 1, FramesPerPacket: 64}) {
		t.Fatalf("ParseCentral(custom) = %+v", central)
	}

	exec, err := ParseExec([]string{
		"-central-url", "ws://localhost:18080/v1/control",
		"-node-id", "exec-test",
		"-worker", "/opt/plugwith-net-worker",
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
		t.Fatalf("ParseExec(custom) = %v", err)
	}
	if exec.CentralURL != "ws://localhost:18080/v1/control" ||
		exec.NodeID != "exec-test" ||
		exec.WorkerPath != "/opt/plugwith-net-worker" ||
		!reflect.DeepEqual(exec.PluginPaths, []string{"/plugins/a.clap", "/plugins/b.so"}) ||
		exec.UDP != (UDPConfig{BindHost: "127.0.0.1", PortMin: 21000, PortMax: 21009}) ||
		exec.Audio != (AudioConfig{SampleRate: 48000, Channels: 2, FramesPerPacket: 64}) {
		t.Fatalf("ParseExec(custom) = %+v", exec)
	}

	worker, err := ParseWorker([]string{
		"--plugin=/plugins/gain.so",
		"-udp-host=127.0.0.1",
		"-udp-port-min=22000",
		"-udp-port-max=22000",
		"-sample-rate=96000",
		"-channels=1",
		"-frames-per-packet=32",
	}, io.Discard)
	if err != nil {
		t.Fatalf("ParseWorker(custom) = %v", err)
	}
	if worker.PluginPath != "/plugins/gain.so" ||
		worker.UDP != (UDPConfig{BindHost: "127.0.0.1", PortMin: 22000, PortMax: 22000}) ||
		worker.Audio != (AudioConfig{SampleRate: 96000, Channels: 1, FramesPerPacket: 32}) {
		t.Fatalf("ParseWorker(custom) = %+v", worker)
	}

	client, err := ParseClient([]string{
		"-central-url", "ws://127.0.0.1:19090/v1/control",
		"-node-id", "client-test",
		"-udp-host", "::1",
		"-udp-port-min", "23000",
		"-udp-port-max", "23010",
		"-sample-rate", "44100",
		"-channels", "2",
		"-frames-per-packet", "128",
	}, io.Discard)
	if err != nil {
		t.Fatalf("ParseClient(custom) = %v", err)
	}
	if client.CentralURL != "ws://127.0.0.1:19090/v1/control" ||
		client.NodeID != "client-test" ||
		client.UDP != (UDPConfig{BindHost: "::1", PortMin: 23000, PortMax: 23010}) ||
		client.Audio != (AudioConfig{SampleRate: 44100, Channels: 2, FramesPerPacket: 128}) {
		t.Fatalf("ParseClient(custom) = %+v", client)
	}
}

func TestParseErrors(t *testing.T) {
	tests := []struct {
		name  string
		parse func(io.Writer) error
		want  error
	}{
		{
			name: "central unexpected arg",
			parse: func(out io.Writer) error {
				_, err := ParseCentral([]string{"extra"}, out)
				return err
			},
			want: ErrUnexpectedArgs,
		},
		{
			name: "exec unexpected arg",
			parse: func(out io.Writer) error {
				_, err := ParseExec([]string{"-plugin", "/a", "extra"}, out)
				return err
			},
			want: ErrUnexpectedArgs,
		},
		{
			name: "worker unexpected arg",
			parse: func(out io.Writer) error {
				_, err := ParseWorker([]string{"-plugin", "/a", "extra"}, out)
				return err
			},
			want: ErrUnexpectedArgs,
		},
		{
			name: "client unexpected arg",
			parse: func(out io.Writer) error {
				_, err := ParseClient([]string{"extra"}, out)
				return err
			},
			want: ErrUnexpectedArgs,
		},
		{
			name: "central invalid listen",
			parse: func(out io.Writer) error {
				_, err := ParseCentral([]string{"-listen", "127.0.0.1"}, out)
				return err
			},
			want: ErrInvalidAddress,
		},
		{
			name: "central sample-rate overflow",
			parse: func(out io.Writer) error {
				_, err := ParseCentral([]string{"-sample-rate", "4294967296"}, out)
				return err
			},
			want: ErrInvalidAudio,
		},
		{
			name: "central channels overflow",
			parse: func(out io.Writer) error {
				_, err := ParseCentral([]string{"-channels", "65536"}, out)
				return err
			},
			want: ErrInvalidAudio,
		},
		{
			name: "exec missing plugin",
			parse: func(out io.Writer) error {
				_, err := ParseExec(nil, out)
				return err
			},
			want: ErrMissingField,
		},
		{
			name: "exec port overflow",
			parse: func(out io.Writer) error {
				_, err := ParseExec([]string{"-plugin", "/a", "-udp-port-min", "65536"}, out)
				return err
			},
			want: ErrInvalidPortRange,
		},
		{
			name: "exec port range reversed",
			parse: func(out io.Writer) error {
				_, err := ParseExec([]string{"-plugin", "/a", "-udp-port-min", "30000", "-udp-port-max", "29999"}, out)
				return err
			},
			want: ErrInvalidPortRange,
		},
		{
			name: "worker missing plugin",
			parse: func(out io.Writer) error {
				_, err := ParseWorker(nil, out)
				return err
			},
			want: ErrMissingField,
		},
		{
			name: "worker frames overflow",
			parse: func(out io.Writer) error {
				_, err := ParseWorker([]string{"-plugin", "/a", "-frames-per-packet", "65536"}, out)
				return err
			},
			want: ErrInvalidAudio,
		},
		{
			name: "client invalid URL",
			parse: func(out io.Writer) error {
				_, err := ParseClient([]string{"-central-url", "http://127.0.0.1:7070/v1/control"}, out)
				return err
			},
			want: ErrInvalidAddress,
		},
		{
			name: "client empty node id",
			parse: func(out io.Writer) error {
				_, err := ParseClient([]string{"-node-id", "  "}, out)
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

	var zeroCentral CentralConfig
	cfg, err := ParseCentral([]string{"-unknown"}, io.Discard)
	if err == nil || !reflect.DeepEqual(cfg, zeroCentral) {
		t.Fatalf("ParseCentral(unknown) = %+v, %v; want zero, error", cfg, err)
	}
	if _, err := ParseCentral([]string{"-sample-rate", "not-a-number"}, io.Discard); err == nil {
		t.Fatal("ParseCentral(invalid int) succeeded")
	}
	if _, err := ParseCentral([]string{"-channels=-1"}, io.Discard); err == nil {
		t.Fatal("ParseCentral(negative channel) succeeded")
	}
}

func TestParseHelp(t *testing.T) {
	tests := []struct {
		name  string
		parse func(io.Writer) error
		want  string
	}{
		{
			name: "central",
			parse: func(out io.Writer) error {
				_, err := ParseCentral([]string{"-h"}, out)
				return err
			},
			want: "-listen",
		},
		{
			name: "exec",
			parse: func(out io.Writer) error {
				_, err := ParseExec([]string{"--help"}, out)
				return err
			},
			want: "-plugin",
		},
		{
			name: "worker",
			parse: func(out io.Writer) error {
				_, err := ParseWorker([]string{"-h"}, out)
				return err
			},
			want: "-udp-port-min",
		},
		{
			name: "client",
			parse: func(out io.Writer) error {
				_, err := ParseClient([]string{"-h"}, out)
				return err
			},
			want: "-central-url",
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
	if _, err := ParseCentral([]string{"-unknown"}, &buf); err == nil {
		t.Fatal("ParseCentral(-unknown) succeeded")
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

func TestParseOptionalAudioAndWorkerFrameFlags(t *testing.T) {
	worker, err := ParseWorker([]string{
		"-plugin", "/plugins/gain.clap",
		"-max-packet-size", "2048",
		"-packet-version", "2",
		"-magic", "TEST",
		"-max-frame-bytes", "4096",
	}, io.Discard)
	if err != nil {
		t.Fatalf("ParseWorker(custom) = %v", err)
	}
	if worker.Audio.MaxPacketSize != 2048 || worker.Audio.Version != 2 || worker.Audio.Magic != "TEST" {
		t.Fatalf("worker audio = %+v", worker.Audio)
	}
	if worker.MaxFrameBytes != 4096 {
		t.Fatalf("worker MaxFrameBytes = %d, want 4096", worker.MaxFrameBytes)
	}

	for _, parse := range []struct {
		name string
		fn   func([]string, io.Writer) error
	}{
		{
			name: "central",
			fn: func(args []string, out io.Writer) error {
				cfg, err := ParseCentral(args, out)
				if err == nil {
					if cfg.Audio.MaxPacketSize != 2048 || cfg.Audio.Version != 2 || cfg.Audio.Magic != "TEST" {
						return fmt.Errorf("central audio = %+v", cfg.Audio)
					}
				}
				return err
			},
		},
		{
			name: "client",
			fn: func(args []string, out io.Writer) error {
				cfg, err := ParseClient(args, out)
				if err == nil {
					if cfg.Audio.MaxPacketSize != 2048 || cfg.Audio.Version != 2 || cfg.Audio.Magic != "TEST" {
						return fmt.Errorf("client audio = %+v", cfg.Audio)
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
			if _, err := ParseWorker(tt.args, io.Discard); !errors.Is(err, tt.want) {
				t.Fatalf("ParseWorker error = %v, want %v", err, tt.want)
			}
		})
	}

	bad := DefaultWorkerConfig()
	bad.PluginPath = "/a"
	bad.MaxFrameBytes = -1
	if err := bad.Validate(); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("negative MaxFrameBytes Validate() = %v, want ErrInvalidConfig", err)
	}
}

func TestClientControlFlagsAndValidation(t *testing.T) {
	cfg, err := ParseClient([]string{
		"-plugin", "/plugins/gain.clap",
		"-plugin-id", "jp.nyarla.plugwith.gain",
		"-target-node-id", "exec-1",
		"-duration", "250ms",
		"-output", "/tmp/plugwith-output.json",
	}, io.Discard)
	if err != nil {
		t.Fatalf("ParseClient(control flags) = %v", err)
	}
	if cfg.PluginPath != "/plugins/gain.clap" ||
		cfg.PluginID != "jp.nyarla.plugwith.gain" ||
		cfg.TargetNodeID != "exec-1" ||
		cfg.Duration != 250*time.Millisecond ||
		cfg.OutputPath != "/tmp/plugwith-output.json" {
		t.Fatalf("ParseClient(control flags) = %+v", cfg)
	}

	tests := []struct {
		name   string
		mutate func(*ClientConfig)
		want   error
	}{
		{name: "blank plugin path", mutate: func(c *ClientConfig) { c.PluginPath = "  " }, want: ErrMissingField},
		{name: "plugin path NUL", mutate: func(c *ClientConfig) { c.PluginPath = "/a\x00" }, want: ErrInvalidConfig},
		{name: "blank plugin id", mutate: func(c *ClientConfig) { c.PluginID = "  " }, want: ErrMissingField},
		{name: "plugin id newline", mutate: func(c *ClientConfig) { c.PluginID = "a\nb" }, want: ErrInvalidConfig},
		{name: "blank target node", mutate: func(c *ClientConfig) { c.TargetNodeID = "  " }, want: ErrMissingField},
		{name: "target node newline", mutate: func(c *ClientConfig) { c.TargetNodeID = "a\nb" }, want: ErrInvalidConfig},
		{name: "negative duration", mutate: func(c *ClientConfig) { c.Duration = -time.Second }, want: ErrInvalidConfig},
		{name: "blank output path", mutate: func(c *ClientConfig) { c.OutputPath = "  " }, want: ErrMissingField},
		{name: "output path NUL", mutate: func(c *ClientConfig) { c.OutputPath = "/tmp/a\x00b" }, want: ErrInvalidConfig},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := DefaultClientConfig()
			tt.mutate(&cfg)
			if err := cfg.Validate(); !errors.Is(err, tt.want) {
				t.Fatalf("Validate() = %v, want %v", err, tt.want)
			}
		})
	}
	if _, err := ParseClient([]string{"-plugin", "/a", "-duration", "-1s"}, io.Discard); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("ParseClient(negative duration) = %v, want ErrInvalidConfig", err)
	}
}
