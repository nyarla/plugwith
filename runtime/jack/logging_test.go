package jack

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	vst2host "github.com/nyarla/plugwith/format/vst2"
	"github.com/nyarla/plugwith/logging"
	"pipelined.dev/signal"
)

func TestStreamLogStateDebugIncludesDetailedState(t *testing.T) {
	t.Parallel()
	var output bytes.Buffer
	logger := newJACKTestLogger(t, logging.LevelDebug, &output)
	start := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	snapshot := streamSnapshot{
		Format:        "VST3",
		Active:        true,
		Mode:          processModeDouble,
		SampleRate:    48000,
		BufferSize:    256,
		MaxFrames:     defaultMaxBlock,
		Capacity:      defaultMaxBlock,
		LastFrames:    256,
		InChannels:    2,
		OutChannels:   2,
		Blocks:        10,
		MIDIInEvents:  3,
		MIDIOutEvents: 4,
		Transport: jackTransport{
			State: jackTransportStop,
			Valid: jackPositionBBT,
			Frame: 123,
			Tempo: 120,
		},
		HasTransport: true,
		XRuns:        2,
		CPULoad:      0.125,
		Realtime:     true,
		Ports:        []string{"audio_in_1", "audio_out_1"},
	}
	var state streamLogState
	state.tick(logger, start, snapshot, false)
	got := output.String()
	for _, want := range []string{
		"[DEBUG] stream state:",
		"format=VST3",
		"active=true",
		"mode=float64",
		"sample_rate=48000",
		"buffer_size=256",
		"max_frames=8192",
		"capacity=8192",
		"frames=256",
		"blocks=10",
		"channels=2/2",
		"midi_in_events=3",
		"midi_out_events=4",
		"transport_state=stopped",
		"transport_frame=123",
		"transport_valid=0x10",
		"tempo=120.00",
		"xruns=2",
		"cpu_load=12.50%",
		"realtime=true",
		"ports=[audio_in_1,audio_out_1]",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("debug stream state = %q, missing %q", got, want)
		}
	}
	if strings.Contains(got, "transport changed") {
		t.Errorf("first snapshot reported a transport change: %q", got)
	}

	// A transport state change is an info event even between debug snapshots.
	output.Reset()
	snapshot.Transport.State = jackTransportRoll
	snapshot.Transport.Frame = 456
	state.tick(logger, start.Add(100*time.Millisecond), snapshot, false)
	got = output.String()
	if !strings.Contains(got, "[INFO] JACK transport changed: stopped -> rolling (frame=456 tempo=120.00)") {
		t.Errorf("transport change log = %q", got)
	}
	if strings.Contains(got, "stream state:") {
		t.Errorf("debug snapshot was not rate limited: %q", got)
	}

	// The periodic snapshot resumes after one second and carries the new state.
	output.Reset()
	state.tick(logger, start.Add(time.Second), snapshot, false)
	got = output.String()
	if !strings.Contains(got, "[DEBUG] stream state:") || !strings.Contains(got, "transport_state=rolling") || !strings.Contains(got, "transport_frame=456") {
		t.Errorf("periodic debug snapshot = %q", got)
	}

	// Force emits a snapshot regardless of the interval.
	output.Reset()
	state.tick(logger, start.Add(1100*time.Millisecond), snapshot, false)
	if output.Len() != 0 {
		t.Errorf("snapshot within interval = %q, want empty", output.String())
	}
	state.tick(logger, start.Add(1100*time.Millisecond), snapshot, true)
	if !strings.Contains(output.String(), "stream state:") {
		t.Errorf("forced snapshot = %q, want stream state", output.String())
	}
}

func TestStreamLogStateHonorsLevels(t *testing.T) {
	t.Parallel()
	t0 := time.Now()
	snapshot := streamSnapshot{
		Format:       "CLAP",
		Active:       true,
		SampleRate:   44100,
		Transport:    jackTransport{State: jackTransportStop, Frame: 10},
		HasTransport: true,
	}

	var infoOutput bytes.Buffer
	infoLogger := newJACKTestLogger(t, logging.LevelInfo, &infoOutput)
	var state streamLogState
	state.tick(infoLogger, t0, snapshot, true)
	if strings.Contains(infoOutput.String(), "stream state:") {
		t.Errorf("info logger emitted debug stream state: %q", infoOutput.String())
	}
	snapshot.Transport.State = jackTransportRoll
	state.tick(infoLogger, t0.Add(time.Millisecond), snapshot, false)
	if !strings.Contains(infoOutput.String(), "[INFO] JACK transport changed") {
		t.Errorf("info logger did not emit transport change: %q", infoOutput.String())
	}

	var warnOutput bytes.Buffer
	warnLogger := newJACKTestLogger(t, logging.LevelWarn, &warnOutput)
	var warnState streamLogState
	warnState.tick(warnLogger, t0, snapshot, true)
	if warnOutput.Len() != 0 {
		t.Errorf("warn logger emitted info/debug events: %q", warnOutput.String())
	}
}

