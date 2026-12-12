package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Fix round 3 (front: stop fixing cases): one sweep over every slot kind x
// every layout x keys in either side. A slot that opens is laid out on the
// screen, inside a side that is visible; esc gives the keys back where
// they were. The guard is slotSide (sides.go).

type sweepLayout struct {
	name string
	make func(w *Workspace, s *surface)
}

var sweepLayouts = []sweepLayout{
	{"one side", func(w *Workspace, s *surface) { s.key("cmd-alt-R"); s.key("cmd-W") }},
	{"two right", func(w *Workspace, s *surface) {}},
	{"two bottom", func(w *Workspace, s *surface) { s.key("cmd-alt-shift-\\") }},
	{"review only", func(w *Workspace, s *surface) { s.key("cmd-alt-R"); s.key("ctrl-cmd-left") }},
	{"results only", func(w *Workspace, s *surface) {
		s.key("cmd-alt-R")
		s.key("cmd-W")
		s.searchFor("beta")
		s.key("ctrl-cmd-left")
	}},
	{"keys only", func(w *Workspace, s *surface) { s.key("cmd-alt-R"); s.key("cmd-W"); s.key("cmd-shift-/") }},
	{"narrow", func(w *Workspace, s *surface) { s.size = port.Point{X: 220, Y: 1000} }},
}

var sweepSlots = []string{"find", "goto", "quick open", "search", "close prompt", "comment box", "keys filter", "crumb dropdown"}

func TestTabsDSlotsLaidOutEverywhere(t *testing.T) {
	for _, lay := range sweepLayouts {
		for _, other := range []bool{false, true} {
			for _, slot := range sweepSlots {
				t.Run(fmt.Sprintf("%s/other %v/%s", lay.name, other, slot), func(t *testing.T) {
					w, s, f := newSearch(t)
					searchHits(w, s, f, "beta")
					s.size = port.Point{X: 1100, Y: 1000}
					s.frame()
					lay.make(w, s)
					if other {
						if !w.twoSides() {
							t.Skip("one side")
						}
						s.key("cmd-alt-\\")
					}
					w.cur.ed.SelectRange(s.h, 0, 0)
					s.settle()
					focus, kside := w.Focus(), w.kside
					opened := false
					switch slot {
					case "find":
						s.key("cmd-F")
					case "goto":
						s.key("ctrl-G")
					case "quick open":
						s.key("cmd-P")
					case "search":
						s.key("cmd-shift-F")
					case "close prompt":
						w.tabs["a.go"].doc.Buf.Snapshot() // a.go unsaved, in no other view: the program's close asks
						w.tabs["a.go"].ed.ReplaceText(0, 0, "x")
						s.frame()
						focus, kside = w.Focus(), w.kside
						w.MayClose()
					case "comment box":
						w.Run(s.h, CmdComment)
					case "keys filter":
						s.key("cmd-shift-/")
						s.frame()
						focus, kside = "keys", w.kside
						if w.Focus() != "keys" {
							t.Fatalf("the Keys tab did not take the keys: %q", w.Focus())
						}
						s.typ("rev")
						s.frame()
						if k := w.keysFocused(); k == nil || k.filter != "rev" || !visibleSide(w, w.whereIs(w.keysTab())) {
							t.Fatalf("the filter is not on the screen: %+v", k)
						}
						return
					case "crumb dropdown":
						if !visible(w.fileTitleRect()) || len(w.lay.fileHead.Crumbs) == 0 {
							t.Skip("no file header on the screen")
						}
						s.pressPiece(w.lay.fileHead.Crumbs[0].Piece)
						focus, kside = w.Focus(), w.kside
					}
					s.frame()
					switch {
					case w.inp != nil:
						opened = true
						if !insideVisibleSide(w, w.lay.inputBox) {
							t.Fatalf("%s (focus %q) laid out at %v, not inside a visible side (%v | %v)", slot, w.Focus(), w.lay.inputBox, w.lay.body[0], w.lay.body[1])
						}
					case w.comp != nil:
						opened = true
						if !insideVisibleSide(w, w.lay.compBox) {
							t.Fatalf("the comment box at %v, not inside a visible side", w.lay.compBox)
						}
					case w.dropdown.open():
						opened = true
						if w.lay.dropR.Dy() <= 0 || w.lay.dropR.Max.X > s.size.X || w.lay.dropR.Min.X < 0 {
							t.Fatalf("the dropdown at %v", w.lay.dropR)
						}
					}
					if !opened {
						return // refused here (no code, no file): nothing to lay out, said in a sentence
					}
					s.press(port.KeyEscape, 0)
					s.frame()
					if w.inp != nil || w.comp != nil || w.dropdown.open() {
						s.press(port.KeyEscape, 0) // a comment box's second esc
						s.frame()
					}
					if w.Focus() != focus || w.kside != kside {
						t.Fatalf("esc: focus %q in side %d, was %q in %d", w.Focus(), w.kside, focus, kside)
					}
				})
			}
		}
	}
}

