package daemon_test

import (
	"context"
	"testing"

	"github.com/nyarla/plugwith/network/daemon"
	"github.com/nyarla/plugwith/network/proto"
)

func pwn103IntPtr(value int) *int { return &value }

func pwn103BaseInstanceInfo() *proto.InstanceInfo {
	return &proto.InstanceInfo{
		InstanceID:      "node-inst-1",
		UDPEndpoint:     &proto.UDPEndpoint{Host: "127.0.0.1", Port: 25000},
		Ports:           proto.AudioPorts{AudioIn: 3, AudioOut: 2, MidiIn: 1, MidiOut: 1},
		Format:          proto.FormatVST3,
		Name:            "Gain",
		Vendor:          "nyarla",
		PluginID:        "123456789abcdef00fedcba987654321",
		LatencySamples:  pwn103IntPtr(12),
		TailSamples:     pwn103IntPtr(-1),
		SampleFormats:   []string{"float32", "float64"},
		SampleRate:      48000,
		FramesPerPacket: 64,
		State:           proto.InstanceCreated,
	}
}

func TestPWN103DaemonPropagatesInstanceMetadata(t *testing.T) {
	tc := startTestDaemon(t, daemon.Options{})
	stub := newAgentStub(t, tc, "agent-1", []proto.CatalogEntry{{
		Format: proto.FormatVST3,
		Name:   "Gain",
		Path:   "/plugins/gain.vst3",
	}}, agentHooks{
		create: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
			return pwn103BaseInstanceInfo(), nil, true
		},
	})
	_ = stub
	client, _ := registerClient(t, tc, "ctl-1")
	session := createSession(t, client, "metadata")

	info := createInstance(t, client, session.SessionID, &proto.InstanceCreate{
		Plugin: proto.PluginSelection{Format: proto.FormatVST3, Path: "/plugins/gain.vst3"},
	})
	if info.Format != proto.FormatVST3 || info.Name != "Gain" || info.Vendor != "nyarla" ||
		info.PluginID != "123456789abcdef00fedcba987654321" ||
		info.Ports.AudioIn != 3 || info.Ports.AudioOut != 2 ||
		info.Ports.MidiIn != 1 || info.Ports.MidiOut != 1 ||
		info.SampleRate != 48000 || info.FramesPerPacket != 64 {
		t.Fatalf("instance.create metadata = %+v", info)
	}
	if info.LatencySamples == nil || *info.LatencySamples != 12 ||
		info.TailSamples == nil || *info.TailSamples != -1 {
		t.Fatalf("instance.create latency/tail = %v/%v", info.LatencySamples, info.TailSamples)
	}
	if len(info.SampleFormats) != 2 || info.SampleFormats[0] != "float32" || info.SampleFormats[1] != "float64" {
		t.Fatalf("instance.create sampleFormats = %v", info.SampleFormats)
	}

	sess, ok := tc.srv.Session(session.SessionID)
	if !ok || len(sess.Instances) != 1 {
		t.Fatalf("session = %+v, %v", sess, ok)
	}
	inst := sess.Instances[0]
	if inst.Format != proto.FormatVST3 || inst.Name != "Gain" || inst.Vendor != "nyarla" ||
		inst.PluginID != "123456789abcdef00fedcba987654321" ||
		inst.Ports.AudioIn != 3 || inst.Ports.AudioOut != 2 ||
		inst.Ports.MidiIn != 1 || inst.Ports.MidiOut != 1 ||
		inst.SampleRate != 48000 || inst.FramesPerPacket != 64 {
		t.Fatalf("session instance metadata = %+v", inst)
	}
	if inst.LatencySamples == nil || *inst.LatencySamples != 12 ||
		inst.TailSamples == nil || *inst.TailSamples != -1 {
		t.Fatalf("session instance latency/tail = %v/%v", inst.LatencySamples, inst.TailSamples)
	}
	if len(inst.SampleFormats) != 2 || inst.SampleFormats[0] != "float32" || inst.SampleFormats[1] != "float64" {
		t.Fatalf("session instance sampleFormats = %v", inst.SampleFormats)
	}

	// Mutating the returned response must not modify the stored snapshot.
	*info.LatencySamples = 99
	info.SampleFormats[0] = "float64"
	sess, _ = tc.srv.Session(session.SessionID)
	if sess.Instances[0].LatencySamples == nil || *sess.Instances[0].LatencySamples != 12 ||
		sess.Instances[0].SampleFormats[0] != "float32" {
		t.Fatalf("response mutation leaked into session snapshot: %+v", sess.Instances[0])
	}
}

func TestPWN103DaemonRejectsMissingOrInvalidInstanceMetadata(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*proto.InstanceInfo)
	}{
		{name: "missing format", mutate: func(i *proto.InstanceInfo) { i.Format = "" }},
		{name: "missing name", mutate: func(i *proto.InstanceInfo) { i.Name = "" }},
		{name: "missing sample rate", mutate: func(i *proto.InstanceInfo) { i.SampleRate = 0 }},
		{name: "missing frames per packet", mutate: func(i *proto.InstanceInfo) { i.FramesPerPacket = 0 }},
		{name: "sample rate mismatch", mutate: func(i *proto.InstanceInfo) { i.SampleRate = 44100 }},
	}
	for _, tcCase := range tests {
		t.Run(tcCase.name, func(t *testing.T) {
			tc := startTestDaemon(t, daemon.Options{})
			stub := newAgentStub(t, tc, "agent-1", gainCatalog("/plugins/gain.clap"), agentHooks{
				create: func(context.Context, *proto.Message) (any, *proto.Error, bool) {
					info := pwn103BaseInstanceInfo()
					tcCase.mutate(info)
					return info, nil, true
				},
			})
			client, _ := registerClient(t, tc, "ctl-1")
			session := createSession(t, client, "invalid-metadata")
			expectRequestError(t, client, proto.TypeInstanceCreate, session.SessionID,
				gainCreate("/plugins/gain.clap"), proto.ErrorCodeInvalidMessage)
			closes := stub.closeRecords()
			if len(closes) != 1 {
				t.Fatalf("cleanup session.close records = %#v, want 1", closes)
			}
			sess, _ := tc.srv.Session(session.SessionID)
			if len(sess.Instances) != 0 {
				t.Fatalf("instances after rejected metadata = %#v", sess.Instances)
			}
		})
	}
}
