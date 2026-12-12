package gitsource

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/changeset"
)

// A configured filter driver's stderr is inherited by git diff and captured in
// gitlist.Error.Output. If a filter writes a line matching "fatal: stat '…':
// No such file or directory" and git diff hits a real failure on a static tree
// (here EACCES on b.txt), treeChanged matches the filter's line, retries, and
// turns the real error into a torn load (err == nil, cs.Torn == true).
func TestZZRev3LoadRetryFilterStderrDoesNotHideRealFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses file permission checks")
	}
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
	if err := os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte("a.txt filter=myf\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("config", "filter.myf.clean", "cat")
	run("add", ".")
	run("-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "init")

	// Optional filter emits a "fatal: stat ..." line to stderr; b.txt has a
	// real EACCES failure on a completely static tree.
	run("config", "filter.myf.clean", `sh -c "printf \"fatal: stat 'cfg': No such file or directory\n\" >&2; cat"`)
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bp := filepath.Join(dir, "b.txt")
	if err := os.WriteFile(bp, []byte("b changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(bp, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(bp, 0o644) })

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cs, err := changeset.Load(ctx, dir, "HEAD", "", changeset.Options{Git: Git, MaxScans: 2})
	if err == nil {
		t.Fatalf("Load returned nil error (torn=%v); want real EACCES failure, not Torn from filter stderr", cs != nil && cs.Torn)
	}
}
