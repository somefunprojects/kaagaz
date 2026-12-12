package changeset_test

import (
	"os"
	"testing"
	"time"
)

// R61 (in force, amended by R104): "changed since loaded" withdraws the
// claim when the tree moves after the load. The deleted
// TestMovedSeesNamesSizesTimes guarded each kind of move on the walk; these
// are the same moves on git's list, through Moved alone.
func TestZZRev2_3c_MovedSeesEachKindOfMove(t *testing.T) {
	for _, tc := range []struct {
		name  string
		after func(f *walkFix)
		moved bool
	}{
		{"clean tracked file edited", func(f *walkFix) { f.write("d/b.txt", "bb\n") }, true},
		{"clean tracked file removed", func(f *walkFix) { f.remove("a.txt") }, true},
		{"new file in a tracked folder", func(f *walkFix) { f.write("d/e/new.txt", "n\n") }, true},
		{"new file in a new folder", func(f *walkFix) { f.write("x/y/new.txt", "n\n") }, true},
		{"row file removed", func(f *walkFix) { f.remove("row.txt") }, true},
		{"row file edited, other size", func(f *walkFix) { f.write("row.txt", "edited again\n") }, true},
		{"row file mtime only", func(f *walkFix) {
			old := time.Now().Add(-time.Hour)
			if err := os.Chtimes(f.abs("row.txt"), old, old); err != nil {
				t.Fatal(err)
			}
		}, false},
		{".git/HEAD names another branch", func(f *walkFix) { f.write(".git/HEAD", "ref: refs/heads/other\n") }, false},
		{"new file under an ignored folder", func(f *walkFix) { f.write("build/out.o", "o\n") }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newWalkFix(t)
			f.write("a.txt", "a\n")
			f.write("d/b.txt", "b\n")
			f.write("d/e/c.txt", "c\n")
			f.write("row.txt", "r\n")
			f.write(".gitignore", "build/\n")
			f.write("build/keep.o", "k\n")
			f.commit()
			f.write("row.txt", "edited\n")
			cs := f.load()
			if p := f.moved(cs); p != "" {
				t.Fatalf("premise: moved at %q right after the load", p)
			}
			tc.after(f)
			if p := f.moved(cs); (p != "") != tc.moved {
				t.Errorf("after %s: moved at %q, want moved=%v", tc.name, p, tc.moved)
			}
		})
	}
}
