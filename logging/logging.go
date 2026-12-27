// Package logging provides the common leveled logging foundation used across
// plugwith.
//
// A Logger writes timestamped lines to standard output by default. Messages
// are filtered by one of four levels: debug, info, warn, and error. A file
// destination can be selected programmatically with Config.File, from the
// <prefix>_LOG_FILE environment variable, or with the -log-file flag. The
// matching level controls are Config.Level, <prefix>_LOG_LEVEL, and
// -log-level. Commands resolve command-specific prefixes before their group
// fallback; PLUGWITH_LOG_LEVEL / PLUGWITH_LOG_FILE remain the common fallback.
//
// This package only provides the shared foundation. Individual commands and
// runtimes are expected to adopt it separately.
package logging

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Environment variables and command-line flags understood by the logging
// configuration helpers.
const (
	// EnvPrefix is the common fallback prefix shared by all commands.
	EnvPrefix = "PLUGWITH"
	// EnvLevel and EnvFile are the common fallback environment variables.
	EnvLevel  = EnvPrefix + "_LOG_LEVEL"
	EnvFile   = EnvPrefix + "_LOG_FILE"
	FlagLevel = "log-level"
	FlagFile  = "log-file"
)

// Level is the severity of a log message. The zero value is LevelInfo.
type Level int

const (
	// LevelDebug is the most verbose level.
	LevelDebug Level = iota - 1
	// LevelInfo is the default level.
	LevelInfo
	// LevelWarn reports recoverable problems.
	LevelWarn
	// LevelError reports failures.
	LevelError
)

// String returns the lower-case name of the level.
func (l Level) String() string {
	switch l {
	case LevelDebug:
		return "debug"
	case LevelInfo:
		return "info"
	case LevelWarn:
		return "warn"
	case LevelError:
		return "error"
	default:
		return fmt.Sprintf("level(%d)", int(l))
	}
}

// Valid reports whether l is one of the four supported levels.
func (l Level) Valid() bool {
	return l >= LevelDebug && l <= LevelError
}

// ParseLevel parses a case-insensitive level name. Surrounding whitespace is
// ignored. Only debug, info, warn, and error are accepted.
func ParseLevel(value string) (Level, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "debug":
		return LevelDebug, nil
	case "info":
		return LevelInfo, nil
	case "warn":
		return LevelWarn, nil
	case "error":
		return LevelError, nil
	default:
		return LevelInfo, fmt.Errorf("invalid log level %q (want debug, info, warn, or error)", value)
	}
}

// Logger writes leveled, timestamped log lines. It is safe for concurrent use.
// A nil *Logger is a no-op logger.
type Logger struct {
	mu     sync.Mutex
	level  Level
	out    io.Writer
	file   *os.File
	now    func() time.Time
	closed atomic.Bool
}

// New creates a Logger from cfg. If cfg.File is set, the file is opened in
// append mode (creating it when necessary) and used instead of standard
// output. Otherwise cfg.Output is used when non-nil, and standard output is
// the default.
func New(cfg Config) (*Logger, error) {
	if !cfg.Level.Valid() {
		return nil, fmt.Errorf("invalid log level %d", int(cfg.Level))
	}
	out := cfg.Output
	var file *os.File
	if cfg.File != "" {
		f, err := os.OpenFile(cfg.File, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return nil, fmt.Errorf("open log file %q: %w", cfg.File, err)
		}
		file = f
		out = f
	} else if out == nil {
		out = os.Stdout
	}
	return &Logger{
		level: cfg.Level,
		out:   out,
		file:  file,
		now:   time.Now,
	}, nil
}

// Enabled reports whether messages at level would be emitted.
func (l *Logger) Enabled(level Level) bool {
	if l == nil || !level.Valid() || l.closed.Load() {
		return false
	}
	return level >= l.level
}

// Log writes msg at level.
func (l *Logger) Log(level Level, msg string) {
	if !l.Enabled(level) {
		return
	}
	l.write(level, msg)
}

// Logf formats and writes a message at level.
func (l *Logger) Logf(level Level, format string, args ...any) {
	if !l.Enabled(level) {
		return
	}
	l.write(level, fmt.Sprintf(format, args...))
}

// Debug writes a debug message.
func (l *Logger) Debug(msg string) { l.Log(LevelDebug, msg) }

// Debugf formats and writes a debug message.
func (l *Logger) Debugf(format string, args ...any) { l.Logf(LevelDebug, format, args...) }

// Info writes an info message.
func (l *Logger) Info(msg string) { l.Log(LevelInfo, msg) }

// Infof formats and writes an info message.
func (l *Logger) Infof(format string, args ...any) { l.Logf(LevelInfo, format, args...) }

// Warn writes a warning message.
func (l *Logger) Warn(msg string) { l.Log(LevelWarn, msg) }

// Warnf formats and writes a warning message.
func (l *Logger) Warnf(format string, args ...any) { l.Logf(LevelWarn, format, args...) }

// Error writes an error message.
func (l *Logger) Error(msg string) { l.Log(LevelError, msg) }

// Errorf formats and writes an error message.
func (l *Logger) Errorf(format string, args ...any) { l.Logf(LevelError, format, args...) }

func (l *Logger) write(level Level, msg string) {
	now := time.Now
	if l.now != nil {
		now = l.now
	}
	timestamp := now().Format("2006-01-02T15:04:05.000Z07:00")
	label := strings.ToUpper(level.String())
	var line string
	if msg == "" {
		line = fmt.Sprintf("%s [%s]\n", timestamp, label)
	} else {
		if !strings.HasSuffix(msg, "\n") {
			msg += "\n"
		}
		line = fmt.Sprintf("%s [%s] %s", timestamp, label, msg)
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed.Load() {
		return
	}
	out := l.out
	if out == nil {
		out = os.Stdout
	}
	_, _ = io.WriteString(out, line)
}

// Close closes the log file owned by the logger, if any, and stops further
// output. It is safe to call Close more than once.
func (l *Logger) Close() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed.Load() {
		return nil
	}
	l.closed.Store(true)
	if l.file == nil {
		return nil
	}
	err := l.file.Close()
	l.file = nil
	return err
}
