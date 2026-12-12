package gitsource

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/changeset"
)

// Review 2 of t3/load-retry-list: gitlist keeps only the FIRST line of
// git's error output (Error.Stderr), and treeChanged looks for "fatal:
// stat '…'" there. git prints its warnings before it dies, so in a repo
// whose .gitattributes asks for CRLF (`*.txt text eol=crlf`, or the common
// `*.bat eol=crlf`) the first line is a line-ending warning and the
// "fatal: stat" is the last line. Measured with git 2.54 (LC_ALL=C), a
// tracked f400.txt removed while `git diff --raw -z -M --numstat` ran:
//
//	warning: in the working copy of 'f001.txt', LF will be replaced by CRLF the next time Git touches it
//	... (one per file)
//	fatal: stat 'f400.txt': No such file or directory
//	exit 128
//
// The load then ends with "git's list of the working tree: git diff failed
// (exit 128): warning: in the working copy of …" instead of listing again:
// the promise's message, and a wrong line in it.
//
// The race inside git cannot be timed from a test, so a git on PATH
// replays that stderr for the diff calls and runs the real git otherwise.

func rev2WarnRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := testgit.Command(dir, args...)
		cmd.Env = testgit.Env("GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q")
	os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte("*.txt text eol=crlf\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\r\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "b.txt"), []byte("b\r\n"), 0o644)
	run("add", ".")
	run("-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "a")
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\nchanged\n"), 0o644)
	return dir
}

// fakeGit puts a git first on PATH that, for git diff --raw, writes lines
// to stderr and exits 128 (git's die), and runs the real git otherwise.
func fakeGit(t *testing.T, lines ...string) {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not found")
	}
	bin := t.TempDir()
	var sb strings.Builder
	sb.WriteString("#!/bin/sh\nfor a in \"$@\"; do\n  if [ \"$a\" = --raw ]; then\n")
	for _, l := range lines {
		sb.WriteString("    printf '%s\\n' \"" + l + "\" >&2\n")
	}
	sb.WriteString("    exit 128\n  fi\ndone\nexec '" + real + "' \"$@\"\n")
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(sb.String()), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func rev2Load(t *testing.T, dir string) (*changeset.ChangeSet, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	return changeset.Load(ctx, dir, "HEAD", "", changeset.Options{Git: Git, MaxScans: 2})
}

// Control: git's fatal line first. Passes on ff264c42d (torn, no error).
func TestZZRev2LoadRetryStatFirstLine(t *testing.T) {
	dir := rev2WarnRepo(t)
	fakeGit(t, "fatal: stat 'b.txt': No such file or directory")
	cs, err := rev2Load(t, dir)
	if err != nil || !cs.Torn {
		t.Fatalf("Load: %v (torn %v); want torn, no error", err, cs != nil && cs.Torn)
	}
}

// The finding: the same death after a line-ending warning.
func TestZZRev2LoadRetryWarningBeforeStat(t *testing.T) {
	dir := rev2WarnRepo(t)
	fakeGit(t,
		"warning: in the working copy of 'a.txt', LF will be replaced by CRLF the next time Git touches it",
		"fatal: stat 'b.txt': No such file or directory")
	cs, err := rev2Load(t, dir)
	if err != nil {
		t.Fatalf("Load: %v; want listed again (torn or loaded), never git's list's error", err)
	}
	if !cs.Torn {
		t.Errorf("not torn, though every list failed on a vanished path")
	}
}
