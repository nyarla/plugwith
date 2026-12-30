package agent_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/proto"
)

func TestPWN203AgentForwardsPluginHostParamChange(t *testing.T) {
	dir := t.TempDir()
	pluginPath := filepath.Join(dir, "effect.clap")
	if err := os.WriteFile(pluginPath, []byte("not loaded"), 0o644); err != nil {
		t.Fatalf("write plugin: %v", err)
	}
	createResult := fakeInstanceResult(
		"clap", "Effect", "Test Vendor", "com.example.effect",
		2, 2, 0, 0, 48000, 128)
	scriptPath := filepath.Join(dir, "event-pluginhost.sh")
	script := fmt.Sprintf(`#!/bin/sh
printf '{"v":1,"type":"ready","id":"r1","payload":{"pid":%%s,"udpEndpoint":{"host":"127.0.0.1","port":20000}}}\n' "$$"
while IFS= read -r line; do
	id=$(printf '%%s\n' "$line" | sed -n 's/^{"v":1,"type":"[^"]*","id":"\([^"]*\)".*/\1/p')
	case "$line" in
		*'"type":"instance.create"'*)
			printf '{"v":1,"type":"instance.create","id":"resp-create","replyTo":"%%s","ok":true,"result":%s}\n' "$id"
			;;
		*'"type":"param.get"'*)
			printf '{"v":1,"type":"event.param_changed","id":"evt-1","payload":{"parameterId":"id:2","value":0.75,"index":1,"display":"On"}}\n'
			printf '{"v":1,"type":"param.get","id":"resp-get","replyTo":"%%s","ok":true,"result":{"index":1,"parameterId":"id:2","value":0.75,"display":"On"}}\n' "$id"
			;;
		*'"type":"instance.destroy"'*)
			printf '{"v":1,"type":"instance.destroy","id":"resp-destroy","replyTo":"%%s","ok":true,"result":{"state":"stopped"}}\n' "$id"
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
`, createResult)
	if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
		t.Fatalf("write event pluginHost: %v", err)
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

	createMsg := requestOK(t, conn, proto.TypeInstanceCreate, "sess-pwn203", &proto.InstanceCreate{
		Plugin: proto.PluginSelection{Path: pluginPath},
	})
	info, ok := createMsg.Result.(*proto.InstanceInfo)
	if !ok || info == nil || info.InstanceID == "" {
		t.Fatalf("instance.create result = %#v", createMsg.Result)
	}
	getMsg := requestOK(t, conn, proto.TypeParamGet, "sess-pwn203", &proto.ParamGet{
		InstanceID:  info.InstanceID,
		ParameterID: "id:2",
	})
	if got, ok := getMsg.Result.(*proto.ParamValue); !ok || got == nil || got.ParameterID != "id:2" {
		t.Fatalf("param.get result = %#v", getMsg.Result)
	}

	select {
	case msg := <-conn.Events():
		if msg == nil || msg.Type != proto.TypeEventParamChanged || msg.SessionID != "sess-pwn203" {
			t.Fatalf("forwarded event message = %#v", msg)
		}
		event, ok := msg.Payload.(*proto.EventParamChanged)
		if !ok || event == nil || event.InstanceID != info.InstanceID ||
			event.ParameterID != "id:2" || event.Value != 0.75 ||
			event.Index == nil || *event.Index != 1 || event.Display != "On" {
			t.Fatalf("forwarded event payload = %#v, want instance %q", msg.Payload, info.InstanceID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for forwarded event.param_changed")
	}

	requestOK(t, conn, proto.TypeInstanceDestroy, "sess-pwn203", &proto.InstanceDestroy{InstanceID: info.InstanceID})
	if err := sup.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
