package agent_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nyarla/plugwith/internal/clapfixture"
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/proto"
)

func TestPWN202AgentParameterRelay(t *testing.T) {
	requirePWN103Fixtures(t)
	pluginPath, err := clapfixture.BuildVariant("gain")
	if err != nil {
		t.Fatalf("build CLAP fixture: %v", err)
	}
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

	before := &proto.ParamList{InstanceID: "inst-1"}
	if perr := requestError(t, conn, proto.TypeParamList, "sess-pwn202", before); perr.Code != proto.ErrorCodeUnknownInstance {
		t.Fatalf("param.list before instance code = %s, want unknown_instance (%v)", perr.Code, perr)
	}

	createMsg := requestOK(t, conn, proto.TypeInstanceCreate, "sess-pwn202", &proto.InstanceCreate{
		Plugin: proto.PluginSelection{Path: pluginPath},
	})
	info, ok := createMsg.Result.(*proto.InstanceInfo)
	if !ok || info == nil {
		t.Fatalf("instance.create result = %#v", createMsg.Result)
	}

	if perr := requestError(t, conn, proto.TypeParamList, "other-session",
		&proto.ParamList{InstanceID: info.InstanceID}); perr.Code != proto.ErrorCodeUnknownSession {
		t.Fatalf("param.list wrong session code = %s, want unknown_session (%v)", perr.Code, perr)
	}
	if perr := requestError(t, conn, proto.TypeParamGet, "sess-pwn202",
		&proto.ParamGet{InstanceID: "missing", ParameterID: "id:1"}); perr.Code != proto.ErrorCodeUnknownInstance {
		t.Fatalf("param.get wrong instance code = %s, want unknown_instance (%v)", perr.Code, perr)
	}

	listMsg := requestOK(t, conn, proto.TypeParamList, "sess-pwn202", &proto.ParamList{InstanceID: info.InstanceID})
	list, ok := listMsg.Result.(*proto.ParamListResult)
	if !ok || list == nil {
		t.Fatalf("param.list result = %#v", listMsg.Result)
	}
	if list.InstanceID != info.InstanceID || len(list.Parameters) != 10 {
		t.Fatalf("param.list = %+v, want 10 parameters", list)
	}
	first := list.Parameters[0]
	if first.Index != 0 || first.ParameterID != "id:1" || first.Name != "Gain" ||
		first.Value != 0.5 || first.DefaultValue != 0.5 || first.Display != "+0.00 dB" ||
		!first.Automatable || first.ReadOnly {
		t.Fatalf("param.list[0] = %+v", first)
	}

	index := 0
	getMsg := requestOK(t, conn, proto.TypeParamGet, "sess-pwn202", &proto.ParamGet{
		InstanceID: info.InstanceID, Index: &index, ParameterID: "id:1",
	})
	got, ok := getMsg.Result.(*proto.ParamValue)
	if !ok || got == nil {
		t.Fatalf("param.get result = %#v", getMsg.Result)
	}
	if got.InstanceID != info.InstanceID || got.Index != 0 || got.ParameterID != "id:1" ||
		got.Value != 0.5 || got.Display != "+0.00 dB" {
		t.Fatalf("param.get = %+v", got)
	}

	setMsg := requestOK(t, conn, proto.TypeParamSet, "sess-pwn202", &proto.ParamSet{
		InstanceID: info.InstanceID, ParameterID: "id:1", Value: 0.25,
	})
	set, ok := setMsg.Result.(*proto.ParamValue)
	if !ok || set == nil {
		t.Fatalf("param.set result = %#v", setMsg.Result)
	}
	if set.InstanceID != info.InstanceID || set.Index != 0 || set.ParameterID != "id:1" ||
		set.Value != 0.25 || set.Display != "-10.00 dB" {
		t.Fatalf("param.set = %+v", set)
	}
	getMsg = requestOK(t, conn, proto.TypeParamGet, "sess-pwn202", &proto.ParamGet{
		InstanceID: info.InstanceID, ParameterID: "id:1",
	})
	got = getMsg.Result.(*proto.ParamValue)
	if got.Value != 0.25 || got.Display != "-10.00 dB" {
		t.Fatalf("param.get after set = %+v", got)
	}
	if perr := requestError(t, conn, proto.TypeParamSet, "sess-pwn202", &proto.ParamSet{
		InstanceID: info.InstanceID, ParameterID: "id:3", Value: 0.5,
	}); perr.Code != proto.ErrorCodeParameterReadOnly {
		t.Fatalf("read-only param.set code = %s, want parameter_read_only (%v)", perr.Code, perr)
	}
	if perr := requestError(t, conn, proto.TypeParamGet, "sess-pwn202", &proto.ParamGet{
		InstanceID: info.InstanceID, ParameterID: "id:999",
	}); perr.Code != proto.ErrorCodeParameterNotFound {
		t.Fatalf("unknown param.get code = %s, want parameter_not_found (%v)", perr.Code, perr)
	}
	// Structured parameter errors must not tear down the pluginHost.
	listMsg = requestOK(t, conn, proto.TypeParamList, "sess-pwn202", &proto.ParamList{InstanceID: info.InstanceID})
	if result, ok := listMsg.Result.(*proto.ParamListResult); !ok || result == nil || len(result.Parameters) != 10 {
		t.Fatalf("param.list after errors = %#v", listMsg.Result)
	}

	pid := waitPIDFile(t, pidFile)
	requestOK(t, conn, proto.TypeInstanceDestroy, "sess-pwn202", &proto.InstanceDestroy{InstanceID: info.InstanceID})
	waitProcessGone(t, pid)
	if err := sup.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestPWN202AgentParamTimeout(t *testing.T) {
	requirePWN103Fixtures(t)
	pluginPath, err := clapfixture.BuildVariant("gain")
	if err != nil {
		t.Fatalf("build CLAP fixture: %v", err)
	}
	wrapper, pidFile := writePIDPluginHostScript(t, builtTestPluginHost(t))
	cfg := config.DefaultAgentConfig()
	cfg.PluginHostPath = wrapper
	cfg.PluginPaths = []string{pluginPath}
	cfg.UDP = freeUDPConfig(t)
	opts := testOptions()
	opts.PluginHostStartTimeout = 2 * time.Second
	opts.PluginHostRequestTimeout = 150 * time.Millisecond
	opts.InstanceCreateTimeout = 5 * time.Second
	opts.PluginHostShutdownTimeout = 2 * time.Second
	sup, _, conn := startPluginHostTestSupervisor(t, cfg, opts)

	createMsg := requestOK(t, conn, proto.TypeInstanceCreate, "sess-timeout", &proto.InstanceCreate{
		Plugin: proto.PluginSelection{Path: pluginPath},
	})
	info := createMsg.Result.(*proto.InstanceInfo)
	pid := waitPIDFile(t, pidFile)
	stopProcess(t, pid)

	if perr := requestError(t, conn, proto.TypeParamGet, "sess-timeout", &proto.ParamGet{
		InstanceID: info.InstanceID, ParameterID: "id:1",
	}); perr.Code != proto.ErrorCodeTimeout {
		t.Fatalf("param.get timeout code = %s, want timeout (%v)", perr.Code, perr)
	}
	waitProcessGone(t, pid)
	if perr := requestError(t, conn, proto.TypeParamList, "sess-timeout",
		&proto.ParamList{InstanceID: info.InstanceID}); perr.Code != proto.ErrorCodeUnknownInstance {
		t.Fatalf("param.list after timeout code = %s, want unknown_instance (%v)", perr.Code, perr)
	}
	if err := sup.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestPWN202AgentParamPluginHostCrash(t *testing.T) {
	dir := t.TempDir()
	pluginPath := filepath.Join(dir, "effect.clap")
	if err := os.WriteFile(pluginPath, []byte("not loaded"), 0o644); err != nil {
		t.Fatalf("write plugin: %v", err)
	}
	pidFile := filepath.Join(dir, "pluginhost.pid")
	createResult := fakeInstanceResult(
		"clap", "Effect", "Test Vendor", "com.example.effect",
		2, 2, 0, 0, 48000, 128)
	scriptPath := filepath.Join(dir, "crash-pluginhost.sh")
	script := fmt.Sprintf(`#!/bin/sh
echo $$ > %s
printf '{"v":1,"type":"ready","id":"r1","payload":{"pid":%%s,"udpEndpoint":{"host":"127.0.0.1","port":20000}}}\n' "$$"
while IFS= read -r line; do
	id=$(printf '%%s\n' "$line" | sed -n 's/^{"v":1,"type":"[^"]*","id":"\([^"]*\)".*/\1/p')
	case "$line" in
		*'"type":"instance.create"'*)
			printf '{"v":1,"type":"instance.create","id":"resp-create","replyTo":"%%s","ok":true,"result":%s}\n' "$id"
			;;
		*'"type":"param.list"'*)
			exit 1
			;;
		*'"type":"shutdown"'*)
			printf '{"v":1,"type":"shutdown","id":"resp-shutdown","replyTo":"%%s","ok":true,"result":{"state":"stopped"}}\n' "$id"
			exit 0
			;;
		*)
			printf '{"v":1,"type":"error","id":"resp-error","replyTo":"%%s","ok":false,"error":{"code":"unsupported_message","message":"unsupported"}}\n' "$id"
			;;
	esac
done
`, shellQuote(pidFile), createResult)
	if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
		t.Fatalf("write crashing pluginHost: %v", err)
	}
	cfg := config.DefaultAgentConfig()
	cfg.PluginHostPath = scriptPath
	cfg.PluginPaths = []string{pluginPath}
	cfg.UDP = freeUDPConfig(t)
	opts := testOptions()
	opts.PluginHostStartTimeout = 2 * time.Second
	opts.PluginHostRequestTimeout = time.Second
	opts.InstanceCreateTimeout = 2 * time.Second
	opts.PluginHostShutdownTimeout = time.Second
	sup, _, conn := startPluginHostTestSupervisor(t, cfg, opts)

	createMsg := requestOK(t, conn, proto.TypeInstanceCreate, "sess-crash", &proto.InstanceCreate{
		Plugin: proto.PluginSelection{Path: pluginPath},
	})
	info := createMsg.Result.(*proto.InstanceInfo)
	pid := waitPIDFile(t, pidFile)
	if perr := requestError(t, conn, proto.TypeParamList, "sess-crash",
		&proto.ParamList{InstanceID: info.InstanceID}); perr.Code != proto.ErrorCodeNodeUnavailable {
		t.Fatalf("param.list after pluginHost exit code = %s, want node_unavailable (%v)", perr.Code, perr)
	}
	waitProcessGone(t, pid)
	if perr := requestError(t, conn, proto.TypeParamList, "sess-crash",
		&proto.ParamList{InstanceID: info.InstanceID}); perr.Code != proto.ErrorCodeUnknownInstance {
		t.Fatalf("param.list after crash cleanup code = %s, want unknown_instance (%v)", perr.Code, perr)
	}
	if err := sup.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
