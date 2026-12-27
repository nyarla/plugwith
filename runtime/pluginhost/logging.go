package pluginhost

import (
	"log"
	"strings"

	"github.com/nyarla/plugwith/logging"
)

// logSink is the internal logger used by pluginhost. The wrappers can pass a
// leveled logger through OpenOptions.Log; the legacy OpenOptions.Logger keeps
// working for callers that do not provide one yet.
type logSink struct {
	leveled *logging.Logger
	std     *log.Logger
}

func newLogSink(opts OpenOptions) logSink {
	if opts.Log != nil {
		return logSink{leveled: opts.Log}
	}
	return stdLogSink(opts.Logger)
}

func stdLogSink(logger *log.Logger) logSink {
	if logger == nil {
		logger = log.Default()
	}
	return logSink{std: logger}
}

func (s logSink) enabled(level logging.Level) bool {
	if s.leveled != nil {
		return s.leveled.Enabled(level)
	}
	return s.std != nil
}

func (s logSink) logf(level logging.Level, format string, args ...any) {
	if s.leveled != nil {
		s.leveled.Logf(level, format, args...)
		return
	}
	if s.std != nil {
		s.std.Printf(format, args...)
	}
}

func (s logSink) Debugf(format string, args ...any) {
	s.logf(logging.LevelDebug, format, args...)
}

func (s logSink) Infof(format string, args ...any) {
	s.logf(logging.LevelInfo, format, args...)
}

func (s logSink) Warnf(format string, args ...any) {
	s.logf(logging.LevelWarn, format, args...)
}

func (s logSink) Errorf(format string, args ...any) {
	s.logf(logging.LevelError, format, args...)
}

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

func (s logSink) standard(level logging.Level) *log.Logger {
	if s.leveled == nil {
		if s.std != nil {
			return s.std
		}
		return log.Default()
	}
	return log.New(levelWriter{logger: s.leveled, level: level}, "", 0)
}
