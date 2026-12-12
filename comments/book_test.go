package comments

import (
	"errors"
	"strings"
	"testing"
)

const src = "package main\n\nfunc main() {\n\tprintln(\"hello\")\n\tprintln(\"world\")\n}\n"

func open1(t *testing.T, text string) (*Book, *MemJournal, func() Options) {
	t.Helper()
	j := &MemJournal{}
	b := must(OpenBook(j, testOptions()))(t)
	return b, j, testOptions
}

func TestStatusUnderEdits(t *testing.T) {
	hello := strings.Index(src, "println(\"hello\")")
	helloEnd := hello + len("println(\"hello\")")
	tests := []struct {
		name       string
		start, end int // the comment
		es, ee     int // the edit
		text       string
		status     AnchorStatus
		reason     OrphanReason
		wantText   string
		wantLines  Lines
	}{
		{"untouched", hello, helloEnd, 0, 0, "", Current, "", "println(\"hello\")", Lines{4, 4}},
		{"line inserted above", hello, helloEnd, 0, 0, "// x\n", Moved, "", "println(\"hello\")", Lines{5, 5}},
		{"text inserted below", hello, helloEnd, len(src), len(src), "// x\n", Current, "", "println(\"hello\")", Lines{4, 4}},
		{"insert exactly at start stays outside", hello, helloEnd, hello, hello, "go ", Current, "", "println(\"hello\")", Lines{4, 4}},
		{"insert exactly at end stays outside", hello, helloEnd, helloEnd, helloEnd, " // hi", Current, "", "println(\"hello\")", Lines{4, 4}},
		{"edit inside", hello, helloEnd, hello + 9, hello + 14, "howdy", Changed, "", "println(\"howdy\")", Lines{4, 4}},
		{"whole range deleted", hello, helloEnd, hello, helloEnd, "", Orphaned, ReasonTextDeleted, "", Lines{}},
		{"whole range replaced", hello, helloEnd, hello - 1, helloEnd + 1, "x", Orphaned, ReasonTextDeleted, "", Lines{}},
		{"multi-line comment", hello, len(src) - 2, 0, 0, "", Current, "", "println(\"hello\")\n\tprintln(\"world\")\n", Lines{4, 5}},
		{"point comment", hello, hello, 0, 0, "", Current, "", "", Lines{4, 4}},
		{"point comment, both sides deleted", hello, hello, hello - 1, hello + 1, "", Orphaned, ReasonTextDeleted, "", Lines{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			b, _, _ := open1(t, src)
			buf := newBuf(src)
			must(b.Attach("main.go", buf))(t)
			v := must(b.Add("main.go", sel(buf, tc.start, tc.end), "why?", Human))(t)
			if v.Status != Current || v.Anchor.Quote != src[tc.start:tc.end] {
				t.Fatalf("new comment: %+v", v)
			}
			if tc.es != tc.ee || tc.text != "" {
				edit(t, buf, tc.es, tc.ee, tc.text)
			}
			v, _ = b.Get(v.ID)
			if v.Status != tc.status || v.Reason != tc.reason {
				t.Fatalf("status %s (%s), want %s (%s)", v.Status, v.Reason, tc.status, tc.reason)
			}
			if tc.status == Orphaned {
				if v.Anchor.Quote != src[tc.start:tc.end] {
					t.Fatalf("orphan lost its quote: %q", v.Anchor.Quote)
				}
				return
			}
			if got := str(buf)[v.Start:v.End]; got != tc.wantText {
				t.Fatalf("range holds %q, want %q", got, tc.wantText)
			}
			if v.Now != tc.wantLines {
				t.Fatalf("lines %+v, want %+v", v.Now, tc.wantLines)
			}
			checkReplay(t, b)
		})
	}
}

func TestOrphanIsStickyAndVisible(t *testing.T) {
	b, j, _ := open1(t, src)
	buf := newBuf(src)
	must(b.Attach("main.go", buf))(t)
	at := strings.Index(src, "println(\"world\")")
	v := must(b.Add("main.go", sel(buf, at, at+7), "rename", Human))(t)
	edit(t, buf, at, at+7, "")
	edit(t, buf, at, at, "println") // the text is back, as after an undo
	got, _ := b.Get(v.ID)
	if got.Status != Orphaned || got.Reason != ReasonTextDeleted {
		t.Fatalf("after delete and reinsert: %s", got.Status)
	}
	if d := b.Draft(); len(d) != 1 || d[0].Included || d[0].Blocked != "orphaned" {
		t.Fatalf("draft: %+v", d)
	}
	if _, err := b.Seal(SealOptions{}); !errors.Is(err, ErrEmptyBatch) {
		t.Fatalf("seal of only an orphan: %v", err)
	}
	// A proposal exists, but nothing is attached until a human says so.
	cands := must(b.Candidates(v.ID))(t)
	if len(cands) != 2 || cands[1] != (Range{at, at + 7}) {
		t.Fatalf("candidates: %v", cands)
	}
	// Saved: the orphan survives a reload although the quote is there.
	ok(t, b.Checkpoint("main.go", nil))
	b2 := must(OpenBook(copyJournal(t, j), testOptions()))(t)
	rep := must(b2.Attach("main.go", newBuf(str(buf))))(t)
	if len(rep.Orphaned) != 1 {
		t.Fatalf("reload: %+v", rep)
	}
	if got, _ := b2.Get(v.ID); got.Status != Orphaned || got.Reason != ReasonTextDeleted {
		t.Fatalf("reload: %s %s", got.Status, got.Reason)
	}
	// The human reattaches.
	got = must(b.Reattach(v.ID, sel(buf, cands[1].Start, cands[1].End)))(t)
	if got.Status != Current || got.Start != at {
		t.Fatalf("reattached: %+v", got)
	}
	checkReplay(t, b)
}

