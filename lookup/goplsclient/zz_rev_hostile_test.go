package goplsclient

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"math/rand"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
)

// zzRevHelper is a fake server. Modes:
//
//	flood_nostdin: after initialize, never read stdin again and spew notifications + stderr forever.
func TestZZRevHelper(t *testing.T) {
	mode := os.Getenv("ZZREV_HELPER")
	if mode == "" {
		return
	}
	r := bufio.NewReader(os.Stdin)
	for {
		frame, err := ReadFrame(r)
		if err != nil {
			os.Exit(0)
		}
		var msg mockServerMsg
		_ = json.Unmarshal(frame, &msg)
		if msg.Method == "initialize" {
			_ = writeMockFrame(os.Stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"capabilities": map[string]any{}}})
			if mode == "flood_nostdin" {
				big := strings.Repeat("x", 4096)
				go func() {
					for {
						os.Stderr.WriteString(big)
					}
				}()
				for i := 0; ; i++ {
					_ = writeMockFrame(os.Stdout, map[string]any{"jsonrpc": "2.0", "method": "window/logMessage", "params": map[string]any{"type": 3, "message": big}})
					if i%50 == 0 { // also server->client requests
						_ = writeMockFrame(os.Stdout, map[string]any{"jsonrpc": "2.0", "id": i, "method": "workspace/configuration", "params": map[string]any{"items": []any{map[string]any{}}}})
					}
				}
			}
		}
	}
}

// Server floods stdout/stderr and stops reading stdin. Calls must return on ctx; Close must kill.
func TestZZRevFloodAndStdinStall(t *testing.T) {
	loadbudget.Watch(t)
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := Start(ctx, Options{
		Binary: os.Args[0], Args: []string{"-test.run=^TestZZRevHelper$"}, Folders: []string{dir},
		Env: append(os.Environ(), "ZZREV_HELPER=flood_nostdin"), ShutdownTimeout: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	pid := c.PID()
	defer syscall.Kill(pid, syscall.SIGKILL)
	big := strings.Repeat("y", 1<<20)
	p := dir + "/a.go"
	os.WriteFile(p, []byte("package a\n"), 0o644)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cctx, cc := context.WithTimeout(context.Background(), 300*time.Millisecond)
			defer cc()
			start := time.Now()
			err := c.DidOpen(cctx, p, 1, big)
			if d := time.Since(start); d > loadbudget.Budget(1500*time.Millisecond) {
				t.Errorf("DidOpen took %v (err %v)", d, err)
			}
			start = time.Now()
			_, err = c.Definition(cctx, Position{Path: p, Line: 0, Col: 0})
			if d := time.Since(start); d > loadbudget.Budget(1500*time.Millisecond) {
				t.Errorf("Definition took %v (err %v)", d, err)
			}
		}()
	}
	wg.Wait()
	start := time.Now()
	err = c.Close()
	t.Logf("Close err=%v after %v", err, time.Since(start))
	if time.Since(start) > loadbudget.Budget(3*time.Second) {
		t.Errorf("Close took %v", time.Since(start))
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Errorf("helper pid %d alive after Close", pid)
	}
	assertNoGoroutineLeaks(t)
}

// Many concurrent queries with random cancels against real gopls, then SIGKILL mid-flight.
func TestZZRevStressCancelKill(t *testing.T) {
	loadbudget.Watch(t)
	fx := createFixtureModule(t)
	c, pid := startRealGopls(t, fx.root)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	col := mustLineCol(t, fx.srcB, 5, "Greet")
	if _, err := c.Definition(ctx, Position{Path: fx.fileB, Line: 5, Col: col}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	killAt := time.Now().Add(400 * time.Millisecond)
	for g := 0; g < 32; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			rng := rand.New(rand.NewSource(int64(g)))
			for i := 0; time.Now().Before(killAt.Add(500 * time.Millisecond)); i++ {
				cctx, cc := context.WithTimeout(ctx, time.Duration(rng.Intn(3000))*time.Microsecond)
				start := time.Now()
				var err error
				switch i % 4 {
				case 0:
					_, err = c.Definition(cctx, Position{Path: fx.fileB, Line: 5, Col: col})
				case 1:
					_, err = c.References(cctx, Position{Path: fx.fileB, Line: 5, Col: col}, true)
				case 2: // b-cut (R49b): Symbols deleted; a second definition
					_, err = c.Definition(cctx, Position{Path: fx.fileB, Line: 5, Col: col})
				case 3:
					err = c.DidChange(cctx, fx.fileA, i, fx.srcA)
				}
				cc()
				if d := time.Since(start); d > loadbudget.Budget(time.Second) {
					t.Errorf("call took %v: %v", d, err)
				}
				if errors.Is(err, ErrExited) {
					return
				}
			}
		}(g)
	}
	time.Sleep(time.Until(killAt))
	syscall.Kill(pid, syscall.SIGKILL)
	wg.Wait()
	if _, err := c.Definition(ctx, Position{Path: fx.fileB, Line: 5, Col: col}); !errors.Is(err, ErrExited) {
		t.Fatalf("after kill: %v", err)
	}
}
