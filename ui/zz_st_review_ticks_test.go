package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

type stTick struct {
	y   float32
	c   port.Color
	ctl string
}

func stReviewTicks(t *testing.T, s *surface) []stTick {
	t.Helper()
	rv := s.w.reviewRect()
	l := s.w.ReviewList()
	rec := newLaneRecCanvas(&testCanvas{}, port.R(0, 0, rv.Dx(), rv.Dy()))
	l.Frame(s.h, port.FrameInfo{Now: time.Now(), Size: port.Point{X: rv.Dx(), Y: rv.Dy()}, Scale: 2}, rec, testShaper{W: 8})
	var out []stTick
	for _, f := range rec.fills {
		if strings.HasPrefix(f.ctl, "tick-") {
			out = append(out, stTick{y: f.r.Min.Y, c: f.c, ctl: f.ctl})
		}
	}
	return out
}

func stSettleReview(t *testing.T, s *surface) {
	t.Helper()
	s.settle()
	for range 40 {
		s.frame()
		if !s.w.ReviewList().LaneSettling() {
			break
		}
	}
}

func stSetupReviewFile(t *testing.T, base, work string) (*Loop, *surface) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	// Add a second file z.go so the review list is always taller than the viewport
	// and paints its scrollbar lane.
	zBase := "package p\n"
	zWork := "package p\n" + strings.Repeat("// filler\n", 40)
	commit, err := NewScratchWorkspace(root, map[string]string{Sample: base, "z.go": zBase})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, Sample), []byte(work), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "z.go"), []byte(zWork), 0o644); err != nil {
		t.Fatal(err)
	}
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Base: commit, Open: Sample, Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if b, ok := l.W.cfg.Marks.(reviewdoc.Behind); ok {
			b.Flush(10 * time.Second)
		}
		l.Close()
	})
	s := newSurface(t, l.W)
	s.size = port.Point{X: 1100, Y: 300}
	s.w.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()
	s.until("review loaded", func() bool {
		return s.w.CodeView() && len(s.w.ReviewItems()) >= 2 && !s.w.Busy()
	})
	stSettleReview(t, s)
	if !visible(s.w.reviewRect()) {
		t.Fatalf("premise: review pane not visible")
	}
	return l, s
}

func stEditDoc(t *testing.T, doc *view.Document, edits ...change.Replace) {
	t.Helper()
	sn := doc.Buf.Snapshot()
	cs, err := change.New(sn.Text().Len(), edits...)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := doc.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: sn.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
}

func stAddComment(t *testing.T, l *Loop, line0, line1 int, body string) comments.ID {
	t.Helper()
	snap := l.W.cur.doc.Buf.Snapshot()
	text := snap.Text()
	a := text.LineStart(line0)
	b := text.LineEnd(line1)
	c, err := l.Book.Add(Sample, comments.Selection{
		Rev:   uint64(snap.Rev()),
		Start: a,
		End:   b,
		Quote: text.Slice(a, b).String(),
	}, body, comments.Human)
	if err != nil {
		t.Fatal(err)
	}
	l.W.bookVer.Add(1)
	return c.ID
}

// BIG: orphaned comments in marksOf (ui/codeview.go:1513-1519) use a fixed
// 1-based line number rather than moving with the text. Typing clear of the
// window moves the excerpt's window past the orphaned line while keepTicks
// keeps the stale comment tick.
func TestZZSTReviewOrphanedCommentMovesWrongInLane(t *testing.T) {
	var base, work strings.Builder
	for i := range 80 {
		line := fmt.Sprintf("line-%02d-unchanged-padding-text\n", i)
		base.WriteString(line)
		if i == 50 {
			work.WriteString("changed-line-50\n")
		} else {
			work.WriteString(line)
		}
	}
	l, s := stSetupReviewFile(t, base.String(), work.String())
	// Comment on line 48 (inside excerpt window 47..53 around line 50).
	stAddComment(t, l, 48, 48, "will orphan")
	stSettleReview(t, s)

	// Delete line 48's text so the comment becomes orphaned at fixed line 49 (0-based 48).
	txt := s.w.cur.doc.Buf.Snapshot().Text()
	stEditDoc(t, s.w.cur.doc, change.Replace{Start: txt.LineStart(48), End: txt.LineStart(49), Text: ""})
	stSettleReview(t, s)

	// Insert 10 newlines at line 0 (clear of the excerpt window): the window
	// moves down past fixed line 49, so the orphaned comment leaves the window.
	stEditDoc(t, s.w.cur.doc, change.Replace{Start: 0, End: 0, Text: strings.Repeat("\n", 10)})
	stSettleReview(t, s)
	kept := stReviewTicks(t, s)

	// Force LaneKey change so laneTicks re-asks every item without keepTicks.
	l.W.bookVer.Add(1)
	stSettleReview(t, s)
	asked := stReviewTicks(t, s)

	if len(asked) == 0 {
		t.Fatalf("premise: no ticks painted")
	}
	if !slices.Equal(kept, asked) {
		t.Fatalf("kept ticks differ from asked after typing clear of window with orphaned comment:\nkept  %v\nasked %v", kept, asked)
	}
}

