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

// An added Go file has one head; first under it the creation's own row,
// headed "file added" with the note "new file, N lines" (no "whole file"
// row), then its rows together, the package clause and the imports as one
// row (front, 2026-12-14, the second form). A changed file's package row
// and an added file that is not Go read as before.
func TestAddedGoFileIsOneFileAddedRow(t *testing.T) {
	r := newRev3Repo(t)
	r.write("old.go", "package p\n\nfunc Old() {}\n", 0o644)
	r.git("init", "-q")
	r.git("add", "-A")
	r.git("commit", "-qm", "base")
	r.write("new.go", "package p\n\nimport \"fmt\"\n\ntype T struct{}\n\nfunc F() { fmt.Println(T{}) }\n", 0o644)
	r.write("bare.go", "package p\n\nfunc G() {}\n", 0o644)
	r.write("new.txt", "1\n2\n", 0o644)
	r.write("old.go", "// Package p.\npackage p\n\nfunc Old() {}\n", 0o644)
	cs, err := changeset.Load(context.Background(), r.root, "HEAD", "", changeset.Options{Git: diskGit})
	if err != nil {
		t.Fatal(err)
	}
	l, err := ledger.Build(gounits.Split(cs))
	if err != nil {
		t.Fatal(err)
	}
	sess, err := reviewdoc.Open(reviewdoc.NewMemStore(), l, reviewdoc.Options{Lens: reviewdoc.ByCalls, LensReadsNoMarks: true}) // the pane's own order
	if err != nil {
		t.Fatal(err)
	}
	doc := sess.Doc()
	src := New(&dirBuffers{t: t, root: r.root, docs: map[string]*view.Document{}})
	defer src.Close()
	src.Update(doc, Options{Fold: map[reviewdoc.ContentID]bool{}, FoldSig: map[reviewdoc.ContentID][32]byte{}, FoldNotes: map[reviewdoc.ContentID]string{}})
	th := tintTheme()
	lst := view.NewList(src, th.Code)
	defer lst.Close()
	lst.SetTheme(th)
	sf := textsurface.New(lst, textsurface.Options{Cols: 120, Rows: 400})
	sf.Frame(time.Unix(1_000_000, 0))
	g := sf.Grid()
	var rows []string
	for i := range g.Rows {
		if s := strings.TrimSpace(g.RowText(i)); s != "" {
			rows = append(rows, s)
		}
	}
	all := strings.Join(rows, "\n")
	// of is the rows from path's file head to the next file head
	of := func(path string) []string {
		var out []string
		in := false
		for _, s := range rows {
			if f := strings.Fields(s); f[0] == path {
				in = true
			} else if in && len(f) > 0 && (strings.HasSuffix(f[0], ".go") || strings.HasSuffix(f[0], ".txt")) {
				break
			}
			if in {
				out = append(out, s)
			}
		}
		return out
	}
	count := func(rs []string, word string) (n int) {
		for _, s := range rs {
			if strings.Contains(s, word) {
				n++
			}
		}
		return n
	}
	for path, lines := range map[string]string{"new.go": "7 lines", "bare.go": "3 lines"} {
		rs := of(path)
		if count(rs, "file added") != 1 || count(rs, "whole file") != 0 || count(rs, "new file, "+lines) != 1 {
			t.Errorf("%s: want one \"file added\" row with \"new file, %s\" and no \"whole file\" row:\n%s", path, lines, strings.Join(rs, "\n"))
		}
	}
	for _, path := range []string{"new.go", "bare.go"} {
		if rs := of(path); len(rs) < 2 || !strings.Contains(rs[1], "file added") {
			t.Errorf("%s: \"file added\" is not the first row under its head:\n%s", path, strings.Join(rs, "\n"))
		}
	}
	if rs := of("new.go"); count(rs, "package, import +") != 1 || count(rs, "import +") != 1 {
		t.Errorf("new.go: its package clause and import are not one row:\n%s", strings.Join(rs, "\n"))
	}
	if rs := of("bare.go"); count(rs, "package +") != 1 {
		t.Errorf("bare.go: no package row:\n%s", strings.Join(rs, "\n"))
	}
	if rs := of("new.go"); count(rs, "type T struct{} +") != 1 || count(rs, "func F() +") != 1 {
		t.Errorf("new.go: its type and func are not under its one head:\n%s", strings.Join(rs, "\n"))
	}
	heads := 0
	for _, s := range rows {
		if strings.Fields(s)[0] == "new.go" {
			heads++
		}
	}
	if heads != 1 {
		t.Errorf("new.go has %d file heads, want 1:\n%s", heads, all)
	}
	if rs := of("old.go"); count(rs, "file added") != 0 {
		t.Errorf("old.go is a changed file and says \"file added\":\n%s", strings.Join(rs, "\n"))
	}
	if rs := of("new.txt"); count(rs, "whole file") != 1 || count(rs, "file added") != 0 {
		t.Errorf("new.txt (not Go) should read as before, one \"whole file\" row:\n%s", strings.Join(rs, "\n"))
	}
}