func TestRuntimeStreamSnapshotsLogDetailedState(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		format     string
		bufferSize string
		channels   string
		log        func(*logging.Logger)
	}{
		{
			name:       "VST2",
			format:     "VST2",
			bufferSize: "buffer_size=256",
			channels:   "channels=2/2",
			log: func(logger *logging.Logger) {
				r := &vst2Runtime{
					host:          &vst2host.Host{SampleRate: signal.Frequency(48000)},
					logger:        logger,
					mode:          processModeFloat,
					bufferSize:    256,
					capacity:      defaultMaxBlock,
					lastFrames:    256,
					inChannels:    2,
					outChannels:   2,
					blocks:        4,
					midiInEvents:  1,
					midiOutEvents: 2,
					portNames:     []string{"audio_in_1", "audio_out_1"},
					transport:     jackTransport{State: jackTransportRoll, Frame: 960, FrameRate: 48000},
				}
				r.logStreamState(true)
			},
		},
		{
			name:       "VST3",
			format:     "VST3",
			bufferSize: "buffer_size=512",
			channels:   "channels=1/1",
			log: func(logger *logging.Logger) {
				r := &vst3Runtime{
					logger:        logger,
					mode:          processModeDouble,
					sampleRate:    48000,
					bufferSize:    512,
					maxFrames:     defaultMaxBlock,
					capacity:      defaultMaxBlock,
					lastFrames:    512,
					inChannels:    1,
					outChannels:   1,
					blocks:        5,
					midiInEvents:  2,
					midiOutEvents: 3,
					portNames:     []string{"audio_in_1", "audio_out_1"},
					transport:     jackTransport{State: jackTransportStop, Frame: 100},
					hasTransport:  true,
				}
				r.logStreamState(true)
			},
		},
		{
			name:       "CLAP",
			format:     "CLAP",
			bufferSize: "buffer_size=128",
			channels:   "channels=2/0",
			log: func(logger *logging.Logger) {
				r := &clapRuntime{
					logger:        logger,
					mode:          processModeFloat,
					sampleRate:    44100,
					bufferSize:    128,
					maxFrames:     defaultMaxBlock,
					capacity:      defaultMaxBlock,
					lastFrames:    128,
					inChannels:    2,
					outChannels:   0,
					blocks:        6,
					midiInEvents:  4,
					midiOutEvents: 0,
					portNames:     []string{"audio_in_1", "audio_in_2", "midi_in"},
					transport:     jackTransport{State: jackTransportRoll, Frame: 500},
					hasTransport:  true,
				}
				r.logStreamState(true)
			},
		},
	}
	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var output bytes.Buffer
			logger := newJACKTestLogger(t, logging.LevelDebug, &output)
			test.log(logger)
			got := output.String()
			for _, want := range []string{
				"[DEBUG] stream state:",
				"format=" + test.format,
				test.bufferSize,
				test.channels,
			} {
				if !strings.Contains(got, want) {
					t.Errorf("%s stream state = %q, missing %q", test.name, got, want)
				}
			}
		})
	}
}

