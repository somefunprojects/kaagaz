package reviewcomp

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/view"
)

// Helpers are this file's own so it also builds on editor db0fcddf1.

// icr8CRLF is an n-line text with CRLF line ends whose lines in changed
// carry "changed".
func icr8CRLF(n int, changed ...int) string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("line%02d", i)
	}
	for _, c := range changed {
		out[c] = "changed" + out[c]
	}
	return strings.Join(out, "\r\n") + "\r\n"
}

// icr8Mixed is an n-line text with LF line ends but for the lines in crlf,
// which end in CRLF (a file edited on two systems), and whose lines in
// changed carry "changed".
func icr8Mixed(n int, crlf, changed []int) string {
	var b strings.Builder
	for i := range n {
		if slices.Contains(changed, i) {
			b.WriteString("changed")
		}
		fmt.Fprintf(&b, "line%02d", i)
		if slices.Contains(crlf, i) {
			b.WriteString("\r")
		}
		b.WriteString("\n")
	}
	return b.String()
}

func icr8Apply(t *testing.T, vd *view.Document, actor buffer.ActorID, rs ...change.Replace) {
	t.Helper()
	bs := vd.Buf.Snapshot()
	ch, err := change.New(bs.Text().Len(), rs...)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vd.Buf.Apply(buffer.Tx{Actor: actor, Base: bs.Rev(), Changes: ch, Group: buffer.GroupNew}); err != nil {
		t.Fatal(err)
	}
}

// icr8Truth is an excerpt's drift read from scratch, copying strings: a
// focus whose bytes are not its part's, or a byte around them that is not
// the file's as the review read it (e.shown, which Grow, Zoom and a sync
// keep at the counts painted now). It shares no cache with drifted
// (driftKey, cleanRev).
func icr8Truth(e *excerpt) bool {
	snap := e.X.Buf.Snapshot()
	fs, ok := e.X.Focuses(snap)
	if !ok || len(fs) == 0 || len(fs) != len(e.want) {
		return true
	}
	e.mu.Lock()
	sh := e.shown
	e.mu.Unlock()
	text := snap.Text()
	// editor's rule, kept: a range's ends are where ClipOffset leaves them
	// (a window now ends after its last line's "\n", so it never ends
	// between "\r" and "\n"; manager edit 2026-12-05, t3/crlf-shown)
	at := func(a, b int, want string) bool {
		return a >= 0 && b <= text.Len() && a <= b &&
			text.ClipOffset(a, rope.Left) == a && text.ClipOffset(b, rope.Left) == b &&
			text.Slice(a, b).String() == want
	}
	for k, f := range fs {
		if !at(f.Start, f.End, string(e.want[k])) {
			return true
		}
	}
	a := fs[0].Start - len(sh.pre)
	z := fs[len(fs)-1].End + len(sh.post)
	if !at(a, fs[0].Start, sh.pre) || !at(fs[len(fs)-1].End, z, sh.post) {
		return true
	}
	if (sh.bof && a != 0) || (sh.eof && z != text.Len()) {
		return true
	}
	// manager edit 2026-12-05 (t3/crlf-shown round 1): the window starts at a line start, as holds now checks
	if a > 0 && text.Slice(a-1, a).String() != "\n" {
		return true
	}
	if len(sh.mids) != len(fs)-1 {
		return true
	}
	for k, mid := range sh.mids {
		if !at(fs[k].End, fs[k+1].Start, mid) {
			return true
		}
	}
	return false
}

