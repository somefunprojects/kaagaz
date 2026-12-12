package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// R82 attacked: events while switching, sizes and widths, many tabs, a
// host opening many files, and R84 with two tabs open.

func (s *surface) key(spec string) {
	s.t.Helper()
	k, ok := ParseKey(spec)
	if !ok {
		s.t.Fatalf("bad key %q", spec)
	}
	s.w.Event(s.h, k)
	checkSides(s, "key "+spec)
}

func (s *surface) typeText(text string) {
	a, b := s.w.TextInput().Selection()
	s.w.TextInput().ReplaceText(a, b, text)
}

// A key, typing, a paste and an undo right after a switch (before any
// frame) go to the tab shown, never the one left.
func TestTabsAttackInputAfterSwitch(t *testing.T) {
	w, s := newTabs(t, "a.go", "b.go")
	a := w.cur
	s.typeText("A")
	s.frame()
	b := s.open("b.go")
	s.typeText("B")
	s.frame()
	p, _ := s.tabPiece("a.go")
	s.click(s.at(p.Name), 1) // no frame after it
	s.typeText("x")
	if !strings.HasPrefix(a.ed.Text(), "Ax") || strings.Contains(b.ed.Text(), "x") {
		t.Fatalf("typed after the switch: a %q b %q", a.ed.Text()[:4], b.ed.Text()[:4])
	}
	s.frame()
	s.key("cmd-Z")
	s.frame()
	s.key("cmd-Z")
	s.settle()
	if !strings.HasPrefix(b.ed.Text(), "B") {
		t.Fatalf("cmd-Z in a.go undid b.go's edit: %q", b.ed.Text())
	}
	w.Event(s.h, port.ScrollEvent{Pos: s.at(p.Name), Delta: port.Point{Y: 40}})
	w.Event(s.h, port.FocusEvent{})
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()
	if w.cur != a || w.Focus() != "file" {
		t.Fatalf("after a wheel on the strip and a focus loss: %s, keys in %s", w.cur.path, w.Focus())
	}
}

// A drag begun in the code and released over the strip selects, switches
// nothing; a press on the strip during a pending open supersedes it.
func TestTabsAttackDragIntoStrip(t *testing.T) {
	w, s := newTabs(t, "a.go", "b.go")
	s.open("b.go")
	b := w.cur
	from := port.Point{X: w.fileRect().Min.X + 80, Y: w.fileRect().Min.Y + 30}
	p, _ := s.tabPiece("a.go")
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: from, Clicks: 1})
	w.Event(s.h, port.PointerEvent{Kind: port.PointerDrag, Pos: s.at(p.Name)})
	w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: s.at(p.Name)})
	s.settle()
	if w.cur != b {
		t.Fatalf("a drag released on a.go's tab showed %s", w.cur.path)
	}
}

// An agent writes the file of a tab not shown, and the shown one, while
// the person switches: each tab shows its own file's text, nothing lost.
func TestTabsAttackAgentEditsWhileSwitching(t *testing.T) {
	w, s, top := newCrumbs(t, true, "", "a.go", "a.go", "b.go")
	a := w.cur
	b := s.open("b.go")
	b.ed.ReplaceText(0, 0, "mine ")
	for i := range 6 {
		os.WriteFile(filepath.Join(top, "a.go"), []byte(fmt.Sprintf("agent %d\ntwo\n", i)), 0o644)
		s.pressTab([]string{"a.go", "b.go"}[i%2], false)
		time.Sleep(30 * time.Millisecond)
		s.settle()
	}
	deadline := time.Now().Add(5 * time.Second)
	for !strings.HasPrefix(a.ed.Text(), "agent 5") && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		s.settle()
	}
	if !strings.HasPrefix(a.ed.Text(), "agent 5") || !strings.HasPrefix(b.ed.Text(), "mine one") {
		t.Fatalf("a %q, b %q", a.ed.Text(), b.ed.Text())
	}
	if p, _ := s.tabPiece("b.go"); !w.lay.strips[0].tabSpecs[p.Of].Unsaved {
		t.Fatal("b.go's dot went")
	}
}

