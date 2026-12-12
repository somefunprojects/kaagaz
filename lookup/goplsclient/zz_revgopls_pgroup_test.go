package goplsclient

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestZZRevGoplsHelper is a fake gopls for the process-group test; it returns at once unless
// REVGOPLS_HELPER is set.
func TestZZRevGoplsHelper(t *testing.T) {
	switch os.Getenv("REVGOPLS_HELPER") {
	case "":
		return
	case "sleep":
		time.Sleep(20 * time.Second)
		os.Exit(0)
	}
	r := bufio.NewReader(os.Stdin)
	for {
		frame, err := readFrame(r)
		if err != nil {
			os.Exit(0)
		}
		var msg mockServerMsg
		if json.Unmarshal(frame, &msg) != nil {
			continue
		}
		switch msg.Method {
		case "initialize":
			_ = writeMockFrame(os.Stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{}})
		case "shutdown":
			// Like gopls with a `go list` (or telemetry) child still running: the child is in
			// gopls's process group (Start sets Setpgid on gopls only).
			cmd := exec.Command(os.Args[0], "-test.run=^TestZZRevGoplsHelper$")
			cmd.Env = append(os.Environ(), "REVGOPLS_HELPER=sleep")
			if cmd.Start() == nil {
				_ = os.WriteFile(os.Getenv("REVGOPLS_PIDFILE"), []byte(strconv.Itoa(cmd.Process.Pid)), 0o644)
			}
			_ = writeMockFrame(os.Stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": nil})
		case "exit":
			os.Exit(0)
		}
	}
}

// SMALL (process-group kill covers only the timeout path). After a graceful Shutdown that
// returns nil, a child gopls left in its process group is still running: the group is killed
// only when shutdown times out (and never after an unexpected exit), so orphans outlive the
// client. Expected: Shutdown returns only after the whole group is gone.
func TestZZRevGoplsGracefulShutdownLeavesGroupMember(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := Start(ctx, Options{
		Binary:          os.Args[0],
		Args:            []string{"-test.run=^TestZZRevGoplsHelper$"},
		Folders:         []string{t.TempDir()},
		Env:             append(os.Environ(), "REVGOPLS_HELPER=server", "REVGOPLS_PIDFILE="+pidFile),
		ShutdownTimeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Shutdown(ctx); err != nil {
		t.Fatalf("graceful Shutdown: %v", err)
	}
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("fixture: helper did not record its child: %v", err)
	}
	child, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || child <= 0 {
		t.Fatalf("fixture: bad child pid %q", raw)
	}
	t.Cleanup(func() { _ = syscall.Kill(child, syscall.SIGKILL) }) // only the PID we recorded
	// b-cut (R49b): Shutdown kills the group but no longer waits for its
	// members to be reaped; the child must still be gone soon after.
	deadline := time.Now().Add(2 * time.Second)
	for syscall.Kill(child, 0) == nil && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if err := syscall.Kill(child, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("child %d of gopls's process group is still running after a graceful Shutdown (Kill(0) err=%v)", child, err)
	}
}
