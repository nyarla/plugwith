package agent_test

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nyarla/plugwith/internal/clapfixture"
	"github.com/nyarla/plugwith/network/agent"
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/daemon"
	"github.com/nyarla/plugwith/network/pluginhost"
	"github.com/nyarla/plugwith/network/proto"
	"github.com/nyarla/plugwith/network/transport"
)

func TestPWN307AgentForwardsAudioAndMIDIStreamsTogether(t *testing.T) {
	dir := t.TempDir()
	pluginPath := filepath.Join(dir, "effect.clap")
	if err := os.WriteFile(pluginPath, []byte("not loaded"), 0o644); err != nil {
		t.Fatalf("write plugin: %v", err)
	}
	createResult := fakeInstanceResult(
		"clap", "Effect", "Test Vendor", "com.example.effect",
		2, 2, 1, 1, 48000, 128)
	script, pidFile, requestsFile := writeFakePluginHost(t, createResult)
	cfg := config.DefaultAgentConfig()
	cfg.PluginHostPath = script
	cfg.PluginPaths = []string{pluginPath}
	cfg.UDP = freeUDPConfig(t)
	opts := testOptions()
	opts.PluginHostStartTimeout = 2 * time.Second
	opts.PluginHostRequestTimeout = time.Second
	opts.InstanceCreateTimeout = 2 * time.Second
	opts.PluginHostShutdownTimeout = time.Second
	sup, _, conn := startPluginHostTestSupervisor(t, cfg, opts)

	msg := requestOK(t, conn, proto.TypeInstanceCreate, "sess-pwn307", &proto.InstanceCreate{
		Plugin: proto.PluginSelection{Path: pluginPath},
	})
	info, ok := msg.Result.(*proto.InstanceInfo)
	if !ok || info == nil || info.Ports != (proto.AudioPorts{AudioIn: 2, AudioOut: 2, MidiIn: 1, MidiOut: 1}) {
		t.Fatalf("instance.create result = %#v", msg.Result)
	}

	const audioID, midiID uint64 = 7, 8
	msg = requestOK(t, conn, proto.TypeStreamOpen, "sess-pwn307", &proto.StreamOpen{
		StreamID: audioID, Media: proto.MediaAudio, Channels: 2,
		SampleRate: 48000, FramesPerPacket: 128,
	})
	if opened, ok := msg.Result.(*proto.StreamOpenResult); !ok || opened == nil || opened.StreamID != audioID {
		t.Fatalf("audio stream.open result = %#v", msg.Result)
	}
	msg = requestOK(t, conn, proto.TypeStreamOpen, "sess-pwn307", &proto.StreamOpen{
		StreamID: midiID, Media: proto.MediaMIDI,
		SampleRate: 48000, FramesPerPacket: 128,
	})
	if opened, ok := msg.Result.(*proto.StreamOpenResult); !ok || opened == nil || opened.StreamID != midiID {
		t.Fatalf("MIDI stream.open result = %#v", msg.Result)
	}

	requests := readFakePluginHostRequests(t, requestsFile)
	var opens []*pluginhost.Message
	for _, m := range requests {
		if m.Type == pluginhost.TypeStreamOpen {
			opens = append(opens, m)
		}
	}
	if len(opens) != 2 {
		t.Fatalf("stream.open forwarded = %d, want 2", len(opens))
	}
	audioOpen, ok := opens[0].Payload.(*pluginhost.StreamOpen)
	if !ok || audioOpen == nil || audioOpen.StreamID != audioID || audioOpen.Media != pluginhost.MediaAudio {
		t.Fatalf("forwarded audio stream.open = %#v", opens[0].Payload)
	}
	midiOpen, ok := opens[1].Payload.(*pluginhost.StreamOpen)
	if !ok || midiOpen == nil || midiOpen.StreamID != midiID || midiOpen.Media != pluginhost.MediaMIDI ||
		midiOpen.Channels != 0 || midiOpen.AudioIn != nil || midiOpen.AudioOut != nil ||
		midiOpen.SampleRate != 48000 || midiOpen.FramesPerPacket != 128 {
		t.Fatalf("forwarded MIDI stream.open = %#v", opens[1].Payload)
	}

	// Duplicate media streams and duplicate stream IDs are rejected before
	// forwarding to the pluginHost.
	before := len(readFakePluginHostRequests(t, requestsFile))
	for _, payload := range []*proto.StreamOpen{
		{StreamID: 9, Media: proto.MediaAudio, Channels: 2, SampleRate: 48000, FramesPerPacket: 128},
		{StreamID: 10, Media: proto.MediaMIDI, SampleRate: 48000, FramesPerPacket: 128},
		{StreamID: midiID, Media: proto.MediaAudio, Channels: 2, SampleRate: 48000, FramesPerPacket: 128},
	} {
		perr := requestError(t, conn, proto.TypeStreamOpen, "sess-pwn307", payload)
		if perr.Code != proto.ErrorCodeConnectionConflict {
			t.Fatalf("duplicate stream.open code = %s, want connection_conflict (%v)", perr.Code, perr)
		}
	}
	if after := len(readFakePluginHostRequests(t, requestsFile)); after != before {
		t.Fatalf("duplicate stream.open reached pluginHost: %d extra requests", after-before)
	}

	requestOK(t, conn, proto.TypeStreamStart, "sess-pwn307", &proto.StreamStart{StreamID: audioID})
	requestOK(t, conn, proto.TypeStreamStart, "sess-pwn307", &proto.StreamStart{StreamID: midiID})
	requestOK(t, conn, proto.TypeStreamClose, "sess-pwn307", &proto.StreamClose{StreamID: midiID})
	requestOK(t, conn, proto.TypeStreamClose, "sess-pwn307", &proto.StreamClose{StreamID: audioID})
	requests = readFakePluginHostRequests(t, requestsFile)
	var starts, closes []uint64
	for _, m := range requests {
		switch m.Type {
		case pluginhost.TypeStreamStart:
			payload, _ := m.Payload.(*pluginhost.StreamStart)
			if payload != nil {
				starts = append(starts, payload.StreamID)
			}
		case pluginhost.TypeStreamClose:
			payload, _ := m.Payload.(*pluginhost.StreamClose)
			if payload != nil {
				closes = append(closes, payload.StreamID)
			}
		}
	}
	if len(starts) != 2 || starts[0] != audioID || starts[1] != midiID {
		t.Fatalf("forwarded stream.start IDs = %v, want [%d %d]", starts, audioID, midiID)
	}
	if len(closes) != 2 || closes[0] != midiID || closes[1] != audioID {
		t.Fatalf("forwarded stream.close IDs = %v, want [%d %d]", closes, midiID, audioID)
	}

	requestOK(t, conn, proto.TypeInstanceDestroy, "sess-pwn307", &proto.InstanceDestroy{InstanceID: info.InstanceID})
	pid := waitPIDFile(t, pidFile)
	waitProcessGone(t, pid)
	if err := sup.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func writeMIDIStallPluginHost(t *testing.T, createResult string) (scriptPath, pidFile, requestsFile string) {
	t.Helper()
	dir := t.TempDir()
	scriptPath = filepath.Join(dir, "fake-pluginhost-stall.sh")
	pidFile = filepath.Join(dir, "pluginhost.pid")
	requestsFile = filepath.Join(dir, "pluginhost.requests")
	script := `#!/bin/sh
echo $$ > @PID_FILE@
: > @REQUESTS_FILE@
printf '{"v":1,"type":"ready","id":"r1","payload":{"pid":%s,"udpEndpoint":{"host":"127.0.0.1","port":20000}}}\n' "$$"
while IFS= read -r line; do
	printf '%s\n' "$line" >> @REQUESTS_FILE@
	id=$(printf '%s\n' "$line" | sed -n 's/^{"v":1,"type":"[^"]*","id":"\([^"]*\)".*/\1/p')
	stream_id=$(printf '%s\n' "$line" | sed -n 's/.*"streamId":\([0-9][0-9]*\).*/\1/p')
	case "$line" in
		*'"type":"instance.create"'*)
			printf '{"v":1,"type":"instance.create","id":"resp-create","replyTo":"%s","ok":true,"result":@CREATE_RESULT@}\n' "$id"
			;;
		*'"type":"stream.open"'*)
			case "$line" in
				*'"media":"midi"'*)
					while :; do :; done
					;;
				*)
					printf '{"v":1,"type":"stream.open","id":"resp-open","replyTo":"%s","ok":true,"result":{"streamId":%s,"state":"created","udpEndpoint":{"host":"127.0.0.1","port":20000}}}\n' "$id" "$stream_id"
					;;
			esac
			;;
		*'"type":"stream.start"'*)
			printf '{"v":1,"type":"stream.start","id":"resp-start","replyTo":"%s","ok":true,"result":{"streamId":%s,"state":"started"}}\n' "$id" "$stream_id"
			;;
		*'"type":"stream.close"'*)
			printf '{"v":1,"type":"stream.close","id":"resp-close","replyTo":"%s","ok":true,"result":{"streamId":%s,"state":"stopped"}}\n' "$id" "$stream_id"
			;;
		*'"type":"shutdown"'*)
			printf '{"v":1,"type":"shutdown","id":"resp-shutdown","replyTo":"%s","ok":true,"result":{"state":"stopped"}}\n' "$id"
			exit 0
			;;
		*)
			printf '{"v":1,"type":"error","id":"resp-error","replyTo":"%s","ok":false,"error":{"code":"unsupported_message","message":"unsupported"}}\n' "$id"
			;;
	esac
done
`
	replacer := strings.NewReplacer(
		"@PID_FILE@", shellQuote(pidFile),
		"@REQUESTS_FILE@", shellQuote(requestsFile),
		"@CREATE_RESULT@", createResult,
	)
	if err := os.WriteFile(scriptPath, []byte(replacer.Replace(script)), 0o755); err != nil {
		t.Fatalf("write stall pluginHost: %v", err)
	}
	return scriptPath, pidFile, requestsFile
}

func TestPWN307AgentMIDIStreamTimeoutCleansUpAndNotifies(t *testing.T) {
	dir := t.TempDir()
	pluginPath := filepath.Join(dir, "effect.clap")
	if err := os.WriteFile(pluginPath, []byte("not loaded"), 0o644); err != nil {
		t.Fatalf("write plugin: %v", err)
	}
	createResult := fakeInstanceResult(
		"clap", "Effect", "Test Vendor", "com.example.effect",
		2, 2, 1, 1, 48000, 128)
	script, pidFile, _ := writeMIDIStallPluginHost(t, createResult)
	cfg := config.DefaultAgentConfig()
	cfg.PluginHostPath = script
	cfg.PluginPaths = []string{pluginPath}
	cfg.UDP = freeUDPConfig(t)
	opts := testOptions()
	opts.PluginHostStartTimeout = 2 * time.Second
	opts.PluginHostRequestTimeout = 250 * time.Millisecond
	opts.InstanceCreateTimeout = 2 * time.Second
	opts.PluginHostShutdownTimeout = time.Second
	sup, _, conn := startPluginHostTestSupervisor(t, cfg, opts)

	msg := requestOK(t, conn, proto.TypeInstanceCreate, "sess-pwn307-timeout", &proto.InstanceCreate{
		Plugin: proto.PluginSelection{Path: pluginPath},
	})
	info, ok := msg.Result.(*proto.InstanceInfo)
	if !ok || info == nil {
		t.Fatalf("instance.create result = %#v", msg.Result)
	}
	requestOK(t, conn, proto.TypeStreamOpen, "sess-pwn307-timeout", &proto.StreamOpen{
		StreamID: 1, Media: proto.MediaAudio, Channels: 2, SampleRate: 48000, FramesPerPacket: 128,
	})
	perr := requestError(t, conn, proto.TypeStreamOpen, "sess-pwn307-timeout", &proto.StreamOpen{
		StreamID: 2, Media: proto.MediaMIDI, SampleRate: 48000, FramesPerPacket: 128,
	})
	if perr.Code != proto.ErrorCodeTimeout {
		t.Fatalf("stalled MIDI stream.open code = %s, want timeout (%v)", perr.Code, perr)
	}
	pid := waitPIDFile(t, pidFile)
	waitProcessGone(t, pid)

	gotStreamFailed := false
	gotLost := false
	deadline := time.After(5 * time.Second)
	for !gotStreamFailed || !gotLost {
		select {
		case event, ok := <-conn.Events():
			if !ok {
				t.Fatal("event channel closed before cleanup events arrived")
			}
			switch event.Type {
			case proto.TypeEventStreamState:
				payload, _ := event.Payload.(*proto.EventStreamState)
				if payload != nil && payload.StreamID == 1 && payload.State == proto.StreamFailed {
					gotStreamFailed = true
				}
			case proto.TypeEventInstanceLost:
				payload, _ := event.Payload.(*proto.EventInstanceLost)
				if payload != nil && payload.InstanceID == info.InstanceID {
					gotLost = true
				}
			}
		case <-deadline:
			t.Fatalf("timed out waiting for cleanup events: streamFailed=%v instanceLost=%v", gotStreamFailed, gotLost)
		}
	}
	// The instance has been torn down and cannot accept further streams.
	perr = requestError(t, conn, proto.TypeStreamOpen, "sess-pwn307-timeout", &proto.StreamOpen{
		StreamID: 3, Media: proto.MediaMIDI, SampleRate: 48000, FramesPerPacket: 128,
	})
	if perr.Code != proto.ErrorCodeUnknownInstance {
		t.Fatalf("stream.open after timeout code = %s, want unknown_instance", perr.Code)
	}
	if err := sup.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestPWN307AgentCrashWithAudioAndMIDIStreamsNotifiesBoth(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping native CLAP fixture in short mode")
	}
	path, err := clapfixture.BuildVariant("gain")
	if err != nil {
		t.Fatalf("build CLAP fixture: %v", err)
	}
	wrapper, pidFile := writePIDPluginHostScript(t, builtTestPluginHost(t))
	udp := freeUDPConfig(t)
	cfg := config.DefaultAgentConfig()
	cfg.NodeID = "agent-pwn307-crash"
	cfg.PluginHostPath = wrapper
	cfg.PluginPaths = []string{path}
	cfg.UDP = udp
	opts := testOptions()
	opts.PluginHostStartTimeout = 2 * time.Second
	opts.PluginHostRequestTimeout = time.Second
	opts.InstanceCreateTimeout = 5 * time.Second
	opts.PluginHostShutdownTimeout = 2 * time.Second
	sup, _, conn := startPluginHostTestSupervisor(t, cfg, opts)

	msg := requestOK(t, conn, proto.TypeInstanceCreate, "sess-pwn307-crash", &proto.InstanceCreate{
		Plugin:     proto.PluginSelection{Format: proto.FormatCLAP, Path: path},
		SampleRate: 48000,
	})
	info, ok := msg.Result.(*proto.InstanceInfo)
	if !ok || info == nil {
		t.Fatalf("instance.create result = %#v", msg.Result)
	}
	requestOK(t, conn, proto.TypeStreamOpen, "sess-pwn307-crash", &proto.StreamOpen{
		StreamID: 11, Media: proto.MediaAudio, Channels: 2, SampleRate: 48000, FramesPerPacket: 128,
	})
	requestOK(t, conn, proto.TypeStreamOpen, "sess-pwn307-crash", &proto.StreamOpen{
		StreamID: 12, Media: proto.MediaMIDI, SampleRate: 48000, FramesPerPacket: 128,
	})
	requestOK(t, conn, proto.TypeStreamStart, "sess-pwn307-crash", &proto.StreamStart{StreamID: 11})
	requestOK(t, conn, proto.TypeStreamStart, "sess-pwn307-crash", &proto.StreamStart{StreamID: 12})
	pid := waitPIDFile(t, pidFile)
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatalf("kill pluginHost: %v", err)
	}
	waitProcessGone(t, pid)

	failed := map[uint64]bool{}
	gotLost := false
	deadline := time.After(5 * time.Second)
	for !failed[11] || !failed[12] || !gotLost {
		select {
		case event, ok := <-conn.Events():
			if !ok {
				t.Fatal("event channel closed before crash events arrived")
			}
			switch event.Type {
			case proto.TypeEventStreamState:
				payload, _ := event.Payload.(*proto.EventStreamState)
				if payload != nil && payload.State == proto.StreamFailed {
					failed[payload.StreamID] = true
				}
			case proto.TypeEventInstanceLost:
				payload, _ := event.Payload.(*proto.EventInstanceLost)
				if payload != nil && payload.InstanceID == info.InstanceID {
					gotLost = true
				}
			}
		case <-deadline:
			t.Fatalf("timed out waiting for crash events: failed=%v instanceLost=%v", failed, gotLost)
		}
	}
	waitUDPPortFree(t, info.UDPEndpoint.Port)
	if err := sup.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestPWN307DaemonAgentPluginHostAudioAndMIDIConnections(t *testing.T) {
	requirePWN103Fixtures(t)
	path, err := clapfixture.BuildVariant("gain")
	if err != nil {
		t.Fatalf("build CLAP gain fixture: %v", err)
	}
	pluginHost := builtTestPluginHost(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv, err := daemon.NewServer(daemon.Options{})
	if err != nil {
		_ = ln.Close()
		t.Fatalf("NewServer: %v", err)
	}
	serveCtx, serveCancel := context.WithCancel(context.Background())
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(serveCtx, ln) }()
	t.Cleanup(func() {
		serveCancel()
		_ = srv.Close()
		select {
		case <-serveErr:
		case <-time.After(3 * time.Second):
			t.Errorf("daemon Serve did not stop")
		}
	})
	for srv.Addr() == "" {
		time.Sleep(time.Millisecond)
	}

	agentCfg := config.DefaultAgentConfig()
	agentCfg.DaemonURL = srv.URL()
	agentCfg.NodeID = "agent-pwn307-integration"
	agentCfg.PluginHostPath = pluginHost
	agentCfg.PluginPaths = []string{path}
	agentCfg.UDP = freeUDPConfig(t)
	opts := testOptions()
	opts.PluginHostStartTimeout = 2 * time.Second
	opts.PluginHostRequestTimeout = time.Second
	opts.InstanceCreateTimeout = 5 * time.Second
	opts.PluginHostShutdownTimeout = 2 * time.Second
	sup, err := agent.Start(context.Background(), agentCfg, opts)
	if err != nil {
		t.Fatalf("agent.Start: %v", err)
	}
	t.Cleanup(func() {
		if err := sup.Close(); err != nil {
			t.Errorf("agent Close: %v", err)
		}
	})

	ctlCtx, ctlCancel := context.WithTimeout(context.Background(), 5*time.Second)
	ctlConn, err := transport.Dial(ctlCtx, srv.URL(), transport.ClientOptions{
		Handler: func(_ context.Context, req *proto.Message) (any, *proto.Error) {
			switch req.Type {
			case proto.TypeStreamStart:
				payload, _ := req.Payload.(*proto.StreamStart)
				return &proto.StreamStartResult{StreamID: payload.StreamID, State: proto.StreamStarted}, nil
			case proto.TypeStreamClose:
				payload, _ := req.Payload.(*proto.StreamClose)
				return &proto.StreamCloseResult{StreamID: payload.StreamID, State: proto.StreamStopped}, nil
			default:
				return nil, &proto.Error{Code: proto.ErrorCodeUnsupportedMessage, Message: "unsupported"}
			}
		},
	})
	ctlCancel()
	if err != nil {
		t.Fatalf("dial ctl: %v", err)
	}
	t.Cleanup(func() { _ = ctlConn.Close() })
	ctlUDP := freeUDPConfig(t)
	welcomeMsg := requestOK(t, ctlConn, proto.TypeHello, "", &proto.Hello{
		Role:        proto.RoleCtl,
		Name:        "ctl-pwn307",
		UDPEndpoint: &proto.UDPEndpoint{Host: ctlUDP.BindHost, Port: ctlUDP.PortMin},
	})
	welcome, ok := welcomeMsg.Result.(*proto.Welcome)
	if !ok || welcome == nil || welcome.NodeID == "" {
		t.Fatalf("ctl hello result = %#v", welcomeMsg.Result)
	}
	sessionMsg := requestOK(t, ctlConn, proto.TypeSessionCreate, "", &proto.SessionCreate{SampleRate: 48000, Name: "pwn307"})
	session, ok := sessionMsg.Result.(*proto.SessionCreated)
	if !ok || session == nil {
		t.Fatalf("session.create result = %#v", sessionMsg.Result)
	}
	instMsg := requestOK(t, ctlConn, proto.TypeInstanceCreate, session.SessionID, &proto.InstanceCreate{
		Plugin: proto.PluginSelection{Path: path},
	})
	info, ok := instMsg.Result.(*proto.InstanceInfo)
	if !ok || info == nil {
		t.Fatalf("instance.create result = %#v", instMsg.Result)
	}
	if info.Ports != (proto.AudioPorts{AudioIn: 2, AudioOut: 2, MidiIn: 1, MidiOut: 1}) {
		t.Fatalf("instance ports = %+v", info.Ports)
	}

	audioMsg := requestOK(t, ctlConn, proto.TypeConnectionCreate, session.SessionID, &proto.ConnectionCreate{
		Source:          proto.EndpointRef{NodeID: welcome.NodeID},
		Destination:     proto.EndpointRef{InstanceID: info.InstanceID},
		Media:           proto.MediaAudio,
		SampleRate:      48000,
		FramesPerPacket: 128,
	})
	audioConn, ok := audioMsg.Result.(*proto.ConnectionInfo)
	if !ok || audioConn == nil || audioConn.State != proto.StreamStarted {
		t.Fatalf("audio connection.create result = %#v", audioMsg.Result)
	}
	midiMsg := requestOK(t, ctlConn, proto.TypeConnectionCreate, session.SessionID, &proto.ConnectionCreate{
		Source:          proto.EndpointRef{NodeID: welcome.NodeID},
		Destination:     proto.EndpointRef{InstanceID: info.InstanceID, Port: "midi_in"},
		Media:           proto.MediaMIDI,
		SampleRate:      48000,
		FramesPerPacket: 128,
	})
	midiConn, ok := midiMsg.Result.(*proto.ConnectionInfo)
	if !ok || midiConn == nil || midiConn.State != proto.StreamStarted {
		t.Fatalf("MIDI connection.create result = %#v", midiMsg.Result)
	}
	conns := srv.Connections()
	if len(conns) != 2 {
		t.Fatalf("connections = %#v, want audio + MIDI", conns)
	}
	var sawAudio, sawMIDI bool
	for _, conn := range conns {
		switch conn.Media {
		case proto.MediaAudio:
			sawAudio = true
		case proto.MediaMIDI:
			sawMIDI = true
		}
	}
	if !sawAudio || !sawMIDI {
		t.Fatalf("connections missing media: %#v", conns)
	}
	requestOK(t, ctlConn, proto.TypeConnectionRemove, session.SessionID, &proto.ConnectionRemove{ConnectionID: audioConn.ConnectionID})
	if conns := srv.Connections(); len(conns) != 1 || conns[0].Media != proto.MediaMIDI {
		t.Fatalf("connections after audio remove = %#v", conns)
	}
	requestOK(t, ctlConn, proto.TypeConnectionRemove, session.SessionID, &proto.ConnectionRemove{ConnectionID: midiConn.ConnectionID})
	if conns := srv.Connections(); len(conns) != 0 {
		t.Fatalf("connections after MIDI remove = %#v", conns)
	}
	requestOK(t, ctlConn, proto.TypeInstanceDestroy, session.SessionID, &proto.InstanceDestroy{InstanceID: info.InstanceID})
	requestOK(t, ctlConn, proto.TypeSessionClose, session.SessionID, &proto.SessionClose{Reason: "done"})
}
