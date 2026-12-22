// Package logging provides a leveled logger for the RDP client with optional
// structured *slog.Logger injection.
package logging

import (
	"context"
	"fmt"
	"log"
	"log/slog"
	"os"
	"strings"
	"sync/atomic"
)

var (
	debugEnabled atomic.Bool
	customLogger atomic.Pointer[slog.Logger]
)

func init() {
	v := os.Getenv("GORDP_DEBUG")
	debugEnabled.Store(strings.EqualFold(v, "debug") || v == "1")
}

var std = log.New(os.Stderr, "", log.LstdFlags|log.LUTC)

// SetLogger installs a structured logger for package-level RDP logging.
// Passing nil restores the default stderr logger controlled by GORDP_DEBUG
// and SetDebug.
func SetLogger(l *slog.Logger) {
	customLogger.Store(l)
}

// Logger returns the currently installed structured logger, or nil when the
// default stderr logger is active.
func Logger() *slog.Logger {
	return customLogger.Load()
}

// SetDebug enables or disables debug logging for the default stderr logger.
// When a custom *slog.Logger is installed via SetLogger, its handler level
// controls whether debug messages are emitted.
func SetDebug(enabled bool) {
	debugEnabled.Store(enabled)
}

// DebugEnabled reports whether RDP debug logging is enabled.
func DebugEnabled() bool {
	if l := customLogger.Load(); l != nil {
		return l.Enabled(context.Background(), slog.LevelDebug)
	}
	return debugEnabled.Load()
}

//go:noinline
func debugf(format string, args ...any) {
	std.Printf("[DEBUG] "+format, args...)
}

// Debug logs a debug message when RDP debug logging is enabled.
func Debug(format string, args ...any) {
	if l := customLogger.Load(); l != nil {
		if !l.Enabled(context.Background(), slog.LevelDebug) {
			return
		}
		l.Debug(fmt.Sprintf(format, args...))
		return
	}
	if !debugEnabled.Load() {
		return
	}
	debugf(format, args...)
}

// Info logs an info message.
func Info(format string, args ...any) {
	if l := customLogger.Load(); l != nil {
		if !l.Enabled(context.Background(), slog.LevelInfo) {
			return
		}
		l.Info(fmt.Sprintf(format, args...))
		return
	}
	std.Printf("[INFO] "+format, args...)
}

// Warn logs a warning message.
func Warn(format string, args ...any) {
	if l := customLogger.Load(); l != nil {
		if !l.Enabled(context.Background(), slog.LevelWarn) {
			return
		}
		l.Warn(fmt.Sprintf(format, args...))
		return
	}
	std.Printf("[WARN] "+format, args...)
}