func visibleSide(w *Workspace, p paneID) bool { return w.sideOf(p) != nil && visible(w.lay.body[p]) }

// insideVisibleSide: r is non-empty and within the outer place of a side
// whose view is on the screen (its header, strip and body).
func insideVisibleSide(w *Workspace, r port.Rect) bool {
	if r.Dx() <= 0 || r.Dy() <= 0 {
		return false
	}
	for p := range w.sides {
		b, hd := w.lay.body[p], w.lay.head[p]
		if b.Dx() > 0 && r.Min.X >= b.Min.X && r.Max.X <= b.Max.X && r.Min.Y >= hd.Min.Y && r.Max.Y <= b.Max.Y+1 {
			return true
		}
	}
	return false
}

// The review's close prompt answered: discard brings the disk's text back
// (the review goes on holding the file) and closes the tab; save saves.
func TestTabsDReviewClosePromptAnswers(t *testing.T) {
	for _, save := range []bool{false, true} {
		w, s, _ := newSearch(t)
		p := filepath.Join(w.cfg.Root, "b.go")
		data, _ := os.ReadFile(p)
		os.WriteFile(p, append(data, []byte("\n// changed\n")...), 0o644)
		w.Run(s.h, CmdReviewReload)
		s.settle()
		b := w.tabs["b.go"]
		if b == nil || w.fileTab(b) != nil {
			t.Fatal("setup: b.go only in the review")
		}
		b.ed.ReplaceText(0, 0, "// unsaved\n")
		s.frame()
		s.key("cmd-alt-R")
		s.key("cmd-W")
		if !strings.Contains(w.ModalText(), "b.go: unsaved") || w.reviewTab() == nil {
			t.Fatalf("no prompt: %q", w.ModalText())
		}
		if save {
			s.key("cmd-S")
		} else {
			s.discardPrompt()
		}
		s.settle()
		disk, _ := os.ReadFile(p)
		if w.reviewTab() != nil || w.ModalText() != "" || b.doc.Modified() || strings.HasPrefix(string(disk), "// unsaved") != save {
			t.Fatalf("save %v: review open %v, prompt %q, modified %v, disk %.12q", save, w.reviewTab() != nil, w.ModalText(), b.doc.Modified(), disk)
		}
	}
}

