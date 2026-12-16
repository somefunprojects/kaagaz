package goplsclient

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

type zzRevLogGate struct {
	match   string
	entered chan struct{}
	done    chan struct{}
	once    sync.Once
	onMatch func()
}

func (g *zzRevLogGate) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte(g.match)) {
		g.once.Do(func() {
			close(g.entered)
			defer close(g.done)
			if g.onMatch != nil {
				g.onMatch()
			}
		})
	}
	return len(p), nil
}

// SMALL (embedded host with a blocked stderr/log writer):
// stalled() (lookup/goplsclient/client.go:736-740) calls display.Logf BEFORE
// c.killProcess(). In an embedded editor (display.LogWithoutWaiting is not
// called; internal/display/closing.go:27), display.Logf writes synchronously
// to log.Default().Writer(). When that writer blocks (a full stderr pipe,
// Ctrl-S on a terminal, or a host logger waiting on a lock), stalled() never
// reaches killProcess(): gopls stays alive past WriteStall and the stalled
// write (and every lock above it: FedTracker.mu, feed.mu, folder.mu) stays
// wedged.
//
// Expected: killProcess() runs before logging, so gopls is killed and DidOpen
// fails with ErrExited within WriteStall even while the log writer is blocked.
func TestZZRevWatchdogBlockedLogPreventsKill(t *testing.T) {
	shortStall(t, 200*time.Millisecond)
	releaseLog := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseLog) }) }

	gate := &zzRevLogGate{
		match:   "gopls (pid ",
		entered: make(chan struct{}),
		done:    make(chan struct{}),
		onMatch: func() { <-releaseLog },
	}
	prevLog := log.Writer()
	log.SetOutput(gate)
	t.Cleanup(func() {
		release()
		select {
		case <-gate.entered:
			<-gate.done
		default:
		}
		log.SetOutput(prevLog)
	})

	c, file := startStopReading(t)
	defer func() {
		release()
		select {
		case <-gate.entered:
			<-gate.done
		default:
		}
	}()
	pid := c.PID()
	big := "package a\n" + strings.Repeat("// "+strings.Repeat("x", 76)+"\n", 1<<14) // 1.3 MB

	errCh := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		errCh <- c.DidOpen(ctx, file, 1, big)
	}()

	select {
	case err := <-errCh:
		release()
		if !errors.Is(err, ErrExited) {
			t.Fatalf("DidOpen: got %v, want ErrExited", err)
		}
	case <-time.After(1 * time.Second):
		alive := syscall.Kill(pid, 0) == nil
		logBlocked := false
		select {
		case <-gate.entered:
			logBlocked = true
		default:
		}
		release()
		select {
		case <-errCh:
		case <-time.After(3 * time.Second):
		}
		t.Fatalf("watchdog failed to kill gopls within 1s (budget 200ms) while log writer was blocked: logBlocked=%v goplsAlive=%v", logBlocked, alive)
	}
}

