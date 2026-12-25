package jack

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nyarla/plugwith/host"
)

func TestRuntimePortsUnregisterNilClient(t *testing.T) {
	t.Parallel()
	ports := runtimePorts{}
	ports.Unregister(nil)
	if _, err := registerRuntimePorts(nil, portPlan{}); err == nil {
		t.Error("registerRuntimePorts accepted a nil client")
	}
}

func TestSessionStateHelpers(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "state.bin")
	logger := log.New(io.Discard, "", 0)
	parts := []jackStatePart{{Name: "state", Data: []byte("payload")}}
	saveSessionState(path, "CLAP", func() ([]jackStatePart, error) {
		return parts, nil
	}, logger)

	var applied []jackStatePart
	if err := loadSessionState(path, "CLAP", func(got []jackStatePart) error {
		applied = got
		return nil
	}); err != nil {
		t.Fatalf("loadSessionState: %v", err)
	}
	if len(applied) != 1 || applied[0].Name != "state" || string(applied[0].Data) != "payload" {
		t.Errorf("applied parts = %+v", applied)
	}
	if err := loadSessionState(path, "VST3", func([]jackStatePart) error { return nil }); err == nil || !strings.Contains(err.Error(), "cannot load plugin state") {
		t.Errorf("wrong format error = %v", err)
	}
	if err := loadSessionState(path, "CLAP", func([]jackStatePart) error { return errors.New("apply failed") }); err == nil || !strings.Contains(err.Error(), "cannot apply plugin state") {
		t.Errorf("apply error = %v", err)
	}

	saveSessionState(filepath.Join(t.TempDir(), "missing", "state.bin"), "CLAP", func() ([]jackStatePart, error) {
		return parts, nil
	}, logger)
	if info, err := os.Stat(path); err != nil || info.Size() == 0 {
		t.Errorf("saved state file = %v/%v", info, err)
	}
}

func TestClientLoopHandlesEvents(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := runClientLoop(clientLoop{ctx: ctx}); err != nil {
		t.Errorf("cancelled loop error = %v", err)
	}

	done := make(chan struct{})
	close(done)
	fatalErr := errors.New("fatal")
	if err := runClientLoop(clientLoop{
		ctx:    context.Background(),
		logger: log.New(io.Discard, "", 0),
		done:   done,
		fatal:  func() error { return fatalErr },
	}); err != fatalErr {
		t.Errorf("fatal loop error = %v, want %v", err, fatalErr)
	}

	editorDone := make(chan struct{})
	close(editorDone)
	if err := runClientLoop(clientLoop{
		ctx:        context.Background(),
		logger:     log.New(io.Discard, "", 0),
		editorDone: editorDone,
	}); err != nil {
		t.Errorf("editor close error = %v", err)
	}

	var events []string
	err := runClientLoop(clientLoop{
		ctx:    context.Background(),
		logger: log.New(io.Discard, "", 0),
		service: func() {
			events = append(events, "service")
		},
		tick: func() (bool, error) {
			events = append(events, "tick")
			return true, nil
		},
	})
	if err != nil {
		t.Errorf("normal tick stop error = %v", err)
	}
	if len(events) != 2 || events[0] != "service" || events[1] != "tick" {
		t.Errorf("loop events = %v, want service then tick", events)
	}
}

func TestClientLoopReturnsTickError(t *testing.T) {
	t.Parallel()
	tickErr := errors.New("tick failed")
	err := runClientLoop(clientLoop{
		ctx:    context.Background(),
		logger: log.New(io.Discard, "", 0),
		tick: func() (bool, error) {
			return false, tickErr
		},
	})
	if err != tickErr {
		t.Errorf("loop error = %v, want %v", err, tickErr)
	}
}

func TestPrintSessionInfo(t *testing.T) {
	t.Parallel()
	latency := uint32(42)
	tail := uint32(0)
	var buf bytes.Buffer
	printSessionInfoTo(&buf, "Gain", host.KindEffect, "Vendor", "", "client", []string{"audio_in_1", "audio_out_1"}, &latency, &tail, false)
	want := "Plugin: Gain (effect)\nVendor: Vendor\nClient: client\nPorts:  audio_in_1, audio_out_1\nLatency: 42 samples\nTail: none\n"
	if got := buf.String(); got != want {
		t.Errorf("VST2 summary = %q, want %q", got, want)
	}

	buf.Reset()
	infinite := ^uint32(0)
	printSessionInfoTo(&buf, "Synth", host.KindInstrument, "", "VST3", "client2", nil, nil, &infinite, true)
	want = "Plugin: Synth (instrument)\nFormat: VST3\nClient: client2\nPorts:  \nLatency: unknown\nTail: infinite\nEditor: X11 window opened\n"
	if got := buf.String(); got != want {
		t.Errorf("VST3 summary = %q, want %q", got, want)
	}
	if strings.Count(buf.String(), "Plugin:") != 1 {
		t.Errorf("summary has duplicate Plugin lines: %q", buf.String())
	}

	buf.Reset()
	printSessionInfoTo(&buf, "Gain", host.KindEffect, "Vendor", "CLAP", "client3", []string{"midi_in"}, nil, nil, false)
	want = "Plugin: Gain (effect)\nVendor: Vendor\nFormat: CLAP\nClient: client3\nPorts:  midi_in\nLatency: unknown\nTail: unknown\n"
	if got := buf.String(); got != want {
		t.Errorf("CLAP summary = %q, want %q", got, want)
	}
}
