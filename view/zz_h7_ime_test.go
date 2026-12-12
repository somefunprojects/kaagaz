package view

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// h7: input-method sync (notes/design/18-ime-sync.md). The tests the
// design was written against. Each says what it promises; the comment
// after "today" is what the editor branch did at 3510bcfd.
//
// h7Gio is the platform as Gio 0.10.3 drives a text input on macOS (read
// from app/os_macos.go and app/ime.go, as zzr3Gio): it keeps its own
// picture (text, selection, composing range), changes it with every call
// of its own, and learns the editor's state only at a frame. A frame while
// it composes compares the report with its picture and, if they differ,
// discards the composition and tells the editor (EditorStateChanged ->
// SetComposingRegion(-1, -1)), which is what h7Gio.frame does.
type h7Gio struct {
	t          *testing.T
	ti         func() port.TextInputClient
	truth      func() string // the text the client reports at a frame
	plat       []rune        // what the input method believes the text is
	cs, ce     int           // its composing range; -1: none
	selS, selE int
	discards   int // compositions Gio discarded because a report contradicted it
}

func h7New(t *testing.T, ti func() port.TextInputClient, truth func() string) *h7Gio {
	g := &h7Gio{t: t, ti: ti, truth: truth, cs: -1, ce: -1}
	g.frame()
	return g
}

func h7Ed(t *testing.T, x *harness) *h7Gio {
	return h7New(t, func() port.TextInputClient { return x.ed }, x.text)
}

// frame is syncIME then Gio's updateState.
func (g *h7Gio) frame() {
	ti := g.ti()
	a, b := ti.Selection()
	text := ti.TextForRange(0, ti.Len())
	if g.cs != -1 && (a != g.selS || b != g.selE || text != string(g.plat)) {
		g.discards++
		g.cs, g.ce = -1, -1
		ti.SetMarkedRange(-1, -1)
		a, b = ti.Selection()
	}
	g.selS, g.selE = a, b
	if g.cs == -1 {
		g.plat = []rune(g.truth())
	}
}

func (g *h7Gio) rng() (int, int) {
	s, e := g.cs, g.ce
	if s == -1 {
		s, e = g.selS, g.selE
	}
	return min(s, e), max(s, e)
}

// replace is EditorReplace: the picture changes whatever the editor does.
func (g *h7Gio) replace(s, e int, text string) {
	g.ti().ReplaceText(s, e, text)
	s, e = min(s, len(g.plat)), min(e, len(g.plat))
	g.plat = append(append(append([]rune{}, g.plat[:s]...), []rune(text)...), g.plat[e:]...)
}

// marked is gio_setMarkedText.
func (g *h7Gio) marked(text string) {
	s, e := g.rng()
	g.replace(s, e, text)
	n := utf8.RuneCountInString(text)
	g.cs, g.ce = s, s+n
	if n == 0 {
		g.cs, g.ce = -1, -1
		g.ti().SetMarkedRange(-1, -1)
	} else {
		g.ti().SetMarkedRange(g.cs, g.ce)
	}
	g.selS, g.selE = s+n, s+n
	g.ti().SetSelection(g.selS, g.selE)
}

// commit is gio_insertText.
func (g *h7Gio) commit(text string) {
	s, e := g.rng()
	g.replace(s, e, text)
	g.cs, g.ce = -1, -1
	g.ti().SetMarkedRange(-1, -1)
	q := s + utf8.RuneCountInString(text)
	g.selS, g.selE = q, q
	g.ti().SetSelection(q, q)
}

func (g *h7Gio) cancel() { g.marked("") }

// h7Window is an excerpt window over line 0 and 1 that can be made to show
// only the other line than comp's (an agent's edit moves it, say).
func h7Window(x *harness, comp int) (hide, show func()) {
	hidden := false
	line := x.ed.text.OffsetToPoint(comp).Line
	other := 1 - min(line, 1)
	x.ed.Window = func(s *buffer.Snapshot) (Window, bool) {
		if hidden {
			return Window{First: other, Last: other}, true
		}
		return Window{First: 0, Last: s.Text().LineCount() - 1}, true
	}
	x.ed.syncWindow(false, 0)
	return func() { hidden = true; x.ed.syncWindow(false, 0) }, func() { hidden = false; x.ed.syncWindow(false, 0) }
}

const h7Text = "AAAA\nBBBB\n"

// h7Person is the text with what was typed or composed taken out.
func h7Person(s string) string {
	for _, c := range []string{"仮名", "かな", "かん", "漢", "か", "k", "x"} {
		s = strings.ReplaceAll(s, c, "")
	}
	return s
}

// --- the three known BIGs (rev2-h5-ime 6ae4f436), on editor's fields ---

