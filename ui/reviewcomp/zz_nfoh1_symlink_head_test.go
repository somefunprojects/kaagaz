package reviewcomp

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// SMALL (new on this branch): ui/reviewcomp/project.go heads any KindAdd
// single-excerpt item whose NewPath ends in ".go" as "file added" without
// checking that the entry is a regular file. An added symlink named link.go
// therefore paints "file added   symlink" right above "new link → orig.go",
// whereas on editor (and for non-.go symlinks) it reads "whole file   symlink".
func TestZZNFOH1SymlinkNamedGoNotHeadedFileAdded(t *testing.T) {
	r := newRev3Repo(t)
	r.write("orig.go", "package p\n\nfunc F() {}\n", 0o644)
	r.git("init", "-q")
	r.git("add", "-A")
	r.git("commit", "-qm", "base")
	r.link("orig.go", "link.go")
	r.link("orig.go", "plain.lnk")

	cs, err := changeset.Load(context.Background(), r.root, "HEAD", "", changeset.Options{Git: diskGit})
	if err != nil {
		t.Fatal(err)
	}
	l, err := ledger.Build(gounits.Split(cs))
	if err != nil {
		t.Fatal(err)
	}
	sess, err := reviewdoc.Open(reviewdoc.NewMemStore(), l, reviewdoc.Options{Lens: reviewdoc.ByCalls, LensReadsNoMarks: true})
	if err != nil {
		t.Fatal(err)
	}
	src := New(&dirBuffers{t: t, root: r.root, docs: map[string]*view.Document{}})
	defer src.Close()
	src.Update(sess.Doc(), Options{Fold: map[reviewdoc.ContentID]bool{}, FoldSig: map[reviewdoc.ContentID][32]byte{}, FoldNotes: map[reviewdoc.ContentID]string{}})
	th := tintTheme()
	lst := view.NewList(src, th.Code)
	defer lst.Close()
	lst.SetTheme(th)
	sf := textsurface.New(lst, textsurface.Options{Cols: 120, Rows: 200})
	sf.Frame(time.Unix(1_000_000, 0))
	g := sf.Grid()
	var rows []string
	for i := range g.Rows {
		if s := strings.TrimSpace(g.RowText(i)); s != "" {
			rows = append(rows, s)
		}
	}
	for i := range len(rows) - 1 {
		if strings.HasPrefix(rows[i], "link.go ") {
			head := rows[i+1]
			if strings.Contains(head, "file added") || !strings.Contains(head, "whole file") {
				t.Fatalf("added symlink link.go headed %q, want \"whole file\" (not \"file added\")", head)
			}
			return
		}
	}
	t.Fatalf("missing link.go in painted rows:\n%s", strings.Join(rows, "\n"))
}
