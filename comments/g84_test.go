package comments

// R84 in the Book: a test for each of job G's fixes.

import (
	"strings"
	"testing"
)

func g84Book(t *testing.T) *Book {
	t.Helper()
	b, err := OpenBook(&MemJournal{}, testOptions())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	return b
}

// g84Reattach comments on quote's last occurrence in was, closes the file,
// and opens it as now.
func g84Reattach(t *testing.T, was, quote, now string) View {
	t.Helper()
	b, buf := g84Book(t), newBuf(was)
	if _, err := b.Attach("a.go", buf); err != nil {
		t.Fatal(err)
	}
	at := strings.LastIndex(was, quote)
	if _, err := b.Add("a.go", sel(buf, at, at+len(quote)), "words", Human); err != nil {
		t.Fatal(err)
	}
	if err := b.Detach("a.go"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Attach("a.go", newBuf(now)); err != nil {
		t.Fatal(err)
	}
	return b.List("")[0]
}

func TestG84AttachNeverTakesTheTwin(t *testing.T) {
	far := strings.Repeat("filler\n", 40)
	was := "top\ntwin\n" + far + "before\ntwin\nafter\n"
	for name, now := range map[string]string{
		"the commented one deleted":  "top\ntwin\n" + far + "before\nafter\n",
		"its whole block deleted":    "top\ntwin\n" + far,
		"the commented one rewrote":  "top\ntwin\n" + far + "before\nother\nafter\n",
		"both moved, only one stays": "new top\ntwin\nnew tail\n",
	} {
		if v := g84Reattach(t, was, "twin", now); v.Status != Orphaned {
			t.Errorf("%s: %s on %v, want orphaned", name, v.Status, v.Now)
		}
	}
}

func TestG84AttachStillFollowsTheSameLine(t *testing.T) {
	was := "one\ntwo\ntarget\nfour\nfive\n"
	for name, c := range map[string]struct {
		now  string
		line int
	}{
		"untouched":     {was, 3},
		"lines above":   {"zero\n" + was, 4},
		"lines below":   {was + "six\n", 3},
		"edit above it": {"one\nTWO\ntarget\nfour\nfive\n", 3},
	} {
		if v := g84Reattach(t, was, "target", c.now); v.Status == Orphaned || v.Now.First != c.line {
			t.Errorf("%s: %s on %v, want line %d", name, v.Status, v.Now, c.line)
		}
	}
}

func TestG84EmptiedPieceByPieceIsOrphaned(t *testing.T) {
	b, buf := g84Book(t), newBuf("one\ntarget\nthree\n")
	if _, err := b.Attach("a.go", buf); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Add("a.go", sel(buf, 4, 10), "words", Human); err != nil {
		t.Fatal(err)
	}
	edit(t, buf, 4, 7, "")
	edit(t, buf, 4, 7, "")
	if v := b.List("")[0]; v.Status != Orphaned || v.Reason != ReasonTextDeleted {
		t.Errorf("%s %s on %v, want orphaned", v.Status, v.Reason, v.Now)
	}
	if _, err := b.Seal(SealOptions{}); err != ErrEmptyBatch {
		t.Errorf("sealed all the same: %v", err)
	}
}

func TestG84BackslashIsAByteOfAName(t *testing.T) {
	b := g84Book(t)
	const name = `dir/a\b.go`
	buf := newBuf("x\n")
	if _, err := b.Attach(name, buf); err != nil {
		t.Fatal(err)
	}
	v, err := b.Add(name, sel(buf, 0, 1), "words", Human)
	if err != nil || v.Path != name {
		t.Fatalf("path %q, %v", v.Path, err)
	}
	if len(b.List("dir/a/b.go")) != 0 {
		t.Error("it answers to the other file's name")
	}
}

func TestG84EmptyLine(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		base := "one" + nl + "two" + nl + nl + "four" + nl
		at := len("one" + nl + "two" + nl)
		for name, c := range map[string]struct {
			a, b   int
			text   string
			status AnchorStatus
			line   int
		}{
			"as it is":                 {0, 0, "", Current, 3},
			"a line far above":         {0, 0, "zero" + nl, Moved, 4},
			"a line right above":       {at, at, "new" + nl, Moved, 4},
			"a line right below":       {at + len(nl), at + len(nl), "new" + nl, Current, 3},
			"typed on it":              {at, at, "x", Orphaned, 0},
			"joined to the line above": {at - len(nl), at, "", Orphaned, 0},
			"joined, with words":       {at - len(nl), at, " and", Orphaned, 0},
			"deleted":                  {at, at + len(nl), "", Orphaned, 0},
			"deleted with others":      {0, at + len(nl), "", Orphaned, 0},
		} {
			b, buf := g84Book(t), newBuf(base)
			if _, err := b.Attach("a", buf); err != nil {
				t.Fatal(err)
			}
			s := sel(buf, at, at)
			s.Line = true
			if _, err := b.Add("a", s, "words", Human); err != nil {
				t.Fatal(err)
			}
			if c.text != "" || c.b > c.a {
				edit(t, buf, c.a, c.b, c.text)
			}
			v := b.List("")[0]
			if v.Status != c.status || c.line > 0 && (v.Now.First != c.line || v.Now.Last != c.line) {
				t.Errorf("%q %s: %s on %v, want %s on %d", nl, name, v.Status, v.Now, c.status, c.line)
				continue
			}
			if v.Anchor.Quote != "" {
				t.Errorf("%s: quote %q", name, v.Anchor.Quote)
			}
			if c.status == Orphaned || c.status == Changed {
				continue
			}
			// saved and opened again, it is the same line
			if err := b.Checkpoint("a", nil); err != nil {
				t.Fatal(err)
			}
			now := str(buf)
			if err := b.Detach("a"); err != nil {
				t.Fatal(err)
			}
			if _, err := b.Attach("a", newBuf(now)); err != nil {
				t.Fatal(err)
			}
			if got := b.List("")[0]; got.Now.First != c.line || got.Start != got.End {
				t.Errorf("%s, opened again: %+v", name, got.Now)
			}
		}
	}
}

func TestG84OldPointKeepsItsMeaning(t *testing.T) {
	b, buf := g84Book(t), newBuf("one\n\nthree\n")
	if _, err := b.Attach("a", buf); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Add("a", sel(buf, 4, 4), "words", Human); err != nil { // no Line: a journal of before
		t.Fatal(err)
	}
	edit(t, buf, 4, 4, "x")
	if v := b.List("")[0]; v.Status != Current || v.Anchor.Line {
		t.Errorf("a point of before changed meaning: %+v", v)
	}
}

func TestG84SealExceptLeavesTheDraft(t *testing.T) {
	b, buf := g84Book(t), newBuf("one\ntwo\n")
	if _, err := b.Attach("a", buf); err != nil {
		t.Fatal(err)
	}
	one := must(b.Add("a", sel(buf, 0, 3), "first", Human))(t)
	must(b.Add("a", sel(buf, 4, 7), "second", Human))(t)
	bt, err := b.Seal(SealOptions{Except: map[ID]bool{one.ID: true}})
	if err != nil || len(bt.Items) != 1 || bt.Items[0].Body != "second" {
		t.Fatalf("%+v %v", bt, err)
	}
	if d := b.Draft(); len(d) != 1 || d[0].ID != one.ID || d[0].State != Open {
		t.Errorf("not kept a draft: %+v", d)
	}
}
