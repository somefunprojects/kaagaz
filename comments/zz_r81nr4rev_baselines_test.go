package comments

import (
	"math/rand"
	"testing"

	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// Reviewer (r81n round 4, Opus 5.5): ruling 3 says a comment on removed rows
// is saved, placed and delivered with the diff's lines, those of
// review/bytetext (a lone CR, a CRLF or an LF ends a line). The reference here
// is bytetext itself, not a second copy of the rule.
func r81nr4DiffLine(t *bytetext.Text, off int) int {
	i := 0
	for i+1 < t.Lines() && t.LineStart(i+1) <= off {
		i++
	}
	return i + 1
}

// Every non-empty range of random texts over a, é, CR and LF (lone CR, CRLF,
// CR CR LF, no break at all, a trailing lone CR), including ranges that start
// or end between a CR and its LF: saved and placed lines are bytetext's.
func TestZZR81NR4BaseLinesAreBytetextsEverywhere(t *testing.T) {
	rng := rand.New(rand.NewSource(81))
	pieces := []string{"a", "é", "\r", "\n", "\r\n", "\r\r\n"}
	texts := []string{"abc", "\r", "\n", "\r\n", "\r\r\n", "a\rb", "a\r\nb\r", "\r\r\r"}
	for range 300 {
		s := ""
		for range rng.Intn(9) + 1 {
			s += pieces[rng.Intn(len(pieces))]
		}
		texts = append(texts, s)
	}
	for _, text := range texts {
		bt := bytetext.New([]byte(text))
		b := must(OpenBook(&MemJournal{}, testOptions()))(t)
		must(b.AttachBase("f.txt", "m", text))(t)
		for s := 0; s < len(text); s++ {
			if !onBoundary(text, s) {
				continue
			}
			for e := s + 1; e <= len(text); e++ {
				if !onBoundary(text, e) {
					continue
				}
				want := Lines{r81nr4DiffLine(bt, s), r81nr4DiffLine(bt, e-1)}
				sel := BaseSelection{Base: "m", Label: "HEAD", Text: text, Start: s, End: e}
				v := must(b.AddBase("f.txt", sel, "x", Human))(t)
				if v.Anchor.Lines != want {
					t.Errorf("%q [%d,%d) %q: saved %v, bytetext %v", text, s, e, text[s:e], v.Anchor.Lines, want)
				}
				if v.Status != Current || v.Now != want {
					t.Errorf("%q [%d,%d): placed %s %v, want current %v", text, s, e, v.Status, v.Now, want)
				}
			}
		}
		b.Close()
	}
}

// A comment saved before the fix (its lines counted "\n" only), then the
// base moves by a line appended at the end: the quote is where it was, on the
// diff's same line, the line its box showed. It is reported Moved, from the
// "\n"-only line (delivered as was_lines) to the diff's line, though nothing
// in the review moved.
func TestZZR81NR4OldCommentThenBaseMovesIsNotMoved(t *testing.T) {
	old := "a\rb\nc\n"
	moved := old + "z\n"
	b := must(OpenBook(&MemJournal{}, testOptions()))(t)
	sel := BaseSelection{Base: "m", Label: "HEAD", Text: old, Start: 4, End: 6, Quote: "c\n"}
	v := must(b.AddBase("f.txt", sel, "x", Human))(t)
	b.comments[v.ID].Anchor.Lines = linesOf(rope.FromString(old), sel.Start, sel.End) // saved before ruling 3
	must(b.AttachBase("f.txt", "m2", moved))(t)
	v, _ = b.Get(v.ID)
	if v.Status != Current || v.Now != (Lines{3, 3}) {
		t.Errorf("old comment, base moved by an appended line: %s now %v was %v; want current at 3..3 (the box's line, unchanged in the diff)",
			v.Status, v.Now, v.Anchor.Lines)
	}
}

// Live-file comments keep counting "\n" only (a lone CR is content), in the
// same Book that holds base comments on the same text.
func TestZZR81NR4LiveFileLinesUnchanged(t *testing.T) {
	text := "a\rb\nc\r\nd\n"
	b := must(OpenBook(&MemJournal{}, testOptions()))(t)
	buf := newBuf(text)
	must(b.Attach("f.txt", buf))(t)
	must(b.AddBase("f.txt", BaseSelection{Base: "m", Label: "HEAD", Text: text, Start: 4, End: 7}, "x", Human))(t)
	must(b.AttachBase("f.txt", "m", text))(t)
	v := must(b.Add("f.txt", sel(buf, 4, 7), "y", Human))(t)
	if v.Anchor.Lines != (Lines{2, 2}) || v.Now != (Lines{2, 2}) {
		t.Errorf("live comment on %q: saved %v now %v, want 2..2 (\\n only)", text[4:7], v.Anchor.Lines, v.Now)
	}
}
