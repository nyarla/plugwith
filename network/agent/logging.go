package agent

import "github.com/nyarla/plugwith/logging"

func (s *Supervisor) logf(level logging.Level, format string, args ...any) {
	if s == nil || s.opts.Logger == nil {
		return
	}
	s.opts.Logger.Logf(level, format, args...)
}

func (s *Supervisor) logDebugf(format string, args ...any) {
	s.logf(logging.LevelDebug, format, args...)
}

func (s *Supervisor) logInfof(format string, args ...any) {
	s.logf(logging.LevelInfo, format, args...)
}

func (s *Supervisor) logWarnf(format string, args ...any) {
	s.logf(logging.LevelWarn, format, args...)
}

func (s *Supervisor) logErrorf(format string, args ...any) {
	s.logf(logging.LevelError, format, args...)
}

func (s *Supervisor) logEnabled(level logging.Level) bool {
	return s != nil && s.opts.Logger != nil && s.opts.Logger.Enabled(level)
}
