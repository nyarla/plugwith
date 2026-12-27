package pwnetpluginhost

import "github.com/nyarla/plugwith/logging"

func (r *runtimeState) logf(level logging.Level, format string, args ...any) {
	if r == nil || r.logger == nil {
		return
	}
	r.logger.Logf(level, format, args...)
}

func (r *runtimeState) logDebugf(format string, args ...any) {
	r.logf(logging.LevelDebug, format, args...)
}

func (r *runtimeState) logInfof(format string, args ...any) {
	r.logf(logging.LevelInfo, format, args...)
}

func (r *runtimeState) logWarnf(format string, args ...any) {
	r.logf(logging.LevelWarn, format, args...)
}

func (r *runtimeState) logErrorf(format string, args ...any) {
	r.logf(logging.LevelError, format, args...)
}

func (r *runtimeState) logEnabled(level logging.Level) bool {
	return r != nil && r.logger != nil && r.logger.Enabled(level)
}

func (s *pluginHostStream) logf(level logging.Level, format string, args ...any) {
	if s == nil || s.logger == nil {
		return
	}
	s.logger.Logf(level, format, args...)
}

func (s *pluginHostStream) logDebugf(format string, args ...any) {
	s.logf(logging.LevelDebug, format, args...)
}

func (s *pluginHostStream) logWarnf(format string, args ...any) {
	s.logf(logging.LevelWarn, format, args...)
}

func (s *pluginHostStream) logEnabled(level logging.Level) bool {
	return s != nil && s.logger != nil && s.logger.Enabled(level)
}
