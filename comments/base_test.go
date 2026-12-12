package comments

import (
	"errors"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/rope"
)

// Comments on removed lines: anchored in the base version of a file.

const baseText = "package p\n\nfunc gone() {\n\treturn\n}\n\nfunc kept() {}\n"

func baseSel(quote string) BaseSelection {
	i := strings.Index(baseText, quote)
	return BaseSelection{Base: "manifest-1", Label: "HEAD 1a2b3c", Text: baseText, Start: i, End: i + len(quote), Quote: quote}
}

func TestBaseCommentStatus(t *testing.T) {
	b := must(OpenBook(&MemJournal{}, testOptions()))(t)
	quote := "func gone() {\n\treturn\n}\n"
	v := must(b.AddBase("p.go", baseSel(quote), "why was this removed?", Human))(t)
	if v.Base == nil || v.Base.Base != "manifest-1" || v.Base.Label != "HEAD 1a2b3c" || v.Path != "p.go" {
		t.Fatalf("base side: %+v", v)
	}
	if v.Anchor.Quote != quote || v.Anchor.Lines != (Lines{3, 5}) || v.Status != Unchecked {
		t.Fatalf("anchor %+v status %s", v.Anchor, v.Status)
	}
	if v.Saved == nil || v.Saved.FileHash != hashString(baseText) {
		t.Fatalf("saved %+v", v.Saved)
	}
	// The same base: current, at the range commented on.
	rep := must(b.AttachBase("p.go", "manifest-1", baseText))(t)
	if len(rep.Placed) != 1 || len(rep.Orphaned) != 0 {
		t.Fatalf("attach: %+v", rep)
	}
	v, _ = b.Get(v.ID)
	if v.Status != Current || baseText[v.Start:v.End] != quote || v.Now != (Lines{3, 5}) {
		t.Fatalf("same base: %s %d %d %+v", v.Status, v.Start, v.End, v.Now)
	}
	// Another base holding the lines elsewhere: moved.
	other := "// header\n" + baseText
	must(b.AttachBase("p.go", "manifest-2", other))(t)
	v, _ = b.Get(v.ID)
	if v.Status != Moved || other[v.Start:v.End] != quote || v.Now != (Lines{4, 6}) {
		t.Fatalf("other base: %s %+v", v.Status, v.Now)
	}
	// A base without them: orphaned, never guessed.
	must(b.AttachBase("p.go", "manifest-3", "package p\n\nfunc kept() {}\n"))(t)
	v, _ = b.Get(v.ID)
	if v.Status != Orphaned || v.Reason != ReasonQuoteNotFound {
		t.Fatalf("base without the lines: %s %s", v.Status, v.Reason)
	}
	// Twice, with no context to choose: ambiguous.
	twice := "x\n" + quote + "y\n" + quote
	must(b.AttachBase("p.go", "manifest-4", twice))(t)
	v, _ = b.Get(v.ID)
	if v.Status != Orphaned || v.Reason != ReasonQuoteAmbiguous {
		t.Fatalf("two occurrences: %s %s", v.Status, v.Reason)
	}
	ok(t, b.DetachBase("p.go"))
	v, _ = b.Get(v.ID)
	if v.Status != Unchecked {
		t.Fatalf("detached: %s", v.Status)
	}
	if err := b.DetachBase("p.go"); !errors.Is(err, ErrNotAttached) {
		t.Fatalf("detach twice: %v", err)
	}
	checkReplay(t, b)
}

