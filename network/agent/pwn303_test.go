package agent_test

import (
	"testing"
	"time"

	"github.com/nyarla/plugwith/internal/clapfixture"
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/proto"
)

func TestPWN303PluginProcessErrorForwardsStreamStateEvent(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping native CLAP fixture in short mode")
	}
	path, err := clapfixture.BuildVariant("gain-process-error-after")
	if err != nil {
		t.Fatalf("build process-error fixture: %v", err)
	}
	wrapper, pidFile := writePIDPluginHostScript(t, builtTestPluginHost(t))
	udp := freeUDPConfig(t)
	cfg := config.DefaultAgentConfig()
	cfg.NodeID = "agent-pwn303"
	cfg.PluginHostPath = wrapper
	cfg.PluginPaths = []string{path}
	cfg.UDP = udp
	opts := testOptions()
	opts.PluginHostStartTimeout = 2 * time.Second
	opts.PluginHostRequestTimeout = time.Second
	opts.InstanceCreateTimeout = 5 * time.Second
	opts.PluginHostShutdownTimeout = 2 * time.Second
	_, _, conn := startPluginHostTestSupervisor(t, cfg, opts)

	msg := requestOK(t, conn, proto.TypeInstanceCreate, "sess-pwn303", &proto.InstanceCreate{
		Plugin:     proto.PluginSelection{Format: proto.FormatCLAP, Path: path},
		SampleRate: 48000,
	})
	info, ok := msg.Result.(*proto.InstanceInfo)
	if !ok || info == nil {
		t.Fatalf("instance.create result = %#v", msg.Result)
	}
	msg = requestOK(t, conn, proto.TypeStreamOpen, "sess-pwn303", &proto.StreamOpen{
		StreamID:        9,
		Media:           proto.MediaAudio,
		Channels:        2,
		SampleRate:      48000,
		FramesPerPacket: 128,
	})
	if _, ok := msg.Result.(*proto.StreamOpenResult); !ok {
		t.Fatalf("stream.open result = %#v", msg.Result)
	}
	requestOK(t, conn, proto.TypeStreamStart, "sess-pwn303", &proto.StreamStart{StreamID: 9})
	pid := waitPIDFile(t, pidFile)

	var streamEvent *proto.Message
	deadline := time.After(5 * time.Second)
	for streamEvent == nil {
		select {
		case event, ok := <-conn.Events():
			if !ok {
				t.Fatal("daemon events channel closed")
			}
			if event.Type == proto.TypeEventStreamState {
				streamEvent = event
			}
		case <-deadline:
			t.Fatal("timed out waiting for stream failure event")
		}
	}
	payload, ok := streamEvent.Payload.(*proto.EventStreamState)
	if !ok || payload == nil || payload.StreamID != 9 || payload.State != proto.StreamFailed ||
		payload.Error == nil || payload.Error.Code != proto.ErrorCodePluginLoadFailed {
		t.Fatalf("event.stream_state = %#v", streamEvent)
	}
	if streamEvent.SessionID != "sess-pwn303" {
		t.Fatalf("event.stream_state session = %q", streamEvent.SessionID)
	}
	// The instance remains alive after a stream failure and can be closed and
	// destroyed normally.
	requestOK(t, conn, proto.TypeStreamClose, "sess-pwn303", &proto.StreamClose{StreamID: 9, Reason: "failed"})
	requestOK(t, conn, proto.TypeInstanceDestroy, "sess-pwn303", &proto.InstanceDestroy{InstanceID: info.InstanceID})
	waitProcessGone(t, pid)
	waitUDPPortFree(t, info.UDPEndpoint.Port)
}