func TestJACKCallbackLogLevels(t *testing.T) {
	t.Parallel()
	var output bytes.Buffer
	logger := newJACKTestLogger(t, logging.LevelDebug, &output)

	connect := newPortConnectCallback(nil, logger)
	connect(1, 2, true)
	connect(1, 2, false)
	if got := output.String(); !strings.Contains(got, "[INFO] JACK routing changed: connected port#1 -> port#2") ||
		!strings.Contains(got, "[INFO] JACK routing changed: disconnected port#1 -> port#2") {
		t.Errorf("routing log = %q", got)
	}

	output.Reset()
	rename := newPortRenameCallback(logger)
	rename(3, "old_port", "new_port")
	if got := output.String(); !strings.Contains(got, "[INFO] JACK port renamed: old_port -> new_port") {
		t.Errorf("rename log = %q", got)
	}

	output.Reset()
	registration := newPortRegistrationCallback(nil, logger)
	registration(4, true)
	registration(4, false)
	if got := output.String(); !strings.Contains(got, "[DEBUG] JACK port registered: port#4") ||
		!strings.Contains(got, "[DEBUG] JACK port unregistered: port#4") {
		t.Errorf("registration log = %q", got)
	}

	output.Reset()
	var xruns atomic.Uint64
	xrun := newXRunCallback(logger, &xruns)
	xrun()
	xrun()
	if got := xruns.Load(); got != 2 {
		t.Errorf("xrun count = %d, want 2", got)
	}
	if got := output.String(); !strings.Contains(got, "[WARN] JACK xrun detected (total=1)") ||
		!strings.Contains(got, "[WARN] JACK xrun detected (total=2)") {
		t.Errorf("xrun log = %q", got)
	}

	var warnOutput bytes.Buffer
	warnLogger := newJACKTestLogger(t, logging.LevelWarn, &warnOutput)
	newPortConnectCallback(nil, warnLogger)(1, 2, true)
	newPortRenameCallback(warnLogger)(3, "a", "b")
	newPortRegistrationCallback(nil, warnLogger)(4, true)
	if warnOutput.Len() != 0 {
		t.Errorf("warn logger emitted info/debug callback logs: %q", warnOutput.String())
	}
}

func TestSaveSessionStateLogLevels(t *testing.T) {
	t.Parallel()
	var output bytes.Buffer
	logger := newJACKTestLogger(t, logging.LevelDebug, &output)
	dir := t.TempDir()
	path := filepath.Join(dir, "state.bin")
	parts := []jackStatePart{{Name: "state", Data: []byte("payload")}}
	saveSessionState(path, "CLAP", func() ([]jackStatePart, error) { return parts, nil }, logger)
	if got := output.String(); !strings.Contains(got, "[INFO] saved plugin state to "+path) {
		t.Errorf("save success log = %q", got)
	}

	output.Reset()
	saveSessionState(filepath.Join(dir, "missing", "state.bin"), "CLAP", func() ([]jackStatePart, error) {
		return parts, nil
	}, logger)
	if got := output.String(); !strings.Contains(got, "[WARN] cannot write plugin state") {
		t.Errorf("save write error log = %q", got)
	}

	output.Reset()
	saveSessionState(path, "CLAP", func() ([]jackStatePart, error) {
		return nil, errors.New("snapshot failed")
	}, logger)
	if got := output.String(); !strings.Contains(got, "[WARN] cannot save plugin state: snapshot failed") {
		t.Errorf("save snapshot error log = %q", got)
	}
}

func TestClientLoopLogsLifecycleEventsAtInfo(t *testing.T) {
	t.Parallel()
	var output bytes.Buffer
	logger := newJACKTestLogger(t, logging.LevelInfo, &output)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := runClientLoop(clientLoop{ctx: ctx, logger: logger}); err != nil {
		t.Fatalf("runClientLoop: %v", err)
	}
	if !strings.Contains(output.String(), "[INFO] shutting down") {
		t.Errorf("shutdown log = %q", output.String())
	}
}

func TestConfigDebugEnabled(t *testing.T) {
	t.Parallel()
	var infoOutput, debugOutput bytes.Buffer
	infoLogger := newJACKTestLogger(t, logging.LevelInfo, &infoOutput)
	debugLogger := newJACKTestLogger(t, logging.LevelDebug, &debugOutput)
	if (config{logger: infoLogger}).debugEnabled() {
		t.Error("info logger enabled debug mode")
	}
	if !(config{logger: debugLogger}).debugEnabled() {
		t.Error("debug logger did not enable debug mode")
	}
	if !(config{debug: true}).debugEnabled() {
		t.Error("-debug did not enable debug mode")
	}
}

