package giosurface

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view"
)

// Go to line (ctrl-G, a kind of the workspace's input slot) through this
// package's frame code, Gio's own input.Router and the transcribed macOS
// entry points (ime_gio_test.go), with the whole workspace as the client:
// the slot's box is a view.Editor of its own, so what an input method
// composes there is the box's, whatever ends the input.

type gotoRig struct {
	*imeRig
	l *ui.Loop
}

func newGotoRig(t *testing.T, text string) *gotoRig {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := ui.NewScratchWorkspace(root, map[string]string{"a.txt": text}); err != nil {
		t.Fatal(err)
	}
	l, err := ui.OpenLoop(ui.LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "a.txt", Font: testFont, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	g := &imeRig{t: t, now: time.Unix(1_700_000_000, 0)}
	g.w = &macWindow{queue: new(input.Router)}
	g.w.imeState.compose = key.Range{Start: -1, End: -1}
	g.s = &surface{client: l.W, renderer: newRenderer(false)}
	l.W.SetWake(g.s.wakeUp) // as Main wires it: a save, load or agent edit that ends between frames asks for one
	for range 3 {
		g.frame()
	}
	deadline := time.Now().Add(10 * time.Second)
	for l.W.Text() != text || l.W.Busy() {
		if time.Now().After(deadline) {
			t.Fatalf("the file did not load: %q", l.W.Text())
		}
		time.Sleep(2 * time.Millisecond)
		g.frame()
	}
	g.frame()
	return &gotoRig{g, l}
}

func (g *gotoRig) ctrlG() {
	g.w.processEvent(key.Event{Name: "G", Modifiers: key.ModCtrl, State: key.Press})
	g.frame()
}

func (g *gotoRig) press(x, y float32) {
	g.w.processEvent(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(x, y), Time: time.Second})
	g.w.processEvent(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: f32.Pt(x, y), Time: time.Second + time.Millisecond})
}

func (g *gotoRig) blur() {
	g.s.setPlatformFocus(false)
	g.w.processEvent(key.FocusEvent{Focus: false})
	g.frame()
}

func (g *gotoRig) focus() {
	g.s.setPlatformFocus(true)
	g.w.processEvent(key.FocusEvent{Focus: true})
	g.frame()
	g.frame()
}

func (g *gotoRig) pos() string { return g.l.W.FileEditor().Position() }

// ctrl-G as Gio's macOS window delivers it opens the slot; digits typed as
// insertText and enter go to the line; a letter typed in the same drain as
// enter lands at the new caret.
func TestGoToLineGioCtrlGTypeEnter(t *testing.T) {
	const text = "one\ntwo\nthree\nfour\n"
	g := newGotoRig(t, text)
	g.ctrlG()
	if g.l.W.CaretIn() != "goto" {
		t.Fatalf("ctrl-G opened no input: the keys are in %q", g.l.W.CaretIn())
	}
	g.key("3")
	g.w.processEvent(key.Event{Name: key.NameReturn, State: key.Press})
	g.w.insertText("x", noRange)
	g.frame()
	g.key("y")
	if want := "one\ntwo\nxythree\nfour\n"; g.l.W.Text() != want || g.w.discards != 0 {
		t.Fatalf("code %q, want %q (discards %d)", g.l.W.Text(), want, g.w.discards)
	}
}

// ctrl-G then keys in the same drain, before any frame paints the box
// (the slot's prime): none is lost, none reaches the code.
func TestGoToLineGioKeysBeforeTheBoxIsPainted(t *testing.T) {
	const text = "one\ntwo\nthree\nfour\n"
	g := newGotoRig(t, text)
	g.w.processEvent(key.Event{Name: "G", Modifiers: key.ModCtrl, State: key.Press})
	g.w.insertText("4", noRange)
	g.w.processEvent(key.Event{Name: key.NameReturn, State: key.Press})
	g.frame()
	if g.pos() != "Ln 4, Col 1" || g.l.W.Text() != text {
		t.Fatalf("caret %s, code %q", g.pos(), g.l.W.Text())
	}
}

