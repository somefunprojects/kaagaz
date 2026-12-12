package view

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/godecl"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// rev2Async is newSticky with every text parsed off the frame (as a file
// over 96 KB is), a wake to wait on, and the view resting in F's body with
// the band shown.
func rev2Async(t *testing.T) (*harness, func()) {
	t.Helper()
	n := godecl.SyncBytes
	t.Cleanup(func() { godecl.SyncBytes = n })
	godecl.SyncBytes = 64
	x := newSticky(t, stickySrc())
	wake := make(chan struct{}, 1)
	x.ed.SetWake(func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	})
	settle := func() { // frames until the current revision's parse has landed, then one more
		for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
			x.frame()
			if x.ed.Doc.decls.Ready(uint64(x.ed.rev)) {
				break
			}
			select {
			case <-wake:
			case <-time.After(10 * time.Millisecond):
			}
		}
		x.frame()
	}
	x.top(lnF+12, 0)
	settle()
	if !x.ed.band.ok || x.ed.band.line != lnF {
		t.Fatalf("no band on F (band %+v)", x.ed.band.ok)
	}
	return x, settle
}

// caretUnderBand reports where the main caret's row is when it is (partly)
// under the band the latest frame painted.
func (x *harness) caretUnderBand() (float32, bool) {
	l, r, _ := x.ed.caretPos(x.ed.sel.Main().Head)
	top := x.ed.rowTop(l, r)
	return top, x.ed.band.ok && top < x.ed.bandBottom()-0.5 && top+x.ed.lineH > 0
}

// Promise 3 on the async path: a Jump to the covered row's line in the
// frame after any edit (an agent writing elsewhere in a big file) finds no
// band (parse pending), so JumpScroll counts the row as in view and does
// not scroll; the parse lands and the band covers the jump's target.
func TestRev2StickyAsyncJumpLandsUnderBand(t *testing.T) {
	x, settle := rev2Async(t)
	end := x.ed.text.Len()
	if _, err := x.ed.AgentReplace(end, end, "// agent\n"); err != nil { // far below the view
		t.Fatal(err)
	}
	off := x.ed.text.LineStart(lnF + 12) // the covered row's line
	x.ed.Jump(x.host, off, off)
	settle()
	if top, under := x.caretUnderBand(); under {
		t.Fatalf("the jump's target is at y %v, under the band (to %v)", top, x.ed.bandBottom())
	}
}

// Promise 2 ("comment box"): the box's own line under the band. The person
// opened a box on a line in F's body, scrolled down a little, and types in
// the box: revealComposer asks RevealBox, and showBox puts the box's line
// as the top row ("the last row of the box's line stays in view") - the
// row the band covers. The band then shows F's head where the commented
// line should be.
func TestRev2StickyRevealBoxPutsItsLineUnderBand(t *testing.T) {
	x := newSticky(t, stickySrc())
	const line = lnF + 20
	setBoxes(x, nil, testBox{"c", line, 60})
	x.frame()
	x.top(line+3, 0) // the box's line and the box scrolled out above
	x.ed.RevealBox("c")
	x.frame()
	x.frame()
	top := x.ed.lineTop(line)
	if x.ed.band.ok && top < x.ed.bandBottom()-0.5 {
		t.Fatalf("after RevealBox the box's line %d is at y %v, under the band (to %v, pinning line %d)", line, top, x.ed.bandBottom(), x.ed.band.line)
	}
}

// Promise 3 / R84: "the person's own edit does not [refuse]". The person
// typed on F's head line; an agent wrote somewhere else (far below); the
// person clicks the band before the next frame. bandJump sees "others"
// in the entries since the frame and then compares the line's text with
// the painted text, which the person's own edit changed: "press again".
// Edits elsewhere never refuse (R84), the person's own never refuse.
func TestRev2StickyOwnEditPlusAgentElsewhereRefuses(t *testing.T) {
	src := stickySrc()
	x := newSticky(t, src)
	at := strings.Index(src, headF) + len(headF)
	x.setSel(0, selection.Caret(at))
	x.top(lnF+10, 0)
	if !x.ed.band.ok || x.ed.band.line != lnF {
		t.Fatal("no band on F")
	}
	x.typ("x")
	end := x.ed.text.Len()
	if _, err := x.ed.AgentReplace(end, end, "// agent\n"); err != nil {
		t.Fatal(err)
	}
	x.click2(x.bandAt(1))
	if strings.Contains(x.ed.Message(), "press again") {
		t.Fatalf("own edit on the band's line + an agent's edit elsewhere refused the jump: %q", x.ed.Message())
	}
	x.wantSel(strconv.Itoa(strings.Index(src, headF)))
}
