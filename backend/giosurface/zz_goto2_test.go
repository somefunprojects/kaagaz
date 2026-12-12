package giosurface

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/transfer"

	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view"
)

// Reviewer (be-goto2): the shared input slot's hand-over (closeInput ->
// view.Editor.HandOver) and paste ownership (boxHost), driven through
// Gio's router for kinds other than go to line, and for a multibuffer
// excerpt getting the keys back.

func newGoto2Rig(t *testing.T, files map[string]string, open string) *gotoRig {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := ui.NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	l, err := ui.OpenLoop(ui.LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: open, Font: testFont, Strict: true})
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
	r := &gotoRig{g, l}
	r.until("the file loads", func() bool { return l.W.Text() == files[open] && !l.W.Busy() })
	return r
}

func (g *gotoRig) until(what string, ok func() bool) {
	g.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			g.t.Fatalf("waited for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
		g.frame()
	}
	g.frame()
}

func (g *gotoRig) shortcut(name key.Name, mods key.Modifiers) {
	g.w.processEvent(key.Event{Name: name, Modifiers: mods, State: key.Press})
}

// answer is the platform answering a clipboard read, as Gio's window does
// the frame after one was asked.
func (g *gotoRig) answer(text string) bool {
	if !g.w.queue.ClipboardRequested() {
		return false
	}
	g.w.processEvent(transfer.DataEvent{Type: "application/text", Open: func() io.ReadCloser {
		return io.NopCloser(strings.NewReader(text))
	}})
	g.frame()
	return true
}

func (g *gotoRig) disk(path string) string {
	d := g.l.W.DocumentOf(path)
	if d == nil {
		return "<no document>"
	}
	return d.Buf.Snapshot().Text().String()
}

// Find over a multibuffer excerpt: typed into the box, then esc and a
// letter in one drain (the platform still holds the box's picture). The
// letter is typed where the excerpt's caret/selection is (the match on
// line 2), once, and nowhere else in the file.
func TestZZGoto2FindOverExcerptEscThenLetter(t *testing.T) {
	const text = "one\ntwo\nthree\nfour\nfive\n"
	g := newGoto2Rig(t, map[string]string{"a.txt": text}, "a.txt")
	if err := g.l.W.OpenMultibuffer(nopHost{}, []string{"a.txt:1-5"}); err != nil {
		t.Fatal(err)
	}
	g.frame()
	g.until("an excerpt takes the caret", func() bool { return g.l.W.MultibufferGoTo(nopHost{}, "four") == nil })
	g.shortcut("F", key.ModShortcut)
	g.frame()
	if g.l.W.CaretIn() != "find" {
		t.Fatalf("cmd-F over the excerpt: keys in %q", g.l.W.CaretIn())
	}
	g.key("t")
	g.key("w")
	g.key("o")
	g.shortcut(key.NameEscape, 0)
	g.w.insertText("x", noRange)
	g.frame()
	g.frame()
	got := g.disk("a.txt")
	if strings.Count(got, "x") != 1 || strings.Contains(strings.Split(got, "\n")[0], "x") {
		t.Fatalf("esc then x over an excerpt: file %q (x must be typed at the excerpt's caret, on line 2 or 4, once)", got)
	}
}

// The input method composing in find's box over an excerpt, then a press
// in the excerpt closes the box and the input method commits: what was
// composed for the box never lands in the file.
func TestZZGoto2FindOverExcerptComposeThenCommitAfterClose(t *testing.T) {
	const text = "one\ntwo\nthree\nfour\nfive\n"
	g := newGoto2Rig(t, map[string]string{"a.txt": text}, "a.txt")
	if err := g.l.W.OpenMultibuffer(nopHost{}, []string{"a.txt:1-5"}); err != nil {
		t.Fatal(err)
	}
	g.frame()
	g.until("an excerpt takes the caret", func() bool { return g.l.W.MultibufferGoTo(nopHost{}, "four") == nil })
	g.shortcut("F", key.ModShortcut)
	g.frame()
	g.compose("t")
	g.compose("tw")
	g.shortcut(key.NameEscape, 0) // closes the box, the keys back to the excerpt
	g.w.insertText("tw", noRange) // the input method commits what it composed
	g.frame()
	g.frame()
	if got := g.disk("a.txt"); got != text {
		t.Fatalf("what was composed in find's box over an excerpt reached the file: %q", got)
	}
}