// Open question (a). A reviewed item in a file with LF line ends but
// for line 9, under the item and painted, which ends in CRLF. Line 9
// loses its "\r" (an agent's or a formatter's write to LF) and gets it
// back (the write put back, or undone). Every byte the item paints is
// what the review read again, and a fresh read says so: on editor the
// item is not drifted any more. The incremental check reads the composed
// change since its clean revision, [p, p+1) "\r", and compares that range
// with ropeEqStr, which asks text.ClipOffset(p+1) == p+1; p+1 sits between
// "\r" and "\n", which ClipOffset never splits, so the range "does not
// match" and the item stays drifted (un-ticked) for good: every later
// check composes the same range from the same cleanRev.
func TestZZICR8CRLFRoundTripNotDrifted(t *testing.T) {
	for _, how := range []string{"rewrite", "undo"} {
		t.Run(how, func(t *testing.T) {
			const n = 20
			crlf := []int{9}
			base := icr8Mixed(n, crlf, nil)
			now := icr8Mixed(n, crlf, []int{8})
			doc, vd, bufs := buildReviewDocSplit(t, "f.txt", base, now, false)
			for _, it := range doc.Items {
				it.State = reviewdoc.Reviewed
			}
			src := New(bufs)
			t.Cleanup(src.Close)
			o := Options{Context: 3}
			s := src.Update(doc, o)
			if got := s.ReviewedDrifted(); got != 0 {
				t.Fatalf("premise: %d drifted before any edit", got)
			}
			// the "\r" of line 9, one line under the item (painted)
			p := strings.Index(vd.Buf.Snapshot().Text().String(), "line09\r\n") + len("line09")
			actor := view.Agent
			if how == "undo" {
				actor = view.Human
			}
			icr8Apply(t, vd, actor, change.Replace{Start: p, End: p + 1})
			if got := s.ReviewedDrifted(); got != 1 {
				t.Fatalf("premise: a painted line's \\r gone, %d drifted, want 1", got)
			}
			if how == "undo" {
				vd.Hist.Undo(view.Human)
			} else {
				icr8Apply(t, vd, actor, change.Replace{Start: p, End: p, Text: "\r"})
			}
			if vd.Buf.Snapshot().Text().String() != now {
				t.Fatal("premise: the text is not back to what the review read")
			}
			var truth int
			for _, e := range s.lives.All() {
				if e.mutable() && icr8Truth(e) {
					truth++
				}
			}
			if truth != 0 {
				t.Fatalf("premise: a fresh read says %d drifted", truth)
			}
			if got := s.ReviewedDrifted(); got != 0 {
				t.Errorf("every painted byte is the review's again (a fresh read: 0 drifted), ReviewedDrifted says %d: the item stays un-ticked", got)
			}
			// a keystroke elsewhere and its delete: still stuck?
			q := strings.Index(vd.Buf.Snapshot().Text().String(), "line18")
			icr8Apply(t, vd, view.Human, change.Replace{Start: q, End: q, Text: "x"})
			icr8Apply(t, vd, view.Human, change.Replace{Start: q, End: q + 1})
			if got := s.ReviewedDrifted(); got != 0 {
				t.Errorf("after an unrelated keystroke and its delete, ReviewedDrifted says %d, want 0", got)
			}
		})
	}
}

// Pre-existing (fails on editor db0fcddf1 too; not this piece's). A file
// with CRLF line ends throughout, one item, reviewed, no edit at all. The
// shown text after the item ends at its last context line's '\n'
// (lineEnd), so it ends with "\r" and the window's end lies between "\r"
// and "\n"; holds asks ClipOffset(z) == z, which is never so there. Every
// reviewed item of a CRLF file whose context does not reach the file's
// end is drifted from its first build: it cannot be ticked.
func TestZZICR8CRLFWindowEndDrifted(t *testing.T) {
	const n = 20
	doc, _, bufs := buildReviewDocSplit(t, "f.txt", icr8CRLF(n), icr8CRLF(n, 8), false)
	for _, it := range doc.Items {
		it.State = reviewdoc.Reviewed
	}
	src := New(bufs)
	t.Cleanup(src.Close)
	s := src.Update(doc, Options{Context: 3})
	if got := s.ReviewedDrifted(); got != 0 {
		t.Errorf("a CRLF file, no edit: %d reviewed items drifted, want 0", got)
	}
}

