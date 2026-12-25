package vst2plugin

import (
	"log"
	"strings"

	"github.com/nyarla/plugwith/logging"
)

// standardLogger adapts the leveled logger to the legacy standard log.Logger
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

// Plugin.logger is either the current *logging.Logger or a legacy
// *log.Logger used by older tests. Keeping both accepted means an injected
// leveled logger gets full level filtering while existing legacy helpers
// continue to capture error messages.
func (p *Plugin) leveledLogger() *logging.Logger {
	if p == nil {
		return nil
	}
	logger, _ := p.logger.(*logging.Logger)
	return logger
}

func (p *Plugin) logEnabled(level logging.Level) bool {
	if p == nil {
		return false
	}
	switch logger := p.logger.(type) {
	case *logging.Logger:
		return logger != nil && logger.Enabled(level)
	case *log.Logger:
		// Legacy loggers have no level filtering. Keep them useful for the
		// error/warning assertions of older tests without emitting lifecycle
		// chatter that those tests do not expect.
		return logger != nil && level >= logging.LevelWarn
	default:
		return false
	}
}

func (p *Plugin) logf(level logging.Level, format string, args ...any) {
	if p == nil {
		return
	}
	switch logger := p.logger.(type) {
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

func (p *Plugin) logDebugf(format string, args ...any) {
	p.logf(logging.LevelDebug, format, args...)
}

func (p *Plugin) logInfof(format string, args ...any) {
	p.logf(logging.LevelInfo, format, args...)
}

func (p *Plugin) logWarnf(format string, args ...any) {
	p.logf(logging.LevelWarn, format, args...)
}

func (p *Plugin) logErrorf(format string, args ...any) {
	p.logf(logging.LevelError, format, args...)
}

func (p *Plugin) closeLogger() {
	if p == nil {
		return
	}
	if logger, ok := p.logger.(*logging.Logger); ok && logger != nil {
		_ = logger.Close()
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
