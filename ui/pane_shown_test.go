package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
)

// A comment on a removed row is stored on the base side: the review's base
// (Doc.Scope), its label (Doc.BaseLabel), the removed line's bytes in the
// base file.
func TestPaneBaseCommentNamesTheBase(t *testing.T) {
	l, s, d := codeSurface(t)
	// Changed (merge of R37 stream-b): the comment edit on type Point is now a Logic
	// item above Area; a taller window keeps Area's removed rows in view.
	s.size.Y = 1400
	s.frame()
	defer l.Close()
	w := l.W
	p := filepath.Join(w.cfg.Root, Sample)
	data, _ := os.ReadFile(p)
	out := strings.Replace(string(data), "\tw := r.Dx()\n\th := r.Dy()\n\treturn w * h\n", "\treturn r.Dx() * r.Dy()\n", 1)
	if err := os.WriteFile(p, []byte(out), 0o644); err != nil {
		t.Fatal(err)
	}
	s.until("the write and the reload", func() bool {
		snap := w.ReviewComposite()
		return !w.Busy() && snap.Doc != nil && len(snap.Doc.Items) == 2 && strings.Contains(w.Text(), "return r.Dx() * r.Dy()")
	})
	s.frame()
	at, ok := w.CodeRemovedPoint("h := r.Dy()")
	if !ok {
		t.Fatalf("no removed row in view:\n%s", dump(w))
	}
	d.Click(at, 1)
	s.frame()
	if !w.Composing() {
		t.Fatalf("no comment box: %q", w.Message())
	}
	d.Type("why inline?")
	d.Key(port.KeyEnter, 0)
	s.frame()
	vs := l.Book.ListBase("")
	if len(vs) != 1 || len(l.Book.List("")) != 0 {
		t.Fatalf("base comments %d, file comments %d: %q", len(vs), len(l.Book.List("")), w.Message())
	}
	v := vs[0]
	doc := w.ReviewComposite().Doc
	if v.Base == nil || v.Base.Base != doc.Scope || v.Base.Label != doc.BaseLabel() || v.Base.Label == "" {
		t.Fatalf("base side %+v, want %q %q", v.Base, doc.Scope, doc.BaseLabel())
	}
	if v.Anchor.Quote != "\th := r.Dy()\n" || v.Body != "why inline?" {
		t.Fatalf("quote %q body %q", v.Anchor.Quote, v.Body)
	}
	if v.Status != comments.Current {
		t.Fatalf("status %v", v.Status)
	}
	if got := w.CommentMark(v.ID); got != "draft" {
		t.Fatalf("its mark says %q", got)
	}
}
