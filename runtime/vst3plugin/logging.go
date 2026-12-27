package vst3plugin

import (
	"fmt"
	"log"
	"strings"

	"github.com/nyarla/plugwith/logging"
)

// levelWriter adapts the leveled logger to the legacy standard log.Logger
// expected by wrapperconfig and older internal helpers.
type levelWriter struct {
	logger *logging.Logger
	level  logging.Level
}

func (w levelWriter) Write(p []byte) (int, error) {
	message := strings.TrimRight(string(p), "\r\n")
	if message != "" && w.logger != nil {
		w.logger.Log(w.level, message)
	}
	return len(p), nil
}

func standardLogger(logger *logging.Logger, level logging.Level) *log.Logger {
	if logger == nil {
		return log.Default()
	}
	return log.New(levelWriter{logger: logger, level: level}, "", 0)
}

// Bridge.logger is either the current *logging.Logger or a legacy
// *log.Logger used by older tests. Keeping both accepted means an injected
// leveled logger gets full level filtering while existing legacy helpers
// continue to capture warning and error messages.
func (b *Bridge) leveledLogger() *logging.Logger {
	if b == nil {
		return nil
	}
	logger, _ := b.logger.(*logging.Logger)
	return logger
}

func (b *Bridge) logEnabled(level logging.Level) bool {
	if b == nil {
		return false
	}
	switch logger := b.logger.(type) {
	case *logging.Logger:
		return logger != nil && logger.Enabled(level)
	case *log.Logger:
		// Legacy loggers have no level filtering. Keep them useful for the
		// warning/error assertions of older tests without emitting lifecycle
		// chatter that those tests do not expect.
		return logger != nil && level >= logging.LevelWarn
	default:
		return false
	}
}

func (b *Bridge) logf(level logging.Level, format string, args ...any) {
	if b == nil {
		return
	}
	switch logger := b.logger.(type) {
	case *logging.Logger:
		if logger != nil {
			logger.Logf(level, format, args...)
		}
	case *log.Logger:
		if logger != nil && level >= logging.LevelWarn {
			logger.Printf(format, args...)
		}
	}
}

func (b *Bridge) logDebugf(format string, args ...any) {
	b.logf(logging.LevelDebug, format, args...)
}

func (b *Bridge) logInfof(format string, args ...any) {
	b.logf(logging.LevelInfo, format, args...)
}

func (b *Bridge) logWarnf(format string, args ...any) {
	b.logf(logging.LevelWarn, format, args...)
}

func (b *Bridge) logErrorf(format string, args ...any) {
	b.logf(logging.LevelError, format, args...)
}

// report logs a message once and suppresses identical repeated messages. The
// audio path can fail on every block, so repeated warnings are emitted again
// only at debug level every 1000 occurrences.
func (b *Bridge) report(level logging.Level, format string, args ...any) {
	if b == nil || !b.logEnabled(level) {
		return
	}
	b.errorMu.Lock()
	defer b.errorMu.Unlock()
	message := format
	if len(args) > 0 {
		message = fmt.Sprintf(format, args...)
	}
	if message == b.lastError {
		b.errorCount++
		if !(b.debug || b.logEnabled(logging.LevelDebug)) || b.errorCount%1000 != 0 {
			return
		}
	} else {
		b.lastError = message
		b.errorCount = 0
	}
	b.logf(level, "%s", message)
}

func (b *Bridge) reportWarn(format string, args ...any) {
	b.report(logging.LevelWarn, format, args...)
}

func (b *Bridge) reportError(format string, args ...any) {
	b.report(logging.LevelError, format, args...)
}

func (b *Bridge) logShimDebug(message string) {
	if b == nil {
		return
	}
	b.logDebugf("shim: %s", message)
}

func (b *Bridge) closeLogger() {
	if b == nil {
		return
	}
	if logger, ok := b.logger.(*logging.Logger); ok && logger != nil {
		_ = logger.Close()
	}
	if b.templateLogger != nil {
		_ = b.templateLogger.Close()
		b.templateLogger = nil
	}
}

func logFallbackError(message string) {
	logger := newLogger()
	if logger == nil {
		return
	}
	logger.Errorf("%s", message)
	_ = logger.Close()
}