func TestReloadAtCheckpoint(t *testing.T) {
	b, j, _ := open1(t, src)
	buf := newBuf(src)
	must(b.Attach("main.go", buf))(t)
	at := strings.Index(src, "\"hello\"")
	c1 := must(b.Add("main.go", sel(buf, at, at+7), "one", Human))(t)
	c2 := must(b.Add("main.go", sel(buf, 0, 7), "two", Human))(t)
	edit(t, buf, at+1, at+6, "HELLO") // c1 is now Changed
	edit(t, buf, 0, 0, "// header\n")
	ok(t, b.Checkpoint("main.go", nil))

	b2 := must(OpenBook(copyJournal(t, j), testOptions()))(t)
	buf2 := newBuf(str(buf))
	must(b2.Attach("main.go", buf2))(t)
	for _, id := range []ID{c1.ID, c2.ID} {
		want, _ := b.Get(id)
		got, _ := b2.Get(id)
		if got.Status != want.Status || got.Start != want.Start || got.End != want.End {
			t.Fatalf("%s: reloaded %s [%d,%d), was %s [%d,%d)", id, got.Status, got.Start, got.End, want.Status, want.Start, want.End)
		}
	}
	if v, _ := b2.Get(c1.ID); v.Status != Changed || str(buf2)[v.Start:v.End] != "\"HELLO\"" {
		t.Fatalf("c1: %+v", v)
	}
	if v, _ := b2.Get(c2.ID); v.Status != Moved {
		t.Fatalf("c2: %s", v.Status)
	}
}

func TestAttachByQuote(t *testing.T) {
	long := strings.Repeat("0123456789abcdef", 64) // 1024 bytes
	tests := []struct {
		name       string
		before     string
		start, end int
		editCur    string // if set, replaces the range before the checkpoint
		after      string
		status     AnchorStatus
		reason     OrphanReason
		wantAt     int
	}{
		{"unique quote, text shifted", "a\nb\nfoo()\n", 4, 9, "", "x\ny\na\nb\nfoo()\n", Moved, "", 8},
		{"same text, no checkpoint match needed", "a\nfoo()\n", 2, 7, "", "a\nfoo()\n", Current, "", 2},
		{"quote gone", "a\nfoo()\n", 2, 7, "", "a\nbar()\n", Orphaned, ReasonQuoteNotFound, 0},
		{"quote almost there is not a match", "a\nfoo()\n", 2, 7, "", "a\nfoo( )\n", Orphaned, ReasonQuoteNotFound, 0},
		{"two occurrences, context picks one", "if a {\n}\nif b {\n}\n", 16, 17, "", "// new\nif a {\n}\nif b {\n}\n", Moved, "", 23},
		{"two occurrences, context changed too", "if a {\n}\nif b {\n}\n", 16, 17, "", "if a {\n}\nif c {\n}\n", Orphaned, ReasonQuoteAmbiguous, 0},
		{"occurrence added elsewhere, context still exact", "x\nfoo()\ny\n", 2, 7, "", "foo()\nx\nfoo()\ny\n", Moved, "", 8},
		{"overlapping occurrences are ambiguous", "zz aa zz", 3, 5, "", "aaa", Orphaned, ReasonQuoteAmbiguous, 0},
		{"changed range found by its saved text", "a\nfoo()\n", 2, 7, "fee()", "top\na\nfee()\n", Changed, "", 6},
		{"changed range, saved text gone too", "a\nfoo()\n", 2, 7, "fee()", "top\na\nfxx()\n", Orphaned, ReasonQuoteNotFound, 0},
		{"point between prefix and suffix", "abc\ndef\n", 4, 4, "", "0\nabc\ndef\n", Moved, "", 6},
		{"point whose surroundings changed", "abc\ndef\n", 4, 4, "", "abc\nxdef\n", Orphaned, ReasonQuoteNotFound, 0},
		{"truncated quote, exact", "s\n" + long + "\ne\n", 2, 2 + len(long), "", "new\ns\n" + long + "\ne\n", Moved, "", 6},
		{"truncated quote, middle differs", "s\n" + long + "\ne\n", 2, 2 + len(long), "", "s\n" + long[:500] + "X" + long[501:] + "\ne\n", Orphaned, ReasonQuoteNotFound, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			j := &MemJournal{}
			opts := testOptions()
			opts.MaxQuote = 128
			b := must(OpenBook(j, opts))(t)
			buf := newBuf(tc.before)
			must(b.Attach("f", buf))(t)
			v := must(b.Add("f", sel(buf, tc.start, tc.end), "c", Human))(t)
			if tc.editCur != "" {
				// Rewrite two bytes inside the range.
				edit(t, buf, tc.start+1, tc.start+3, tc.editCur[1:3])
			}
			ok(t, b.Checkpoint("f", nil))

			b2 := must(OpenBook(copyJournal(t, j), opts))(t)
			buf2 := newBuf(tc.after)
			must(b2.Attach("f", buf2))(t)
			got, _ := b2.Get(v.ID)
			if got.Status != tc.status || got.Reason != tc.reason {
				t.Fatalf("status %s (%s), want %s (%s)", got.Status, got.Reason, tc.status, tc.reason)
			}
			if tc.status != Orphaned && got.Start != tc.wantAt {
				t.Fatalf("placed at %d, want %d", got.Start, tc.wantAt)
			}
			if tc.status == Current || tc.status == Moved {
				if tc.after[got.Start:got.End] != tc.before[tc.start:tc.end] {
					t.Fatalf("placed on %q", tc.after[got.Start:got.End])
				}
			}
		})
	}
}