// BIG: Snapshot.Home (ui/mbuf/mbuf.go:311, ui/codeview.go:1429) assigns a
// comment to the excerpt whose focus is nearest. An edit clear of excerpt 2's
// window can shift a spanning comment out of excerpt 1 so excerpt 2 becomes
// Home, yet keepTicks on excerpt 2 keeps 0 comment ticks.
func TestZZSTReviewTwoExcerptsHomeSwitchesOnClearEdit(t *testing.T) {
	var base, work strings.Builder
	for i := range 90 {
		line := fmt.Sprintf("line-%02d-unchanged-padding-text\n", i)
		base.WriteString(line)
		switch i {
		case 10:
			work.WriteString("changed-hunk-one\n")
		case 23:
			work.WriteString("changed-hunk-two\n")
		default:
			work.WriteString(line)
		}
	}
	l, s := stSetupReviewFile(t, base.String(), work.String())
	// Comment spanning lines 12..20: overlaps excerpt 1 (window 7..13, focus 10, dist 2)
	// and excerpt 2 (window 20..26, focus 23, dist 3) -> excerpt 1 is Home.
	stAddComment(t, l, 12, 20, "spans gap")
	stSettleReview(t, s)

	// Insert 6 newlines at line 11 (inside excerpt 1, clear of excerpt 2's window 20..26):
	// comment moves to 18..26 (out of excerpt 1's 7..13, into excerpt 2's 26..32),
	// so Snapshot.Home switches to excerpt 2.
	ls11 := s.w.cur.doc.Buf.Snapshot().Text().LineStart(11)
	stEditDoc(t, s.w.cur.doc, change.Replace{Start: ls11, End: ls11, Text: strings.Repeat("\n", 6)})
	stSettleReview(t, s)
	kept := stReviewTicks(t, s)

	l.W.bookVer.Add(1)
	stSettleReview(t, s)
	asked := stReviewTicks(t, s)

	if len(asked) == 0 {
		t.Fatalf("premise: no ticks painted")
	}
	if !slices.Equal(kept, asked) {
		t.Fatalf("kept ticks differ from asked after Home switched excerpts:\nkept  %v\nasked %v", kept, asked)
	}
}

// BIG: a Sent comment spanning across a window's top edge changes its status
// (Current -> Changed) and tick color (You -> NeedsYou) when edited outside
// the window (ui/codeview.go:1540-1548), which keepTicks misses.
func TestZZSTReviewCrossEdgeSentCommentColorChanges(t *testing.T) {
	var base, work strings.Builder
	for i := range 80 {
		line := fmt.Sprintf("line-%02d-unchanged-padding-text\n", i)
		base.WriteString(line)
		if i == 50 {
			work.WriteString("changed-line-50\n")
		} else {
			work.WriteString(line)
		}
	}
	l, s := stSetupReviewFile(t, base.String(), work.String())
	// Sent comment spanning lines 40..49 (window is 47..53): starts outside window, ends inside.
	stAddComment(t, l, 40, 49, "sent comment")
	if _, err := l.Book.Seal(comments.SealOptions{}); err != nil {
		t.Fatal(err)
	}
	l.W.bookVer.Add(1)
	stSettleReview(t, s)

	// Edit line 40 (well clear of window 47..53): invalidates comment quote -> status Changed (NeedsYou color).
	ls40 := s.w.cur.doc.Buf.Snapshot().Text().LineStart(40)
	stEditDoc(t, s.w.cur.doc, change.Replace{Start: ls40, End: ls40 + 4, Text: "EDIT"})
	stSettleReview(t, s)
	kept := stReviewTicks(t, s)

	l.W.bookVer.Add(1)
	stSettleReview(t, s)
	asked := stReviewTicks(t, s)

	if len(asked) == 0 {
		t.Fatalf("premise: no ticks painted")
	}
	if !slices.Equal(kept, asked) {
		t.Fatalf("kept ticks have stale comment color after edit outside window:\nkept  %v\nasked %v", kept, asked)
	}
}
