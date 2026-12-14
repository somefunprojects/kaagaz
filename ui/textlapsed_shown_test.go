package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// tlsText is the review text of now by both build paths: whole (build) and
// in groups as the pages are cut (newTextSrc).
func tlsText(t *testing.T, w *Workspace) (in reviewTextIn, whole, paged string) {
	t.Helper()
	in = w.reviewTextIn()
	out, ok := in.build(nil, false)
	if !ok {
		t.Fatal("build stopped")
	}
	src := newTextSrc(in)
	var b strings.Builder
	for g := range src.groups() {
		for _, c := range src.group(g) {
			b.WriteString(c)
		}
	}
	return in, out.text, b.String()
}

// The review text says of each item what the pane says: a ticked item whose
// open tab changed since the load reads "[!]" and "changed since loaded",
// never "[x]", in both build paths, and its section counts it out; the
// document's own rows keep its tick, and the text is as before once the
// edit is undone.
func TestTextLapsedShownSaysWhatThePaneSays(t *testing.T) {
	r := threeItems(t, -1)
	w := r.w
	r.mark(0, 1, 2)
	_, before, beforePaged := tlsText(t, w)
	if before != beforePaged {
		t.Fatalf("premise: the two paths differ before any edit")
	}
	if n := strings.Count(before, "\n[x] "); n != 3 {
		t.Fatalf("premise: %d ticked item lines, want 3:\n%s", n, before)
	}
	tlEdit(t, r, "// Point is", "/*x*/ ")
	truth := tlLapsedTruth(w)
	if len(truth) == 0 {
		t.Fatal("premise: the pane shows no item lapsed")
	}
	in, whole, paged := tlsText(t, w)
	if len(in.lapsed) != len(truth) {
		t.Fatalf("the text's set has %d items, the pane shows %d lapsed", len(in.lapsed), len(truth))
	}
	if whole != paged {
		t.Errorf("the two paths differ:\nwhole:\n%s\npaged:\n%s", whole, paged)
	}
	p := w.progressNow()
	if got := strings.Count(whole, "\n[x] "); got != p.Reviewed {
		t.Errorf("%d item lines say [x], the head says %d reviewed:\n%s", got, p.Reviewed, whole)
	}
	for _, c := range truth {
		it, _ := w.rv.shown.Item(c)
		want := "\n[!] " + it.Header.Title + "  " + it.Header.Status.String()
		i := strings.Index(whole, want)
		if i < 0 {
			t.Errorf("no line %q in the text:\n%s", want, whole)
			continue
		}
		rest := whole[i+1:]
		rest = rest[strings.IndexByte(rest, '\n')+1:]
		if !strings.HasPrefix(rest, "    "+claim.ChangedShort+"\n") {
			t.Errorf("the line under %q is %q, want %q", want, rest[:strings.IndexByte(rest, '\n')], "    "+claim.ChangedShort)
		}
		if it.State != reviewdoc.Reviewed || it.ChangedNow {
			t.Errorf("the shown document's own item was changed: state %v ChangedNow %v", it.State, it.ChangedNow)
		}
	}
	var sec *reviewdoc.SectionHeader
	for _, row := range w.rv.shown.Rows {
		if h, ok := row.(*reviewdoc.SectionHeader); ok && h.Section == w.rv.shown.Items[0].Section() {
			sec = h
		}
	}
	if sec == nil {
		t.Fatal("premise: no section header for the items")
	}
	was := reviewdoc.RowLines(sec)[0].Text
	h := *sec
	h.Reviewed -= len(truth)
	now := reviewdoc.RowLines(&h)[0].Text
	if strings.Contains(whole, was) || !strings.Contains(whole, now) {
		t.Errorf("the section line: want %q and not %q:\n%s", now, was, whole)
	}
	if !in.same(w.reviewTextIn()) {
		t.Error("the same moment asked twice is not the same input: every page ask would build again")
	}
}
