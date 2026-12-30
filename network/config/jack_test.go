package config

import (
	"bytes"
	"errors"
	"flag"
	"io"
	"strings"
	"testing"

	"github.com/nyarla/plugwith/logging"
)

func TestDefaultJackConfig(t *testing.T) {
	cfg := DefaultJackConfig()
	if cfg.DaemonURL != DefaultDaemonURL || cfg.NodeID != DefaultJackNodeID ||
		cfg.Name != DefaultJackName || cfg.FramesPerPacket != DefaultFramesPerPacket {
		t.Fatalf("DefaultJackConfig() = %+v", cfg)
	}
	if cfg.UDP != (UDPConfig{BindHost: "127.0.0.1", PortMin: 20200, PortMax: 20299}) {
		t.Fatalf("DefaultJackConfig().UDP = %+v", cfg.UDP)
	}
	if err := cfg.Validate(); !errors.Is(err, ErrMissingField) {
		t.Fatalf("DefaultJackConfig().Validate() = %v, want ErrMissingField", err)
	}
	cfg.PluginPath = "/plugins/test.clap"
	if err := cfg.Validate(); err != nil {
		t.Fatalf("JackConfig with plugin Validate() = %v", err)
	}
}

func TestParseJackFlagsAndValidation(t *testing.T) {
	cfg, err := ParseJack([]string{
		"-daemon-url", "ws://127.0.0.1:7070/v1/control",
		"-node-id", "jack-test",
		"-target-node-id", "agent-2",
		"-plugin", "/plugins/test.clap",
		"-plugin-id", "jp.nyarla.test",
		"-format", "clap",
		"-name", "test-jack",
		"-frames-per-packet", "64",
		"-param", "id:1=0.35",
		"-param", "index:0=0.5",
		"-udp-host", "127.0.0.1",
		"-udp-port-min", "23000",
		"-udp-port-max", "23010",
	}, io.Discard)
	if err != nil {
		t.Fatalf("ParseJack: %v", err)
	}
	if cfg.DaemonURL != "ws://127.0.0.1:7070/v1/control" ||
		cfg.NodeID != "jack-test" || cfg.TargetNodeID != "agent-2" ||
		cfg.PluginPath != "/plugins/test.clap" || cfg.PluginID != "jp.nyarla.test" ||
		cfg.PluginFormat != "clap" || cfg.Name != "test-jack" ||
		cfg.FramesPerPacket != 64 || len(cfg.Params) != 2 ||
		cfg.Params[0].ParameterID != "id:1" || cfg.Params[0].Value != 0.35 ||
		cfg.Params[1].Index == nil || *cfg.Params[1].Index != 0 || cfg.Params[1].Value != 0.5 {
		t.Fatalf("ParseJack = %+v", cfg)
	}
	if cfg.UDP != (UDPConfig{BindHost: "127.0.0.1", PortMin: 23000, PortMax: 23010}) {
		t.Fatalf("ParseJack UDP = %+v", cfg.UDP)
	}

	for _, args := range [][]string{
		{},
		{"-plugin", "/a.clap", "-format", "au"},
		{"-plugin", "/a.so", "-format", "vst2", "-plugin-id", "x"},
		{"-plugin", "/a.clap", "-frames-per-packet", "0"},
		{"-plugin", "/a.clap", "-frames-per-packet", "293"},
		{"-plugin", "/a.clap", "-frames-per-packet", "65536"},
		{"-plugin", "/a.clap", "-param", "id:1=2"},
		{"-plugin", "/a.clap", "-name", "  "},
		{"-plugin", "/a.clap", "-daemon-url", "http://127.0.0.1:7070/v1/control"},
		{"-plugin", "/a.clap", "-udp-port-min", "30000", "-udp-port-max", "29999"},
	} {
		if _, err := ParseJack(args, io.Discard); err == nil {
			t.Errorf("ParseJack(%q) succeeded", args)
		}
	}

	cfg, err = ParseJack([]string{"-version"}, io.Discard)
	if err != nil {
		t.Fatalf("ParseJack(-version): %v", err)
	}
	if !cfg.Version {
		t.Fatalf("ParseJack(-version).Version = false")
	}

	var out bytes.Buffer
	if _, err := ParseJack([]string{"-h"}, &out); !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("ParseJack(-h) = %v, want flag.ErrHelp", err)
	}
	if !strings.Contains(out.String(), "-daemon-url") || !strings.Contains(out.String(), "-frames-per-packet") {
		t.Fatalf("help output = %q", out.String())
	}
}

func TestParseJackLoggingFlagsDebugAndEnvironment(t *testing.T) {
	t.Setenv("PWNET_JACK_LOG_LEVEL", "warn")
	t.Setenv("PWNET_JACK_LOG_FILE", "jack-env.log")
	cfg, err := ParseJack([]string{"-plugin", "/a.clap"}, io.Discard)
	if err != nil {
		t.Fatalf("ParseJack env: %v", err)
	}
	if cfg.Logging.Level != logging.LevelWarn || cfg.Logging.File != "jack-env.log" {
		t.Fatalf("Logging = %+v, want warn/jack-env.log", cfg.Logging)
	}

	cfg, err = ParseJack([]string{"-plugin", "/a.clap", "-log-level", "error", "-log-file", "cli.log"}, io.Discard)
	if err != nil {
		t.Fatalf("ParseJack flags: %v", err)
	}
	if cfg.Logging.Level != logging.LevelError || cfg.Logging.File != "cli.log" {
		t.Fatalf("Logging = %+v, want error/cli.log", cfg.Logging)
	}

	cfg, err = ParseJack([]string{"-plugin", "/a.clap", "-debug"}, io.Discard)
	if err != nil {
		t.Fatalf("ParseJack debug: %v", err)
	}
	if !cfg.Debug || cfg.Logging.Level != logging.LevelDebug {
		t.Fatalf("ParseJack debug config = %+v", cfg)
	}

	t.Setenv("PWNET_JACK_LOG_LEVEL", "verbose")
	if _, err := ParseJack([]string{"-plugin", "/a.clap"}, io.Discard); err == nil {
		t.Fatal("ParseJack accepted invalid PWNET_JACK_LOG_LEVEL")
	}
	if _, err := ParseJack([]string{"-plugin", "/a.clap", "-debug"}, io.Discard); err != nil {
		t.Fatalf("ParseJack(-debug) with invalid env: %v", err)
	}
	if cfg, err := ParseJack([]string{"-plugin", "/a.clap", "-log-level", "info"}, io.Discard); err != nil || cfg.Logging.Level != logging.LevelInfo {
		t.Fatalf("ParseJack explicit log level with invalid env = %+v, %v", cfg, err)
	}
}
