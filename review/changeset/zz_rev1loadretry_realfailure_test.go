package changeset

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// beforeFirstList runs fn once right before delegating to the real GitList,
// and counts how many times List is called.
type beforeFirstList struct {
	GitList
	calls atomic.Int32
	fn    func()
}

func (b *beforeFirstList) List(ctx context.Context, dir, base string, ignored bool) (*WorkList, error) {
	if b.calls.Add(1) == 1 && b.fn != nil {
		b.fn()
	}
	return b.GitList.List(ctx, dir, base, ignored)
}

// A real NotRepo failure from git when the opened folder is gone between
// openRepo and git's list ("not in a git working tree (fatal: cannot change
// to '…': No such file or directory).") must fail at once with today's error,
// never retry or become a false "changed during scan" (Torn).
func TestZZRev1LoadRetryRemovedDirNotTorn(t *testing.T) {
	r := newRepoT(t)
	r.write("sub/a.txt", "a\n")
	r.commit()
	sub := filepath.Join(r.dir, "sub")

	waits := countWaits(t, nil)
	g := &beforeFirstList{
		GitList: testGit,
		fn: func() {
			if err := os.RemoveAll(sub); err != nil {
				t.Errorf("remove sub: %v", err)
			}
		},
	}
	cs, err := Load(context.Background(), sub, "HEAD", "", Options{Git: g, Confine: true})
	if err == nil {
		t.Fatalf("Load returned nil error (torn=%v); want today's NotRepo error", cs != nil && cs.Torn)
	}
	if !strings.Contains(err.Error(), "git's list of the working tree:") ||
		!strings.Contains(err.Error(), "not in a git working tree") {
		t.Errorf("Load err = %q; want git's list NotRepo error", err.Error())
	}
	if g.calls.Load() != 1 || waits.Load() != 0 {
		t.Errorf("lists=%d pauses=%d; want 1 list and 0 pauses on a real failure", g.calls.Load(), waits.Load())
	}
}

// Same when the folder is replaced by a regular file ("not in a git working
// tree (fatal: cannot change to '…': Not a directory).").
func TestZZRev1LoadRetryFileAsDirNotTorn(t *testing.T) {
	r := newRepoT(t)
	r.write("sub/a.txt", "a\n")
	r.commit()
	sub := filepath.Join(r.dir, "sub")

	waits := countWaits(t, nil)
	g := &beforeFirstList{
		GitList: testGit,
		fn: func() {
			if err := os.RemoveAll(sub); err != nil {
				t.Errorf("remove sub: %v", err)
			}
			if err := os.WriteFile(sub, []byte("not a dir\n"), 0o644); err != nil {
				t.Errorf("write file at sub: %v", err)
			}
		},
	}
	cs, err := Load(context.Background(), sub, "HEAD", "", Options{Git: g, Confine: true})
	if err == nil {
		t.Fatalf("Load returned nil error (torn=%v); want today's NotRepo error", cs != nil && cs.Torn)
	}
	if !strings.Contains(err.Error(), "git's list of the working tree:") ||
		!strings.Contains(err.Error(), "not in a git working tree") {
		t.Errorf("Load err = %q; want git's list NotRepo error", err.Error())
	}
	if g.calls.Load() != 1 || waits.Load() != 0 {
		t.Errorf("lists=%d pauses=%d; want 1 list and 0 pauses on a real failure", g.calls.Load(), waits.Load())
	}
}

// A corrupt split index whose sharedindex file is missing makes git diff exit
// 128 with "fatal: .git/sharedindex.…: index file open failed: No such file or
// directory". That is a real repository failure, not a vanished working-tree
// file: it must return today's error at once without retrying into Torn.
func TestZZRev1LoadRetryBrokenSplitIndexNotTorn(t *testing.T) {
	r := newRepoT(t)
	r.write("a.txt", "a\n")
	r.commit()
	r.git("update-index", "--split-index")
	shared, err := filepath.Glob(filepath.Join(r.dir, ".git", "sharedindex.*"))
	if err != nil || len(shared) == 0 {
		t.Fatalf("expected split index sharedindex file: glob=%v err=%v", shared, err)
	}
	for _, p := range shared {
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}

	waits := countWaits(t, nil)
	g := &beforeFirstList{GitList: testGit}
	cs, err := Load(context.Background(), r.dir, "HEAD", "", Options{Git: g})
	if err == nil {
		t.Fatalf("Load returned nil error (torn=%v); want today's split-index error", cs != nil && cs.Torn)
	}
	if !strings.Contains(err.Error(), "git's list of the working tree:") ||
		!strings.Contains(err.Error(), "index file open failed") {
		t.Errorf("Load err = %q; want git diff index open failure", err.Error())
	}
	if g.calls.Load() != 1 || waits.Load() != 0 {
		t.Errorf("lists=%d pauses=%d; want 1 list and 0 pauses on a real failure", g.calls.Load(), waits.Load())
	}
}
