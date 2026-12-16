package goplsclient

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/wire"
)

// The watchdog's budget is the lookups' budget, the same number (the front,
// 12-15): goplsclient does not import wire (it stays a leaf), so a test
// holds them equal.
func TestZZWatchdogBudgetIsDefaultBudget(t *testing.T) {
	if WriteStall != wire.DefaultBudget {
		t.Fatalf("WriteStall %v, wire.DefaultBudget %v: the same number", WriteStall, wire.DefaultBudget)
	}
}

func shortStall(t *testing.T, d time.Duration) {
	was := WriteStall
	WriteStall = d // read once, at start: set before the client starts
	t.Cleanup(func() { WriteStall = was })
}

// TestZZWatchdogHelper is a fake gopls that answers initialize and then
// stops reading its stdin (GOPLSCLIENT_WD=stop), never exiting on its own.
func TestZZWatchdogHelper(t *testing.T) {
	if os.Getenv("GOPLSCLIENT_WD") != "stop" {
		return
	}
	r := bufio.NewReader(os.Stdin)
	for {
		frame, err := readFrame(r)
		if err != nil {
			os.Exit(0)
		}
		if strings.Contains(string(frame), `"initialized"`) {
			time.Sleep(time.Minute) // stopped reading
			os.Exit(0)
		}
		if strings.Contains(string(frame), `"initialize"`) {
			_ = writeMockFrame(os.Stdout, map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{"capabilities": map[string]any{}}})
		}
	}
}

func startStopReading(t *testing.T) (*Client, string) {
	t.Helper()
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := Start(ctx, Options{
		Binary: os.Args[0], Args: []string{"-test.run=^TestZZWatchdogHelper$"}, Folders: []string{dir},
		Env: append(os.Environ(), "GOPLSCLIENT_WD=stop"), ShutdownTimeout: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	pid := c.PID()
	t.Cleanup(func() {
		_ = c.Close()
		_ = syscall.Kill(pid, syscall.SIGKILL) // only if a failure left it: its pid is still unreaped then
		assertNoGoroutineLeaks(t)
	})
	return c, filepath.Join(dir, "a.go")
}

// A write gopls stopped reading (a buffer far past the pipe's 64 KiB) ends
// within the budget as a kill -9 of gopls at the same point does: the same
// error class and text, gopls gone, every later question failing the same.
func TestZZWatchdogStallIsKillNine(t *testing.T) {
	loadbudget.Watch(t)
	shortStall(t, 500*time.Millisecond)
	big := "package a\n" + strings.Repeat("// "+strings.Repeat("x", 76)+"\n", 1<<14) // 1.3 MB
	got := map[string][2]string{}
	for _, how := range []string{"stall", "kill-9"} {
		c, file := startStopReading(t)
		pid := c.PID()
		if how == "kill-9" {
			time.AfterFunc(200*time.Millisecond, func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
		}
		t0 := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := c.DidOpen(ctx, file, 1, big)
		cancel()
		took := time.Since(t0)
		if !errors.Is(err, ErrExited) {
			t.Fatalf("%s: DidOpen: %v, want ErrExited", how, err)
		}
		if b := loadbudget.Budget(3 * time.Second); took > b {
			t.Fatalf("%s: DidOpen took %v, past %v (WriteStall 500ms)", how, took, b)
		}
		ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
		_, err2 := c.Definition(ctx, Position{Path: file, Line: 1, Col: 1})
		cancel()
		if !errors.Is(err2, ErrExited) {
			t.Fatalf("%s: a later question: %v, want ErrExited", how, err2)
		}
		for end := time.Now().Add(3 * time.Second); syscall.Kill(pid, 0) == nil; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s: gopls %d alive", how, pid)
			}
		}
		got[how] = [2]string{err.Error(), err2.Error()}
	}
	if got["stall"] != got["kill-9"] {
		t.Fatalf("a stall is heard differently from a kill -9:\n stall  %q\n kill-9 %q", got["stall"], got["kill-9"])
	}
}

// A write that returns before the budget is no stall, however near the
// budget (the front's 29.9 s case, scaled): gopls lives and answers.
func TestZZWatchdogSlowReaderNotKilled(t *testing.T) {
	shortStall(t, time.Second)
	dir := t.TempDir()
	file := filepath.Join(dir, "a.go")
	c := startMockPipeClient(t, []string{dir}, func(r *bufio.Reader, w io.Writer) {
		for {
			msg, ok := readMockMsg(t, r)
			if !ok {
				return
			}
			switch msg.Method {
			case "initialized":
				time.Sleep(700 * time.Millisecond) // slow to read the next write, not stopped
			case "initialize", "textDocument/definition":
				_ = writeMockFrame(w, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": []any{}})
			}
		}
	})
	if err := c.DidOpen(context.Background(), file, 1, "package a\n"); err != nil {
		t.Fatalf("a write read at 0.7 of the budget: %v", err)
	}
	time.Sleep(1500 * time.Millisecond) // past where the write's timer would have fired
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := c.Definition(ctx, Position{Path: file, Line: 0, Col: 0}); errors.Is(err, ErrExited) {
		t.Fatalf("killed after a write that returned: %v", err)
	}
}

// The watchdog racing Close: Close's own shutdown timeout and the watchdog
// both kill the same unreaped gopls; nothing panics, nothing leaks
// (startStopReading's cleanup checks goroutines), and Close returns.
func TestZZWatchdogRacesClose(t *testing.T) {
	shortStall(t, 300*time.Millisecond)
	big := strings.Repeat("x", 1<<20)
	c, file := startStopReading(t)
	go func() { _ = c.DidOpen(context.Background(), file, 1, big) }()
	time.Sleep(250 * time.Millisecond)
	done := make(chan error, 1)
	go func() { done <- c.Close() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Close hung with the watchdog firing")
	}
}