// SMALL (R100 / Shutdown contract, goroutine leak past Close):
// writeLoop (lookup/goplsclient/client.go:702-706) runs the watchdog via
// time.AfterFunc without tracking the callback goroutine in c.wg. stall.Stop()
// does not wait for an already-started AfterFunc callback. When the watchdog
// fires (or races Close), c.Close()/c.Shutdown()'s c.wg.Wait() returns while
// goplsclient.(*Client).stalled is still running.
//
// Expected: Close() waits for any in-flight watchdog callback to exit before
// returning, leaving zero goplsclient goroutines on runtime.Stack.
func TestZZRevWatchdogAfterFuncOutlivesClose(t *testing.T) {
	shortStall(t, 150*time.Millisecond)
	closeReturned := make(chan struct{})
	var closeOnce sync.Once
	markClosed := func() { closeOnce.Do(func() { close(closeReturned) }) }
	var sawLogAfterClose atomic.Bool

	gate := &zzRevLogGate{
		match:   "gopls (pid ",
		entered: make(chan struct{}),
		done:    make(chan struct{}),
		onMatch: func() {
			select {
			case <-closeReturned:
				sawLogAfterClose.Store(true)
			case <-time.After(600 * time.Millisecond):
			}
		},
	}
	prevLog := log.Writer()
	log.SetOutput(gate)
	t.Cleanup(func() {
		markClosed()
		select {
		case <-gate.entered:
			<-gate.done
		default:
		}
		log.SetOutput(prevLog)
	})

	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := Start(ctx, Options{
		Binary: os.Args[0], Args: []string{"-test.run=^TestZZWatchdogHelper$"}, Folders: []string{dir},
		Env: append(os.Environ(), "GOPLSCLIENT_WD=stop"), ShutdownTimeout: 50 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	pid := c.PID()
	t.Cleanup(func() {
		markClosed()
		select {
		case <-gate.entered:
			<-gate.done
		default:
		}
		_ = c.Close()
		_ = syscall.Kill(pid, syscall.SIGKILL)
		assertNoGoroutineLeaks(t)
	})

	file := filepath.Join(dir, "a.go")
	big := "package a\n" + strings.Repeat("// "+strings.Repeat("x", 76)+"\n", 1<<14)
	openDone := make(chan error, 1)
	go func() {
		openDone <- c.DidOpen(context.Background(), file, 1, big)
	}()

	select {
	case <-gate.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("watchdog did not fire within 3s")
	}

	_ = c.Close()

	// Snapshot stacks immediately after Close returns (before unblocking gate).
	buf := make([]byte, 1<<20)
	n := runtime.Stack(buf, true)
	var live []string
	for _, st := range strings.Split(string(buf[:n]), "\n\n") {
		if strings.Contains(st, "goplsclient.(*Client).") {
			live = append(live, st)
		}
	}
	markClosed()
	<-gate.done
	<-openDone

	if len(live) > 0 || sawLogAfterClose.Load() {
		t.Fatalf("Close() returned while watchdog goroutine was still running (sawLogAfterClose=%v):\n%s",
			sawLogAfterClose.Load(), strings.Join(live, "\n\n"))
	}
}

// TestZZRevWatchdogHelper implements a non-exec wrapper shim (GOPLSCLIENT_REV_WD=shim)
// around a child gopls (GOPLSCLIENT_REV_WD=flood_nostdin) that stops reading stdin
// after initialized while flooding stdout with workspace/configuration requests.
func TestZZRevWatchdogHelper(t *testing.T) {
	switch os.Getenv("GOPLSCLIENT_REV_WD") {
	case "":
		return
	case "shim":
		cmd := exec.Command(os.Args[0], "-test.run=^TestZZRevWatchdogHelper$")
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		cmd.Env = append(os.Environ(), "GOPLSCLIENT_REV_WD=flood_nostdin")
		if err := cmd.Start(); err != nil {
			os.Exit(2)
		}
		if p := os.Getenv("GOPLSCLIENT_REV_CHILD_PID"); p != "" {
			tmp := p + ".tmp"
			_ = os.WriteFile(tmp, []byte(strconv.Itoa(cmd.Process.Pid)), 0o644)
			_ = os.Rename(tmp, p)
		}
		_ = cmd.Wait()
		os.Exit(0)
	case "flood_nostdin":
		stopFile := os.Getenv("GOPLSCLIENT_REV_STOP")
		r := bufio.NewReader(os.Stdin)
		for {
			frame, err := readFrame(r)
			if err != nil {
				os.Exit(0)
			}
			if strings.Contains(string(frame), `"initialize"`) {
				_ = writeMockFrame(os.Stdout, map[string]any{
					"jsonrpc": "2.0",
					"id":      1,
					"result":  map[string]any{"capabilities": map[string]any{}},
				})
				continue
			}
			if strings.Contains(string(frame), `"initialized"`) {
				go func() {
					// Each workspace/configuration response has 400 nulls (~2 KiB), so:
					// - ~32 responses fill the 64 KiB stdin pipe -> writeLoop blocks in stdin.Write.
					// - next 256 fill writeCh (cap 256) -> readLoop blocks in enqueueFire(..., true).
					// - remaining ~12 requests (~15 KiB) fit in the stdout pipe buffer so this
					//   goroutine finishes writing stdout and never triggers SIGPIPE on stdout close.
					items := make([]any, 400)
					for i := range items {
						items[i] = map[string]any{}
					}
					for i := 1; i <= writeQueueCap+44; i++ {
						if err := writeMockFrame(os.Stdout, map[string]any{
							"jsonrpc": "2.0",
							"id":      i,
							"method":  "workspace/configuration",
							"params":  map[string]any{"items": items},
						}); err != nil {
							return
						}
					}
				}()
				for end := time.Now().Add(time.Minute); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
					if stopFile != "" {
						if _, err := os.Stat(stopFile); err == nil {
							os.Exit(0)
						}
					}
				}
				os.Exit(0)
			}
		}
	}
}

// SMALL (process group + enqueueFire deadlock):
// stalled() calls killProcess() (lookup/goplsclient/client.go:524-531, 738),
// which signals only c.pid (not -c.pid) and closes c.stdout (not c.stdin).
// When gopls runs under a non-exec wrapper shim (or any child in its process
// group keeps stdin open) AND readLoop blocks in handleServerRequest ->
// enqueueFire(..., true) because writeCh (cap 256) filled while writeLoop was
// blocked in c.stdin.Write:
//   - SIGKILL of c.pid kills only the shim; the child stays alive holding stdin.
//   - c.stdin.Write never gets EPIPE and c.stdin is never closed -> c.done never closes.
//   - readLoop stays blocked in enqueueFire waiting for c.done -> c.readDone never closes.
//   - waitLoop stays blocked on c.readDone -> never kills -c.pid or reaps c.pid.
//
// Expected: watchdog kills the process group (or closes c.stdin) so DidOpen
// fails with ErrExited within WriteStall and the child process is terminated.
func TestZZRevWatchdogProcessGroupStdinFloodDeadlock(t *testing.T) {
	shortStall(t, 300*time.Millisecond)
	dir := t.TempDir()
	childPIDFile := filepath.Join(dir, "child.pid")
	stopFile := filepath.Join(dir, "stop")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := Start(ctx, Options{
		Binary:  os.Args[0],
		Args:    []string{"-test.run=^TestZZRevWatchdogHelper$"},
		Folders: []string{dir},
		Env: append(os.Environ(),
			"GOPLSCLIENT_REV_WD=shim",
			"GOPLSCLIENT_REV_CHILD_PID="+childPIDFile,
			"GOPLSCLIENT_REV_STOP="+stopFile,
		),
		ShutdownTimeout: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	readChildPID := func() int {
		b, err := os.ReadFile(childPIDFile)
		if err != nil {
			return 0
		}
		n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
		return n
	}
	errCh := make(chan error, 1)
	openDone := make(chan struct{})
	t.Cleanup(func() {
		_ = os.WriteFile(stopFile, nil, 0o644)
		_ = c.Close()
		select {
		case <-openDone:
		case <-time.After(3 * time.Second):
		}
		assertNoGoroutineLeaks(t)
	})

	// Wait briefly so childPIDFile is populated before triggering the stall.
	for deadline := time.Now().Add(500 * time.Millisecond); readChildPID() == 0 && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}

	file := filepath.Join(dir, "a.go")
	big := "package a\n" + strings.Repeat("// "+strings.Repeat("x", 76)+"\n", 1<<14) // 1.3 MB
	go func() {
		defer close(openDone)
		dctx, dcancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer dcancel()
		errCh <- c.DidOpen(dctx, file, 1, big)
	}()

	select {
	case err := <-errCh:
		if !errors.Is(err, ErrExited) {
			t.Fatalf("DidOpen: got %v, want ErrExited", err)
		}
	case <-time.After(3 * time.Second):
		cp := readChildPID()
		childAlive := cp > 0 && syscall.Kill(cp, 0) == nil
		t.Fatalf("watchdog deadlocked for 3s (budget 300ms): shim=%d child=%d childAlive=%v", c.PID(), cp, childAlive)
	}

	if cp := readChildPID(); cp > 0 {
		deadline := time.Now().Add(2 * time.Second)
		for syscall.Kill(cp, 0) == nil && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if err := syscall.Kill(cp, 0); !errors.Is(err, syscall.ESRCH) {
			t.Fatalf("child pid %d of gopls process group still alive after watchdog kill: %v", cp, err)
		}
	}
}
