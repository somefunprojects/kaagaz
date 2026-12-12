//go:build unix

package agentproc

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/internal/loadbudget"
)

func fake(t *testing.T) (bin, dir string) {
	t.Helper()
	dir = t.TempDir()
	bin = filepath.Join(dir, "fakeacp")
	if out, err := exec.Command("go", "build", "-o", bin, "github.com/somefunprojects/kaagaz/testrig/fakeacp").CombinedOutput(); err != nil {
		t.Fatalf("go build fakeacp: %v\n%s", err, out)
	}
	return bin, dir
}

func waitPhase(t *testing.T, a *Agent, want Phase, within time.Duration) string {
	t.Helper()
	for end := time.Now().Add(within); ; time.Sleep(10 * time.Millisecond) {
		p, d := a.Status()
		if p == want {
			return d
		}
		if time.Now().After(end) {
			t.Fatalf("phase %s (%s), want %s", p, d, want)
		}
	}
}

func pidsOf(t *testing.T, file string) []int {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		data, _ := os.ReadFile(file)
		var out []int
		for _, f := range strings.Fields(string(data)) {
			if p, err := strconv.Atoi(f); err == nil {
				out = append(out, p)
			}
		}
		if len(out) >= 2 || time.Now().After(end) {
			return out
		}
	}
}

func gone(pid int) bool {
	if syscall.Kill(pid, 0) != nil {
		return true
	}
	out, _ := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	st := strings.TrimSpace(string(out))
	return st == "" || strings.HasPrefix(st, "Z")
}

func TestStartNoSuchCommand(t *testing.T) {
	_, err := Start(Options{Argv: []string{"/no/such/agent"}, Dir: t.TempDir()})
	if err == nil {
		t.Fatal("started a command that does not exist")
	}
}

// A handshake that does not finish in time ends the session with that
// reason and the process with it; the Outbox is told (disconnected).
func TestHandshakeTimeout(t *testing.T) {
	bin, dir := fake(t)
	a, err := Start(Options{Argv: []string{bin, "-delay", "30s"}, Dir: dir, Handshake: 300 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if p, _ := a.Status(); p != Starting {
		t.Fatalf("phase %s right after Start, want starting", p)
	}
	ss, _ := a.Sessions(context.Background())
	if len(ss) != 1 || ss[0].State != agentport.StateUnknown || agentport.RouteOf(ss[0].ID) != agentport.RouteACP {
		t.Fatalf("sessions while starting: %+v", ss)
	}
	if _, err := a.Send(context.Background(), ss[0].ID, agentport.Prompt{Key: "b1", Text: "x"}); err == nil {
		t.Fatal("Send while starting succeeded")
	}
	d := waitPhase(t, a, Ended, 5*time.Second)
	if !strings.Contains(d, "did not finish the handshake in 300ms") {
		t.Fatalf("detail %q", d)
	}
	select {
	case <-a.Exited():
	case <-time.After(5 * time.Second):
		t.Fatal("the process is still running after the handshake timed out")
	}
}

// Close ends an agent that ignores SIGTERM and the end of its stdin, and
// its helper, in a little over the two seconds it gives SIGTERM.
func TestCloseKillsTheGroup(t *testing.T) {
	loadbudget.Watch(t)
	bin, dir := fake(t)
	pidfile := filepath.Join(dir, "pids")
	a, err := Start(Options{Argv: []string{bin, "-ignoreterm", "-hang", "-helper", "-pidfile", pidfile}, Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	waitPhase(t, a, Ready, 10*time.Second)
	pids := pidsOf(t, pidfile)
	if len(pids) != 2 || pids[0] != a.PID() {
		t.Fatalf("pids %v, agent pid %d", pids, a.PID())
	}
	start := time.Now()
	a.Close()
	took := time.Since(start)
	if took > loadbudget.Budget(4*time.Second) {
		t.Errorf("Close took %v", took)
	}
	for end := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if gone(pids[0]) && gone(pids[1]) {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("still running after Close: %v", pids)
		}
	}
	if p, d := a.Status(); p != Ended || d != "stopped by dt" {
		t.Fatalf("after Close: %s %q", p, d)
	}
}
