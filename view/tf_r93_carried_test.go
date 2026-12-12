package view

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// R93 (front): commenting acts on what the latest frame showed whole,
// whoever made the selection. The tests below carry only the "unseen text
// is never quoted" scenario of reviewer tests R93 retired (they read the
// whose-a-selection-is flag R93 removed). Each names its source.

func r93WideText() string { // rev2WideText of view/zz_rev2seen_origin_test.go (86540c90)
	var b strings.Builder
	for i := range 20 {
		if i == 5 {
			b.WriteString(strings.Repeat("wide ", 200) + "\n")
			continue
		}
		fmt.Fprintf(&b, "line %03d\n", i)
	}
	return b.String()
}

// From TestZZRev2SeenNarrowWrappedRowPastEdgeNotSeen (rev2-tf-seen1
// 86540c90): wrapped rows run past the edge of a pane narrower than four
// cells; bytes right of it were never on the screen.
func TestTFR93CarriedZZRev2SeenNarrowWrappedRowPastEdgeNotSeen(t *testing.T) {
	x := newHarness(t, "abcdefghijklmnop\nsecond\n")
	e := x.ed
	e.Wrap = true
	narrow := func() {
		e.Frame(x.host, port.FrameInfo{Now: time.Now(), Size: port.Point{X: e.textLeft() + 2*testCW, Y: testH}, Scale: 2}, &recCanvas{}, fakeShaper{W: testCW})
	}
	narrow()
	narrow()
	e.Jump(x.host, 2, 4) // "cd": right of the two cells the pane shows
	narrow()
	narrow()
	if e.SeenAsIs(2, 4, true) {
		t.Error("a selection past the right edge of a two-cell pane counts as all seen")
	}
}

// From TestZZRev2SeenAltClickThenEscKeepsJumpPlaced (rev2-tf-seen1
// 86540c90): a line far wider than the view, selected by a jump; a cursor
// added on a line on screen, then esc back to the first: the wide line
// was never all on the screen and is not quoted.
func TestTFR93CarriedZZRev2SeenAltClickThenEscKeepsJumpPlaced(t *testing.T) {
	x := newHarness(t, r93WideText())
	e := x.ed
	x.frame()
	start, end := e.text.LineStart(5), e.text.LineEnd(5)
	e.Jump(x.host, start, end)
	x.frame()
	x.click(2, 2, 1, port.ModAlt)
	x.frame()
	x.do("select.collapse")
	x.frame()
	m := e.Selections().Main()
	if m.From() != start || m.To() != end {
		t.Fatalf("setup: esc did not go back to the jump's range: %+v", m)
	}
	if e.SeenAsIs(m.From(), m.To(), true) {
		t.Error("a line never all on the screen counts as seen after add-cursor then esc")
	}
}

// From TestZZRev2SeenAltClickAddRemoveKeepsJumpPlaced (rev2-tf-seen1
// 86540c90): the same by alt-clicking the added caret away again.
func TestTFR93CarriedZZRev2SeenAltClickAddRemoveKeepsJumpPlaced(t *testing.T) {
	x := newHarness(t, r93WideText())
	e := x.ed
	x.frame()
	start, end := e.text.LineStart(5), e.text.LineEnd(5)
	e.Jump(x.host, start, end)
	x.frame()
	x.click(2, 2, 1, port.ModAlt)
	x.frame()
	x.click(2, 2, 1, port.ModAlt)
	x.frame()
	m := e.Selections().Main()
	if m.From() != start || m.To() != end {
		t.Fatalf("setup: not back to the jump's range: %+v (%s)", m, x.sel())
	}
	if e.SeenAsIs(m.From(), m.To(), true) {
		t.Error("a line never all on the screen counts as seen after adding and removing a caret")
	}
}

// From TestZZRev3SeenAgentGrowsHisSelectionOffScreen (rev3-tf-seen1
// 5f5445ca): his drag over lines 2..4, scrolled far away; an agent puts
// thirty lines inside it; the agent's lines were never painted.
func TestTFR93CarriedZZRev3SeenAgentGrowsHisSelectionOffScreen(t *testing.T) {
	x := newHarness(t, rev3sLines(200))
	e := x.ed
	x.press(2, 1, 1, 0)
	x.dragTo(4, 3)
	x.release()
	x.frame()
	e.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: 150 * e.lineH}})
	x.frame()
	at := e.text.LineStart(3)
	snap := x.doc.Buf.Snapshot()
	cs, _ := change.New(snap.Text().Len(), change.Replace{Start: at, End: at, Text: strings.Repeat("AGENT TEXT NEVER SHOWN\n", 30)})
	if _, err := x.doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	x.frame()
	m := e.Selections().Main()
	if !strings.Contains(e.text.Slice(m.From(), m.To()).String(), "AGENT TEXT") {
		t.Fatalf("setup: the agent's text is not inside the selection: %q", e.text.Slice(m.From(), m.To()).String())
	}
	if e.SeenAsIs(m.From(), m.To(), true) {
		t.Error("thirty lines of an agent's text no frame painted count as seen")
	}
}

