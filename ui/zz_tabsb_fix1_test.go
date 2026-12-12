package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// Fix round 1 attacks (job B). An item the person edited folds and stays
// folded while its lines stay as they were when it folded; any later
// change to them (the person's in the file, or an agent's) opens it.
func TestTabsBFix1EditedFoldStaysUntilItsLinesChange(t *testing.T) {
	for _, who := range []string{"person", "agent"} {
		t.Run(who, func(t *testing.T) {
			r := threeItems(t, -1)
			r.w.setFocus(r.s.h, paneLeft)
			if err := r.s.driver().GoTo("func Zero"); err != nil {
				t.Fatal(err)
			}
			r.s.driver().Type("X")
			r.frames()
			r.caret(0, false)
			r.w.Run(r.s.h, CmdFoldItem)
			r.frames()
			r.want(0, reviewdoc.Unreviewed, true)
			// an edit elsewhere in the file: still folded
			r.w.setFocus(r.s.h, paneLeft)
			if err := r.s.driver().GoTo("func Dist"); err != nil {
				t.Fatal(err)
			}
			r.s.driver().Type("// elsewhere\n")
			r.frames()
			r.want(0, reviewdoc.Unreviewed, true)
			// a change to its own lines: it opens
			doc := r.w.Document()
			bs := doc.Buf.Snapshot()
			at := strings.Index(bs.Text().String(), "Xfunc Zero") + 1
			if at <= 0 {
				t.Fatal("premise: the edit is not in the file")
			}
			if who == "person" {
				if err := r.s.driver().GoTo("Xfunc Zero"); err != nil {
					t.Fatal(err)
				}
				r.s.driver().Type("Y")
			} else {
				cs, err := change.New(bs.Text().Len(), change.Replace{Start: at, End: at, Text: "Agent"})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := doc.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: bs.Rev(), Changes: cs}); err != nil {
					t.Fatal(err)
				}
			}
			r.frames()
			snap := r.w.ReviewComposite()
			if snap.Item(headIndex(snap, r.head(0))).Head.Folded {
				t.Fatalf("a change to a folded item's lines (%s) left it folded:\n%s", who, dump(r.w))
			}
		})
	}
}

// The all key's hint and what it does agree at every mix: none folded,
// some, all, with an edited item folded or open.
func TestTabsBFix1AllHintMatchesTheKeyAtEveryMix(t *testing.T) {
	for mix := range 16 {
		t.Run(fmt.Sprint(mix), func(t *testing.T) {
			r := threeItems(t, -1)
			if mix&8 != 0 { // item 1 edited
				r.w.setFocus(r.s.h, paneLeft)
				if err := r.s.driver().GoTo("// a line"); err != nil {
					t.Fatal(err)
				}
				r.s.driver().Type("E")
				r.frames()
			}
			r.caret(2, false)
			var cs []reviewdoc.ContentID
			for i := range 2 {
				if mix&(1<<i) != 0 {
					cs = append(cs, r.content(i))
				}
			}
			r.w.setFolds(true, cs...)
			if mix&4 != 0 {
				r.w.Run(r.s.h, CmdFoldItem) // the caret's item folded by key: the caret on its head
			}
			r.frames()
			hs := strings.Join(r.w.Hints(), " | ")
			r.w.Run(r.s.h, CmdFoldReviewed)
			r.frames()
			snap, folded := r.w.ReviewComposite(), 0
			for i := range 3 {
				if snap.Item(headIndex(snap, r.head(i))).Head.Folded {
					folded++
				}
			}
			switch {
			case strings.Contains(hs, "fold all") && folded != 3:
				t.Fatalf("hint %q, then %d of 3 folded", hs, folded)
			case strings.Contains(hs, "open all") && folded != 0:
				t.Fatalf("hint %q, then %d of 3 folded", hs, folded)
			case !strings.Contains(hs, " all"):
				t.Fatalf("no all hint: %q", hs)
			}
		})
	}
}

// Find in a results list: a match in a file hidden by a folded group and a
// folded file opens both; stepping on to a match in another folded file
// opens that one; the count names every match, folded or not.
func TestTabsBFix1FindOpensNestedFolds(t *testing.T) {
	r := resultsRig(t)
	r.mbPoint("one") // README, in Docs
	m := r.w.listResults().m
	m.FoldHead(mbID(t, r, "file|a.go"))
	m.FoldHead(mbID(t, r, "file|b.go"))
	m.FoldHead(mbID(t, r, "group|Code"))
	r.frame()
	r.w.Run(r.h, CmdFind)
	r.typeText("Three")
	r.frame()
	if c := r.w.FindCount(); !strings.HasSuffix(c, "of 1") {
		t.Fatalf("count %q: a.go's folded line 7 is the one match", c)
	}
	r.w.Run(r.h, CmdFindNext)
	r.frame()
	r.frame()
	if m.Folded("group|Code") || m.Folded("file|a.go") {
		t.Fatalf("the match's folds stayed: group %v file %v", m.Folded("group|Code"), m.Folded("file|a.go"))
	}
	if !m.Folded("file|b.go") {
		t.Fatal("a fold with no match in it opened")
	}
	r.w.closeInput(r.h, false)
	r.frame()
	r.w.Run(r.h, CmdFind)
	r.w.inp.ed.SelectRange(paneHost{r.h}, 0, len(r.w.inp.ed.Text()))
	r.typeText("Two")
	r.w.Run(r.h, CmdFindNext)
	r.frame()
	r.frame()
	if m.Folded("file|b.go") {
		t.Fatal("stepping to a match in a folded file left it folded")
	}
}

