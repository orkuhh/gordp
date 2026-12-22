package logging

import (
	"bytes"
	"io"
	"log"
	"log/slog"
	"strings"
	"sync"
	"testing"
)

func withTestLogger(t *testing.T, debug bool) *bytes.Buffer {
	t.Helper()
	prevStd := std
	prevDebug := debugEnabled.Load()
	prevCustom := Logger()
	var buf bytes.Buffer
	std = log.New(&buf, "", 0)
	SetLogger(nil)
	SetDebug(debug)
	t.Cleanup(func() {
		std = prevStd
		SetDebug(prevDebug)
		SetLogger(prevCustom)
	})
	return &buf
}

func TestDebugEnabled(t *testing.T) {
	withTestLogger(t, false)
	if DebugEnabled() {
		t.Fatal("DebugEnabled() = true, want false")
	}

	SetDebug(true)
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

	SetDebug(true)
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

func TestSetLogger(t *testing.T) {
	withTestLogger(t, false)
	if Logger() != nil {
		t.Fatal("Logger() != nil by default")
	}

	var buf bytes.Buffer
	infoLogger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	SetLogger(infoLogger)
	if Logger() != infoLogger {
		t.Fatal("Logger() did not return installed logger")
	}
	if DebugEnabled() {
		t.Fatal("DebugEnabled() = true for info-level slog logger")
	}

	Debug("suppressed %d", 1)
	Info("hello %s", "world")
	Warn("careful %d", 2)
	out := buf.String()
	if strings.Contains(out, "suppressed") {
		t.Fatalf("debug message was not suppressed: %q", out)
	}
	if !strings.Contains(out, "level=INFO") || !strings.Contains(out, `msg="hello world"`) {
		t.Fatalf("missing INFO log in %q", out)
	}
	if !strings.Contains(out, "level=WARN") || !strings.Contains(out, `msg="careful 2"`) {
		t.Fatalf("missing WARN log in %q", out)
	}

	buf.Reset()
	debugLogger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	SetLogger(debugLogger)
	if !DebugEnabled() {
		t.Fatal("DebugEnabled() = false for debug-level slog logger")
	}
	Debug("shown %d", 7)
	if !strings.Contains(buf.String(), "level=DEBUG") || !strings.Contains(buf.String(), `msg="shown 7"`) {
		t.Fatalf("missing DEBUG log in %q", buf.String())
	}

	SetLogger(nil)
	if Logger() != nil {
		t.Fatal("Logger() != nil after SetLogger(nil)")
	}
}

func TestSetLoggerConcurrent(t *testing.T) {
	withTestLogger(t, false)
	l1 := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelDebug}))
	l2 := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelWarn}))
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := range 200 {
				switch (id + j) % 3 {
				case 0:
					SetLogger(l1)
				case 1:
					SetLogger(l2)
				default:
					SetLogger(nil)
				}
				_ = Logger()
				_ = DebugEnabled()
				Debug("d %d %d", id, j)
				Info("i %d %d", id, j)
				Warn("w %d %d", id, j)
			}
		}(i)
	}
	wg.Wait()
}