// From TestZZRev3SeenBandCoversViewTallPlacedLoops (rev3-tf-seen1
// 5f5445ca): twenty lines inside func F, the view's height, under the
// sticky band, which covers the top row: the selection never counts as
// seen unless a frame painted every one of its lines whole below the band
// (no press loop: ui's refusal of a selection says what to do, never
// "press again").
func TestTFR93CarriedZZRev3SeenBandCoversViewTallPlacedLoops(t *testing.T) {
	x := newSticky(t, stickySrc())
	e := x.ed
	from, to := e.text.LineStart(lnF+10), e.text.LineEnd(lnF+29)
	e.Jump(x.host, from, to)
	x.frame()
	for range 5 {
		if e.SeenAsIs(from, to, true) {
			_, pls := e.PaintedRows()
			for ln := lnF + 10; ln <= lnF+29; ln++ {
				if !slicesContainsLine(pls, ln) {
					t.Fatalf("counted as seen, but line %d was not painted whole (band line %d)", ln, e.stickyLine())
				}
			}
			return
		}
		e.UncoverCaret(x.host)
		x.frame()
		x.frame()
	}
}

func slicesContainsLine(pls []PaintedLine, ln int) bool {
	for _, pl := range pls {
		if pl.Line == ln && pl.R0 <= pl.R1 {
			return true
		}
	}
	return false
}

// From TestZZRev3SeenIMECancelRestoresPlacedAsHis (rev3-tf-seen1
// 5f5445ca): a jump's lines 5..80 with a second cursor; a composition
// types "k" over them and is cancelled, putting the range back: lines no
// frame painted are not quoted.
func TestTFR93CarriedZZRev3SeenIMECancelRestoresPlacedAsHis(t *testing.T) {
	x := newHarness(t, rev3sLines(200))
	e := x.ed
	start, end := e.text.LineStart(5), e.text.LineEnd(80)
	e.Jump(x.host, start, end)
	x.frame()
	e.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: -1e6}})
	x.frame()
	x.setSel(1, selection.Caret(e.text.LineStart(3)), selection.Range{Anchor: start, Head: end})
	x.frame()
	imeStart(x, "k")
	x.frame()
	imeUpdate(t, x, "")
	e.SetMarkedRange(0, 0)
	x.frame()
	m := e.Selections().Main()
	if m.Empty() || !strings.HasPrefix(e.text.Slice(m.From(), m.To()).String(), "line 005") {
		t.Skipf("the cancel did not restore the range as a selection: %s", x.sel())
	}
	if e.SeenAsIs(m.From(), m.To(), true) {
		t.Errorf("%d lines no frame painted whole count as seen after a cancelled composition", strings.Count(e.text.Slice(m.From(), m.To()).String(), "\n"))
	}
}

// From TestZZRevColsFromLineLaidOutMidFrame (rev-tf-cols fa13330a), its
// half R93 keeps: a frame never lays out a line it does not paint for
// bookkeeping (that dropped the painted record every frame under an
// agent's stream, R60a). His select-all scrolled away with an agent
// writing on line 0: no frame is unsettled.
func TestTFR93CarriedZZRevColsFromLineLaidOutMidFrame(t *testing.T) {
	var b strings.Builder
	for i := range 400 {
		fmt.Fprintf(&b, "line %d %s\n", i, strings.Repeat("word ", 30))
	}
	x := newWrapHarness(t, b.String(), 300, 20*21+statusH)
	e := x.ed
	e.SelectRange(x.host, 0, len(b.String()))
	e.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: 21 * 600}})
	x.harness.frame()
	e.unsettled = 0
	for range 10 {
		agentEdit(t, x.harness, 0, 0, "agent words grow line zero ")
		x.harness.frame()
	}
	if e.unsettled != 0 {
		t.Errorf("an agent writing on line 0 with a select-all scrolled away: %d frames laid a row out mid-paint", e.unsettled)
	}
}
