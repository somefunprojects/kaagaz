package changeset

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// A reload with the workspace's memo (Options.Memo) shows exactly what a
// cold load shows (R103's equality promise): the memo holds facts keyed by
// object id only, and every working file is read again on every load (R16).
// Each case changes the tree or the repository between two loads made with
// one memo, then compares the second with a load made with none.

func memoLoadsEqual(t *testing.T, r *repoT, base string, memo *gitobj.Memo, what string) {
	t.Helper()
	ctx := context.Background()
	warm, err := Load(ctx, r.dir, base, "", Options{Git: testGit, Memo: memo})
	if err != nil {
		t.Fatalf("%s: warm: %v", what, err)
	}
	cold, err := Load(ctx, r.dir, base, "", Options{Git: testGit})
	if err != nil {
		t.Fatalf("%s: cold: %v", what, err)
	}
	warm.IgnoredAsOf, cold.IgnoredAsOf = time.Time{}, time.Time{}
	if !reflect.DeepEqual(warm, cold) {
		t.Fatalf("%s: the reload with the memo differs from a cold load\nwarm: %s\ncold: %s", what, csSummary(warm), csSummary(cold))
	}
}

func csSummary(cs *ChangeSet) string {
	var b strings.Builder
	for _, f := range cs.Files {
		b.WriteString(f.Path())
		b.WriteString(" ")
		b.WriteString(f.Status.String())
		for _, c := range f.Changes {
			b.WriteString(" " + c.Kind.String())
		}
		b.WriteString("; ")
	}
	return b.String()
}

func TestMemoReloadEqualsColdLoad(t *testing.T) {
	r := newRepoT(t)
	r.write("a.txt", "one\n")
	r.write("b.txt", "bee\n")
	r.write("dir/c.txt", "sea\n")
	r.write("Case.go", "package x\n")
	if err := os.Symlink("a.txt", filepath.Join(r.dir, "link")); err != nil {
		t.Fatal(err)
	}
	base := r.commit()
	memo := gitobj.NewMemo()
	memoLoadsEqual(t, r, base, memo, "clean tree, memo empty")
	memoLoadsEqual(t, r, base, memo, "clean tree, memo full")

	p := func(n string) string { return filepath.Join(r.dir, n) }
	// mtime granularity and a same-size rewrite within the same second:
	// the bytes change, size and mtime do not.
	fi, _ := os.Stat(p("a.txt"))
	r.write("a.txt", "two\n")
	os.Chtimes(p("a.txt"), fi.ModTime(), fi.ModTime())
	memoLoadsEqual(t, r, base, memo, "same-size rewrite, mtime put back")

	// the clock going backwards: an mtime older than the last load
	r.write("b.txt", "bea\n")
	old := time.Now().Add(-48 * time.Hour)
	os.Chtimes(p("b.txt"), old, old)
	memoLoadsEqual(t, r, base, memo, "mtime set into the past")

	// a file replaced by rename
	os.WriteFile(p("dir/c.tmp"), []byte("see\n"), 0o644)
	if err := os.Rename(p("dir/c.tmp"), p("dir/c.txt")); err != nil {
		t.Fatal(err)
	}
	memoLoadsEqual(t, r, base, memo, "replaced by rename")

	// a case-only rename
	if err := os.Rename(p("Case.go"), p("case.go")); err != nil {
		t.Fatal(err)
	}
	memoLoadsEqual(t, r, base, memo, "case-only rename")

	// a symlink retargeted
	os.Remove(p("link"))
	os.Symlink("b.txt", p("link"))
	memoLoadsEqual(t, r, base, memo, "symlink retargeted")

	// deleted, then re-created with other bytes, and then with the base's
	os.Remove(p("b.txt"))
	memoLoadsEqual(t, r, base, memo, "deleted")
	r.write("b.txt", "bed\n")
	memoLoadsEqual(t, r, base, memo, "re-created, other bytes")
	r.write("b.txt", "bee\n")
	memoLoadsEqual(t, r, base, memo, "re-created, the base's bytes")

	// an index refresh, and a git switch to another branch
	r.git("update-index", "-q", "--refresh") // exits 1 for files that need an update; -q does not
	memoLoadsEqual(t, r, base, memo, "index refreshed")
	r.git("add", "-A")
	memoLoadsEqual(t, r, base, memo, "all staged")
	r.git("checkout", "-q", "-b", "other")
	r.write("dir/c.txt", "other branch\n")
	other := r.commit()
	r.git("checkout", "-q", "main")
	r.git("switch", "-q", "other")
	memoLoadsEqual(t, r, base, memo, "switched to another branch")
	memoLoadsEqual(t, r, other, memo, "another base, memo of the first")
	r.git("checkout", "-q", base)
	memoLoadsEqual(t, r, other, memo, "checkout of the base commit")

	// git repacking every object between two loads
	r.git("gc", "-q", "--aggressive")
	memoLoadsEqual(t, r, base, memo, "repacked")
}

// A file written while the memo's load hashes it: that load says changed
// during scan, and the next load, with the same memo, equals a cold one.
func TestMemoReloadAfterAWriteWhileHashed(t *testing.T) {
	r := newRepoT(t)
	r.write("a.txt", "one\n")
	base := r.commit()
	r.write("a.txt", "two\n") // changed, so git's list names it and the load reads it
	memo := gitobj.NewMemo()
	full := filepath.Join(r.dir, "a.txt")
	writes := 0
	testHookAfterOpen = func(p string) {
		if p == full && writes < 1 {
			writes++
			os.WriteFile(full, []byte("one, then more\n"), 0o644)
		}
	}
	cs, err := Load(context.Background(), r.dir, base, "", Options{Git: testGit, Memo: memo, MaxScans: 1})
	testHookAfterOpen = nil
	if err != nil {
		t.Fatal(err)
	}
	if writes != 1 || !cs.Torn {
		t.Fatalf("the write while hashing was not seen: writes %d torn %v %s", writes, cs.Torn, csSummary(cs))
	}
	memoLoadsEqual(t, r, base, memo, "after a write while hashed")
}

// A base blob the memo knows, gone from the object store since: the reload
// says what a cold load says (the base's content cannot be read), not what
// the memo remembers.
func TestMemoReloadAfterABaseObjectIsGone(t *testing.T) {
	r := newRepoT(t)
	r.write("a.txt", "one\n")
	base := r.commit()
	memo := gitobj.NewMemo()
	memoLoadsEqual(t, r, base, memo, "fill the memo")
	id := strings.TrimSpace(r.git("rev-parse", base+":a.txt"))
	obj := filepath.Join(r.dir, ".git", "objects", id[:2], id[2:])
	if err := os.Remove(obj); err != nil {
		t.Skip("the blob is not loose:", err)
	}
	memoLoadsEqual(t, r, base, memo, "a base blob removed from the store")
	cold, _ := Load(context.Background(), r.dir, base, "", Options{Git: testGit})
	if f := file(cold, "a.txt"); f == nil || !hasKind(f, KindUnreadable) {
		t.Fatalf("fixture: the cold load does not say the base is unreadable: %s", csSummary(cold))
	}
}