// An agent edits before the composition and the next update arrives before
// the platform hears. The update names the platform's composing range; the
// mark it sets next is what that update put in. Today: the update stamps the
// picture as of the agent's text, the mark lands on "AAか", and the cancel
// deletes the person's "AA".
func TestH7AgentEditThenUpdate(t *testing.T) {
	x := newHarness(t, h7Text)
	x.setSel(0, selection.Caret(2))
	g := h7Ed(t, x)
	g.marked("k")
	g.marked("かな")
	z2Agent(t, x, 0, 0, "ZZ")
	x.ed.sync()
	g.marked("かなn")
	g.cancel()
	g.frame()
	x.wantText("ZZ" + h7Text)
}

// An excerpt window moves the caret, and a key arrives before the platform
// hears. Plain typing over the platform's selection goes to the editor's
// caret, and the composition is what that key typed. Today: the composition
// lands on the person's text.
func TestH7WindowMovedBeforeFirstKey(t *testing.T) {
	t.Run("beforeTheFirstKey", func(t *testing.T) {
		x := newHarness(t, h7Text)
		hide, show := h7Window(x, 2)
		x.setSel(0, selection.Caret(2))
		g := h7Ed(t, x)
		hide()
		g.marked("k")
		show()
		g.marked("かな")
		g.commit("仮名")
		g.frame()
		if got := h7Person(x.text()); got != h7Text {
			t.Errorf("text %q: the person's text is now %q, want %q", x.text(), got, h7Text)
		}
	})
	t.Run("afterARefusedCommit", func(t *testing.T) {
		x := newHarness(t, h7Text)
		hide, show := h7Window(x, 2)
		x.setSel(0, selection.Caret(2))
		g := h7Ed(t, x)
		g.marked("k")
		hide()
		g.commit("仮名")
		show()
		g.marked("x")
		g.cancel()
		g.frame()
		if got := h7Person(x.text()); got != h7Text {
			t.Errorf("text %q: the person's text is now %q, want %q", x.text(), got, h7Text)
		}
	})
}

// Refused plain keys, then a composition cancelled before a frame: the
// person's text is as it was. Today this holds; f49d2e1e broke it. Kept as
// the guard that the new picture holds refused keys too.
func TestH7RefusedKeysThenComposition(t *testing.T) {
	for _, rf := range []struct {
		name string
		set  func(x *harness, on bool)
	}{
		{"locked", func(x *harness, on bool) {
			x.ed.Locked = ""
			if on {
				x.ed.Locked = "locked"
			}
		}},
		{"box", func(x *harness, on bool) { x.ed.refused = func() bool { return on } }},
	} {
		t.Run(rf.name, func(t *testing.T) {
			x := newHarness(t, h7Text)
			x.setSel(0, selection.Caret(2))
			g := h7Ed(t, x)
			rf.set(x, true)
			g.commit("k")
			g.commit("x")
			rf.set(x, false)
			g.marked("か")
			g.cancel()
			g.frame()
			x.wantText(h7Text)
			x.wantSel("2")
		})
	}
}

// --- (b): the text under a composition changes from elsewhere ---

// An agent's edit that touches the marked text cancels the composition:
// nothing of it lands, one line says so, and the platform's later update
// and commit, sent before it hears, land nowhere. Today: the composition
// goes on over what is left ("な") and the commit replaces it.
func TestH7AgentEditUnderComposition(t *testing.T) {
	x := newHarness(t, h7Text)
	x.setSel(0, selection.Caret(2))
	g := h7Ed(t, x)
	g.marked("k")
	g.marked("かな") // "AAかなAA": the mark is bytes 2..8
	z2Agent(t, x, 0, 5, "Z")
	x.ed.sync()
	if x.ed.msg == "" {
		t.Errorf("the composition ended under an agent's edit with no line")
	}
	g.marked("かなn")
	g.commit("仮名")
	g.frame()
	x.wantText("ZAA\nBBBB\n")
}

// The other half of (b): an agent's edit elsewhere is not a change under
// the composition. It goes on, and the report at a frame is the platform's
// own picture, so Gio never discards it (R84's lesson: "anything changed
// since the frame" livelocks while an agent streams). Today: the report
// moves by the agent's two runes and Gio discards the composition.
func TestH7AgentEditElsewhereKeepsComposition(t *testing.T) {
	x := newHarness(t, h7Text)
	x.setSel(0, selection.Caret(7))
	g := h7Ed(t, x)
	g.marked("k")
	g.marked("かな")
	g.frame()
	z2Agent(t, x, 0, 0, "ZZ")
	g.frame()
	if g.discards != 0 {
		t.Fatalf("Gio discarded the composition after an agent's edit on another line")
	}
	g.marked("かん")
	g.commit("漢")
	g.frame()
	x.wantText("ZZAAAA\nBB漢BB\n")
}

