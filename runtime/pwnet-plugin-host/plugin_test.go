package pwnetpluginhost

import (
	"bufio"
	"bytes"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/nyarla/plugwith/internal/clapfixture"
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/fixture"
	"github.com/nyarla/plugwith/network/pluginhost"
	"github.com/nyarla/plugwith/network/proto"
)

var (
	gainModule       string
	tracedModule     string
	badInitModule    string
	noParamsModule   string
	nativeFixtureErr error
	nativeSkip       string
)

func TestMain(m *testing.M) {
	flag.Parse()
	code := func() int {
		if testing.Short() || runtime.GOOS != "linux" {
			return m.Run()
		}
		if _, err := clapfixture.Compiler(); err != nil {
			nativeSkip = "C compiler not available: " + err.Error()
			return m.Run()
		}
		var err error
		gainModule, err = clapfixture.Build(clapfixture.Spec{Name: "gain", Source: "gain"})
		if err != nil {
			nativeFixtureErr = err
			return m.Run()
		}
		tracedModule, err = clapfixture.Build(clapfixture.TracedSpec("-DPWCLAP_ENTRY_TRACE=1"))
		if err != nil {
			nativeFixtureErr = err
			return m.Run()
		}
		badInitModule, err = clapfixture.Build(clapfixture.Spec{
			Name:   "gain-badinit",
			Source: "gain",
			Flags:  []string{"-DPWCLAP_BAD_INIT=1"},
		})
		if err != nil {
			nativeFixtureErr = err
			return m.Run()
		}
		noParamsModule, err = clapfixture.Build(clapfixture.Spec{
			Name:   "gain-noparams",
			Source: "gain",
			Flags:  []string{"-DPWCLAP_NO_PARAMS=1", "-DPWCLAP_ENTRY_TRACE=1"},
		})
		if err != nil {
			nativeFixtureErr = err
			return m.Run()
		}
		return m.Run()
	}()
	os.Exit(code)
}

func requireNativeFixture(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping native CLAP fixture in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native CLAP fixture is not available on %s", runtime.GOOS)
	}
	if nativeSkip != "" {
		t.Skip(nativeSkip)
	}
	if nativeFixtureErr != nil {
		t.Fatal(nativeFixtureErr)
	}
	if gainModule == "" {
		t.Fatal("gain fixture was not prepared")
	}
}

func pluginTestConfig(t *testing.T, pluginPath string) config.PluginHostConfig {
	t.Helper()
	cfg := config.DefaultPluginHostConfig()
	cfg.PluginPath = pluginPath
	return cfg
}

func processGainGolden(t *testing.T, instance *PluginInstance) {
	t.Helper()
	// PWN-102 removed the pluginHost's implicit gain fixture setup. The PoC
	// golden contract sets Gain (id:1) to -6 dB normalized to 0.35 explicitly.
	if _, perr := instance.SetParam(nil, "id:1", 0.35); perr != nil {
		t.Fatalf("SetParam(gain): %v", perr)
	}
	input := fixture.InputSamples()
	output := make([]float32, len(input))
	inputs := make([][]float32, fixture.Channels)
	outputs := make([][]float32, fixture.Channels)
	for block := 0; block < fixture.Blocks; block++ {
		start := block * fixture.FramesPerPacket
		for channel := 0; channel < fixture.Channels; channel++ {
			inStart := channel*fixture.Frames + start
			outStart := channel*fixture.Frames + start
			inputs[channel] = input[inStart : inStart+fixture.FramesPerPacket]
			outputs[channel] = output[outStart : outStart+fixture.FramesPerPacket]
		}
		if err := instance.ProcessFloat(fixture.FramesPerPacket, inputs, outputs); err != nil {
			t.Fatalf("ProcessFloat block %d: %v", block, err)
		}
	}
	golden, err := fixture.LoadGolden()
	if err != nil {
		t.Fatalf("LoadGolden: %v", err)
	}
	if err := fixture.CompareSamples(output, golden.Samples); err != nil {
		t.Fatalf("pluginHost gain output does not match golden: %v", err)
	}
}