// The front's rule (fix round 4): anything open over a side (the input
// slot, the close prompt, the crumbs' dropdown, the comment box) follows
// its side when the sides renumber, or closes, the moment its side changes
// or goes. Swept: slot kinds x layouts (each side one tab) x the keys in
// either side x "the other side goes" / "the keys switch sides" (by the
// host, not a key: a key would close the slot first).
func TestTabsDSlotsFollowTheirSide(t *testing.T) {
	layouts := []sweepLayout{
		{"file | review", func(w *Workspace, s *surface) {}},
		{"file | file", func(w *Workspace, s *surface) {
			s.key("cmd-alt-R")
			s.key("cmd-W")
			s.open("b.go")
			s.key("ctrl-cmd-right")
		}},
		{"file / file (bottom)", func(w *Workspace, s *surface) {
			s.key("cmd-alt-R")
			s.key("cmd-W")
			s.open("b.go")
			s.key("ctrl-cmd-right")
			if !w.bottom {
				s.key("cmd-alt-shift-\\")
			}
		}},
		{"review | file", func(w *Workspace, s *surface) {
			s.key("cmd-alt-R")
			s.key("ctrl-cmd-left")
			s.key("cmd-shift-[") // a.go
			s.key("ctrl-cmd-right")
		}},
	}
	slots := []string{"find", "goto", "quick open", "search", "close prompt", "comment box"} // the dropdown: TestTabsDDropdownFollowsItsSide
	for _, lay := range layouts {
		for _, keysOther := range []bool{false, true} {
			for _, slot := range slots {
				for _, event := range []string{"the other side goes", "the keys switch sides"} {
					t.Run(fmt.Sprintf("%s/%v/%s/%s", lay.name, keysOther, slot, event), func(t *testing.T) {
						w, s, _ := newSearch(t)
						s.size = port.Point{X: 1800, Y: 1000}
						s.frame()
						lay.make(w, s)
						if keysOther {
							s.key("cmd-alt-\\")
						}
						s.settle()
						if !w.twoSides() || len(w.sides[0].tabs) != 1 || len(w.sides[1].tabs) != 1 {
							t.Fatalf("setup: %q | %q", sideTitles(w, paneLeft), sideTitles(w, paneRight))
						}
						if e := w.editorOf(paneLeft); e != nil {
							e.SelectRange(s.h, 0, 0)
						}
						s.frame()
						path := w.cur.path
						switch slot {
						case "find":
							s.key("cmd-F")
						case "goto":
							s.key("ctrl-G")
						case "quick open":
							s.key("cmd-P")
						case "search":
							s.key("cmd-shift-F")
						case "close prompt":
							w.tabs["a.go"].ed.ReplaceText(0, 0, "x")
							s.frame()
							w.MayClose()
						case "comment box":
							w.Run(s.h, CmdComment)
						case "crumb dropdown":
							if !visible(w.fileTitleRect()) || len(w.lay.fileHead.Crumbs) == 0 {
								t.Skip("no file header with the keys")
							}
							s.pressPiece(w.lay.fileHead.Crumbs[0].Piece)
						}
						s.frame()
						if w.inp == nil && w.comp == nil && !w.dropdown.open() {
							t.Skip("refused here: nothing open")
						}
						switch event {
						case "the other side goes":
							q := other(w.kside)
							w.closeView(s.h, q, w.sides[q].cur)
						case "the keys switch sides":
							w.focusSide(s.h, other(w.kside))
						}
						s.frame()
						s.frame()
						switch {
						case w.inp != nil && !insideVisibleSide(w, w.lay.inputBox):
							t.Fatalf("%s open (focus %q) at %v, over no visible side (%v | %v)", slot, w.Focus(), w.lay.inputBox, w.lay.body[0], w.lay.body[1])
						case w.comp != nil && !insideVisibleSide(w, w.lay.compBox):
							t.Fatalf("the comment box open at %v, over no visible side", w.lay.compBox)
						case w.dropdown.open() && (w.cur.path != path || !visible(w.fileTitleRect()) || w.lay.dropR.Dy() <= 0):
							t.Fatalf("the dropdown of %s open over %s (header %v)", path, w.cur.path, w.fileTitleRect())
						}
					})
				}
			}
		}
	}
}

// The outline's (crumbs') dropdown over a side, the same rule: it closes
// the moment its header is another view's (the keys switch sides, the
// other side goes and the sides renumber), never left over another file.
func TestTabsDDropdownFollowsItsSide(t *testing.T) {
	for _, other := range []string{"b.go", "n.txt"} {
		for _, bottom := range []bool{false, true} {
			for _, event := range []string{"the keys switch sides", "the other side goes", "its own side goes"} {
				t.Run(fmt.Sprintf("%s/bottom %v/%s", other, bottom, event), func(t *testing.T) {
					w, _, s := newOutline(t, outlineGo)
					s.load(other)
					if err := w.Open(s.h, other, nil); err != nil {
						t.Fatal(err)
					}
					s.settle()
					w.Run(s.h, CmdTabToSecond) // the other file to the second side
					if bottom != w.bottom {
						w.Run(s.h, CmdSplitTurn)
					}
					w.otherSide(s.h) // a.go, the first side
					s.settle()
					s.caretTo(5)
					s.pressDecl()
					if !w.dropdown.open() || w.cur.path != "a.go" {
						t.Fatal("setup: a.go's outline is not open")
					}
					switch event {
					case "the keys switch sides":
						w.focusSide(s.h, paneRight)
					case "the other side goes":
						w.closeView(s.h, paneRight, w.sides[paneRight].cur)
					case "its own side goes":
						w.Open(s.h, other, nil) // keys to the other file's side
						s.settle()
						w.closeTab(s.h, "a.go") // a.go's side goes; the second renumbers
					}
					s.settle()
					if w.dropdown.open() && w.cur.path != "a.go" {
						t.Fatalf("a.go's outline open over %s", w.cur.path)
					}
					if w.dropdown.open() && (!visible(w.fileTitleRect()) || w.lay.dropR.Dy() <= 0) {
						t.Fatalf("the outline open with no header under it: %v", w.fileTitleRect())
					}
				})
			}
		}
	}
}
