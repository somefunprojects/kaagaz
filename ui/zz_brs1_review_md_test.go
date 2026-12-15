package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

type brs1InvHost struct {
	testHost
	inv   int
	invAt int
}

func (h *brs1InvHost) Invalidate()            { h.inv++ }
func (h *brs1InvHost) InvalidateAt(time.Time) { h.invAt++ }

func makeLongMD(lines, wordsPerLine int, modLine int, modSuffix string) string {
	long := strings.Repeat("word ", wordsPerLine)
	var b strings.Builder
	for i := range lines {
		b.WriteString(long)
		if i == modLine {
			b.WriteString(modSuffix)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func TestZZBRS1_UIOpenComposerOnLongMarkdownStallsOffscreen(t *testing.T) {
	const modLine = 300
	base := makeLongMD(400, 300, -1, "")
	disk := makeLongMD(400, 300, modLine, "changed")
	l, s := chgLoop(t, map[string]string{"doc.md": base}, map[string]string{"doc.md": disk}, "doc.md")
	s.size = port.Point{X: 900, Y: 400}
	s.frame()

	w := l.W
	tab := w.cur
	if tab == nil || !tab.ed.Wrap || !tab.ed.Prose {
		t.Fatalf("premise: expected wrapped prose Markdown tab, got tab=%v wrap=%v prose=%v", tab != nil, tab.ed.Wrap, tab.ed.Prose)
	}

	tv := tab.ed.TextView()
	from, to := tv.Text.LineStart(modLine), tv.Text.LineEnd(modLine)

	ih := &brs1InvHost{}
	w.commentHere(ih, tab, tv, from, to, 0)
	if w.comp == nil {
		t.Fatal("premise: composer did not open")
	}

	// Drive frames as an event-driven host: paint one frame for the open, then
	// keep painting immediately only while the workspace asks for another frame
	// via Invalidate (ignoring delayed InvalidateAt timers such as 6s status notes).
	frames := 0
	for range 30 {
		beforeInv := ih.inv
		w.Frame(ih, port.FrameInfo{Now: time.Now(), Size: s.size, Scale: 2}, &testCanvas{}, testShaper{W: 8})
		frames++
		if ih.inv == beforeInv {
			break
		}
	}

	r, ok := tab.ed.BoxRect(composeKey)
	if !ok || r.Min.Y < 0 || r.Max.Y > s.size.Y {
		t.Fatalf("after %d host-driven frames came to rest (inv=%d, invAt=%d), composer box is at %v (painted=%v): typed text would land unseen",
			frames, ih.inv, ih.invAt, r, ok)
	}
}

func TestZZBRS1_UIStickyShortPaneComposerLocksScroll(t *testing.T) {
	var b strings.Builder
	b.WriteString("package p\n\n")
	for range 5 {
		b.WriteString("// top comment\n")
	}
	b.WriteString("func F() {\n")
	const bodyLine = 8 // first line inside func F (line 7 is "func F() {")
	for range 30 {
		b.WriteString("\tx := 1\n")
	}
	b.WriteString("}\n")
	src := b.String()

	l, s := chgLoop(t, map[string]string{"p.go": src}, map[string]string{"p.go": src}, "p.go")
	s.size = port.Point{X: 900, Y: 300}
	s.frame()

	w := l.W
	tab := w.cur
	tv := tab.ed.TextView()
	from, to := tv.Text.LineStart(bodyLine), tv.Text.LineEnd(bodyLine)

	// Open a multi-line comment composer (8 lines -> composerHeight > viewH - 2*lineH).
	w.openComposer(s.h, tab, tv, from, to, "1\n2\n3\n4\n5\n6\n7\n8", "", 0, -1)
	s.frame()
	s.frame()
	if w.comp == nil {
		t.Fatal("premise: composer did not open")
	}

	yRevealed := tab.ed.ScrollY()
	tab.ed.Event(paneHost{s.h}, port.ScrollEvent{Pos: port.Point{X: 100, Y: 50}, Delta: port.Point{Y: -80}})
	yAfterWheel := tab.ed.ScrollY()
	if yAfterWheel >= yRevealed-10 {
		t.Fatalf("premise: wheel scroll did not move up (was %v, now %v, compH=%v)", yRevealed, yAfterWheel, w.composerHeight())
	}
	s.frame()
	if got := tab.ed.ScrollY(); got > yAfterWheel+0.5 {
		t.Fatalf("scrolling file tab to %v with composer open in Go pane was undone back to %v (compH=%v)", yAfterWheel, got, w.composerHeight())
	}
}