func TestPluginInstanceProcessesGainGolden(t *testing.T) {
	requireNativeFixture(t)
	instance, err := NewPluginInstance(pluginTestConfig(t, gainModule))
	if err != nil {
		t.Fatalf("NewPluginInstance: %v", err)
	}
	defer func() {
		if err := instance.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()

	info := instance.Info()
	if info == nil {
		t.Fatal("Info returned nil")
	}
	if info.Name != "Gain" || info.Inputs != fixture.Channels || info.Outputs != fixture.Channels ||
		info.SampleRate != fixture.SampleRate || info.FramesPerPacket != uint16(fixture.FramesPerPacket) ||
		info.State != pluginhost.InstanceStateCreated {
		t.Fatalf("Info = %+v", info)
	}
	processGainGolden(t, instance)
}

func TestRuntimeStateCreatesAndProcessesGain(t *testing.T) {
	requireNativeFixture(t)
	state := &runtimeState{cfg: pluginTestConfig(t, gainModule)}
	info, perr := state.createInstance()
	if perr != nil {
		t.Fatalf("createInstance: %v", perr)
	}
	if info == nil || info.Name != "Gain" || info.State != pluginhost.InstanceStateCreated {
		t.Fatalf("instance info = %+v", info)
	}
	if state.instance == nil {
		t.Fatal("runtime state did not retain the loaded instance")
	}
	processGainGolden(t, state.instance)
	if perr := state.destroyInstance(); perr != nil {
		t.Fatalf("destroyInstance: %v", perr)
	}
	if state.instance != nil {
		t.Fatal("destroyInstance retained the instance")
	}
}

func TestPluginInstanceBufferValidationAndClose(t *testing.T) {
	requireNativeFixture(t)
	instance, err := NewPluginInstance(pluginTestConfig(t, gainModule))
	if err != nil {
		t.Fatalf("NewPluginInstance: %v", err)
	}
	inputs := [][]float32{make([]float32, fixture.FramesPerPacket), make([]float32, fixture.FramesPerPacket)}
	outputs := [][]float32{make([]float32, fixture.FramesPerPacket), make([]float32, fixture.FramesPerPacket)}

	if err := instance.ProcessFloat(0, inputs, outputs); !errors.Is(err, ErrInvalidAudioBuffer) {
		t.Fatalf("ProcessFloat(0) error = %v, want ErrInvalidAudioBuffer", err)
	}
	if err := instance.ProcessFloat(fixture.FramesPerPacket, inputs[:1], outputs); !errors.Is(err, ErrInvalidAudioBuffer) {
		t.Fatalf("wrong input channel count error = %v, want ErrInvalidAudioBuffer", err)
	}
	if err := instance.ProcessFloat(fixture.FramesPerPacket, inputs, outputs[:1]); !errors.Is(err, ErrInvalidAudioBuffer) {
		t.Fatalf("wrong output channel count error = %v, want ErrInvalidAudioBuffer", err)
	}
	short := [][]float32{make([]float32, fixture.FramesPerPacket-1), make([]float32, fixture.FramesPerPacket)}
	if err := instance.ProcessFloat(fixture.FramesPerPacket, short, outputs); !errors.Is(err, ErrInvalidAudioBuffer) {
		t.Fatalf("short input error = %v, want ErrInvalidAudioBuffer", err)
	}
	shortOut := [][]float32{make([]float32, fixture.FramesPerPacket), make([]float32, fixture.FramesPerPacket-1)}
	if err := instance.ProcessFloat(fixture.FramesPerPacket, inputs, shortOut); !errors.Is(err, ErrInvalidAudioBuffer) {
		t.Fatalf("short output error = %v, want ErrInvalidAudioBuffer", err)
	}
	if err := instance.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := instance.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if info := instance.Info(); info != nil {
		t.Fatalf("Info after Close = %+v, want nil", info)
	}
	if err := instance.ProcessFloat(fixture.FramesPerPacket, inputs, outputs); !errors.Is(err, ErrInstanceClosed) {
		t.Fatalf("ProcessFloat after Close error = %v, want ErrInstanceClosed", err)
	}

	var nilInstance *PluginInstance
	if err := nilInstance.ProcessFloat(fixture.FramesPerPacket, inputs, outputs); !errors.Is(err, ErrInstanceClosed) {
		t.Fatalf("nil ProcessFloat error = %v, want ErrInstanceClosed", err)
	}
	if err := nilInstance.Close(); err != nil {
		t.Fatalf("nil Close: %v", err)
	}
	if info := nilInstance.Info(); info != nil {
		t.Fatalf("nil Info = %+v, want nil", info)
	}
}

func TestPluginInstanceAcceptsArbitraryPluginLayouts(t *testing.T) {
	requireNativeFixture(t)
	tests := []struct {
		name    string
		module  string
		mutate  func(*config.PluginHostConfig)
		inputs  int
		outputs int
	}{
		{
			name:    "channel layout comes from plugin",
			module:  tracedModule,
			mutate:  func(cfg *config.PluginHostConfig) { cfg.Audio.Channels = 1 },
			inputs:  2,
			outputs: 2,
		},
		{
			name:    "no parameters",
			module:  noParamsModule,
			inputs:  2,
			outputs: 2,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			trace := filepath.Join(t.TempDir(), "entry-trace")
			t.Setenv("PWCLAP_ENTRY_TRACE", trace)
			cfg := pluginTestConfig(t, test.module)
			if test.mutate != nil {
				test.mutate(&cfg)
			}
			instance, err := NewPluginInstance(cfg)
			if err != nil {
				t.Fatalf("NewPluginInstance: %v", err)
			}
			info := instance.Info()
			if info == nil || info.Inputs != test.inputs || info.Outputs != test.outputs {
				t.Fatalf("Info = %+v, want %d in / %d out", info, test.inputs, test.outputs)
			}
			if err := instance.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}
			if got := readEntryTrace(t, trace); got != "ID" {
				t.Fatalf("entry trace after accepted plugin lifecycle = %q, want %q", got, "ID")
			}
		})
	}
}

