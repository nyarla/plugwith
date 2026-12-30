package agent_test

import (
	"runtime"
	"testing"
	"time"

	"github.com/nyarla/plugwith/internal/clapfixture"
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/proto"
)

func requirePWN102CLAPFixture(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping native CLAP fixture in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native CLAP fixture is not available on %s", runtime.GOOS)
	}
	if _, err := clapfixture.Compiler(); err != nil {
		t.Skipf("C compiler not available: %v", err)
	}
	path, err := clapfixture.Build(clapfixture.Spec{
		Name:   "gain-bundled",
		Source: "gain",
		Flags:  []string{"-DPWCLAP_BUNDLED=1"},
	})
	if err != nil {
		t.Fatalf("build bundled CLAP fixture: %v", err)
	}
	return path
}

func TestPWN102InstanceCreatePluginIDErrorsCleanUpPluginHost(t *testing.T) {
	pluginPath := requirePWN102CLAPFixture(t)
	wrapper, pidFile := writePIDPluginHostScript(t, builtTestPluginHost(t))
	cfg := config.DefaultAgentConfig()
	cfg.PluginHostPath = wrapper
	cfg.PluginPaths = []string{pluginPath}
	cfg.UDP = freeUDPConfig(t)
	opts := testOptions()
	opts.PluginHostStartTimeout = 2 * time.Second
	opts.PluginHostRequestTimeout = time.Second
	opts.InstanceCreateTimeout = 5 * time.Second
	opts.PluginHostShutdownTimeout = 2 * time.Second
	sup, _, conn := startPluginHostTestSupervisor(t, cfg, opts)

	invalidID := &proto.InstanceCreate{
		Plugin: proto.PluginSelection{Format: proto.FormatCLAP, Path: pluginPath, ID: "does.not.exist"},
	}
	if perr := requestError(t, conn, proto.TypeInstanceCreate, "sess-pwn102", invalidID); perr.Code != proto.ErrorCodePluginLoadFailed {
		t.Fatalf("invalid ID instance.create code = %s, want plugin_load_failed (%v)", perr.Code, perr)
	}
	pid := waitPIDFile(t, pidFile)
	waitProcessGone(t, pid)

	valid := &proto.InstanceCreate{
		Plugin: proto.PluginSelection{
			Format: proto.FormatCLAP,
			Path:   pluginPath,
			ID:     "jp.nyarla.plugwith.gain",
		},
	}
	msg := requestOK(t, conn, proto.TypeInstanceCreate, "sess-pwn102", valid)
	info, ok := msg.Result.(*proto.InstanceInfo)
	if !ok || info == nil {
		t.Fatalf("valid instance.create result = %#v", msg.Result)
	}
	if info.Format != proto.FormatCLAP || info.Name != "Gain" ||
		info.PluginID != "jp.nyarla.plugwith.gain" ||
		info.Ports.AudioIn != 2 || info.Ports.AudioOut != 2 ||
		info.Ports.MidiIn != 1 || info.Ports.MidiOut != 1 {
		t.Fatalf("valid InstanceInfo = %+v", info)
	}
	pid = waitPIDFile(t, pidFile)
	requestOK(t, conn, proto.TypeInstanceDestroy, "sess-pwn102", &proto.InstanceDestroy{InstanceID: info.InstanceID})
	waitProcessGone(t, pid)
	if err := sup.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestPWN102ActivationFailureCleansUpPluginHost(t *testing.T) {
	pluginPath := requirePWN102CLAPFixture(t)
	t.Setenv("PWCLAP_REJECT_SAMPLE_RATE", "48000")
	wrapper, pidFile := writePIDPluginHostScript(t, builtTestPluginHost(t))
	cfg := config.DefaultAgentConfig()
	cfg.PluginHostPath = wrapper
	cfg.PluginPaths = []string{pluginPath}
	cfg.UDP = freeUDPConfig(t)
	opts := testOptions()
	opts.PluginHostStartTimeout = 2 * time.Second
	opts.PluginHostRequestTimeout = time.Second
	opts.InstanceCreateTimeout = 5 * time.Second
	opts.PluginHostShutdownTimeout = 2 * time.Second
	sup, _, conn := startPluginHostTestSupervisor(t, cfg, opts)

	payload := &proto.InstanceCreate{
		Plugin: proto.PluginSelection{
			Format: proto.FormatCLAP,
			Path:   pluginPath,
			ID:     "jp.nyarla.plugwith.gain",
		},
	}
	if perr := requestError(t, conn, proto.TypeInstanceCreate, "sess-activate", payload); perr.Code != proto.ErrorCodePluginLoadFailed {
		t.Fatalf("activate failure code = %s, want plugin_load_failed (%v)", perr.Code, perr)
	}
	pid := waitPIDFile(t, pidFile)
	waitProcessGone(t, pid)
	if err := sup.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
