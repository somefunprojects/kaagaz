package ui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitsource"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/reviewdoc/docview"
)

func TestScratchWorkspace(t *testing.T) {
	dir := t.TempDir()
	base, err := NewScratchWorkspace(dir, map[string]string{"a.go": "package a\n\nfunc A() int { return 1 }\n", "docs/NOTES.md": "# Notes\n", "z.txt": "z\n"})
	if err != nil {
		t.Fatal(err)
	}
	head, err := changeset.Head(context.Background(), dir)
	if err != nil || head != base {
		t.Fatalf("head %q base %q err %v", head, base, err)
	}
	cs, err := changeset.Load(context.Background(), dir, base, "", changeset.Options{Git: gitsource.Git})
	if err != nil {
		t.Fatal(err)
	}
	if len(cs.Files) != 0 {
		t.Fatalf("clean tree has %d changed files: %v", len(cs.Files), cs.Files[0].Path())
	}
	// the index stages the commit: git itself sees a clean tree
	if git, err := exec.LookPath("git"); err == nil {
		cmd := testgit.CommandPath(git, "", "status", "--porcelain")
		cmd.Dir, cmd.Env = dir, testgit.Env("GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
		out, err := cmd.CombinedOutput()
		if err != nil || len(out) != 0 {
			t.Fatalf("git status of the fresh scratch tree: %v %q", err, out)
		}
	}
	os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n\n// A returns one.\nfunc A() int { return 1 }\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "docs/NOTES.md"), []byte("# Notes\n- did a thing\n"), 0o644)
	cs, err = changeset.Load(context.Background(), dir, base, "", changeset.Options{Git: gitsource.Git})
	if err != nil {
		t.Fatal(err)
	}
	l, err := ledger.Build(cs)
	if err != nil {
		t.Fatal(err)
	}
	s, err := reviewdoc.Open(reviewdoc.NewMemStore(), l, reviewdoc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !s.Doc().Complete() || len(s.Doc().Items) != 2 {
		t.Fatalf("complete %v items %d", s.Doc().Complete(), len(s.Doc().Items))
	}
	if testing.Verbose() {
		e := docview.NewFlat(s.Doc).Current().Entry(0)
		fmt.Print(e.Text)
		for _, l := range e.Lines {
			fmt.Println(l.Start, l.Line.Kind, l.Line.Prefix, l.Line.Exact)
		}
		fmt.Println(s.Doc().Progress())
	}
}
