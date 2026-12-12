package ui

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// R117 B review, question 5: the paint's base read (paintBaseOf, used for
// a file whose base bytes the change set did not hold) is asked with a
// path relative to the review's root (FileChange.OldPath). With the root
// below the repository's top, `<id>:<path>` names a path from the top:
// the read finds the top's file of that name, or nothing, never the
// root's file. readBase (the file tab's) adds the Lister's prefix; the
// paint does not.
func TestZZR117BBytesPaintBaseRootBelowTop(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string { t.Helper(); return gitBlameExec(t, top, nil, args...) }
	git("init", "-q", "-b", "main")
	git("config", "user.name", "A. Author")
	git("config", "user.email", "a@example.com")
	write := func(p, s string) {
		t.Helper()
		full := filepath.Join(top, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a.go", "the top's a.go\n")
	write("pkg/a.go", "pkg's a.go\n")
	write("pkg/only.go", "only in pkg\n")
	git("add", "-A")
	git("commit", "-q", "-m", "base")
	head := git("rev-parse", "HEAD")

	root := filepath.Join(top, "pkg")
	l, err := OpenLoop(LoopOptions{Root: root, Base: head, StateDir: filepath.Join(t.TempDir(), "state"), Open: "a.go", Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	w := l.W
	doc := &reviewdoc.Doc{Ledger: &ledger.Ledger{ChangeSet: &changeset.ChangeSet{Dir: root, Base: changeset.Rev{ID: head}}}}
	bt := w.paintBaseOf(doc)
	if bt == nil || bt.Read == nil {
		t.Fatal("no paint base for a git-backed review")
	}
	for p, want := range map[string]string{"a.go": "pkg's a.go\n", "only.go": "only in pkg\n"} {
		got, err := bt.Read(context.Background(), p, 1<<20)
		if err != nil || string(got) != want {
			t.Errorf("paint base of %s (root pkg/): %q, %v; want %q", p, got, err, want)
		}
	}
}
