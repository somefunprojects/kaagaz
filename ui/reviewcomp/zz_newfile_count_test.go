package reviewcomp

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// A new file's "whole file" row says the file's own line count folded
// and open (its one row of words is not its one line); a new file whose
// lines are not known (too large, binary, a link) says no count folded.
// Read off the painted rows.
func TestZZNewFileCountFoldedAndOpen(t *testing.T) {
	r := newRev3Repo(t)
	r.write("a.txt", "a\n", 0o644)
	r.git("init", "-q")
	r.git("add", "-A")
	r.git("commit", "-qm", "base")
	r.write("four.txt", "1\n2\n3\n4\n", 0o644)
	r.write("nonl.txt", "1\n2\n3\n4", 0o644)
	r.write("twonl.txt", "1\n2\n3\n4\n\n", 0o644)
	r.write("crlf.txt", "1\r\n2\r\n3\r\n4\r\n", 0o644)
	r.write("empty.txt", "", 0o644)
	r.write("four.go", "package p\n\nfunc F() {\n}\n", 0o644)
	r.write("b.bin", "a\x00b\n", 0o644)
	r.write("huge.txt", strings.Repeat("h\n", 1500), 0o644)
	r.link("a.txt", "lnk")
	cs, err := changeset.Load(context.Background(), r.root, "HEAD", "", changeset.Options{Git: diskGit, HugeBytes: 2000})
	if err != nil {
		t.Fatal(err)
	}
	l, err := ledger.Build(gounits.Split(cs))
	if err != nil {
		t.Fatal(err)
	}
	sess, err := reviewdoc.Open(reviewdoc.NewMemStore(), l, reviewdoc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	doc := sess.Doc()
	// paint is the pane's rows, every item folded or none
	paint := func(more string, fold bool) []string {
		src := New(&dirBuffers{t: t, root: r.root, docs: map[string]*view.Document{}})
		defer src.Close()
		f := map[reviewdoc.ContentID]bool{}
		for _, it := range doc.Items {
			f[it.Content] = fold
		}
		src.Update(doc, Options{ClaimMore: more, Fold: f, FoldSig: map[reviewdoc.ContentID][32]byte{}, FoldNotes: map[reviewdoc.ContentID]string{}})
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
		return rows
	}
	// head is the file's creation/whole-file row (the row after its file head)
	// and the three rows after that. An added Go file's creation row is headed
	// "file added" (front, 2026-12-14); every other file keeps "whole file" or "binary".
	head := func(rows []string, path string) (string, string) {
		for i := range len(rows) - 1 {
			if f := strings.Fields(rows[i]); f[0] == path {
				ok := strings.Contains(rows[i+1], "whole file") || strings.Contains(rows[i+1], "binary")
				if path == "four.go" {
					ok = strings.Contains(rows[i+1], "file added")
				}
				if ok {
					return rows[i+1], strings.Join(rows[i+2:min(i+5, len(rows))], "\n")
				}
			}
		}
		return "", ""
	}
	count := regexp.MustCompile(`\b[0-9][0-9,]* lines?\b`)
	for _, more := range []string{claim.More, ""} {
		folded, open := paint(more, true), paint(more, false)
		for path, want := range map[string]string{
			"four.txt": "4 lines", "nonl.txt": "4 lines", "twonl.txt": "5 lines", "crlf.txt": "4 lines",
			"four.go": "4 lines", "empty.txt": "",
			"b.bin": "", "huge.txt": "", "lnk": "",
		} {
			fh, _ := head(folded, path)
			if fh == "" {
				t.Fatalf("more %q: %s: no whole-file row folded in %q", more, path, folded)
			}
			if got := count.FindAllString(fh, -1); want == "" && len(got) > 0 || want != "" && (len(got) != 1 || got[0] != want) {
				t.Errorf("more %q: %s folded says %q, want %q: %q", more, path, got, want, fh)
			}
			oh, words := head(open, path)
			if path == "empty.txt" && !strings.Contains(fh, "new file, empty") { // its open words, not "0 lines"
				t.Errorf("more %q: empty.txt folded says %q, want \"new file, empty\"", more, fh)
			}
			if want != "" && !strings.Contains(words, "new file, "+want) {
				t.Errorf("more %q: %s open says %q under %q, want \"new file, %s\"", more, path, words, oh, want)
			}
		}
	}
}

// A new file an agent is still writing while the review loads: the first
// load's count, then the next load's, folded and open alike (one document
// gives both).
func TestZZNewFileCountFollowsTheNextLoad(t *testing.T) {
	r := newRev3Repo(t)
	r.write("a.txt", "a\n", 0o644)
	r.git("init", "-q")
	r.git("add", "-A")
	r.git("commit", "-qm", "base")
	load := func() *reviewdoc.Doc {
		cs, err := changeset.Load(context.Background(), r.root, "HEAD", "", changeset.Options{Git: diskGit})
		if err != nil {
			t.Fatal(err)
		}
		l, err := ledger.Build(gounits.Split(cs))
		if err != nil {
			t.Fatal(err)
		}
		sess, err := reviewdoc.Open(reviewdoc.NewMemStore(), l, reviewdoc.Options{})
		if err != nil {
			t.Fatal(err)
		}
		return sess.Doc()
	}
	src := New(&dirBuffers{t: t, root: r.root, docs: map[string]*view.Document{}})
	t.Cleanup(src.Close)
	// says is the whole-file item's head cells and its rows' words
	says := func(doc *reviewdoc.Doc, fold bool) string {
		f := map[reviewdoc.ContentID]bool{}
		for _, it := range doc.Items {
			f[it.Content] = fold
		}
		snap := src.Update(doc, Options{ClaimMore: claim.More, Fold: f, FoldSig: map[reviewdoc.ContentID][32]byte{}, FoldNotes: map[reviewdoc.ContentID]string{}})
		var out []string
		in := false
		for i := range snap.Len() {
			vi := snap.Item(i)
			if vi.Head == nil {
				continue
			}
			var cs []string
			for _, c := range vi.Head.Cells {
				cs = append(cs, c.Text)
			}
			row := strings.Join(cs, " ")
			if vi.Head.Kind == view.HeadItem {
				in = strings.Contains(row, "whole file")
			}
			if in && (vi.Head.Kind == view.HeadItem || !vi.Folded) {
				out = append(out, row)
			}
		}
		return strings.Join(out, " | ")
	}
	r.write("n.txt", "1\n2\n3\n", 0o644)
	first := load()
	r.write("n.txt", "1\n2\n3\n4\n", 0o644)
	next := load()
	for _, c := range []struct {
		doc           *reviewdoc.Doc
		fold          bool
		want, notWant string
	}{
		{first, true, " 3 lines", "4 lines"}, {first, false, "new file, 3 lines", "4 lines"},
		{next, true, " 4 lines", "3 lines"}, {next, false, "new file, 4 lines", "3 lines"},
		{first, true, " 3 lines", "4 lines"},
	} {
		if got := says(c.doc, c.fold); !strings.Contains(got, c.want) || strings.Contains(got, c.notWant) {
			t.Errorf("fold %v: %q, want %q", c.fold, got, c.want)
		}
	}
}