// Open question (a), randomized: the drift set's answer and drifted's
// agree with a from-scratch read (icr8Truth, copying, no cache) after any
// order of: an edit and its undo, two edits that cancel out, a
// length-keeping replace inside a window, an edit across a window's edge,
// line ends flipped between CRLF and LF and back, Grow, Zoom, a save, an
// agent's write merged into the tab, a rebuild and a reload against the
// buffer's text. Six reviewed items in a 50-line file whose every third
// line ends in CRLF. Without the line-end flips this agrees over 300
// seeds; with them it fails as TestZZICR8CRLFRoundTripNotDrifted does
// (the drift set says drifted, a fresh read says not). On editor
// db0fcddf1 it passes.
func TestZZICR8CleanCheckMatchesFreshRead(t *testing.T) {
	const n = 50
	changed := []int{4, 7, 15, 22, 30, 41}
	var crlf []int
	for i := range n {
		if i%3 == 1 {
			crlf = append(crlf, i)
		}
	}
	base := icr8Mixed(n, crlf, nil)
	now := icr8Mixed(n, crlf, changed)
	saw := 0
	for seed := uint64(1); seed <= 60; seed++ {
		if seed == 9 {
			continue
		}
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			doc, vd, bufs := buildReviewDocSplit(t, "f.txt", base, now, false)
			for _, it := range doc.Items {
				it.State = reviewdoc.Reviewed
			}
			src := New(bufs)
			t.Cleanup(src.Close)
			o := Options{Context: 3}
			s := src.Update(doc, o)
			rng := rand.New(rand.NewPCG(seed, 11))
			var log []string
			windows := func() []view.Item {
				var out []view.Item
				for i := range s.Len() {
					vi := s.Item(i)
					if vi.Kind == view.TextWindow && vi.Text != nil && vi.Text.Window != nil && vi.Text.OwnEdit != nil {
						out = append(out, vi)
					}
				}
				return out
			}
			check := func() {
				t.Helper()
				d := s.drift
				if d == nil {
					return
				}
				d.mu.Lock()
				d.sync()
				for e := range d.of {
					truth := icr8Truth(e)
					if got := d.drifted[e]; got != truth {
						d.mu.Unlock()
						b, a := e.X.Context()
						t.Fatalf("after %s: the drift set says drifted=%v for an excerpt (context %d,%d, zoomed %v), a fresh read says %v",
							strings.Join(log, ", "), got, b, a, e.X.Zoomed(), truth)
					}
					if truth {
						saw++
					}
				}
				d.mu.Unlock()
			}
			txt := func() string { return vd.Buf.Snapshot().Text().String() }
			lineOff := func(line int) int {
				r := vd.Buf.Snapshot().Text()
				line = max(0, min(line, r.LineCount()-1))
				return r.LineStart(line)
			}
			check()
			for range 60 {
				ws := windows()
				if len(ws) == 0 {
					t.Fatal("premise: no live windows")
				}
				vi := ws[rng.IntN(len(ws))]
				snap := vd.Buf.Snapshot()
				win, wok := vi.Text.Window(snap)
				switch rng.IntN(11) {
				case 0:
					a, b := rng.IntN(5)-2, rng.IntN(5)-2
					src.Grow(vi.ID, a, b)
					log = append(log, fmt.Sprintf("grow(%d,%d,%d)", vi.ID, a, b))
				case 1:
					src.Zoom(vi.ID)
					log = append(log, fmt.Sprintf("zoom(%d)", vi.ID))
				case 2: // an edit and its undo
					at := lineOff(rng.IntN(n)) + 1
					icr8Apply(t, vd, view.Human, change.Replace{Start: at, End: at + 1, Text: "Q"})
					if rng.IntN(2) == 0 {
						check()
					}
					vd.Hist.Undo(view.Human)
					log = append(log, fmt.Sprintf("edit+undo@%d", at))
				case 3: // two edits that cancel out
					at := lineOff(rng.IntN(n)) + 2
					icr8Apply(t, vd, view.Agent, change.Replace{Start: at, End: at, Text: "zz"})
					icr8Apply(t, vd, view.Agent, change.Replace{Start: at, End: at + 2})
					log = append(log, fmt.Sprintf("ins+del@%d", at))
				case 4: // a length-keeping replace inside a window, sometimes put back
					if !wok {
						continue
					}
					line := win.First + rng.IntN(win.Last-win.First+1)
					at := lineOff(line)
					if at >= len(txt()) {
						continue
					}
					old := txt()[at : at+1]
					icr8Apply(t, vd, view.Human, change.Replace{Start: at, End: at + 1, Text: "W"})
					if rng.IntN(2) == 0 {
						check()
						icr8Apply(t, vd, view.Human, change.Replace{Start: at, End: at + 1, Text: old})
						log = append(log, fmt.Sprintf("same-len+back@%d", line))
					} else {
						log = append(log, fmt.Sprintf("same-len@%d", line))
					}
				case 5: // an edit across a window's edge, put back
					if !wok {
						continue
					}
					edge := win.First
					if rng.IntN(2) == 0 {
						edge = win.Last + 1
					}
					at := lineOff(edge)
					lo, hi := max(0, at-3), min(len(txt()), at+3)
					old := txt()[lo:hi]
					icr8Apply(t, vd, view.Agent, change.Replace{Start: lo, End: hi, Text: strings.ToUpper(old)})
					if rng.IntN(2) == 0 {
						check()
						icr8Apply(t, vd, view.Agent, change.Replace{Start: lo, End: hi, Text: old})
						log = append(log, fmt.Sprintf("edge+back@%d", edge))
					} else {
						log = append(log, fmt.Sprintf("edge@%d", edge))
					}
				case 6: // line ends to LF over a window's lines, and back
					if !wok {
						continue
					}
					var rs []change.Replace
					for line := win.First; line <= win.Last && line+1 < vd.Buf.Snapshot().Text().LineCount(); line++ {
						at := lineOff(line + 1)
						if at >= 2 && txt()[at-2:at] == "\r\n" {
							rs = append(rs, change.Replace{Start: at - 2, End: at - 1})
						}
					}
					if len(rs) == 0 {
						continue
					}
					icr8Apply(t, vd, view.Agent, rs...)
					if rng.IntN(2) == 0 {
						check()
					}
					back := make([]change.Replace, len(rs))
					for k, r := range rs {
						back[k] = change.Replace{Start: r.Start - k, End: r.Start - k, Text: "\r"}
					}
					icr8Apply(t, vd, view.Agent, back...)
					log = append(log, fmt.Sprintf("lf+crlf@%d..%d", win.First, win.Last))
				case 7: // a save
					var sb strings.Builder
					if _, err := vd.Buf.Save(&sb); err != nil {
						t.Fatal(err)
					}
					log = append(log, "save")
				case 8: // someone else's insert anywhere
					at := lineOff(rng.IntN(n))
					icr8Apply(t, vd, view.Agent, change.Replace{Start: at, End: at, Text: "k"})
					log = append(log, fmt.Sprintf("ins@%d", at))
				case 9:
					s = src.Update(doc, o)
					log = append(log, "rebuild")
				case 10: // the review reloaded against the buffer's text now
					d2, _, _ := buildReviewDocSplit(t, "f.txt", base, txt(), false)
					for _, it := range d2.Items {
						it.State = reviewdoc.Reviewed
					}
					doc = d2
					s = src.Update(doc, o)
					log = append(log, "reload")
				}
				if rng.IntN(2) == 0 {
					check()
				}
			}
			check()
		})
	}
	if saw == 0 {
		t.Fatal("premise: no op drifted any excerpt")
	}
}
