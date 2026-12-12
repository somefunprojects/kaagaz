package gitlist

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// isolate points git's user configuration at empty temp folders, so no
// test reads the owner's ~/.gitconfig (its lfs filters, say) or the
// system's.
func isolate(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, ".gitconfig"))
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"} {
		t.Setenv(k, "t")
	}
	for _, k := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(k, "t@example.invalid")
	}
}

func gitIdentityEnv() []string {
	var extra []string
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL"} {
		if v, ok := os.LookupEnv(k); ok {
			extra = append(extra, k+"="+v)
		}
	}
	return testgit.Env(extra...)
}

// git runs the real git for a test's setup (tests may run programs; the
// package's own calls are the ones under test).
func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := testgit.Command(dir, args...)
	cmd.Env = gitIdentityEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

// newRepo is an empty repository with branch main.
func newRepo(t *testing.T) string {
	t.Helper()
	isolate(t)
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main", ".")
	git(t, dir, "config", "commit.gpgsign", "false")
	return dir
}

func write(t *testing.T, dir, name, body string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func commitAll(t *testing.T, dir string) {
	t.Helper()
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "c", "--allow-empty")
}

func list(t *testing.T, root string, opt Options) (*Lister, *Result) {
	t.Helper()
	l, err := New(context.Background(), root, opt)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { l.Close() })
	res, err := l.List(context.Background(), "")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	return l, res
}

func rowOf(res *Result, path string) *Row {
	for i := range res.Rows {
		if res.Rows[i].Path == path {
			return &res.Rows[i]
		}
	}
	return nil
}

// fakeGit writes an executable script that stands in for git. body is
// /bin/sh; "$@" are git's arguments.
func fakeGit(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "git")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// gone waits (bounded) until pid names no process, not even a zombie:
// kill(pid, 0) fails with ESRCH only once the process was reaped.
func gone(t *testing.T, pid int, within time.Duration) bool {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		if err := syscall.Kill(pid, 0); err == syscall.ESRCH {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// pids collects the pids the package starts.
type pids struct {
	ch chan int
}

func newPids() *pids { return &pids{ch: make(chan int, 64)} }

func (p *pids) hook() func(string, int) { return func(_ string, pid int) { p.ch <- pid } }

func (p *pids) all() []int {
	var out []int
	for {
		select {
		case pid := <-p.ch:
			out = append(out, pid)
		default:
			return out
		}
	}
}

func execGit(dir string, args ...string) *exec.Cmd {
	cmd := testgit.Command(dir, args...)
	cmd.Env = gitIdentityEnv()
	return cmd
}
