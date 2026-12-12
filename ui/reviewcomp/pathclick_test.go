package reviewcomp

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

type pathTestBufs struct{}

func (pathTestBufs) Name(p string) (string, error)          { return p, nil }
func (pathTestBufs) Acquire(string) (*view.Document, error) { return nil, os.ErrNotExist }
func (pathTestBufs) Release(string)                         {}
func (pathTestBufs) Open(string) *view.Document             { return nil }

func TestFileHeadPathCellsCarryActOpenFileOnly(t *testing.T) {
	root := t.TempDir()
	write := func(rel, s string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("pkg/mod.go", "package pkg\n\nfunc A() int { return 1 }\n")
	write("gone/del.go", "package gone\n\nfunc Gone() {}\n")
	write("old.go", "package ren\n\nconst A = 1\nconst B = 2\nconst C = 3\nconst D = 4\n")
	write("img/a.bin", "\x89PNG\r\n\x1a\n\x00\x01\x02\x03")

	baseID := gitCommitBase(t, root)
	write("pkg/mod.go", "package pkg\n\nfunc A() int { return 2 }\n")
	if err := os.Remove(filepath.Join(root, "gone/del.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "old.go")); err != nil {
		t.Fatal(err)
	}
	write("new.go", "package ren\n\nconst A = 1\nconst B = 2\nconst C = 3\nconst D = 4\n")
	write("img/a.bin", "\x89PNG\r\n\x1a\n\x00\x01\x02\x03\x04\x05")

	cs, err := changeset.Load(context.Background(), root, baseID, "", changeset.Options{Git: diskGit})
	if err != nil {
		t.Fatal(err)
	}
	l, err := ledger.Build(cs)
	if err != nil {
		t.Fatal(err)
	}
	sess, err := reviewdoc.Open(reviewdoc.NewMemStore(), l, reviewdoc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	src := New(pathTestBufs{})
	t.Cleanup(src.Close)
	s := src.Update(sess.Doc(), Options{})

	fileHeads := 0
	for i := range s.Len() {
		it := s.Item(i)
		if it.Kind != view.Header || it.Head == nil || it.Head.Kind != view.HeadFile {
			continue
		}
		fileHeads++
		sawPath := false
		for _, c := range it.Head.Cells {
			switch c.Role {
			case view.CellDir, view.CellPath:
				sawPath = true
				if c.Action != ActOpenFile {
					t.Errorf("HeadFile cell %+v: Action=%q, want %q", c, c.Action, ActOpenFile)
				}
			case view.CellMark:
				if c.Action != ActMarkFile {
					t.Errorf("HeadFile CellMark Action=%q, want %q", c.Action, ActMarkFile)
				}
			case view.CellFold:
				if c.Action != ActFoldFile {
					t.Errorf("HeadFile CellFold Action=%q, want %q", c.Action, ActFoldFile)
				}
			default:
				if c.Action != "" {
					t.Errorf("HeadFile non-target cell %+v unexpectedly has Action=%q", c, c.Action)
				}
			}
		}
		if !sawPath {
			t.Errorf("HeadFile %d has no CellPath/CellDir", it.ID)
		}
	}
	if fileHeads < 4 {
		t.Fatalf("expected at least 4 HeadFile rows (mod, del, ren, bin), got %d", fileHeads)
	}
}