// The window loses the keys while the input method composes in the box
// (the slot stays open, as find's does: esc closes it), or a press in the
// code closes it; the input method commits, unmarks or does nothing. What
// was composed never lands in the code, and the code takes typing after.
func TestGoToLineGioCompositionEndedByBlurOrPress(t *testing.T) {
	ends := map[string]func(g *gotoRig){
		"commit": func(g *gotoRig) { g.w.insertText("12", noRange) },
		"unmark": func(g *gotoRig) { g.w.unmarkText() },
		"none":   func(g *gotoRig) {},
	}
	for _, how := range []string{"blur", "press"} {
		for name, end := range ends {
			t.Run(how+" "+name, func(t *testing.T) {
				const text = "one\ntwo\nthree\nfour\n"
				g := newGotoRig(t, text)
				g.ctrlG()
				g.compose("1")
				g.compose("12")
				if how == "blur" {
					end(g)
					g.blur()
					g.focus()
					if g.l.W.CaretIn() != "goto" {
						t.Fatalf("after the window came back the keys are in %q", g.l.W.CaretIn())
					}
					g.w.processEvent(key.Event{Name: key.NameEscape, State: key.Press})
					g.frame()
				} else {
					g.press(200, 120) // in the code, below the slot
					end(g)
					g.frame()
					g.frame()
				}
				if g.l.W.CaretIn() != "file" {
					t.Fatalf("after %s the keys are in %q", how, g.l.W.CaretIn())
				}
				if g.l.W.Text() != text {
					t.Fatalf("what was composed in the box reached the code: %q", g.l.W.Text())
				}
				d := g.w.discards
				g.key("x")
				g.compose("か")
				g.commit("か")
				if got := g.l.W.Text(); len(got) != len(text)+1+len("か") || strings.Count(got, "x") != 1 || g.w.discards != d {
					t.Fatalf("x and か typed in the code after: %q (discards %d)", got, g.w.discards-d)
				}
			})
		}
	}
}

// cmd-F while go to line is open: find's box takes the slot (one kind at a
// time), empty of what was typed for go to line; esc, and ctrl-G again
// opens go to line empty.
func TestGoToLineGioCmdFSwitchesKind(t *testing.T) {
	const text = "one\ntwo\nthree\nfour\n"
	g := newGotoRig(t, text)
	g.ctrlG()
	g.key("3")
	g.w.processEvent(key.Event{Name: "F", Modifiers: key.ModShortcut, State: key.Press})
	g.frame()
	g.key("t")
	g.key("w")
	g.w.processEvent(key.Event{Name: key.NameReturn, State: key.Press})
	g.frame()
	g.w.processEvent(key.Event{Name: key.NameEscape, State: key.Press})
	g.frame()
	if got := g.l.W.FileEditor().TextView(); g.l.W.Text() != text || got.Selections.Main().Empty() {
		t.Fatalf("find after go to line: code %q, nothing selected", g.l.W.Text())
	}
	g.ctrlG()
	g.w.processEvent(key.Event{Name: key.NameReturn, State: key.Press})
	g.frame()
	if g.l.W.Message() != "Enter a line number or line:column" {
		t.Fatalf("ctrl-G after find: %q", g.l.W.Message())
	}
}

// The round-3 reviewer's cases (TestZZ3GoToLine*, written against the
// editor-level input of be-goto), on the slot.

// Another writer edits the file while the box is open; enter and a letter
// arrive in one drain: the letter is typed at the new caret, once.
func TestGoToLineGioAgentEditWhileOpenThenType(t *testing.T) {
	g := newGotoRig(t, "one\ntwo\nthree\nfour\n")
	g.ctrlG()
	g.key("2")
	doc := g.l.W.Document()
	snap := doc.Buf.Snapshot()
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: 0, End: 0, Text: "agent\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := doc.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	g.frame()
	g.w.processEvent(key.Event{Name: key.NameReturn, State: key.Press})
	g.w.insertText("x", noRange)
	g.frame()
	g.key("y")
	if want := "agent\nxyone\ntwo\nthree\nfour\n"; g.l.W.Text() != want || g.w.discards != 0 {
		t.Fatalf("code %q, want %q (discards %d)", g.l.W.Text(), want, g.w.discards)
	}
}

// A composition open in the code when ctrl-G comes: it ends where it is
// (a workspace command ends it, as cmd-F does), its text once in the code;
// what is composed next is the box's.
func TestGoToLineGioCtrlGDuringCodeComposition(t *testing.T) {
	g := newGotoRig(t, "one\ntwo\n")
	g.compose("k")
	g.compose("か")
	g.ctrlG()
	g.compose("4")
	g.commit("4")
	if want := "かone\ntwo\n"; g.l.W.Text() != want || g.l.W.CaretIn() != "goto" {
		t.Fatalf("code %q, want %q; keys in %q (discards %d)", g.l.W.Text(), want, g.l.W.CaretIn(), g.w.discards)
	}
}

// Three cursors, the line typed through the input method, enter and a
// letter in one drain: one caret, the letter typed there only.
func TestGoToLineGioCursorsComposedEnterType(t *testing.T) {
	g := newGotoRig(t, "aa\nbb\ncc\ndd\n")
	ed := g.l.W.FileEditor()
	for range 2 {
		if _, err := ed.Exec(nopHost{}, "select.addCursorBelow", view.Args{}); err != nil {
			t.Fatal(err)
		}
	}
	g.frame()
	g.ctrlG()
	g.compose("4")
	g.commit("4")
	g.w.processEvent(key.Event{Name: key.NameReturn, State: key.Press})
	g.w.insertText("x", noRange)
	g.frame()
	g.key("y")
	if n := len(ed.Selections().Ranges()); g.l.W.Text() != "aa\nbb\ncc\nxydd\n" || n != 1 || g.w.discards != 0 {
		t.Fatalf("code %q, %d cursors (discards %d)", g.l.W.Text(), n, g.w.discards)
	}
}

