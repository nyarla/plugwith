package pluginhost

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/nyarla/plugwith/logging"
)

type loggingTestHosted struct {
	nullHosted
	panicResume bool
	resumeErr   error
}

func (h *loggingTestHosted) Resume() error {
	if h.panicResume {
		panic("resume panic")
	}
	return h.resumeErr
}

func newPluginHostTestLogger(t *testing.T, level logging.Level, output *bytes.Buffer) *logging.Logger {
	t.Helper()
	logger, err := logging.New(logging.Config{Level: level, Output: output})
	if err != nil {
		t.Fatalf("logging.New: %v", err)
	}
	return logger
}

func TestMainThreadHostedLogsPanicsAsErrors(t *testing.T) {
	t.Parallel()
	var output bytes.Buffer
	logger := newPluginHostTestLogger(t, logging.LevelDebug, &output)
	defer logger.Close()
	main := startMainThread()
	defer main.shutdown()

	host := newMainThreadHostedWithLogger(&loggingTestHosted{panicResume: true}, main, logSink{leveled: logger})
	if err := host.Resume(); err == nil {
		t.Fatal("Resume succeeded after a panic")
	}
	got := output.String()
	if !strings.Contains(got, "[ERROR] plugin main-thread call panicked: resume: panic on the plugin main thread: resume panic") {
		t.Errorf("panic log = %q, want an error entry", got)
	}
	if strings.Contains(got, "[WARN]") {
		t.Errorf("panic log = %q, contains a warning", got)
	}
	if err := host.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestMainThreadHostedLogsOrdinaryFailuresAsWarnings(t *testing.T) {
	t.Parallel()
	var output bytes.Buffer
	logger := newPluginHostTestLogger(t, logging.LevelDebug, &output)
	defer logger.Close()
	main := startMainThread()
	defer main.shutdown()

	host := newMainThreadHostedWithLogger(&loggingTestHosted{resumeErr: errors.New("resume rejected")}, main, logSink{leveled: logger})
	if _, err := host.State(); err == nil {
		t.Fatal("State succeeded for the pass-through hosted plugin")
	}
	got := output.String()
	if !strings.Contains(got, "[WARN] plugin main-thread call failed: get complete state: pass-through plugin has no state") {
		t.Errorf("error log = %q, want a warning entry", got)
	}
	if strings.Contains(got, "[ERROR]") {
		t.Errorf("failure log = %q, contains an error entry", got)
	}
	if err := host.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
