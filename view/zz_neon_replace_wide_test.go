package view

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/change"
)

// BIG. On a wide match, Editor.Jump puts the match's start at the left margin
// (fromX - hMargin), then Frame rounds scrollX to the nearest pixel. With any
// real font whose advance is not an integer (e.g. 7.4 px) at a normal 800 px
// pane, rounding scrollX down by <0.5 px leaves aimX[1]-x0 strictly less than
// aimX[1]-aimX[0]-aimX[2], so SeenRange stays false forever and Enter in the
// replace line loops without ever replacing the match.
func TestZZNeonReplaceWideMatchScrollRounding(t *testing.T) {
	q := strings.Repeat("abcdefghij", 30) // 300 chars, wider than the 800 px pane
	// 500 * 7.4 = 3700.0; hMargin = 4 * 7.4 = 29.6; 3700.0 - 29.6 = 3670.4 -> rounds down to 3670.
	text := strings.Repeat("y", 500) + q + " z\n"
	at := strings.Index(text, q)
	x := newHarness(t, text)
	x.ed.Wrap = false
	sh := fakeShaper{W: 7.4}
	fi := port.FrameInfo{Now: time.Now(), Size: port.Point{X: 800, Y: 400}, Scale: 1}
	x.ed.Frame(x.host, fi, &recCanvas{}, sh)

	for range 4 {
		res := x.ed.Replace(x.host, x.doc.Buf.Snapshot().Rev(),
			[]change.Replace{{Start: at, End: at + len(q), Text: "short"}},
			ReplaceOpts{CaretAfter: true, Seen: true})
		if !res.Unseen {
			break
		}
		x.ed.Jump(x.host, at, at+len(q))
		x.ed.Frame(x.host, fi, &recCanvas{}, sh)
		x.ed.Frame(x.host, fi, &recCanvas{}, sh)
	}
	if strings.Contains(x.ed.Text(), q) {
		t.Fatalf("wide match never replaced after 4 jump+frame cycles with charW=7.4 (scrollX=%v aimX=%v SeenRange=%v)",
			x.ed.scrollX, x.ed.aimX, x.ed.SeenRange(at, at+len(q)))
	}
}

// BIG. Editor.Jump to a wide match on a long line (>32 KB) with multi-byte
// UTF-8 sets scrollX = fromX - hMargin, but the piece-layout loop in Frame
// increments e.gen and on try > 0 calls revealX(e.caretX(main.Head)),
// scrolling to the match's end and pushing its start off the left edge.
// After the frame the match's start is not painted, so SeenRange is false
// and Enter in replace refuses to replace it.
func TestZZNeonReplaceWideMatchLongLineUTF8(t *testing.T) {
	q := strings.Repeat("abcdefghij", 30) // 300 chars = 2400 px, wider than 400 px pane
	text := "start " + strings.Repeat("é ", 15000) + q + " end\nnext\n"
	at := strings.Index(text, q)
	x := newHarness(t, text)
	x.ed.Wrap = false
	sh := fakeShaper{W: 8}
	fi := port.FrameInfo{Now: time.Now(), Size: port.Point{X: 400, Y: 300}, Scale: 1}
	x.ed.Frame(x.host, fi, &recCanvas{}, sh)

	x.ed.Jump(x.host, at, at+len(q))
	x.ed.Frame(x.host, fi, &recCanvas{}, sh)
	if !x.ed.SeenRange(at, at+len(q)) {
		t.Fatalf("after Jump + frame on a >32 KB UTF-8 line, wide match is not SeenRange (scrollX=%v aimX=%v)",
			x.ed.scrollX, x.ed.aimX)
	}
}