// Undo (a command: the person leaves the composition) and then the
// platform's commit, sent before it hears: the commit lands nowhere. Today:
// it is "another range, done as asked" and replaces the person's text.
func TestH7UndoThenLateCommit(t *testing.T) {
	x := newHarness(t, h7Text)
	x.setSel(0, selection.Caret(2))
	g := h7Ed(t, x)
	g.marked("k")
	g.marked("かな")
	x.do("edit.undo")
	g.commit("仮名")
	g.frame()
	if strings.Contains(x.text(), "仮名") || h7Person(x.text()) != h7Text {
		t.Errorf("text %q: a commit after undo landed, or the person's text changed (want %q around nothing)", x.text(), h7Text)
	}
}

// A reload (a foreign entry replacing the whole text, as a clean buffer's
// reload from disk is) during a composition: cancelled, and the late
// commit lands nowhere. Today: the mark is gone with the text, and the
// commit is typed at the platform's old offsets.
func TestH7ReloadThenLateCommit(t *testing.T) {
	x := newHarness(t, h7Text)
	x.setSel(0, selection.Caret(2))
	g := h7Ed(t, x)
	g.marked("k")
	g.marked("かな")
	const disk = "CCCC\nDDDD\n"
	z2Agent(t, x, 0, len(x.text()), disk)
	x.ed.sync()
	g.marked("かなn")
	g.commit("仮名")
	g.frame()
	x.wantText(disk)
}

// The excerpt window stops showing the composition's line: the editor
// takes the marked text back (dropHiddenComposition), and the platform's
// update and commit, sent before it hears, land nowhere.
func TestH7WindowDropsCompositionThenLateCommit(t *testing.T) {
	x := newHarness(t, h7Text)
	hide, _ := h7Window(x, 2)
	x.setSel(0, selection.Caret(2))
	g := h7Ed(t, x)
	g.marked("k")
	g.marked("かな")
	hide()
	g.marked("かなn")
	g.commit("仮名")
	g.frame()
	if h7Person(x.text()) != h7Text || strings.Contains(x.text(), "仮名") {
		t.Errorf("text %q: the late commit landed, or the person's text changed", x.text())
	}
}

// Focus moves to another editor behind the same text input (here a List's
// second excerpt; the comment box and the code are the same shape behind
// the workspace's router) while a composition is open, and the platform's
// commit arrives before it hears. It is the first editor's composition: it
// lands in neither. The two excerpts show the same lines of two files, so
// the first one's offsets are shown text in the second. Today: the commit
// replaces "\nb" of the second file.
func TestH7FocusMovedThenLateCommit(t *testing.T) {
	a := NewDocument(lines(40, "alpha"), buffer.Options{})
	b := NewDocument(lines(40, "beta"), buffer.Options{})
	ia, _ := excerptOf(t, 11, a, offOfLine(a, 5), offOfLine(a, 7))
	ib, _ := excerptOf(t, 21, b, offOfLine(b, 5), offOfLine(b, 7))
	x := newListHarness(t,
		headItem(10, HeadFile, HeadCell{Role: CellPath, Text: "a.go"}), ia,
		headItem(20, HeadFile, HeadCell{Role: CellPath, Text: "b.go"}), ib)
	x.l.FocusItem(x.h, 11)
	_, ea := x.l.Focused()
	ea.sync()
	ea.setSel(0, selection.Caret(offOfLine(a, 5)+2))
	x.frame()
	wantB := b.Buf.Snapshot().Text().String()
	g := h7New(t, x.l.TextInput, func() string {
		if _, ed := x.l.Focused(); ed != nil {
			return ed.Text()
		}
		return ""
	})
	g.marked("k")
	g.marked("かな")
	x.l.FocusItem(x.h, 21) // a click in the other excerpt
	g.commit("仮名")
	x.frame()
	g.frame()
	if got := b.Buf.Snapshot().Text().String(); got != wantB {
		t.Errorf("the first excerpt's commit landed in the second file:\n%q", got)
	}
	if got := a.Buf.Snapshot().Text().String(); strings.Contains(got, "仮名") {
		t.Errorf("the commit sent after the keys moved landed in the first file")
	}
}

// What rv2's retired tests (R87) still hold: every refusal, at every place,
// in every script, never touches the person's text and nothing lands
// twice, and the picture is the platform's at every step (rv2.check).
func TestH7RefusalNeverReachesThePersonsText(t *testing.T) {
	composed := []string{"仮名に", "仮名", "かなに", "かなn", "かな", "漢", "か", "k", "x"}
	for _, rf := range rv2Refusals {
		for _, pl := range rv2Places {
			for _, sc := range rv2Scripts {
				t.Run(rf.name+"/"+pl.name+"/"+sc.name, func(t *testing.T) {
					got, _ := rv2Run(t, pl, rf, sc, true, nil)
					person := got
					for _, c := range composed {
						if strings.Count(got, c) > 1 && c != "k" && c != "か" {
							t.Errorf("text %q: %q landed twice", got, c)
						}
						person = strings.ReplaceAll(person, c, "")
					}
					if person != pl.text {
						t.Errorf("text %q: the person's text is now %q, want %q", got, person, pl.text)
					}
				})
			}
		}
	}
}
