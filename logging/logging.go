// Package logging provides a simple leveled logger for the RDP client.
package logging

import (
	"log"
	"os"
	"strings"
)

var debugEnabled = strings.EqualFold(os.Getenv("GORDP_DEBUG"), "debug") || os.Getenv("GORDP_DEBUG") == "1"

var std = log.New(os.Stderr, "", log.LstdFlags|log.LUTC)

// DebugEnabled reports whether RDP debug logging is enabled.
func DebugEnabled() bool {
	return debugEnabled
}

//go:noinline
func debugf(format string, args ...any) {
	std.Printf("[DEBUG] "+format, args...)
}

// Debug logs a debug message when RDP debug logging is enabled.
func Debug(format string, args ...any) {
	if !debugEnabled {
		return
	}
	debugf(format, args...)
}

// Info logs an info message.
func Info(format string, args ...any) {
	std.Printf("[INFO] "+format, args...)
}

// Warn logs a warning message.
func Warn(format string, args ...any) {
	std.Printf("[WARN] "+format, args...)
}
