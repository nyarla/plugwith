package pwnetjack

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nyarla/plugwith/logging"
	"github.com/nyarla/plugwith/network/proto"
	"github.com/nyarla/plugwith/network/transport"
)

type safeLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *safeLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *safeLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestPWN403StartupParamListAndSettingLogs(t *testing.T) {
	ts := startTestControlServer(t, controlServerOptions{
		paramList: []proto.ParamInfo{
			{
				Index: 0, ParameterID: "id:1", Name: "Gain", ShortName: "Gain", Module: "Main",
				Unit: "dB", Value: 0.5, Display: "0.00 dB", DefaultValue: 0.5, Automatable: true,
			},
			{
				Index: 1, ParameterID: "id:2", Name: "Mode", ShortName: "Mode",
				Unit: "", Value: 0, Display: "Off", DefaultValue: 0, StepCount: 2, Automatable: true,
			},
		},
	})
	rec := ts.recorder
	fake := newFakeJack(rec, 48000)
	var logBuf safeLogBuffer
	logger, err := logging.New(logging.Config{Level: logging.LevelDebug, Output: &logBuf})
	if err != nil {
		t.Fatalf("logging.New: %v", err)
	}
	opts := testOptions(func(name string) (Jack, error) {
		rec.addJack("jack.open:" + name)
		return fake, nil
	})
	opts.Logger = logger
	args := jackArgs(t, ts.url, "-param", "id:1=0.35")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stderr bytes.Buffer
	codeCh := make(chan int, 1)
	go func() {
		codeCh <- runCLIWithOptions(ctx, args, opts, &stderr)
	}()
	waitRecorder(t, "connections", func() bool {
		return countType(rec, proto.TypeConnectionCreate) == 2
	})
	cancel()
	if code := waitRunCode(t, codeCh); code != 0 {
		t.Fatalf("runCLI code = %d, stderr = %s", code, stderr.String())
	}
	gotTypes := rec.requestTypes(false)
	wantPrefix := []proto.MessageType{
		proto.TypeHello,
		proto.TypeSessionCreate,
		proto.TypeInstanceCreate,
		proto.TypeParamList,
		proto.TypeParamSet,
	}
	if len(gotTypes) < len(wantPrefix) {
		t.Fatalf("request types = %v, want prefix %v", gotTypes, wantPrefix)
	}
	for i := range wantPrefix {
		if gotTypes[i] != wantPrefix[i] {
			t.Fatalf("request types = %v, want prefix %v", gotTypes, wantPrefix)
		}
	}
	logs := logBuf.String()
	for _, want := range []string{
		"parameters: count=2",
		"parameter: index=0 id=id:1 name=\"Gain\"",
		"module=\"Main\" unit=\"dB\" value=0.5 display=\"0.00 dB\"",
		"parameter set: index=0 id=id:1 value=0.35",
	} {
		if !strings.Contains(logs, want) {
			t.Fatalf("logs missing %q:\n%s", want, logs)
		}
	}
}

func TestPWN403ParamListSummaryAtInfoSuppressesDetail(t *testing.T) {
	var logBuf safeLogBuffer
	logger, err := logging.New(logging.Config{Level: logging.LevelInfo, Output: &logBuf})
	if err != nil {
		t.Fatalf("logging.New: %v", err)
	}
	pl := newParameterLog(logger)
	pl.observeList(defaultTestParamList())
	logs := logBuf.String()
	if !strings.Contains(logs, "parameters: count=3") {
		t.Fatalf("info log missing summary:\n%s", logs)
	}
	if strings.Contains(logs, "parameter: index=") {
		t.Fatalf("info log unexpectedly contains per-parameter detail:\n%s", logs)
	}
}

