package agent_test

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nyarla/plugwith/internal/clapfixture"
	"github.com/nyarla/plugwith/internal/vst2fixture"
	"github.com/nyarla/plugwith/internal/vst3fixture"
	"github.com/nyarla/plugwith/network/agent"
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/pluginhost"
	"github.com/nyarla/plugwith/network/proto"
)

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}

func fakeInstanceResult(format, name, vendor, pluginID string, inputs, outputs, midiIn, midiOut int, sampleRate uint32, frames uint16) string {
	return fmt.Sprintf(
		`{"name":%q,"inputs":%d,"outputs":%d,"format":%q,"pluginId":%q,"vendor":%q,"midiIn":%d,"midiOut":%d,"latencySamples":12,"tailSamples":-1,"sampleFormats":["float32","float64"],"sampleRate":%d,"framesPerPacket":%d,"state":"created","udpEndpoint":{"host":"127.0.0.1","port":20000}}`,
		name, inputs, outputs, format, pluginID, vendor, midiIn, midiOut, sampleRate, frames)
}

const fakePluginHostScript = `#!/bin/sh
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
		*'"type":"instance.destroy"'*)
			printf '{"v":1,"type":"instance.destroy","id":"resp-destroy","replyTo":"%s","ok":true,"result":{"state":"stopped"}}\n' "$id"
			;;
		*'"type":"stream.open"'*)
			printf '{"v":1,"type":"stream.open","id":"resp-open","replyTo":"%s","ok":true,"result":{"streamId":%s,"state":"created","udpEndpoint":{"host":"127.0.0.1","port":20000}}}\n' "$id" "$stream_id"
			;;
		*'"type":"stream.start"'*)
			printf '{"v":1,"type":"stream.start","id":"resp-start","replyTo":"%s","ok":true,"result":{"streamId":%s,"state":"started"}}\n' "$id" "$stream_id"
			;;
		*'"type":"stream.close"'*)
			printf '{"v":1,"type":"stream.close","id":"resp-close","replyTo":"%s","ok":true,"result":{"streamId":%s,"state":"stopped"}}\n' "$id" "$stream_id"
			;;
		*'"type":"ping"'*)
			printf '{"v":1,"type":"ping","id":"resp-ping","replyTo":"%s","ok":true,"result":{"pid":%s}}\n' "$id" "$$"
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

func writeFakePluginHost(t *testing.T, createResult string) (scriptPath, pidFile, requestsFile string) {
	t.Helper()
	dir := t.TempDir()
	scriptPath = filepath.Join(dir, "fake-pluginhost.sh")
	pidFile = filepath.Join(dir, "pluginhost.pid")
	requestsFile = filepath.Join(dir, "pluginhost.requests")
	replacer := strings.NewReplacer(
		"@PID_FILE@", shellQuote(pidFile),
		"@REQUESTS_FILE@", shellQuote(requestsFile),
		"@CREATE_RESULT@", createResult,
	)
	script := replacer.Replace(fakePluginHostScript)
	if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake pluginHost: %v", err)
	}
	return scriptPath, pidFile, requestsFile
}

func readFakePluginHostRequests(t *testing.T, requestsFile string) []*pluginhost.Message {
	t.Helper()
	data, err := os.ReadFile(requestsFile)
	if err != nil {
		t.Fatalf("read fake pluginHost requests: %v", err)
	}
	text := strings.TrimSpace(string(data))
	if text == "" {
		return nil
	}
	lines := strings.Split(text, "\n")
	messages := make([]*pluginhost.Message, 0, len(lines))
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		msg, err := pluginhost.Decode([]byte(line))
		if err != nil {
			t.Fatalf("decode fake pluginHost request %q: %v", line, err)
		}
		messages = append(messages, msg)
	}
	return messages
}

func findPluginHostRequest(t *testing.T, messages []*pluginhost.Message, typ pluginhost.MessageType) *pluginhost.Message {
	t.Helper()
	for _, msg := range messages {
		if msg.Type == typ {
			return msg
		}
	}
	return nil
}

func TestPWN101SelectsCatalogEntryWithOmittedFormatAndForwardsSelection(t *testing.T) {
	dir := t.TempDir()
	pluginPath := filepath.Join(dir, "effect.clap")
	if err := os.WriteFile(pluginPath, []byte("not loaded"), 0o644); err != nil {
		t.Fatalf("write plugin: %v", err)
	}
	createResult := fakeInstanceResult(
		"clap", "Effect", "Test Vendor", "com.example.effect",
		1, 2, 1, 0, 48000, 64)
	script, pidFile, requestsFile := writeFakePluginHost(t, createResult)
	opts := testOptions()
	opts.PluginHostStartTimeout = 2 * time.Second
	opts.PluginHostRequestTimeout = time.Second
	opts.InstanceCreateTimeout = 2 * time.Second
	opts.PluginHostShutdownTimeout = time.Second
	sup, _, conn := startPluginHostTestSupervisor(t, func() config.AgentConfig {
		cfg := config.DefaultAgentConfig()
		cfg.PluginHostPath = script
		cfg.PluginPaths = []string{pluginPath}
		cfg.UDP = freeUDPConfig(t)
		return cfg
	}(), opts)

	msg := requestOK(t, conn, proto.TypeInstanceCreate, "sess-pwn101", &proto.InstanceCreate{
		Plugin:          proto.PluginSelection{Path: pluginPath, ID: "com.example.effect"},
		SampleRate:      48000,
		FramesPerPacket: 64,
		Channels:        proto.AudioPorts{AudioIn: 1, AudioOut: 2, MidiIn: 1},
	})
	info, ok := msg.Result.(*proto.InstanceInfo)
	if !ok || info == nil {
		t.Fatalf("instance.create result = %#v", msg.Result)
	}
	if info.Format != proto.FormatCLAP || info.Name != "Effect" || info.Vendor != "Test Vendor" ||
		info.PluginID != "com.example.effect" ||
		info.Ports.AudioIn != 1 || info.Ports.AudioOut != 2 ||
		info.Ports.MidiIn != 1 || info.Ports.MidiOut != 0 ||
		info.SampleRate != 48000 || info.FramesPerPacket != 64 {
		t.Fatalf("InstanceInfo = %+v", info)
	}
	if info.LatencySamples == nil || *info.LatencySamples != 12 ||
		info.TailSamples == nil || *info.TailSamples != -1 ||
		len(info.SampleFormats) != 2 || info.SampleFormats[0] != "float32" || info.SampleFormats[1] != "float64" {
		t.Fatalf("InstanceInfo metadata = %+v", info)
	}

	requests := readFakePluginHostRequests(t, requestsFile)
	create := findPluginHostRequest(t, requests, pluginhost.TypeInstanceCreate)
	if create == nil {
		t.Fatal("pluginHost did not receive instance.create")
	}
	payload, ok := create.Payload.(*pluginhost.InstanceCreate)
	if !ok || payload == nil || payload.Plugin == nil {
		t.Fatalf("local instance.create payload = %#v", create.Payload)
	}
	if payload.Plugin.Format != pluginhost.PluginFormatCLAP ||
		payload.Plugin.Path != pluginPath ||
		payload.Plugin.ID != "com.example.effect" ||
		payload.SampleRate != 48000 || payload.FramesPerPacket != 64 {
		t.Fatalf("local plugin selection = %+v", payload.Plugin)
	}

	destroyMsg := requestOK(t, conn, proto.TypeInstanceDestroy, "sess-pwn101", &proto.InstanceDestroy{InstanceID: info.InstanceID})
	if destroyed, ok := destroyMsg.Result.(*proto.InstanceDestroyed); !ok || destroyed == nil || destroyed.State != proto.InstanceStopped {
		t.Fatalf("instance.destroy result = %#v", destroyMsg.Result)
	}
	pid := waitPIDFile(t, pidFile)
	waitProcessGone(t, pid)
	if err := sup.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestPWN101RejectsChannelMismatchAndCleansUp(t *testing.T) {
	dir := t.TempDir()
	pluginPath := filepath.Join(dir, "effect.clap")
	if err := os.WriteFile(pluginPath, []byte("not loaded"), 0o644); err != nil {
		t.Fatalf("write plugin: %v", err)
	}
	createResult := fakeInstanceResult(
		"clap", "Effect", "Test Vendor", "",
		1, 2, 1, 0, 48000, 128)

	cases := []struct {
		name     string
		channels proto.AudioPorts
	}{
		{name: "audio input", channels: proto.AudioPorts{AudioIn: 2, AudioOut: 2}},
		{name: "audio output", channels: proto.AudioPorts{AudioIn: 1, AudioOut: 1}},
		{name: "midi input", channels: proto.AudioPorts{MidiIn: 2}},
		{name: "midi output", channels: proto.AudioPorts{MidiOut: 1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			script, pidFile, _ := writeFakePluginHost(t, createResult)
			cfg := config.DefaultAgentConfig()
			cfg.PluginHostPath = script
			cfg.PluginPaths = []string{pluginPath}
			cfg.UDP = freeUDPConfig(t)
			opts := testOptions()
			opts.PluginHostStartTimeout = 2 * time.Second
			opts.InstanceCreateTimeout = 2 * time.Second
			opts.PluginHostShutdownTimeout = time.Second
			sup, _, conn := startPluginHostTestSupervisor(t, cfg, opts)

			perr := requestError(t, conn, proto.TypeInstanceCreate, "sess-pwn101", &proto.InstanceCreate{
				Plugin:   proto.PluginSelection{Path: pluginPath},
				Channels: tc.channels,
			})
			if perr.Code != proto.ErrorCodeInvalidMessage {
				t.Fatalf("instance.create code = %s, want invalid_message (%v)", perr.Code, perr)
			}
			pid := waitPIDFile(t, pidFile)
			waitProcessGone(t, pid)
			if perr := requestError(t, conn, proto.TypeStreamOpen, "sess-pwn101", &proto.StreamOpen{
				StreamID: 1, Media: proto.MediaAudio, Channels: 1, SampleRate: 48000, FramesPerPacket: 128,
			}); perr.Code != proto.ErrorCodeUnknownInstance {
				t.Fatalf("stream.open after rejected create code = %s, want unknown_instance", perr.Code)
			}
			if err := sup.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}
		})
	}
}

func TestPWN101SelectionResolutionErrors(t *testing.T) {
	dir := t.TempDir()
	pluginPath := filepath.Join(dir, "allowed.clap")
	if err := os.WriteFile(pluginPath, []byte("not loaded"), 0o644); err != nil {
		t.Fatalf("write plugin: %v", err)
	}
	missingPath := filepath.Join(dir, "missing.clap")

	cfg := config.DefaultAgentConfig()
	cfg.PluginHostPath = filepath.Join(dir, "unused-pluginhost")
	cfg.PluginPaths = []string{pluginPath, pluginPath}
	cfg.UDP = freeUDPConfig(t)
	_, _, conn := startPluginHostTestSupervisor(t, cfg, testOptions())

	ambiguous := &proto.InstanceCreate{Plugin: proto.PluginSelection{Path: pluginPath}}
	if perr := requestError(t, conn, proto.TypeInstanceCreate, "sess-pwn101", ambiguous); perr.Code != proto.ErrorCodeInvalidMessage {
		t.Fatalf("ambiguous selection code = %s, want invalid_message (%v)", perr.Code, perr)
	}

	idOnly := &proto.InstanceCreate{Plugin: proto.PluginSelection{Format: proto.FormatCLAP, ID: "com.example.effect"}}
	perr := requestError(t, conn, proto.TypeInstanceCreate, "sess-pwn101", idOnly)
	if perr.Code != proto.ErrorCodePluginNotFound {
		t.Fatalf("id-only selection code = %s, want plugin_not_found (%v)", perr.Code, perr)
	}
	if !strings.Contains(perr.Message, "path") {
		t.Fatalf("id-only selection message = %q, want path guidance", perr.Message)
	}
	idOnly.Plugin.Format = ""
	perr = requestError(t, conn, proto.TypeInstanceCreate, "sess-pwn101", idOnly)
	if perr.Code != proto.ErrorCodePluginNotFound || !strings.Contains(perr.Message, "path") {
		t.Fatalf("id-only without format error = %v, want plugin_not_found with path guidance", perr)
	}

	for _, selection := range []proto.PluginSelection{
		{Path: missingPath},
		{Format: proto.FormatVST3, Path: pluginPath},
		{Format: proto.FormatCLAP, Path: missingPath},
	} {
		perr := requestError(t, conn, proto.TypeInstanceCreate, "sess-pwn101", &proto.InstanceCreate{Plugin: selection})
		if perr.Code != proto.ErrorCodePluginNotFound {
			t.Fatalf("selection %+v code = %s, want plugin_not_found (%v)", selection, perr.Code, perr)
		}
	}
}

func TestPWN101MIDIStreamRequiresPluginMIDIPorts(t *testing.T) {
	dir := t.TempDir()
	pluginPath := filepath.Join(dir, "effect.clap")
	if err := os.WriteFile(pluginPath, []byte("not loaded"), 0o644); err != nil {
		t.Fatalf("write plugin: %v", err)
	}

	t.Run("no MIDI ports", func(t *testing.T) {
		createResult := fakeInstanceResult(
			"clap", "Effect", "Test Vendor", "",
			2, 2, 0, 0, 48000, 128)
		script, _, requestsFile := writeFakePluginHost(t, createResult)
		cfg := config.DefaultAgentConfig()
		cfg.PluginHostPath = script
		cfg.PluginPaths = []string{pluginPath}
		cfg.UDP = freeUDPConfig(t)
		opts := testOptions()
		opts.PluginHostStartTimeout = 2 * time.Second
		opts.InstanceCreateTimeout = 2 * time.Second
		opts.PluginHostShutdownTimeout = time.Second
		sup, _, conn := startPluginHostTestSupervisor(t, cfg, opts)
		msg := requestOK(t, conn, proto.TypeInstanceCreate, "sess-pwn101", &proto.InstanceCreate{
			Plugin: proto.PluginSelection{Path: pluginPath},
		})
		info, ok := msg.Result.(*proto.InstanceInfo)
		if !ok || info == nil || info.Ports.MidiIn != 0 || info.Ports.MidiOut != 0 {
			t.Fatalf("InstanceInfo = %#v", msg.Result)
		}
		perr := requestError(t, conn, proto.TypeStreamOpen, "sess-pwn101", &proto.StreamOpen{
			StreamID: 5, Media: proto.MediaMIDI, SampleRate: 48000, FramesPerPacket: 128,
		})
		if perr.Code != proto.ErrorCodePortNotFound {
			t.Fatalf("MIDI stream.open code = %s, want port_not_found (%v)", perr.Code, perr)
		}
		requests := readFakePluginHostRequests(t, requestsFile)
		if findPluginHostRequest(t, requests, pluginhost.TypeStreamOpen) != nil {
			t.Fatal("agent forwarded MIDI stream.open although plugin has no MIDI ports")
		}
		if err := sup.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})

	t.Run("has MIDI port", func(t *testing.T) {
		createResult := fakeInstanceResult(
			"clap", "Effect", "Test Vendor", "",
			2, 2, 1, 0, 48000, 128)
		script, _, requestsFile := writeFakePluginHost(t, createResult)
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
		msg := requestOK(t, conn, proto.TypeInstanceCreate, "sess-pwn101", &proto.InstanceCreate{
			Plugin: proto.PluginSelection{Path: pluginPath},
		})
		info, ok := msg.Result.(*proto.InstanceInfo)
		if !ok || info == nil || info.Ports.MidiIn != 1 || info.Ports.MidiOut != 0 {
			t.Fatalf("InstanceInfo = %#v", msg.Result)
		}
		msg = requestOK(t, conn, proto.TypeStreamOpen, "sess-pwn101", &proto.StreamOpen{
			StreamID: 5, Media: proto.MediaMIDI, SampleRate: 48000, FramesPerPacket: 128,
		})
		opened, ok := msg.Result.(*proto.StreamOpenResult)
		if !ok || opened == nil || opened.StreamID != 5 || opened.State != proto.StreamCreated {
			t.Fatalf("MIDI stream.open result = %#v", msg.Result)
		}
		requests := readFakePluginHostRequests(t, requestsFile)
		open := findPluginHostRequest(t, requests, pluginhost.TypeStreamOpen)
		if open == nil {
			t.Fatal("agent did not forward MIDI stream.open")
		}
		payload, ok := open.Payload.(*pluginhost.StreamOpen)
		if !ok || payload == nil || payload.Media != pluginhost.MediaMIDI || payload.StreamID != 5 {
			t.Fatalf("local stream.open payload = %#v", open.Payload)
		}
		if err := sup.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})
}

func TestPWN101BuildCatalogAllFormatsAndDoesNotLoadNativeCode(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping native fixtures in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native fixtures are not available on %s", runtime.GOOS)
	}
	if _, err := clapfixture.Compiler(); err != nil {
		t.Skipf("C compiler not available: %v", err)
	}
	if _, err := vst2fixture.Compiler(); err != nil {
		t.Skipf("C compiler not available: %v", err)
	}
	if _, err := vst3fixture.Compiler(); err != nil {
		t.Skipf("C++ compiler not available: %v", err)
	}
	clapPath, err := clapfixture.Build(clapfixture.Spec{Name: "gain", Source: "gain"})
	if err != nil {
		t.Fatalf("build CLAP fixture: %v", err)
	}
	vst3Path, err := vst3fixture.BuildVariant("minimal")
	if err != nil {
		t.Fatalf("build VST3 fixture: %v", err)
	}
	vst2Path, err := vst2fixture.Gain()
	if err != nil {
		t.Fatalf("build VST2 fixture: %v", err)
	}
	entries, err := agent.BuildCatalog([]string{clapPath, vst3Path, vst2Path})
	if err != nil {
		t.Fatalf("BuildCatalog: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("entries = %#v, want 3", entries)
	}
	want := []struct {
		format proto.PluginFormat
		name   string
		path   string
	}{
		{proto.FormatCLAP, "gain", clapPath},
		{proto.FormatVST3, "minimal", vst3Path},
		{proto.FormatVST2, "gain", vst2Path},
	}
	for i, w := range want {
		if entries[i].Format != w.format || entries[i].Name != w.name || entries[i].Path != w.path || entries[i].ID != "" {
			t.Fatalf("entries[%d] = %#v, want format=%s name=%q path=%q id empty", i, entries[i], w.format, w.name, w.path)
		}
	}

	// A traced CLAP fixture writes a file if clap_entry.init is called. The
	// agent catalog builder only calls format.Detect, so the trace must never
	// appear after BuildCatalog.
	tracePath := filepath.Join(t.TempDir(), "entry.trace")
	t.Setenv("PWCLAP_ENTRY_TRACE", tracePath)
	tracedPath, err := clapfixture.Build(clapfixture.Spec{
		Name:   "gain-entrytrace-pwn101",
		Source: "gain",
		Flags:  []string{"-DPWCLAP_ENTRY_TRACE=1"},
	})
	if err != nil {
		t.Fatalf("build traced CLAP fixture: %v", err)
	}
	tracedEntries, err := agent.BuildCatalog([]string{tracedPath})
	if err != nil {
		t.Fatalf("BuildCatalog traced: %v", err)
	}
	if len(tracedEntries) != 1 || tracedEntries[0].ID != "" {
		t.Fatalf("traced entries = %#v", tracedEntries)
	}
	if _, err := os.Stat(tracePath); !os.IsNotExist(err) {
		t.Fatalf("BuildCatalog loaded native plugin code (trace stat err = %v)", err)
	}
}

func TestPWN101VST2IDRejectedWithOmittedFormat(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping native fixture in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native fixture is not available on %s", runtime.GOOS)
	}
	if _, err := vst2fixture.Compiler(); err != nil {
		t.Skipf("C compiler not available: %v", err)
	}
	pluginPath, err := vst2fixture.Gain()
	if err != nil {
		t.Fatalf("build VST2 fixture: %v", err)
	}
	dir := t.TempDir()
	cfg := config.DefaultAgentConfig()
	cfg.PluginHostPath = filepath.Join(dir, "unused-pluginhost")
	cfg.PluginPaths = []string{pluginPath}
	cfg.UDP = freeUDPConfig(t)
	_, _, conn := startPluginHostTestSupervisor(t, cfg, testOptions())

	perr := requestError(t, conn, proto.TypeInstanceCreate, "sess-pwn101", &proto.InstanceCreate{
		Plugin: proto.PluginSelection{Path: pluginPath, ID: "forbidden"},
	})
	if perr.Code != proto.ErrorCodeInvalidMessage {
		t.Fatalf("VST2 path+id selection code = %s, want invalid_message (%v)", perr.Code, perr)
	}
}

func TestPWN101SelectionResolvesAllFormats(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping native fixtures in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native fixtures are not available on %s", runtime.GOOS)
	}
	if _, err := clapfixture.Compiler(); err != nil {
		t.Skipf("C compiler not available: %v", err)
	}
	if _, err := vst2fixture.Compiler(); err != nil {
		t.Skipf("C compiler not available: %v", err)
	}
	if _, err := vst3fixture.Compiler(); err != nil {
		t.Skipf("C++ compiler not available: %v", err)
	}
	clapPath, err := clapfixture.Build(clapfixture.Spec{Name: "gain", Source: "gain"})
	if err != nil {
		t.Fatalf("build CLAP fixture: %v", err)
	}
	vst3Path, err := vst3fixture.BuildVariant("minimal")
	if err != nil {
		t.Fatalf("build VST3 fixture: %v", err)
	}
	vst2Path, err := vst2fixture.Gain()
	if err != nil {
		t.Fatalf("build VST2 fixture: %v", err)
	}

	cases := []struct {
		name     string
		format   proto.PluginFormat
		localFmt string
		path     string
		pluginID string
	}{
		{name: "clap", format: proto.FormatCLAP, localFmt: pluginhost.PluginFormatCLAP, path: clapPath, pluginID: "jp.nyarla.plugwith.gain"},
		{name: "vst3", format: proto.FormatVST3, localFmt: pluginhost.PluginFormatVST3, path: vst3Path},
		{name: "vst2", format: proto.FormatVST2, localFmt: pluginhost.PluginFormatVST2, path: vst2Path},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			createResult := fakeInstanceResult(
				tc.localFmt, tc.name, "Test Vendor", tc.pluginID,
				2, 2, 1, 1, 48000, 128)
			script, _, requestsFile := writeFakePluginHost(t, createResult)
			cfg := config.DefaultAgentConfig()
			cfg.PluginHostPath = script
			cfg.PluginPaths = []string{tc.path}
			cfg.UDP = freeUDPConfig(t)
			opts := testOptions()
			opts.PluginHostStartTimeout = 2 * time.Second
			opts.InstanceCreateTimeout = 2 * time.Second
			opts.PluginHostShutdownTimeout = time.Second
			sup, _, conn := startPluginHostTestSupervisor(t, cfg, opts)

			selection := proto.PluginSelection{Path: tc.path, ID: tc.pluginID}
			msg := requestOK(t, conn, proto.TypeInstanceCreate, "sess-pwn101", &proto.InstanceCreate{
				Plugin: selection,
			})
			info, ok := msg.Result.(*proto.InstanceInfo)
			if !ok || info == nil || info.Format != tc.format || info.PluginID != tc.pluginID {
				t.Fatalf("InstanceInfo = %#v", msg.Result)
			}
			requests := readFakePluginHostRequests(t, requestsFile)
			create := findPluginHostRequest(t, requests, pluginhost.TypeInstanceCreate)
			if create == nil {
				t.Fatal("pluginHost did not receive instance.create")
			}
			payload, ok := create.Payload.(*pluginhost.InstanceCreate)
			if !ok || payload == nil || payload.Plugin == nil {
				t.Fatalf("local instance.create payload = %#v", create.Payload)
			}
			if payload.Plugin.Format != tc.localFmt || payload.Plugin.Path != tc.path || payload.Plugin.ID != tc.pluginID {
				t.Fatalf("local plugin selection = %+v, want format=%s path=%q id=%q",
					payload.Plugin, tc.localFmt, tc.path, tc.pluginID)
			}
			if err := sup.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}
		})
	}
}