func TestRunLogsFatalErrorThroughLoggingConfig(t *testing.T) {
	t.Parallel()
	logPath := filepath.Join(t.TempDir(), "jack.log")
	pluginPath := filepath.Join(t.TempDir(), "missing.vst3")
	err := Run([]string{"-log-level", "error", "-log-file", logPath, pluginPath})
	if err == nil {
		t.Fatal("Run accepted a missing plugin")
	}
	var logged *loggedError
	if !errors.As(err, &logged) {
		t.Fatalf("Run error = %T %v, want loggedError", err, err)
	}
	data, readErr := os.ReadFile(logPath)
	if readErr != nil {
		t.Fatalf("read log file: %v", readErr)
	}
	got := string(data)
	if !strings.Contains(got, "[ERROR]") {
		t.Errorf("log file = %q, want error entry", got)
	}
	if strings.Contains(got, "[INFO]") || strings.Contains(got, "[DEBUG]") || strings.Contains(got, "[WARN]") {
		t.Errorf("error level log file contains lower level entries: %q", got)
	}
}

func TestClientLoopChecksFatalErrorOnContextCancel(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	fatalErr := errors.New("fatal")
	err := runClientLoop(clientLoop{
		ctx:    ctx,
		logger: discardLogger,
		fatal:  func() error { return fatalErr },
	})
	if err != fatalErr {
		t.Errorf("cancelled loop error = %v, want fatal error %v", err, fatalErr)
	}
}

func TestRunUsesEnvironmentLoggingConfig(t *testing.T) {
	t.Run("command specific", func(t *testing.T) {
		logPath := filepath.Join(t.TempDir(), "env.log")
		pluginPath := filepath.Join(t.TempDir(), "missing.vst3")
		t.Setenv(logging.EnvLevel, "debug")
		t.Setenv(logging.EnvFile, filepath.Join(t.TempDir(), "common.log"))
		t.Setenv("PLUGWITH_JACK_CLIENT_LOG_LEVEL", "error")
		t.Setenv("PLUGWITH_JACK_CLIENT_LOG_FILE", logPath)
		err := Run([]string{pluginPath})
		if err == nil {
			t.Fatal("Run accepted a missing plugin")
		}
		data, readErr := os.ReadFile(logPath)
		if readErr != nil {
			t.Fatalf("read log file: %v", readErr)
		}
		got := string(data)
		if !strings.Contains(got, "[ERROR]") {
			t.Errorf("environment log file = %q, want error entry", got)
		}
		if strings.Contains(got, "[DEBUG]") || strings.Contains(got, "[INFO]") || strings.Contains(got, "[WARN]") {
			t.Errorf("error level environment log contains lower level entries: %q", got)
		}
	})

	t.Run("common fallback", func(t *testing.T) {
		logPath := filepath.Join(t.TempDir(), "env.log")
		pluginPath := filepath.Join(t.TempDir(), "missing.vst3")
		t.Setenv(logging.EnvLevel, "error")
		t.Setenv(logging.EnvFile, logPath)
		t.Setenv("PLUGWITH_JACK_CLIENT_LOG_LEVEL", "")
		t.Setenv("PLUGWITH_JACK_CLIENT_LOG_FILE", "")
		err := Run([]string{pluginPath})
		if err == nil {
			t.Fatal("Run accepted a missing plugin")
		}
		data, readErr := os.ReadFile(logPath)
		if readErr != nil {
			t.Fatalf("read log file: %v", readErr)
		}
		got := string(data)
		if !strings.Contains(got, "[ERROR]") {
			t.Errorf("environment log file = %q, want error entry", got)
		}
		if strings.Contains(got, "[DEBUG]") || strings.Contains(got, "[INFO]") || strings.Contains(got, "[WARN]") {
			t.Errorf("error level environment log contains lower level entries: %q", got)
		}
	})

	t.Run("command line overrides environment", func(t *testing.T) {
		envPath := filepath.Join(t.TempDir(), "env.log")
		cliPath := filepath.Join(t.TempDir(), "cli.log")
		pluginPath := filepath.Join(t.TempDir(), "missing.vst3")
		t.Setenv("PLUGWITH_JACK_CLIENT_LOG_LEVEL", "verbose")
		t.Setenv("PLUGWITH_JACK_CLIENT_LOG_FILE", envPath)
		err := Run([]string{"-log-level", "error", "-log-file", cliPath, pluginPath})
		if err == nil {
			t.Fatal("Run accepted a missing plugin")
		}
		if _, statErr := os.Stat(envPath); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("environment log file was created despite -log-file: %v", statErr)
		}
		data, readErr := os.ReadFile(cliPath)
		if readErr != nil {
			t.Fatalf("read CLI log file: %v", readErr)
		}
		if got := string(data); !strings.Contains(got, "[ERROR]") {
			t.Errorf("CLI log file = %q, want error entry", got)
		}
	})
}