func TestPWN403ParamSetFailuresExitWithError(t *testing.T) {
	tests := []struct {
		name       string
		opts       controlServerOptions
		extraArgs  []string
		wantErr    string
		wantInLogs []proto.MessageType
	}{
		{
			name:      "unknown id",
			extraArgs: []string{"-param", "id:999=0.5"},
			wantErr:   "param.set id:999: parameter_not_found",
			wantInLogs: []proto.MessageType{
				proto.TypeHello,
				proto.TypeSessionCreate,
				proto.TypeInstanceCreate,
				proto.TypeParamList,
				proto.TypeParamSet,
				proto.TypeInstanceDestroy,
				proto.TypeSessionClose,
			},
		},
		{
			name:      "read only parameter",
			extraArgs: []string{"-param", "id:3=0.5"},
			wantErr:   "param.set id:3: parameter_read_only",
			wantInLogs: []proto.MessageType{
				proto.TypeHello,
				proto.TypeSessionCreate,
				proto.TypeInstanceCreate,
				proto.TypeParamList,
				proto.TypeParamSet,
				proto.TypeInstanceDestroy,
				proto.TypeSessionClose,
			},
		},
		{
			name:      "index selector failure",
			extraArgs: []string{"-param", "index:9=0.5"},
			wantErr:   "param.set index:9: parameter_not_found",
			wantInLogs: []proto.MessageType{
				proto.TypeHello,
				proto.TypeSessionCreate,
				proto.TypeInstanceCreate,
				proto.TypeParamList,
				proto.TypeParamSet,
				proto.TypeInstanceDestroy,
				proto.TypeSessionClose,
			},
		},
		{
			name: "param list failure",
			opts: controlServerOptions{
				paramListErr: &proto.Error{Code: proto.ErrorCodeParameterNotFound, Message: "list failed"},
			},
			wantErr: "param.list: parameter_not_found",
			wantInLogs: []proto.MessageType{
				proto.TypeHello,
				proto.TypeSessionCreate,
				proto.TypeInstanceCreate,
				proto.TypeParamList,
				proto.TypeInstanceDestroy,
				proto.TypeSessionClose,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts := startTestControlServer(t, tt.opts)
			rec := ts.recorder
			fake := newFakeJack(rec, 48000)
			args := jackArgs(t, ts.url, tt.extraArgs...)
			var stderr bytes.Buffer
			opts := testOptions(func(name string) (Jack, error) {
				rec.addJack("jack.open:" + name)
				return fake, nil
			})
			code := runCLIWithOptions(context.Background(), args, opts, &stderr)
			if code != 1 {
				t.Fatalf("runCLI code = %d, want 1 (stderr %s)", code, stderr.String())
			}
			if !strings.Contains(stderr.String(), tt.wantErr) {
				t.Fatalf("stderr = %q, want %q", stderr.String(), tt.wantErr)
			}
			assertRequests(t, rec.requestTypes(false), tt.wantInLogs...)
			events := rec.jackEvents()
			if len(events) != 2 || events[0] != "jack.open:test-jack" || events[1] != "jack.close" {
				t.Fatalf("JACK events = %v, want open then close without activation", events)
			}
		})
	}
}

func TestPWN403ParamChangedEventsLoggedAndDuplicatesMarked(t *testing.T) {
	ts := startTestControlServer(t, controlServerOptions{})
	rec := ts.recorder
	fake := newFakeJack(rec, 48000)
	var logBuf safeLogBuffer
	logger, err := logging.New(logging.Config{Level: logging.LevelInfo, Output: &logBuf})
	if err != nil {
		t.Fatalf("logging.New: %v", err)
	}
	opts := testOptions(func(name string) (Jack, error) {
		rec.addJack("jack.open:" + name)
		return fake, nil
	})
	opts.Logger = logger
	args := jackArgs(t, ts.url)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stderr bytes.Buffer
	codeCh := make(chan int, 1)
	go func() {
		codeCh <- runCLIWithOptions(ctx, args, opts, &stderr)
	}()
	waitRecorder(t, "connections", func() bool {
		return countType(rec, proto.TypeConnectionCreate) == 2
	})
	var conn *transport.Conn
	select {
	case conn = <-ts.connCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for control connection")
	}
	index := 0
	event := &proto.EventParamChanged{
		InstanceID: ts.instanceID, ParameterID: "id:1", Value: 0.25,
		Index: &index, Display: "-6 dB",
	}
	if err := conn.SendEvent(context.Background(), proto.TypeEventParamChanged, ts.sessionID, event); err != nil {
		t.Fatalf("SendEvent: %v", err)
	}
	waitUntilForLog(t, &logBuf, "parameter changed: index=0 id=id:1 value=0.25 display=\"-6 dB\"")
	if err := conn.SendEvent(context.Background(), proto.TypeEventParamChanged, ts.sessionID, event); err != nil {
		t.Fatalf("SendEvent duplicate: %v", err)
	}
	waitUntilForLog(t, &logBuf, "duplicate=true")
	cancel()
	if code := waitRunCode(t, codeCh); code != 0 {
		t.Fatalf("runCLI code = %d, stderr = %s", code, stderr.String())
	}
}

func waitUntilForLog(t *testing.T, buf *safeLogBuffer, want string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !strings.Contains(buf.String(), want) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for log %q:\n%s", want, buf.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
}