func TestPluginInstanceInvalidConfig(t *testing.T) {
	cfg := config.DefaultPluginHostConfig()
	if _, err := NewPluginInstance(cfg); !errors.Is(err, config.ErrMissingField) {
		t.Fatalf("NewPluginInstance error = %v, want config.ErrMissingField", err)
	}
}

func readEntryTrace(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		t.Fatalf("read entry trace: %v", err)
	}
	return string(data)
}

func TestPluginInstanceCloseReleasesModule(t *testing.T) {
	requireNativeFixture(t)
	trace := filepath.Join(t.TempDir(), "entry-trace")
	t.Setenv("PWCLAP_ENTRY_TRACE", trace)
	cfg := pluginTestConfig(t, tracedModule)

	first, err := NewPluginInstance(cfg)
	if err != nil {
		t.Fatalf("first NewPluginInstance: %v", err)
	}
	if got := readEntryTrace(t, trace); got != "I" {
		t.Fatalf("entry trace after open = %q, want %q", got, "I")
	}
	if err := first.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if got := readEntryTrace(t, trace); got != "ID" {
		t.Fatalf("entry trace after close = %q, want %q", got, "ID")
	}
	if err := first.Close(); err != nil {
		t.Fatalf("first second Close: %v", err)
	}
	if got := readEntryTrace(t, trace); got != "ID" {
		t.Fatalf("entry trace after second close = %q, want %q", got, "ID")
	}

	second, err := NewPluginInstance(cfg)
	if err != nil {
		t.Fatalf("second NewPluginInstance: %v", err)
	}
	if err := second.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if got := readEntryTrace(t, trace); got != "IDID" {
		t.Fatalf("entry trace after reopen/close = %q, want %q", got, "IDID")
	}
}