func TestBaseCommentRefusals(t *testing.T) {
	b := must(OpenBook(&MemJournal{}, testOptions()))(t)
	s := baseSel("return")
	s.Quote = "retur"
	if _, err := b.AddBase("p.go", s, "x", Human); !errors.Is(err, ErrQuote) {
		t.Fatalf("wrong quote: %v", err)
	}
	s = baseSel("return")
	s.End = len(baseText) + 1
	if _, err := b.AddBase("p.go", s, "x", Human); !errors.Is(err, ErrRange) {
		t.Fatalf("range past the end: %v", err)
	}
	s = baseSel("return")
	s.Base = ""
	if _, err := b.AddBase("p.go", s, "x", Human); !errors.Is(err, ErrInvalid) {
		t.Fatalf("no base: %v", err)
	}
	s = BaseSelection{Base: "m", Label: "m", Text: "é\n", Start: 1, End: 2}
	if _, err := b.AddBase("p.go", s, "x", Human); !errors.Is(err, ErrRange) {
		t.Fatalf("inside a rune: %v", err)
	}
	v := must(b.AddBase("p.go", baseSel("return"), "x", Human))(t)
	if _, err := b.Reattach(v.ID, Selection{}); !errors.Is(err, ErrState) {
		t.Fatalf("reattach of a base comment: %v", err)
	}
	if _, err := b.Candidates(v.ID); !errors.Is(err, ErrState) {
		t.Fatalf("candidates of a base comment: %v", err)
	}
}

// TestBaseCommentsStayOffTheFile: a comment on removed lines is never placed
// in, listed with, or moved with the working file of the same path.
func TestBaseCommentsStayOffTheFile(t *testing.T) {
	b := must(OpenBook(&MemJournal{}, testOptions()))(t)
	baseC := must(b.AddBase("p.go", baseSel("func gone() {"), "removed?", Human))(t)
	buf := newBuf("package p\n\nfunc gone() {}\n") // the quote is in the file too
	rep := must(b.Attach("p.go", buf))(t)
	if len(rep.Placed)+len(rep.Orphaned) != 0 {
		t.Fatalf("attach of the file touched the base comment: %+v", rep)
	}
	fileC := must(b.Add("p.go", sel(buf, 0, 9), "pkg", Human))(t)
	if l := b.List(""); len(l) != 1 || l[0].ID != fileC.ID {
		t.Fatalf("List: %+v", l)
	}
	if l := b.List("p.go"); len(l) != 1 || l[0].ID != fileC.ID {
		t.Fatalf("List(p.go): %+v", l)
	}
	if l := b.ListBase(""); len(l) != 1 || l[0].ID != baseC.ID {
		t.Fatalf("ListBase: %+v", l)
	}
	ok(t, b.Checkpoint("p.go", nil))
	ok(t, b.Detach("p.go"))
	ok(t, b.Rename("p.go", "q.go"))
	got, _ := b.Get(baseC.ID)
	if got.Path != "p.go" {
		t.Fatalf("a rename in the working tree moved a base comment to %s", got.Path)
	}
	if got, _ := b.Get(fileC.ID); got.Path != "q.go" {
		t.Fatalf("the file comment was not renamed: %s", got.Path)
	}
	checkReplay(t, b)
	ok(t, b.Compact())
	checkReplay(t, b)
	r := must(OpenBook(copyJournal(t, b.j), testOptions()))(t)
	if v, _ := r.Get(baseC.ID); v.Base == nil || v.Base.Label != "HEAD 1a2b3c" {
		t.Fatalf("after compaction and reload: %+v", v.Base)
	}
}

