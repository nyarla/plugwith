package jack

import (
	"bytes"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/nyarla/plugwith/logging"
)

func newJACKTestLogger(t *testing.T, level logging.Level, output *bytes.Buffer) *logging.Logger {
	t.Helper()
	logger, err := logging.New(logging.Config{Level: level, Output: output})
	if err != nil {
		t.Fatalf("logging.New: %v", err)
	}
	t.Cleanup(func() { _ = logger.Close() })
	return logger
}

func loggedMessage(line string) string {
	if index := strings.Index(line, "] "); index >= 0 {
		return line[index+2:]
	}
	return line
}

func TestRTLogDrainsInOrder(t *testing.T) {
	t.Parallel()
	var logs rtLog
	for _, message := range []string{"first", "second", "third"} {
		logs.enqueueString(logging.LevelInfo, message)
	}
	var output bytes.Buffer
	logs.drain(newJACKTestLogger(t, logging.LevelDebug, &output))
	lines := strings.Split(strings.TrimSuffix(output.String(), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("drained %d messages, want 3: %q", len(lines), output.String())
	}
	for index, message := range []string{"first", "second", "third"} {
		if got := loggedMessage(lines[index]); got != message {
			t.Errorf("message %d = %q, want %q", index, got, message)
		}
		if !strings.Contains(lines[index], "[INFO]") {
			t.Errorf("line %d = %q, want info level", index, lines[index])
		}
	}
	if got := logs.droppedCount(); got != 0 {
		t.Errorf("dropped = %d, want 0", got)
	}
}

func TestRTLogPreservesLevels(t *testing.T) {
	t.Parallel()
	var logs rtLog
	logs.enqueueString(logging.LevelDebug, "debug message")
	logs.enqueueString(logging.LevelWarn, "warn message")
	logs.enqueueString(logging.LevelError, "error message")
	var output bytes.Buffer
	logs.drain(newJACKTestLogger(t, logging.LevelDebug, &output))
	got := output.String()
	for _, want := range []string{
		"[DEBUG] debug message",
		"[WARN] warn message",
		"[ERROR] error message",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("drained output = %q, want %q", got, want)
		}
	}

	// A level below the logger threshold is filtered without losing order.
	logs.enqueueString(logging.LevelDebug, "hidden")
	logs.enqueueString(logging.LevelInfo, "shown")
	output.Reset()
	logs.drain(newJACKTestLogger(t, logging.LevelInfo, &output))
	if strings.Contains(output.String(), "hidden") {
		t.Errorf("info logger emitted debug message: %q", output.String())
	}
	if !strings.Contains(output.String(), "[INFO] shown") {
		t.Errorf("info logger output = %q, want shown message", output.String())
	}
}

func TestRTLogDropsWhenFull(t *testing.T) {
	t.Parallel()
	var logs rtLog
	const total = rtLogSlots + 5
	for index := 0; index < total; index++ {
		logs.enqueueString(logging.LevelInfo, strconv.Itoa(index))
	}
	if got := logs.droppedCount(); got != 5 {
		t.Errorf("dropped = %d, want 5", got)
	}

	var output bytes.Buffer
	logs.drain(newJACKTestLogger(t, logging.LevelDebug, &output))
	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != rtLogSlots {
		t.Fatalf("drained %d messages, want %d", len(lines), rtLogSlots)
	}
	for index, line := range lines {
		if got := loggedMessage(line); got != strconv.Itoa(index) {
			t.Errorf("message %d = %q, want %q", index, got, strconv.Itoa(index))
		}
	}
	// The queue is usable again after the consumer made room.
	logs.enqueueString(logging.LevelInfo, "after drain")
	output.Reset()
	logs.drain(newJACKTestLogger(t, logging.LevelDebug, &output))
	if got := loggedMessage(strings.TrimSuffix(output.String(), "\n")); got != "after drain" {
		t.Errorf("log after drain = %q", got)
	}
}

func TestRTLogTruncatesLongMessages(t *testing.T) {
	t.Parallel()
	var logs rtLog
	logs.enqueueString(logging.LevelInfo, strings.Repeat("x", rtLogMessageSize+32))
	var output bytes.Buffer
	logs.drain(newJACKTestLogger(t, logging.LevelDebug, &output))
	message := loggedMessage(strings.TrimSuffix(output.String(), "\n"))
	if got := len(message); got != rtLogMessageSize {
		t.Errorf("drained message length = %d, want %d", got, rtLogMessageSize)
	}
}

func TestRTLogEnqueueDoesNotAllocate(t *testing.T) {
	var logs rtLog
	allocs := testing.AllocsPerRun(100, func() {
		logs.logBufferGrowth(8192)
	})
	if allocs != 0 {
		t.Errorf("logBufferGrowth allocated %v times per call", allocs)
	}
}

func TestRTLogConcurrentProducerAndDrain(t *testing.T) {
	t.Parallel()
	var logs rtLog
	var output bytes.Buffer
	var outputMu sync.Mutex
	logger, err := logging.New(logging.Config{Level: logging.LevelDebug, Output: &lockedWriter{mu: &outputMu, buffer: &output}})
	if err != nil {
		t.Fatalf("logging.New: %v", err)
	}
	defer logger.Close()

	const messages = 400
	done := make(chan struct{})
	go func() {
		defer close(done)
		for index := 0; index < messages; index++ {
			logs.enqueueString(logging.LevelInfo, strconv.Itoa(index))
		}
	}()

	for {
		select {
		case <-done:
			// The logger writes through a mutex; protect the test buffer as
			// the drain may interleave with the final producer.
			logs.drain(logger)
			outputMu.Lock()
			lines := strings.Split(strings.TrimSpace(output.String()), "\n")
			outputMu.Unlock()
			for _, line := range lines {
				if line == "" {
					continue
				}
				message := loggedMessage(line)
				if message == "" {
					continue
				}
				if _, err := strconv.Atoi(message); err != nil {
					t.Fatalf("drained a torn message %q: %v", line, err)
				}
			}
			return
		default:
			logs.drain(logger)
		}
	}
}

type lockedWriter struct {
	mu     *sync.Mutex
	buffer *bytes.Buffer
}

func (w *lockedWriter) Write(data []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buffer.Write(data)
}

func TestRTLogLongProcessErrorDoesNotAllocate(t *testing.T) {
	var logs rtLog
	op := errors.New("process failed")
	err := errors.New(strings.Repeat("y", rtLogMessageSize*4))
	allocs := testing.AllocsPerRun(100, func() {
		logs.logProcessFailure(op, err)
	})
	if allocs != 0 {
		t.Errorf("logProcessFailure allocated %v times per call", allocs)
	}
	var output bytes.Buffer
	logs.drain(newJACKTestLogger(t, logging.LevelDebug, &output))
	lines := strings.Split(strings.TrimSuffix(output.String(), "\n"), "\n")
	if len(lines) == 0 || len(lines[0]) == 0 {
		t.Fatal("process failure was not logged")
	}
	if !strings.Contains(lines[0], "[WARN]") {
		t.Errorf("process failure line = %q, want warn level", lines[0])
	}
	if got := len(loggedMessage(lines[0])); got != rtLogMessageSize {
		t.Errorf("first drained message length = %d, want %d", got, rtLogMessageSize)
	}
}