// Esc in the box, then the press-and-hold accent popup on the first letter
// typed in the code: the letter is corrected in place, once.
func TestGoToLineGioEscThenAccent(t *testing.T) {
	g := newGotoRig(t, "one\ntwo\n")
	g.l.W.FileEditor().SelectRange(nopHost{}, 3, 3)
	g.frame()
	g.ctrlG()
	g.key("1")
	g.key("2")
	g.w.processEvent(key.Event{Name: key.NameEscape, State: key.Press})
	g.frame()
	g.key("e")
	g.frame()
	g.accent("é")
	if want := "oneé\ntwo\n"; g.l.W.Text() != want {
		t.Fatalf("code %q, want %q (discards %d)", g.l.W.Text(), want, g.w.discards)
	}
}

// Every kind of the slot (find, quick open, go to line, search) closed or
// left by enter, esc or a press, and a letter or a paste in the same drain
// (the platform still holds the box's picture; the paste is answered a
// frame later): what is typed lands once, where the person now is, or is
// dropped with a line; never in a file the person left, never twice.
func TestSlotEndThenTypeOrPasteInOneDrain(t *testing.T) {
	const a, bee = "one\ntwo\nthree\nfour\n", "bravo\n"
	type kind struct {
		name string
		open func(g *gotoRig)
	}
	kinds := []kind{
		{"find", func(g *gotoRig) { g.shortcut("F", key.ModShortcut); g.frame(); g.key("t"); g.key("h"); g.key("r") }},
		{"open", func(g *gotoRig) {
			g.shortcut("P", key.ModShortcut)
			g.frame()
			g.key("b")
			g.key("e")
			g.until("bee.txt listed", func() bool {
				rows, _ := g.l.W.QuickRows()
				return len(rows) > 0 && strings.Contains(rows[0], "bee.txt")
			})
		}},
		{"goto", func(g *gotoRig) { g.ctrlG(); g.key("3") }},
		{"search", func(g *gotoRig) { g.shortcut("F", key.ModShortcut|key.ModShift); g.frame(); g.key("q") }},
	}
	for _, k := range kinds {
		for _, end := range []string{"enter", "esc", "press"} {
			for _, after := range []string{"letter", "paste"} {
				if k.name == "search" && end == "enter" {
					continue // runs a search: no search service in this rig (ui's search tests)
				}
				t.Run(k.name+" "+end+" "+after, func(t *testing.T) {
					g := newGoto2Rig(t, map[string]string{"a.txt": a, "bee.txt": bee}, "a.txt")
					g.l.W.SetPaths(func(context.Context, bool) ([]string, error) { return []string{"a.txt", "bee.txt"}, nil })
					k.open(g)
					switch end {
					case "enter":
						g.shortcut(key.NameReturn, 0)
					case "esc":
						g.shortcut(key.NameEscape, 0)
					case "press":
						g.press(200, 120)
					}
					what := "x"
					if after == "letter" {
						g.w.insertText("x", noRange)
					} else {
						what = "P"
						g.shortcut("V", key.ModShortcut)
					}
					g.frame()
					g.answer(what)
					g.until("at rest", func() bool { return !g.l.W.Busy() })
					g.answer(what) // a cmd-V held for a file being opened asks when it is played
					inA, inB := strings.Count(g.disk("a.txt"), what), strings.Count(g.disk("bee.txt"), what)
					inBox := 0
					if g.l.W.CaretIn() == k.name {
						inBox = 1 // the box stayed (find's enter steps): it got it
					}
					said := strings.Contains(g.l.W.Message(), "not ")
					if inA+inB+inBox > 1 || inA+inB+inBox == 0 && !said {
						t.Fatalf("%q landed %d times in a.txt, %d in bee.txt, box %d; said %q", what, inA, inB, inBox, g.l.W.Message())
					}
					if k.name == "open" && end == "enter" && inA != 0 {
						t.Fatalf("typed with enter in quick open, %q landed in the file left: %q", what, g.disk("a.txt"))
					}
					want := map[string]string{"find esc": "one\ntwo\n" + what + "ee\nfour\n", "goto enter": "one\ntwo\n" + what + "three\nfour\n",
						"goto esc": what + a, "open esc": what + a, "search esc": what + a}[k.name+" "+end]
					if want != "" && g.disk("a.txt") != want {
						t.Fatalf("a.txt %q, want %q", g.disk("a.txt"), want)
					}
				})
			}
		}
	}
}