func TestBaseCommentSealed(t *testing.T) {
	b := must(OpenBook(&MemJournal{}, testOptions()))(t)
	v := must(b.AddBase("p.go", baseSel("\treturn\n"), "keep this", Human))(t)
	must(b.AttachBase("p.go", "manifest-1", baseText))(t)
	bt := must(b.Seal(SealOptions{}))(t)
	if len(bt.Items) != 1 {
		t.Fatalf("items: %+v", bt.Items)
	}
	it := bt.Items[0]
	if it.Comment != v.ID || it.Base == nil || it.Base.Label != "HEAD 1a2b3c" || it.Status != Current || it.Now != (Lines{4, 4}) {
		t.Fatalf("sealed item: %+v", it)
	}
	bt.Items[0].Base.Label = "changed by the caller"
	again, _ := b.Batch(bt.ID)
	if again.Items[0].Base.Label != "HEAD 1a2b3c" {
		t.Fatal("a batch shares its base side with the caller")
	}
	now := must(b.BatchNow(bt.ID))(t)
	if now.Items[0].Since != nil {
		t.Fatalf("nothing changed, yet: %+v", now.Items[0].Since)
	}
	ok(t, b.DetachBase("p.go"))
	now = must(b.BatchNow(bt.ID))(t)
	if now.Items[0].Status != Unchecked || now.Items[0].Since == nil {
		t.Fatalf("after detaching the base: %+v", now.Items[0])
	}
	checkReplay(t, b)
}

// A journal record cannot bring in a base comment without its position.
func TestBaseCommentRecordValidated(t *testing.T) {
	b := must(OpenBook(&MemJournal{}, testOptions()))(t)
	a := Anchor{Quote: "x", QuoteLen: 1, QuoteHash: hashString("x")}
	err := b.apply(&record{Ev: evCreated, ID: "c_99", Path: "p.go", Body: "b", Author: Human,
		Anchor: &a, BaseSide: &BaseSide{Base: "m"}}, true)
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("a base comment without a saved position: %v", err)
	}
}

// Ruling 3 (2026-12-07): a comment on removed rows has the lines the review
// showed it on, counted as the diff counts (a lone CR ends a line), when made
// and when placed again; a text with no lone CR counts as before. An anchor
// saved before (its lines counted "\n" only) at the very range of the same
// base is not moved.
func TestR81NBaseCommentLinesAreTheDiffs(t *testing.T) {
	for _, c := range []struct {
		text, quote string
		want        Lines
	}{
		{"a\rb\rc\nd\n", "c\n", Lines{3, 3}},
		{"a\rb\rc\nd\n", "b\rc\n", Lines{2, 3}},
		{"p\r\r\nq\r\nr\n", "q\r\n", Lines{3, 3}},
		{"x\r\r\ry\nz\n", "y\n", Lines{4, 4}},
		{"m\r\nn\ro\r\np\r", "p\r", Lines{4, 4}},
		{"m\r\nn\ro\r\np\r", "o\r\np", Lines{3, 4}},
		{baseText, "func gone() {\n\treturn\n}\n", Lines{3, 5}},
	} {
		b := must(OpenBook(&MemJournal{}, testOptions()))(t)
		i := strings.LastIndex(c.text, c.quote)
		sel := BaseSelection{Base: "m", Label: "HEAD", Text: c.text, Start: i, End: i + len(c.quote), Quote: c.quote}
		v := must(b.AddBase("f.txt", sel, "x", Human))(t)
		if v.Anchor.Lines != c.want {
			t.Errorf("%q in %q: saved lines %v, want %v", c.quote, c.text, v.Anchor.Lines, c.want)
		}
		must(b.AttachBase("f.txt", "m", c.text))(t)
		v, _ = b.Get(v.ID)
		if v.Status != Current || v.Now != c.want {
			t.Errorf("%q in %q: placed %s %v, want current %v", c.quote, c.text, v.Status, v.Now, c.want)
		}
		if c.text == baseText {
			continue
		}
		// saved before ruling 3: lines counted "\n" only
		b2 := must(OpenBook(&MemJournal{}, testOptions()))(t)
		v2 := must(b2.AddBase("f.txt", sel, "x", Human))(t)
		b2.comments[v2.ID].Anchor.Lines = linesOf(rope.FromString(c.text), sel.Start, sel.End)
		must(b2.AttachBase("f.txt", "m", c.text))(t)
		if v2, _ = b2.Get(v2.ID); v2.Status != Current {
			t.Errorf("%q in %q: an anchor saved before is %s, want current", c.quote, c.text, v2.Status)
		}
	}
}
