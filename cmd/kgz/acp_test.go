//go:build darwin || cgo

package main

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// buildFakeACP builds testrig/fakeacp, the fake ACP agent, into dir.
func buildFakeACP(t *testing.T, dir string) string {
	t.Helper()
	bin := filepath.Join(dir, "fakeacp")
	out, err := exec.Command("go", "build", "-o", bin, "github.com/somefunprojects/kaagaz/testrig/fakeacp").CombinedOutput()
	if err != nil {
		t.Fatalf("go build fakeacp: %v\n%s", err, out)
	}
	return bin
}

// alive reports whether pid is a live process (not a zombie).
func alive(pid int) bool {
	if syscall.Kill(pid, 0) != nil {
		return false
	}
	out, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	st := strings.TrimSpace(string(out))
	return err == nil && st != "" && !strings.HasPrefix(st, "Z")
}

// TestACPHelperProcess is dt as far as the agent is concerned, run by
// TestACPSignalKillsAgent in a process of its own: the -acp agent started
// on a directory and dt's signal handler with the window's close path,
// before any window is up (giosurface.Quit has no window to close).
func TestACPHelperProcess(t *testing.T) {
	cmdline, dir := os.Getenv("DT_TEST_ACP_CMD"), os.Getenv("DT_TEST_ACP_DIR")
	if cmdline == "" {
		t.Skip("run by TestACPSignalKillsAgent")
	}
	ag, err := newACPAgent(cmdline)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ag.start(dir); err != nil {
		t.Fatal(err)
	}
	quitOnSignal(ag.close)
	os.Stdout.WriteString("dt-ready\n")
	time.Sleep(time.Minute)
	t.Fatal("no signal came")
}

// dt -acp: a SIGTERM to dt ends the agent it started and the agent's
// helpers, even an agent that ignores SIGTERM and the end of its stdin
// (layer A: a real dt signal handler and real processes, no window; the
// window's own close path runs the same function, giosurface quit_test.go).
func TestACPSignalKillsAgent(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs processes for a few seconds")
	}
	dir := t.TempDir()
	bin := buildFakeACP(t, dir)
	pidfile := filepath.Join(dir, "pids")
	cmd := exec.Command(os.Args[0], "-test.run=^TestACPHelperProcess$", "-test.v")
	cmd.Env = withChildTmpDir(t, append(os.Environ(),
		"DT_TEST_ACP_CMD="+bin+" -mode ask -helper -ignoreterm -hang -pidfile "+pidfile,
		"DT_TEST_ACP_DIR="+dir,
		"HOME="+dir, "XDG_CACHE_HOME="+filepath.Join(dir, "cache"))) // the agent's log goes there
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	dtPid := cmd.Process.Pid
	defer func() {
		if alive(dtPid) {
			cmd.Process.Kill() // our own child, by its handle
		}
	}()
	ready := make(chan bool, 1)
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			if sc.Text() == "dt-ready" {
				ready <- true
			}
		}
	}()
	select {
	case <-ready:
	case <-time.After(30 * time.Second):
		t.Fatal("the dt helper did not start its agent")
	}
	var pids []int
	for end := time.Now().Add(10 * time.Second); len(pids) < 2; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the agent wrote no pids (%v)", pids)
		}
		data, _ := os.ReadFile(pidfile)
		pids = pids[:0]
		for _, f := range strings.Fields(string(data)) {
			if p, err := strconv.Atoi(f); err == nil {
				pids = append(pids, p)
			}
		}
	}
	for _, p := range pids {
		if !alive(p) {
			t.Fatalf("agent process %d is not running before the signal", p)
		}
	}
	start := time.Now()
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("dt did not exit within 15 s of SIGTERM")
	}
	t.Logf("dt exited %v after SIGTERM", time.Since(start).Round(time.Millisecond))
	for end := time.Now().Add(3 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var left []int
		for _, p := range pids {
			if alive(p) {
				left = append(left, p)
			}
		}
		if len(left) == 0 {
			break
		}
		if time.Now().After(end) {
			for _, p := range left {
				syscall.Kill(p, syscall.SIGKILL) // recorded pids of this test's own agent
			}
			t.Fatalf("after dt exited, agent processes %v were still running", left)
		}
	}
}