func TestPluginInstanceDrainsActivateRestart(t *testing.T) {
	requireNativeFixture(t)
	trace := filepath.Join(t.TempDir(), "thread-trace")
	t.Setenv("PWCLAP_THREAD_TRACE", trace)

	instance, err := NewPluginInstance(pluginTestConfig(t, tracedModule))
	if err != nil {
		t.Fatalf("NewPluginInstance: %v", err)
	}
	defer func() {
		if err := instance.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()
	events := readPluginThreadEvents(t, trace)
	activations := 0
	deactivations := 0
	for _, event := range events {
		switch event.Event {
		case "activate":
			activations++
		case "deactivate":
			deactivations++
		}
	}
	if activations < 2 || deactivations < 1 {
		t.Fatalf("activation restart was not drained before use: activations=%d deactivations=%d events=%+v",
			activations, deactivations, events)
	}
	processGainGolden(t, instance)
}

func TestPluginInstanceActivationFailureReleasesModule(t *testing.T) {
	requireNativeFixture(t)
	trace := filepath.Join(t.TempDir(), "entry-trace")
	t.Setenv("PWCLAP_ENTRY_TRACE", trace)
	t.Setenv("PWCLAP_REJECT_SAMPLE_RATE", strconv.FormatUint(uint64(fixture.SampleRate), 10))

	if _, err := NewPluginInstance(pluginTestConfig(t, tracedModule)); err == nil {
		t.Fatal("NewPluginInstance succeeded with a rejected sample rate")
	}
	if got := readEntryTrace(t, trace); got != "ID" {
		t.Fatalf("entry trace after failed activation = %q, want %q", got, "ID")
	}
}

type pluginThreadEvent struct {
	Event string
	TID   uint64
	Main  int
	Audio int
}

func readPluginThreadEvents(t *testing.T, path string) []pluginThreadEvent {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read thread trace: %v", err)
	}
	var events []pluginThreadEvent
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) != 4 {
			continue
		}
		tid, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			continue
		}
		main, err := strconv.Atoi(fields[2])
		if err != nil {
			continue
		}
		audio, err := strconv.Atoi(fields[3])
		if err != nil {
			continue
		}
		events = append(events, pluginThreadEvent{Event: fields[0], TID: tid, Main: main, Audio: audio})
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan thread trace: %v", err)
	}
	return events
}

func findThreadEvent(events []pluginThreadEvent, name string) (pluginThreadEvent, bool) {
	for _, event := range events {
		if event.Event == name {
			return event, true
		}
	}
	return pluginThreadEvent{}, false
}

func TestPluginInstanceUsesFixedMainAndSeparateAudioThread(t *testing.T) {
	requireNativeFixture(t)
	trace := filepath.Join(t.TempDir(), "thread-trace")
	t.Setenv("PWCLAP_THREAD_TRACE", trace)

	instance, err := NewPluginInstance(pluginTestConfig(t, tracedModule))
	if err != nil {
		t.Fatalf("NewPluginInstance: %v", err)
	}
	inputs := [][]float32{make([]float32, fixture.FramesPerPacket), make([]float32, fixture.FramesPerPacket)}
	outputs := [][]float32{make([]float32, fixture.FramesPerPacket), make([]float32, fixture.FramesPerPacket)}
	var wg sync.WaitGroup
	wg.Add(1)
	processErr := make(chan error, 1)
	go func() {
		defer wg.Done()
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		processErr <- instance.ProcessFloat(fixture.FramesPerPacket, inputs, outputs)
	}()
	wg.Wait()
	if err := <-processErr; err != nil {
		t.Fatalf("ProcessFloat: %v", err)
	}
	if err := instance.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	events := readPluginThreadEvents(t, trace)
	var mainTID uint64
	for _, name := range []string{"init", "create", "activate", "deactivate", "destroy"} {
		event, ok := findThreadEvent(events, name)
		if !ok {
			t.Fatalf("thread trace has no %s event: %+v", name, events)
		}
		if event.Main != 1 {
			t.Errorf("%s was not reported as the main thread: %+v", name, event)
		}
		if mainTID == 0 {
			mainTID = event.TID
		} else if event.TID != mainTID {
			t.Errorf("%s ran on thread %d, want the fixed main thread %d", name, event.TID, mainTID)
		}
	}
	process, ok := findThreadEvent(events, "process")
	if !ok {
		t.Fatalf("thread trace has no process event: %+v", events)
	}
	if process.TID == mainTID {
		t.Errorf("process ran on the plugin main thread %d", mainTID)
	}
	if process.Audio != 1 || process.Main != 0 {
		t.Errorf("process thread-check = main %d audio %d, want main 0 audio 1: %+v",
			process.Main, process.Audio, process)
	}
	for _, name := range []string{"start_processing", "stop_processing"} {
		event, ok := findThreadEvent(events, name)
		if !ok {
			t.Errorf("thread trace has no %s event: %+v", name, events)
			continue
		}
		if event.TID == mainTID {
			t.Errorf("%s ran on the plugin main thread %d", name, mainTID)
		}
		if event.Audio != 1 {
			t.Errorf("%s was not reported as the audio thread: %+v", name, event)
		}
	}
}