// The chevron: at 360, 520 and 1200 px, normal and large text, its middle
// and 9 px either side and the head's top and bottom pixel rows fold (a
// wrapped head's second row too); it is a hand; it is never the checkbox's
// target nor the checkbox its; a press on it before the frame that
// painted the head's place refuses (the press is the last frame's).
func TestTabsBFix1ChevronAtWidthsAndSizes(t *testing.T) {
	for _, c := range []struct {
		width float32
		zoom  int
	}{{1200, 0}, {520, 0}, {360, 0}, {1200, 6}, {520, 6}, {360, 6}} {
		t.Run(fmt.Sprintf("w%v_z%d", c.width, c.zoom), func(t *testing.T) {
			r := threeItems(t, -1)
			r.s.size.X = c.width
			for range c.zoom {
				s, _ := ParseKey("cmd-=")
				r.w.Event(r.s.h, s)
			}
			r.frames()
			l := r.w.ReviewList()
			l.ScrollToItem(r.head(1))
			r.frames()
			fp, ok := l.ActionPoint(r.head(1), reviewcomp.ActFold)
			mp, okm := l.ActionPoint(r.head(1), reviewcomp.ActMark)
			if !ok || !okm {
				t.Fatalf("no chevron or checkbox:\n%s", dump(r.w))
			}
			rc, _ := l.ItemRect(r.head(1))
			if fp.X >= mp.X {
				t.Fatalf("the chevron (%v) is not left of the checkbox (%v)", fp, mp)
			}
			// the chevron is a hand
			r.w.Event(r.s.h, port.PointerEvent{Kind: port.PointerMove, Pos: reviewPoint(r.w, fp)})
			if r.s.h.cursor != port.CursorPointer {
				t.Fatalf("over the chevron the pointer is %v", r.s.h.cursor)
			}
			for _, p := range []port.Point{{X: fp.X, Y: rc.Min.Y + 1}, {X: fp.X - 9, Y: rc.Max.Y - 1}, {X: fp.X + 9, Y: fp.Y}} {
				r.s.driver().Click(reviewPoint(r.w, p), 1)
				r.frames()
				r.want(1, reviewdoc.Unreviewed, true)
				r.s.driver().Click(reviewPoint(r.w, p), 1) // the chevron again opens it
				r.frames()
				r.want(1, reviewdoc.Unreviewed, false)
			}
			// the checkbox marks, folds nothing; the chevron folds, marks nothing
			r.s.driver().Click(reviewPoint(r.w, mp), 1)
			r.frames()
			if st := r.w.ReviewComposite().Doc.Items[1].State; st == reviewdoc.Unreviewed {
				t.Fatal("the checkbox's press did not mark")
			}
			r.w.codeAction(r.s.h, r.head(1), reviewcomp.ActMark) // take it back
			r.frames()
			r.want(1, reviewdoc.Unreviewed, false)
			// before a frame: the item above folds by key, then a press where
			// the chevron was painted: refused, nothing else folds
			r.caret(0, false)
			r.w.Run(r.s.h, CmdFoldItem)
			r.s.driver().Click(reviewPoint(r.w, fp), 1)
			r.frames()
			snap := r.w.ReviewComposite()
			if !snap.Item(headIndex(snap, r.head(0))).Head.Folded {
				t.Fatal("premise: item 0 not folded")
			}
			if it := r.w.ReviewComposite().Doc.Items[1]; r.w.rv.code.fold[it.Content] || it.State != reviewdoc.Unreviewed {
				t.Fatal("a press before the frame acted on what moved under it")
			}
		})
	}
}

// A head that wraps (a narrow pane, large text): the chevron's target is
// its full height, every row.
func TestTabsBFix1ChevronOnAWrappedHead(t *testing.T) {
	r := threeItems(t, -1)
	r.s.size.X = 360
	for range 8 {
		s, _ := ParseKey("cmd-=")
		r.w.Event(r.s.h, s)
	}
	r.frames()
	l := r.w.ReviewList()
	var wrapped view.ItemID
	for _, p := range l.PaintedItems() {
		if _, ok := l.ActionPoint(p.ID, reviewcomp.ActFold); ok && p.Head && p.Rows > 1 {
			wrapped = p.ID
			break
		}
	}
	if wrapped == 0 {
		t.Skip("no head wraps at this size")
	}
	fp, ok := l.ActionPoint(wrapped, reviewcomp.ActFold)
	rc, _ := l.ItemRect(wrapped)
	if !ok {
		t.Fatal("no chevron on the wrapped head")
	}
	r.s.driver().Click(reviewPoint(r.w, port.Point{X: fp.X, Y: rc.Max.Y - 2}), 1)
	r.frames()
	it := r.w.ReviewComposite().ItemOf(wrapped)
	if it == nil || !r.w.rv.code.fold[it.Content] {
		t.Fatalf("a press on the wrapped head's last row under the chevron did not fold it")
	}
}
