package jack

import (
	"bytes"
	"errors"
	"log"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestRTLogDrainsInOrder(t *testing.T) {
	t.Parallel()
	var logs rtLog
	for _, message := range []string{"first", "second", "third"} {
		logs.enqueueString(message)
	}
	var output bytes.Buffer
	logs.drain(log.New(&output, "", 0))
	if got, want := output.String(), "first\nsecond\nthird\n"; got != want {
		t.Errorf("drained log = %q, want %q", got, want)
	}
	if got := logs.droppedCount(); got != 0 {
		t.Errorf("dropped = %d, want 0", got)
	}
}

func TestRTLogDropsWhenFull(t *testing.T) {
	t.Parallel()
	var logs rtLog
	const total = rtLogSlots + 5
	for index := 0; index < total; index++ {
		logs.enqueueString(strconv.Itoa(index))
	}
	if got := logs.droppedCount(); got != 5 {
		t.Errorf("dropped = %d, want 5", got)
	}

	var output bytes.Buffer
	logs.drain(log.New(&output, "", 0))
	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != rtLogSlots {
		t.Fatalf("drained %d messages, want %d", len(lines), rtLogSlots)
	}
	for index, line := range lines {
		if line != strconv.Itoa(index) {
			t.Errorf("message %d = %q, want %q", index, line, strconv.Itoa(index))
		}
	}
	// The queue is usable again after the consumer made room.
	logs.enqueueString("after drain")
	output.Reset()
	logs.drain(log.New(&output, "", 0))
	if got := output.String(); got != "after drain\n" {
		t.Errorf("log after drain = %q", got)
	}
}

func TestRTLogTruncatesLongMessages(t *testing.T) {
	t.Parallel()
	var logs rtLog
	logs.enqueueString(strings.Repeat("x", rtLogMessageSize+32))
	var output bytes.Buffer
	logs.drain(log.New(&output, "", 0))
	if got := len(strings.TrimSuffix(output.String(), "\n")); got != rtLogMessageSize {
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
	logger := log.New(&lockedWriter{mu: &outputMu, buffer: &output}, "", 0)

	const messages = 400
	done := make(chan struct{})
	go func() {
		defer close(done)
		for index := 0; index < messages; index++ {
			logs.enqueueString(strconv.Itoa(index))
		}
	}()

	for {
		select {
		case <-done:
			logs.drain(logger)
			outputMu.Lock()
			lines := strings.Split(strings.TrimSpace(output.String()), "\n")
			outputMu.Unlock()
			for _, line := range lines {
				if line == "" {
					continue
				}
				if _, err := strconv.Atoi(line); err != nil {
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
	logs.drain(log.New(&output, "", 0))
	lines := strings.Split(strings.TrimSuffix(output.String(), "\n"), "\n")
	if len(lines) == 0 || len(lines[0]) != rtLogMessageSize {
		t.Errorf("first drained message length = %d, want %d", len(lines[0]), rtLogMessageSize)
	}
}