func TestPluginHostRunInstanceLifecycle(t *testing.T) {
	requireNativeFixture(t)
	cfg := pluginTestConfig(t, gainModule)
	var input bytes.Buffer
	input.Write(frameLine(t, mustRequest(t, "create-1", pluginhost.TypeInstanceCreate, &pluginhost.InstanceCreate{})))
	input.Write(frameLine(t, mustRequest(t, "create-2", pluginhost.TypeInstanceCreate, &pluginhost.InstanceCreate{})))
	input.Write(frameLine(t, mustRequest(t, "ping-1", pluginhost.TypePing, &pluginhost.Ping{})))
	input.Write(frameLine(t, mustRequest(t, "destroy-1", pluginhost.TypeInstanceDestroy, &pluginhost.InstanceDestroy{})))
	input.Write(frameLine(t, mustRequest(t, "destroy-2", pluginhost.TypeInstanceDestroy, &pluginhost.InstanceDestroy{})))
	input.Write(frameLine(t, mustRequest(t, "shutdown-1", pluginhost.TypeShutdown, &pluginhost.Shutdown{})))

	var out bytes.Buffer
	if err := Run(cfg, &input, &out, Options{}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	msgs := readAllMessages(t, out.Bytes())
	if len(msgs) != 7 {
		t.Fatalf("got %d messages, want 7: %#v", len(msgs), msgs)
	}
	if msgs[0].Type != pluginhost.TypeReady {
		t.Fatalf("first message = %#v", msgs[0])
	}
	createResp := msgs[1]
	if createResp.Type != pluginhost.TypeInstanceCreate || createResp.ReplyTo != "create-1" ||
		createResp.OK == nil || !*createResp.OK {
		t.Fatalf("create response = %#v", createResp)
	}
	info, ok := createResp.Result.(*pluginhost.InstanceInfo)
	if !ok || info.Name != "Gain" || info.Inputs != fixture.Channels || info.Outputs != fixture.Channels ||
		info.SampleRate != fixture.SampleRate || info.FramesPerPacket != uint16(fixture.FramesPerPacket) ||
		info.State != pluginhost.InstanceStateCreated {
		t.Fatalf("create result = %#v", createResp.Result)
	}
	duplicate := msgs[2]
	if duplicate.Type != pluginhost.TypeError || duplicate.ReplyTo != "create-2" ||
		duplicate.Error == nil || duplicate.Error.Code != proto.ErrorCodeInvalidMessage {
		t.Fatalf("duplicate create response = %#v", duplicate)
	}
	if msgs[3].Type != pluginhost.TypePing || msgs[3].ReplyTo != "ping-1" || msgs[3].Error != nil {
		t.Fatalf("ping response = %#v", msgs[3])
	}
	destroyResp := msgs[4]
	if destroyResp.Type != pluginhost.TypeInstanceDestroy || destroyResp.ReplyTo != "destroy-1" ||
		destroyResp.OK == nil || !*destroyResp.OK {
		t.Fatalf("destroy response = %#v", destroyResp)
	}
	if result, ok := destroyResp.Result.(*pluginhost.InstanceDestroyed); !ok || result.State != pluginhost.InstanceStateStopped {
		t.Fatalf("destroy result = %#v", destroyResp.Result)
	}
	missing := msgs[5]
	if missing.Type != pluginhost.TypeError || missing.ReplyTo != "destroy-2" ||
		missing.Error == nil || missing.Error.Code != proto.ErrorCodeUnknownInstance {
		t.Fatalf("second destroy response = %#v", missing)
	}
	if msgs[6].Type != pluginhost.TypeShutdown || msgs[6].ReplyTo != "shutdown-1" || msgs[6].Error != nil {
		t.Fatalf("shutdown response = %#v", msgs[6])
	}
}

func TestPluginHostRunClosesLoadedInstance(t *testing.T) {
	requireNativeFixture(t)
	for _, test := range []struct {
		name  string
		input func(t *testing.T) []byte
	}{
		{
			name: "shutdown",
			input: func(t *testing.T) []byte {
				var buf bytes.Buffer
				buf.Write(frameLine(t, mustRequest(t, "create-1", pluginhost.TypeInstanceCreate, &pluginhost.InstanceCreate{})))
				buf.Write(frameLine(t, mustRequest(t, "shutdown-1", pluginhost.TypeShutdown, &pluginhost.Shutdown{})))
				return buf.Bytes()
			},
		},
		{
			name: "eof",
			input: func(t *testing.T) []byte {
				var buf bytes.Buffer
				buf.Write(frameLine(t, mustRequest(t, "create-1", pluginhost.TypeInstanceCreate, &pluginhost.InstanceCreate{})))
				return buf.Bytes()
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			trace := filepath.Join(t.TempDir(), "entry-trace")
			t.Setenv("PWCLAP_ENTRY_TRACE", trace)
			cfg := pluginTestConfig(t, tracedModule)
			var out bytes.Buffer
			if err := Run(cfg, bytes.NewReader(test.input(t)), &out, Options{}); err != nil {
				t.Fatalf("Run: %v", err)
			}
			msgs := readAllMessages(t, out.Bytes())
			if len(msgs) < 2 || msgs[1].Type != pluginhost.TypeInstanceCreate ||
				msgs[1].Error != nil || msgs[1].OK == nil || !*msgs[1].OK {
				t.Fatalf("messages = %#v", msgs)
			}
			if got := readEntryTrace(t, trace); got != "ID" {
				t.Fatalf("entry trace after pluginHost exit = %q, want %q", got, "ID")
			}
		})
	}
}

func TestPluginHostRunLoadFailureRecovers(t *testing.T) {
	requireNativeFixture(t)
	invalidPath := filepath.Join(t.TempDir(), "invalid.clap")
	if err := os.WriteFile(invalidPath, []byte("not a plugin"), 0o644); err != nil {
		t.Fatalf("write invalid plugin: %v", err)
	}
	tests := []struct {
		name string
		path string
	}{
		{name: "missing path", path: filepath.Join(t.TempDir(), "missing.clap")},
		{name: "invalid plugin", path: invalidPath},
		{name: "plugin init failure", path: badInitModule},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cfg := pluginTestConfig(t, test.path)
			var input bytes.Buffer
			input.Write(frameLine(t, mustRequest(t, "create-1", pluginhost.TypeInstanceCreate, &pluginhost.InstanceCreate{})))
			input.Write(frameLine(t, mustRequest(t, "ping-1", pluginhost.TypePing, &pluginhost.Ping{})))
			input.Write(frameLine(t, mustRequest(t, "shutdown-1", pluginhost.TypeShutdown, &pluginhost.Shutdown{})))
			var out bytes.Buffer
			if err := Run(cfg, &input, &out, Options{}); err != nil {
				t.Fatalf("Run: %v", err)
			}
			msgs := readAllMessages(t, out.Bytes())
			if len(msgs) != 4 {
				t.Fatalf("got %d messages, want 4: %#v", len(msgs), msgs)
			}
			loadErr := msgs[1]
			if loadErr.Type != pluginhost.TypeError || loadErr.ReplyTo != "create-1" ||
				loadErr.Error == nil || loadErr.Error.Code != proto.ErrorCodePluginLoadFailed {
				t.Fatalf("load error response = %#v", loadErr)
			}
			if loadErr.Error.Message == "" || !strings.Contains(loadErr.Error.Message, "plugin") {
				t.Fatalf("load error message = %q", loadErr.Error.Message)
			}
			if msgs[2].Type != pluginhost.TypePing || msgs[2].ReplyTo != "ping-1" || msgs[2].Error != nil {
				t.Fatalf("ping after load failure = %#v", msgs[2])
			}
			if msgs[3].Type != pluginhost.TypeShutdown || msgs[3].ReplyTo != "shutdown-1" || msgs[3].Error != nil {
				t.Fatalf("shutdown response = %#v", msgs[3])
			}
		})
	}
}

func TestPluginHostRunDoesNotLoadPluginBeforeCreate(t *testing.T) {
	requireNativeFixture(t)
	trace := filepath.Join(t.TempDir(), "entry-trace")
	t.Setenv("PWCLAP_ENTRY_TRACE", trace)
	cfg := pluginTestConfig(t, tracedModule)
	var input bytes.Buffer
	input.Write(frameLine(t, mustRequest(t, "shutdown-1", pluginhost.TypeShutdown, &pluginhost.Shutdown{})))
	var out bytes.Buffer
	if err := Run(cfg, &input, &out, Options{}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := readEntryTrace(t, trace); got != "" {
		t.Fatalf("entry trace without instance.create = %q, want empty", got)
	}
	msgs := readAllMessages(t, out.Bytes())
	if len(msgs) != 2 || msgs[0].Type != pluginhost.TypeReady || msgs[1].Type != pluginhost.TypeShutdown {
		t.Fatalf("messages = %#v", msgs)
	}
}