// At sizes 14, 24 and 32 and narrow widths the strip, the header and the
// code never overlap; the current tab is drawn; a non-ASCII name is cut
// whole.
func TestTabsAttackSizesAndWidths(t *testing.T) {
	names := []string{"a.go", "日本語のファイル名.go", "naïve_🙂_file.go", "d/x.go"}
	w, s := newTabs(t, names...)
	for _, n := range names[1:] {
		s.open(n)
	}
	w.cur.ed.ReplaceText(0, 0, "x")
	for _, size := range []float32{14, 24, 32} {
		w.codeSize = size
		for _, width := range []float32{1600, 800, 400, 240} {
			s.size.X = width
			for _, n := range names {
				w.Open(s.h, n, nil)
				s.settle()
				if w.lay.strips[0].tabs.Max.Y > w.fileTitleRect().Min.Y || w.fileTitleRect().Max.Y > w.fileRect().Min.Y {
					t.Fatalf("size %v width %v: strip %v header %v file %v overlap", size, width, w.lay.strips[0].tabs, w.fileTitleRect(), w.fileRect())
				}
				if w.lay.strips[0].tabs.Dy() != w.th.Space.ItemHead && w.fileRect().Dy() > 2*w.th.Space.ItemHead {
					t.Fatalf("size %v: strip %v high, the token is %v", size, w.lay.strips[0].tabs.Dy(), w.th.Space.ItemHead)
				}
				p, ok := s.tabPiece(n)
				if !ok {
					t.Fatalf("size %v width %v: %s's tab not shown", size, width, n)
				}
				for _, r := range p.Name.Text {
					if r == '�' {
						t.Fatalf("a cut name holds a broken character: %q", p.Name.Text)
					}
				}
			}
		}
	}
}

// Fifty files opened by a host, each by its own request, in order: fifty
// tabs in that order, the last shown; closing them all from the right
// leaves the first.
func TestTabsAttackHostOpensMany(t *testing.T) {
	var names []string
	for i := range 50 {
		names = append(names, fmt.Sprintf("p%02d/f.go", i))
	}
	w, s := newTabs(t, names...)
	for _, n := range names[1:] {
		if err := w.Open(s.h, n, nil); err != nil {
			t.Fatal(err)
		}
	}
	s.settle()
	if got := s.tabOrder(); got != strings.Join(names, " ") || w.cur.path != names[49] {
		t.Fatalf("tabs %q, shown %s", got, w.cur.path)
	}
	if p, ok := s.tabPiece(names[49]); !ok || !strings.Contains(p.Name.Text, "49") {
		t.Fatalf("the shown tab says %q", p.Name.Text)
	}
	for range 49 {
		s.key("cmd-W")
		s.settle()
	}
	if len(w.strip()) != 1 || w.cur.path != names[0] || w.lay.strips[0].tabs.Dy() != 0 {
		t.Fatalf("left %d tabs, %s shown", len(w.strip()), w.cur.path)
	}
}

// R84 with two tabs: cmd-K right after a switch comments on the tab shown
// once a frame has painted it, never on the tab left; a box open on one
// tab is kept as a draft when the other is pressed, and closing that tab
// keeps the draft.
func TestTabsAttackCommentAcrossTabs(t *testing.T) {
	w, s := newTabs(t, "a.go", "b.go")
	a := w.cur
	b := s.open("b.go")
	b.ed.SelectRange(s.h, 0, 3)
	s.frame()
	s.pressTab("a.go", false)
	a.ed.SelectRange(s.h, 4, 7)
	s.key("cmd-K") // a.go not painted since the switch: refused, or aimed at a.go
	s.frame()
	if w.comp != nil && w.comp.tab != a {
		t.Fatalf("cmd-K after the switch opened a box on %s", w.comp.tab.path)
	}
	if w.comp == nil {
		s.key("cmd-K")
		s.frame()
	}
	if w.comp == nil || w.comp.tab != a {
		t.Fatalf("cmd-K on a.go painted: no box on a.go (%q)", w.Message())
	}
	s.typeText("on a")
	s.pressTab("b.go", false)
	if w.comp != nil || w.drafts() != 1 {
		t.Fatalf("pressing b.go's tab: box %v, drafts %d", w.comp != nil, w.drafts())
	}
	v := w.commentList()[0]
	if v.Path != "a.go" || v.Body != "on a" {
		t.Fatalf("the draft is %q on %s", v.Body, v.Path)
	}
	s.pressTab("a.go", true)
	if w.fileTab(a) != nil || w.drafts() != 1 {
		t.Fatalf("closing a.go: open %v, drafts %d", w.fileTab(a) != nil, w.drafts())
	}
	s.open("a.go")
	if w.drafts() != 1 || w.commentList()[0].Path != "a.go" {
		t.Fatal("a.go opened again lost its draft")
	}
}

// R84's stream rule with two tabs: an agent writing the hidden tab's file
// every frame never makes cmd-K on the shown tab refuse.
func TestTabsAttackStreamIntoOtherTab(t *testing.T) {
	w, s, top := newCrumbs(t, true, "", "a.go", "a.go", "b.go")
	b := s.open("b.go")
	b.ed.SelectRange(s.h, 0, 3)
	s.settle()
	stop := time.Now().Add(time.Second)
	for i := 0; time.Now().Before(stop); i++ {
		os.WriteFile(filepath.Join(top, "a.go"), []byte(fmt.Sprintf("stream %d\n", i)), 0o644)
		s.frame()
		if i == 10 {
			s.key("cmd-K")
			s.frame()
			if w.comp == nil || w.comp.tab != b {
				t.Fatalf("cmd-K during the stream: %q", w.Message())
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
}
