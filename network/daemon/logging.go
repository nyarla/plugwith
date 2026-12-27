package daemon

import "github.com/nyarla/plugwith/logging"

func (s *Server) logf(level logging.Level, format string, args ...any) {
	if s == nil || s.opts.Logger == nil {
		return
	}
	s.opts.Logger.Logf(level, format, args...)
}

func (s *Server) logDebugf(format string, args ...any) {
	s.logf(logging.LevelDebug, format, args...)
}

func (s *Server) logInfof(format string, args ...any) {
	s.logf(logging.LevelInfo, format, args...)
}

func (s *Server) logWarnf(format string, args ...any) {
	s.logf(logging.LevelWarn, format, args...)
}

func (s *Server) logErrorf(format string, args ...any) {
	s.logf(logging.LevelError, format, args...)
}

func (s *Server) logEnabled(level logging.Level) bool {
	return s != nil && s.opts.Logger != nil && s.opts.Logger.Enabled(level)
}
