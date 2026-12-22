package logging

import (
	"bytes"
	"log"
	"strings"
	"testing"
)

func withTestLogger(t *testing.T, debug bool) *bytes.Buffer {
	t.Helper()
	prevStd := std
	prevDebug := debugEnabled
	var buf bytes.Buffer
	std = log.New(&buf, "", 0)
	debugEnabled = debug
	t.Cleanup(func() {
		std = prevStd
		debugEnabled = prevDebug
	})
	return &buf
}

func TestDebugEnabled(t *testing.T) {
	withTestLogger(t, false)
	if DebugEnabled() {
		t.Fatal("DebugEnabled() = true, want false")
	}

	debugEnabled = true
	if !DebugEnabled() {
		t.Fatal("DebugEnabled() = false, want true")
	}
}

func TestDebug(t *testing.T) {
	buf := withTestLogger(t, false)
	Debug("hidden %d", 42)
	if buf.Len() != 0 {
		t.Fatalf("Debug() logged %q when disabled, want empty output", buf.String())
	}

	debugEnabled = true
	Debug("visible %s", "msg")
	got := strings.TrimSpace(buf.String())
	want := "[DEBUG] visible msg"
	if got != want {
		t.Fatalf("Debug() = %q, want %q", got, want)
	}
}

func TestInfo(t *testing.T) {
	buf := withTestLogger(t, false)
	Info("connected %d", 3389)
	got := strings.TrimSpace(buf.String())
	want := "[INFO] connected 3389"
	if got != want {
		t.Fatalf("Info() = %q, want %q", got, want)
	}
}

func TestWarn(t *testing.T) {
	buf := withTestLogger(t, false)
	Warn("retrying %s", "auth")
	got := strings.TrimSpace(buf.String())
	want := "[WARN] retrying auth"
	if got != want {
		t.Fatalf("Warn() = %q, want %q", got, want)
	}
}