// Quick open: a file chosen with enter and a letter typed in the same
// drain. The file the person left is never edited by that letter.
func TestZZGoto2QuickOpenEnterThenLetter(t *testing.T) {
	const a, b = "alpha line\nsecond\n", "bravo\n"
	g := newGoto2Rig(t, map[string]string{"a.txt": a, "bee.txt": b}, "a.txt")
	g.l.W.SetPaths(func(context.Context, bool) ([]string, error) { return []string{"a.txt", "bee.txt"}, nil })
	g.shortcut("P", key.ModShortcut)
	g.frame()
	if g.l.W.CaretIn() != "open" {
		t.Fatalf("cmd-P: keys in %q", g.l.W.CaretIn())
	}
	g.key("b")
	g.key("e")
	g.until("quick open lists bee.txt", func() bool {
		rows, _ := g.l.W.QuickRows()
		return len(rows) > 0 && strings.Contains(rows[0], "bee.txt")
	})
	g.shortcut(key.NameReturn, 0)
	g.w.insertText("x", noRange)
	g.frame()
	g.until("bee.txt is shown", func() bool { return g.l.W.Text() != a && !g.l.W.Busy() })
	if got := g.disk("a.txt"); got != a {
		t.Fatalf("a letter typed with enter in quick open edited the file left behind: %q", got)
	}
}

// Find's box over the file: a paste asked for by the code (cmd-V), then
// cmd-F in the same drain, before the platform answers. The paste was the
// code's: it does not land in the find box (in the code, or dropped with
// a line).
func TestZZGoto2CodePasteThenBoxOpens(t *testing.T) {
	const text = "one\ntwo\n"
	g := newGoto2Rig(t, map[string]string{"a.txt": text}, "a.txt")
	g.shortcut("V", key.ModShortcut)
	g.shortcut("F", key.ModShortcut)
	g.frame()
	if !g.answer("PASTED") {
		t.Skip("no clipboard read was asked through the router")
	}
	g.frame()
	if g.l.W.CaretIn() != "find" {
		t.Fatalf("keys in %q", g.l.W.CaretIn())
	}
	if !strings.Contains(g.l.W.Text(), "PASTED") && !strings.Contains(g.l.W.Message(), "Paste cancelled") {
		t.Fatalf("cmd-V in the code then cmd-F: the code's paste went to the find box (code %q, message %q)", g.l.W.Text(), g.l.W.Message())
	}
}

// Go to line's box asks for a paste and is answered: the line is typed in
// the box, enter goes there (a sanity check of answer() through the router).
func TestZZGoto2BoxPasteAnswered(t *testing.T) {
	const text = "one\ntwo\nthree\n"
	g := newGoto2Rig(t, map[string]string{"a.txt": text}, "a.txt")
	g.ctrlG()
	g.shortcut("V", key.ModShortcut)
	g.frame()
	if !g.answer("3") {
		t.Fatal("no clipboard read was asked through the router")
	}
	g.shortcut(key.NameReturn, 0)
	g.frame()
	if g.pos() != "Ln 3, Col 1" || g.l.W.Text() != text {
		t.Fatalf("caret %s, code %q, message %q", g.pos(), g.l.W.Text(), g.l.W.Message())
	}
}

// ctrl-G, esc and a letter in one drain (the box never reported to the
// platform), three cursors: the letter is typed at every cursor, once.
func TestZZGoto2OpenCloseTypeOneDrainCursors(t *testing.T) {
	const text = "aa\nbb\ncc\n"
	g := newGoto2Rig(t, map[string]string{"a.txt": text}, "a.txt")
	ed := g.l.W.FileEditor()
	ed.SelectRange(nopHost{}, 2, 2)
	g.frame()
	for range 2 {
		if _, err := ed.Exec(nopHost{}, "select.addCursorBelow", view.Args{}); err != nil {
			t.Fatal(err)
		}
	}
	g.frame()
	g.frame()
	g.shortcut("G", key.ModCtrl)
	g.shortcut(key.NameEscape, 0)
	g.w.insertText("x", noRange)
	g.frame()
	g.key("y")
	if want := "aaxy\nbbxy\nccxy\n"; g.l.W.Text() != want {
		t.Fatalf("code %q, want %q (discards %d)", g.l.W.Text(), want, g.w.discards)
	}
}

// Find's box asks for a paste, then esc in the same drain; the answer
// comes after the box closed: not in the code, said in one line.
func TestZZGoto2FindPasteThenEsc(t *testing.T) {
	const text = "one\ntwo\n"
	g := newGoto2Rig(t, map[string]string{"a.txt": text}, "a.txt")
	g.shortcut("F", key.ModShortcut)
	g.frame()
	g.shortcut("V", key.ModShortcut)
	g.shortcut(key.NameEscape, 0)
	g.frame()
	if !g.answer("ZZ") {
		t.Fatal("no clipboard read was asked through the router")
	}
	if g.l.W.Text() != text || !strings.Contains(g.l.W.Message(), "Paste cancelled") {
		t.Fatalf("code %q, message %q", g.l.W.Text(), g.l.W.Message())
	}
}
