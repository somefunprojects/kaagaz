package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/godecl"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

const outlineGo = `package a

import "fmt"

// Width is documented.
func Width() int {
	return 1
}

type Box[K comparable] struct {
	k K
}

func (b *Box[K]) Width() int { return 0 }

var x = fmt.Sprint()

func Last() {
	_ = x
}
`

func newOutline(t *testing.T, src string) (*Workspace, *memStore, *surface) {
	t.Helper()
	w, m, s := newMemWorkspace(t, map[string]string{"a.go": src, "b.go": src, "n.txt": src}, "a.go", nil)
	s.c.keep = true
	s.size.X = 1800 // room for the crumb beside the counters
	s.settle()
	return w, m, s
}

// caretTo puts the file's caret at the start of line (0-based), as a key
// or a click would, and paints.
func (s *surface) caretTo(line int) {
	ed := s.w.FileEditor()
	at := ed.TextView().Text.LineStart(line)
	ed.SelectRange(paneHost{s.h}, at, at)
	s.frame()
}

func (s *surface) declCrumb() string { return s.w.lay.fileHead.Decl.Text }

func (s *surface) pressDecl() {
	s.t.Helper()
	if s.w.lay.fileHead.Decl.W <= 0 {
		s.t.Fatalf("no decl crumb in %+v", s.w.lay.fileHead)
	}
	s.pressPiece(s.w.lay.fileHead.Decl)
}

func (s *surface) dropTexts() []string {
	var out []string
	if d := s.w.dropdown; d.open() {
		for _, r := range d.rows {
			out = append(out, r.text)
		}
	}
	return out
}

func (s *surface) caretLine() int {
	v := s.w.FileEditor().TextView()
	return v.Text.OffsetToPoint(v.Selections.Main().Head).Line
}

// Promise 1: the header's path ends with the declaration at the caret,
// painted, following the caret from one frame to the next; none outside
// one; none for another language.
func TestOutlineCrumbFollowsTheCaret(t *testing.T) {
	w, _, s := newOutline(t, outlineGo)
	for line, want := range map[int]string{0: "", 2: "", 4: "", 5: "func Width", 7: "func Width", 9: "type Box", 13: "func (Box) Width", 14: "", 15: "var x", 18: "func Last"} {
		s.caretTo(line)
		if got := s.declCrumb(); got != want || want != "" && !s.shows(want) {
			t.Errorf("line %d: crumb %q, want %q (painted %q)", line, got, want, s.c.texts)
		}
	}
	s.caretTo(9)
	s.key("down") // a key moves the caret: the next frame follows
	s.key("down")
	s.key("down")
	s.key("down")
	s.frame()
	if got := s.declCrumb(); got != "func (Box) Width" {
		t.Fatalf("after the keys: %q", got)
	}
	p := port.Point{X: w.fileRect().Min.X + 120, Y: w.fileRect().Min.Y + 5} // a click on the first line
	s.click(p, 1)
	s.frame()
	if s.caretLine() != 0 || s.declCrumb() != "" {
		t.Fatalf("after a click on line %d: %q", s.caretLine(), s.declCrumb())
	}
	s.load("n.txt")
	if err := w.Open(s.h, "n.txt", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	s.caretTo(5)
	if s.declCrumb() != "" {
		t.Fatalf("a .txt file has %q", s.declCrumb())
	}
}

// Promise 2: a press on the crumb drops the outline in file order, the
// caret's marked; a row puts the caret alone at the start of its line, in
// view, the keys in the file; the next key types there.
func TestOutlineListJumps(t *testing.T) {
	w, _, s := newOutline(t, outlineGo)
	s.caretTo(13)
	w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: '2', Mods: port.ModCmd}) // the keys elsewhere
	s.frame()
	s.pressDecl()
	if got := strings.Join(s.dropTexts(), "|"); got != "func Width|type Box|func (Box) Width|var x|func Last" {
		t.Fatalf("the list: %q", got)
	}
	if !w.dropdown.rows[2].here || w.dropdown.rows[0].here || !s.shows("func Last") {
		t.Fatalf("marked or painted wrong: %+v %q", w.dropdown.rows, s.c.texts)
	}
	s.click(s.rowAt("func Last"), 1)
	s.frame()
	ed := w.FileEditor()
	v := ed.TextView()
	if w.dropdown.open() || s.caretLine() != 17 || !v.Selections.Main().Empty() || len(v.Selections.Ranges()) != 1 ||
		v.Selections.Main().Head != v.Text.LineStart(17) || w.Focus() != "file" {
		t.Fatalf("the jump: open %v, line %d, sel %+v, focus %q", w.dropdown.open(), s.caretLine(), v.Selections, w.Focus())
	}
	if s.declCrumb() != "func Last" {
		t.Fatalf("the crumb after the jump: %q", s.declCrumb())
	}
	s.typeText("Z")
	s.frame()
	if got := ed.TextView().Text.Line(17).String(); got != "Zfunc Last() {\n" && got != "Zfunc Last() {" {
		t.Fatalf("typing after the jump: %q", got)
	}
	w.Run(s.h, CmdMbBack) // one step of back, as go to line's
	s.settle()
	if s.caretLine() != 13 {
		t.Fatalf("back went to line %d", s.caretLine())
	}
}

// Promise 3 (after review: a press goes to the row as painted): a row of
// a list read before the text changed jumps to that declaration where it
// is now; one no longer in the file jumps nowhere, says so, and the list
// is read again.
func TestOutlineStaleRowDoesNotJump(t *testing.T) {
	agent := func(w *Workspace, s *surface, _ *memStore) {
		doc := w.DocumentOf("a.go")
		snap := doc.Buf.Snapshot()
		at := strings.Index(snap.Text().String(), "// Width")
		cs, _ := change.New(snap.Text().Len(), change.Replace{Start: at, End: at, Text: "func Added() {}\n\n"})
		if _, err := doc.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: snap.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name string
		do   func(*Workspace, *surface, *memStore)
		rows string // the list read again
	}{
		{"agent adds", agent, "func Added|func Width|type Box|func (Box) Width|func Last"},
		{"agent removes", func(w *Workspace, s *surface, _ *memStore) {
			doc := w.DocumentOf("a.go")
			snap := doc.Buf.Snapshot()
			from := strings.Index(snap.Text().String(), "type Box")
			to := strings.Index(snap.Text().String(), "func (b")
			cs, _ := change.New(snap.Text().Len(), change.Replace{Start: from, End: to})
			if _, err := doc.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: snap.Rev(), Changes: cs}); err != nil {
				t.Fatal(err)
			}
		}, "func Width|func (Box) Width|func Last"},
		{"typed and undone", func(w *Workspace, s *surface, _ *memStore) {
			s.typeText("// x\n")
			s.frame()
			s.key("cmd-Z")
		}, "func Width|type Box|func (Box) Width|func Last"},
		{"reloaded from disk", func(w *Workspace, s *surface, m *memStore) {
			m.set(memRoot+"/a.go", strings.Replace(outlineGo, "func Last", "func First() {}\n\nfunc Last", 1))
			doc := w.DocumentOf("a.go")
			was := doc.Buf.Snapshot().Rev()
			if !doc.Reload() {
				t.Fatal("no reload")
			}
			for doc.Buf.Snapshot().Rev() == was {
				time.Sleep(time.Millisecond)
			}
		}, "func Width|type Box|func (Box) Width|func First|func Last"},
		{"agent deletes it", func(w *Workspace, s *surface, _ *memStore) {
			doc := w.DocumentOf("a.go")
			snap := doc.Buf.Snapshot()
			from := strings.Index(snap.Text().String(), "func Last")
			cs, _ := change.New(snap.Text().Len(), change.Replace{Start: from, End: snap.Text().Len()})
			if _, err := doc.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: snap.Rev(), Changes: cs}); err != nil {
				t.Fatal(err)
			}
		}, "gone"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, m, s := newOutline(t, outlineGo)
			s.caretTo(5)
			w.FileEditor().TextView()
			s.pressDecl()
			p := s.rowAt("func Last")
			c.do(w, s, m)
			before := w.FileEditor().TextView()
			s.click(p, 1)
			s.frame()
			after := w.FileEditor().TextView()
			if c.rows == "gone" {
				if after.Selections.Main() != before.Selections.Main() || !w.dropdown.open() || slices.Contains(s.dropTexts(), "func Last") ||
					!strings.Contains(w.Message(), "func Last is no longer in the file") {
					t.Fatalf("gone: moved %v, list %q, said %q", after.Selections.Main() != before.Selections.Main(), s.dropTexts(), w.Message())
				}
				return
			}
			if got := after.Text.Line(s.caretLine()).String(); !strings.HasPrefix(got, "func Last") || w.dropdown.open() {
				t.Fatalf("the row went to %q (list open %v)", got, w.dropdown.open())
			}
		})
	}
}

// A tab switch or closing the file closes the list; the press where a row
// was is then the text's, as after the directory list.
func TestOutlineClosesWithTheFile(t *testing.T) {
	for _, how := range []string{"switch", "close"} {
		w, _, s := newOutline(t, outlineGo)
		s.load("b.go")
		if err := w.Open(s.h, "b.go", nil); err != nil {
			t.Fatal(err)
		}
		s.settle()
		s.pressTab("a.go", false)
		s.settle()
		s.caretTo(5)
		s.pressDecl()
		switch how {
		case "switch": // a host's open, or a step back: no key switches tabs
			if err := w.Open(s.h, "b.go", nil); err != nil {
				t.Fatal(err)
			}
		case "close":
			w.Run(s.h, CmdTabClose)
		}
		s.settle()
		if w.dropdown.open() || w.cur.path != "b.go" {
			t.Fatalf("%s: list open %v on %s", how, w.dropdown.open(), w.cur.path)
		}
	}
}

// Promise 4 and R71's closing: a press elsewhere closes the list and only
// that (no caret move, no selection); esc; a second press on the crumb.
func TestOutlineClosesLikeTheDirectoryList(t *testing.T) {
	w, _, s := newOutline(t, outlineGo)
	s.caretTo(5)
	before := w.FileEditor().TextView()
	s.pressDecl()
	p := port.Point{X: w.fileRect().Min.X + 200, Y: w.fileRect().Max.Y - 40}
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
	w.Event(s.h, port.PointerEvent{Kind: port.PointerMove, Pos: port.Point{X: p.X - 150, Y: p.Y - 200}})
	w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: p.X - 150, Y: p.Y - 200}})
	s.frame()
	after := w.FileEditor().TextView()
	if w.dropdown.open() || after.Selections.Main() != before.Selections.Main() || after.Rev != before.Rev {
		t.Fatalf("a press-drag elsewhere did more than close: %+v to %+v", before.Selections.Main(), after.Selections.Main())
	}
	s.pressDecl()
	s.key("escape")
	s.frame()
	if w.dropdown.open() || w.FileEditor().TextView().Rev != before.Rev {
		t.Fatal("esc")
	}
	s.pressDecl()
	s.pressDecl()
	if w.dropdown.open() {
		t.Fatal("a second press on the crumb left the list open")
	}
	s.pressDecl()
	s.pressCrumbAny() // a directory crumb: its list instead
	if w.dropdown.open() && w.dropdown.dir == outlineKey {
		t.Fatal("a directory crumb kept the outline")
	}
	w.Event(s.h, port.FocusEvent{Focused: false})
	s.frame()
}

func (s *surface) pressCrumbAny() {
	if cs := s.w.lay.fileHead.Crumbs; len(cs) > 0 {
		s.pressPiece(cs[len(cs)-1].Piece)
	}
}

// The command opens the list where the crumb is; with no crumb, nothing.
func TestOutlineCommand(t *testing.T) {
	w, _, s := newOutline(t, outlineGo)
	if w.Run(s.h, CmdOutline) || w.dropdown.open() {
		t.Fatal("no crumb, yet the command opened")
	}
	s.caretTo(9)
	if !w.Run(s.h, CmdOutline) || !w.dropdown.open() || w.dropdown.dir != outlineKey {
		t.Fatal("the command did not open the outline")
	}
	s.frame()
	if !s.shows("func Last") {
		t.Fatalf("not painted: %q", s.c.texts)
	}
}

// 2,000 declarations: the list opens marked and in view, scrolls to its
// end, and costs little.
func TestOutlineLong(t *testing.T) {
	var b strings.Builder
	b.WriteString("package a\n\n")
	for i := range 2000 {
		fmt.Fprintf(&b, "func F%04d() {\n\t_ = %d\n}\n\n", i, i)
	}
	w, _, s := newOutline(t, b.String())
	s.caretTo(4 * 1500)
	// a file this big is parsed off the UI goroutine, and the crumb is
	// empty until the parse has ended (DeclAtCaret): waited for, not
	// assumed done by the first frame (it was not, at load)
	s.until("the declarations read", func() bool {
		_, _, _, ready, _ := w.FileEditor().Outline()
		return ready
	})
	s.frame()
	if s.declCrumb() != "func F1499" {
		t.Fatalf("crumb %q", s.declCrumb())
	}
	start := time.Now()
	s.pressDecl()
	took := time.Since(start)
	t.Logf("opened 2000 rows in %v (with a frame)", took)
	if !s.shows("func F1499") || s.shows("func F0000") {
		t.Fatal("the caret's row is not in view")
	}
	w.Event(s.h, port.ScrollEvent{Pos: s.rowAt("func F1499"), Delta: port.Point{Y: 1e7}})
	s.frame()
	if !s.shows("func F1999") {
		t.Fatal("the wheel did not reach the end")
	}
	s.click(s.rowAt("func F1999"), 1)
	s.frame()
	if s.caretLine() != 2+4*1999 {
		t.Fatalf("line %d", s.caretLine())
	}
}

// An unsaved file: the crumb follows the name and its mark, and an edit
// that ends the declaration's lines above the caret takes it away.
func TestOutlineCrumbUnsaved(t *testing.T) {
	w, _, s := newOutline(t, outlineGo)
	s.caretTo(6)
	s.typeText("x := 1\n\t")
	s.frame()
	l := w.lay.fileHead
	if !strings.HasSuffix(l.Name.Text, view.UnsavedMark) || l.Decl.Text != "func Width" || l.Decl.X < l.Name.X+l.Name.W {
		t.Fatalf("unsaved: %+v", l)
	}
	s.typeText("}\n")
	s.frame()
	if s.declCrumb() != "" {
		t.Fatalf("after closing the func above the caret: %q", s.declCrumb())
	}
}

// The front's width order (2026-11-24) in the workspace: at panes of 320,
// 800 and 1280 px, sizes 13 and 28, one pane and two, the name always
// shows; the declaration's crumb shows whenever a directory crumb does;
// the agent's counter is never given up for it; at an 800 px pane, size
// 13, it shows.
func TestOutlineWidths(t *testing.T) {
	src := strings.Replace(outlineGo, "func Last", "func (w *Workspace) paintHeaders", 1)
	for _, one := range []bool{false, true} {
		for _, size := range []float32{13, 28} {
			for _, pane := range []float32{320, 800, 1280} {
				w, _, s := newMemWorkspace(t, map[string]string{"internal/ui/a.go": src}, "internal/ui/a.go", func(c *Config) {
					if one {
						c.Layout = LayoutFile
					}
				})
				s.c.keep = true
				w.codeSize = size
				s.size.X = pane
				if !one {
					s.size.X = 2 * pane
				}
				s.settle()
				s.caretTo(18)
				l := w.lay.fileHead
				var cr, cs []string
				for _, c := range l.Crumbs {
					cr = append(cr, c.Text)
				}
				for _, c := range l.Counters {
					cs = append(cs, c.Text)
				}
				t.Logf("one %v size %v pane %v (header %v): crumbs %q name %q decl %q counters %q", one, size, pane, w.fileTitleRect().Dx(), cr, l.Name.Text, l.Decl.Text, cs)
				var used float32
				for _, c := range l.Crumbs {
					used += c.W
				}
				least := w.cache.Get(w.shaper, "func (Work…", w.th.UI(view.StepUI, 400)).Width // its least form: MinName runes and "…"
				if l.Name.W == 0 || len(cr) > 0 && l.Decl.W == 0 && used >= least || !slices.Contains(cs, "agent: idle") && pane >= 800 {
					t.Errorf("out of order: %+v", l)
				}
				if size == 13 && pane == 800 && l.Decl.W == 0 {
					t.Errorf("no declaration at an 800 px pane, size 13")
				}
			}
		}
	}
}

// A big file (its parse off the frame): the crumb is absent or the
// current revision's, never an older one's; the list opened before the
// parse ends says it is reading, then fills; nothing in it is pressable
// meanwhile.
func TestOutlineWhileParsing(t *testing.T) {
	was := godecl.SyncBytes
	godecl.SyncBytes = 0 // every parse off the frame
	t.Cleanup(func() { godecl.SyncBytes = was })
	w, _, s := newOutline(t, outlineGo)
	s.caretTo(5)
	if s.declCrumb() != "func Width" {
		t.Fatalf("settled: %q", s.declCrumb())
	}
	for i := range 30 {
		doc := w.DocumentOf("a.go")
		snap := doc.Buf.Snapshot()
		old := "func Width"
		at := strings.Index(snap.Text().String(), "func Width")
		if at < 0 {
			at = strings.Index(snap.Text().String(), "func Wodth")
			old = "func Wodth"
		}
		next := map[string]string{"func Width": "func Wodth", "func Wodth": "func Width"}[old]
		cs, _ := change.New(snap.Text().Len(), change.Replace{Start: at, End: at + len(old), Text: next})
		if _, err := doc.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: snap.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
		s.frame()
		if got := s.declCrumb(); got != "" && got != next {
			t.Fatalf("round %d: crumb %q of an older text, want %q or none", i, got, next)
		}
	}
	s.settle()
	s.caretTo(5)
	doc := w.DocumentOf("a.go")
	snap := doc.Buf.Snapshot()
	cs, _ := change.New(snap.Text().Len(), change.Replace{Start: 0, End: 0, Text: "// x\n"})
	if _, err := doc.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	if !w.Run(s.h, CmdOutline) { // the crumb as last painted; the text newer
		t.Fatal("the command did not open")
	}
	if got := s.dropTexts(); len(got) != 1 || got[0] != "Loading symbols…" || !w.dropdown.reading {
		t.Fatalf("before the parse: %q", got)
	}
	if !w.Busy() {
		t.Fatal("not busy while reading")
	}
	s.settle()
	if got := strings.Join(s.dropTexts(), "|"); !strings.HasPrefix(got, "func Width|type Box") || w.dropdown.reading {
		t.Fatalf("after the parse: %q", got)
	}
}

// A 200 KB+ file (parsed off the frame at the default SyncBytes): the
// outline opened while typing says it is reading; a press on that row, and
// typing meanwhile, jump nowhere; once filled it is of the latest text and
// a row jumps.
func TestOutlineBigFileWhileTyping(t *testing.T) {
	var b strings.Builder
	b.WriteString("package a\n\n")
	for i := 0; b.Len() < 220<<10; i++ {
		fmt.Fprintf(&b, "func F%05d() {\n\t_ = %d // padding padding padding padding\n}\n\n", i, i)
	}
	if b.Len() <= godecl.SyncBytes {
		t.Fatal("not big enough")
	}
	w, _, s := newOutline(t, b.String())
	s.caretTo(6)
	for i := 0; s.declCrumb() != "func F00001"; i++ { // the parse ends off the frame, then a frame shows it
		if i > 2000 {
			t.Fatalf("settled: %q", s.declCrumb())
		}
		time.Sleep(time.Millisecond)
		s.frame()
	}
	ed := w.FileEditor()
	at := ed.TextView().Text.LineStart(9) // the blank line after F00001; no frame: the crumb painted stays
	ed.SelectRange(paneHost{s.h}, at, at)
	s.typeText("func Typed() {}\n")
	if !w.Run(s.h, CmdOutline) {
		t.Fatal("did not open")
	}
	if got := s.dropTexts(); len(got) != 1 || got[0] != "Loading symbols…" {
		t.Fatalf("while parsing: %q", got)
	}
	s.typeText("x")
	// A new revision. The frame's header asks for its parse before the
	// dropdown is painted, so the parse may end within the frame: then the
	// list fills from the "x" text here, and an open list is not read again
	// as the text changes (view/DECISIONS "Outline"), so typing after it is
	// not checked against it.
	s.frame()
	last := "func Typed" // the last declaration typed before the list filled
	if w.dropdown.reading {
		before := ed.TextView()
		s.click(port.Point{X: w.lay.dropRows.Min.X + 10, Y: w.lay.dropRows.Min.Y + 5}, 1)
		after := ed.TextView()
		if after.Selections.Main() != before.Selections.Main() || after.Rev != before.Rev || !w.dropdown.open() {
			t.Fatal("a press on the reading row moved or changed something, or closed it")
		}
		// typing meanwhile: no frame until settle, and only a frame fills the list
		s.key("backspace")
		s.typeText("func Typed2() {}\n")
		last = "func Typed2"
	} else {
		t.Log("the parse ended before the frame: the reading row was not pressed")
	}
	s.settle()
	got := s.dropTexts()
	var want []string
	if es, _, _, ready, ok := ed.Outline(); ok && ready {
		for _, e := range es {
			want = append(want, e.Label)
		}
	}
	if !slices.Equal(got, want) || w.dropdown.reading {
		t.Fatalf("filled: %q, the text's outline %q", got[:min(5, len(got))], want[:min(5, len(want))])
	}
	if last == "func Typed2" && (len(got) < 4 || got[2] != "func Typed" || got[3] != "func Typed2") || len(got) < 3 || got[2] != "func Typed" {
		t.Fatalf("filled: %q", got[:min(5, len(got))])
	}
	s.click(s.rowAt(last), 1)
	s.frame()
	if l := ed.TextView().Text.Line(s.caretLine()).String(); !strings.HasPrefix(l, last+"()") {
		t.Fatalf("jumped to %q", l)
	}
}

// R85b with the list open: the close prompt takes the pointer, so the
// list closes when it shows and never covers "discard"; esc keeps editing;
// the file stays until discard is pressed where it is painted.
func TestOutlineWithTheClosePrompt(t *testing.T) {
	w, _, s := newOutline(t, outlineGo)
	s.load("b.go")
	if err := w.Open(s.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if err := w.Open(s.h, "a.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	s.caretTo(5)
	s.typeText("// unsaved\n")
	s.frame()
	s.pressDecl()
	s.key("cmd-W")
	s.settle()
	if w.ModalText() == "" || w.dropdown.open() {
		t.Fatalf("prompt %q, list open %v", w.ModalText(), w.dropdown.open())
	}
	w.Run(s.h, CmdOutline) // a host's palette
	s.frame()
	if w.dropdown.open() {
		t.Fatal("the list opened over the prompt")
	}
	s.key("escape")
	s.settle()
	if w.ModalText() != "" || w.cur.path != "a.go" || !w.cur.doc.Modified() {
		t.Fatal("esc should keep editing")
	}
}

// 320 px at size 28: the name only, nothing overlaps, no crumb is pressable
// that is not painted.
func TestOutlineNarrowBig(t *testing.T) {
	w, _, s := newOutline(t, outlineGo)
	w.codeSize = 28
	s.size.X = 320
	s.settle()
	s.caretTo(18)
	l := w.lay.fileHead
	if l.Name.W == 0 || l.Decl.W > 0 && l.Decl.X+l.Decl.W > w.fileTitleRect().Dx() {
		t.Fatalf("%+v", l)
	}
	if w.Run(s.h, CmdOutline) != (l.Decl.W > 0) {
		t.Fatal("the command opened without a painted crumb, or not with one")
	}
}

// A row's jump never lands under the sticky band: off screen it is
// centred, on screen (also the row the band covers) it is in view below
// the band. Long funcs so that the band shows.
func TestOutlineJumpNotUnderTheBand(t *testing.T) {
	var b strings.Builder
	b.WriteString("package a\n\n")
	for i := range 60 {
		fmt.Fprintf(&b, "func F%02d() {\n", i)
		for j := range 30 {
			fmt.Fprintf(&b, "\t_ = %d\n", j)
		}
		b.WriteString("}\n\n")
	}
	w, _, s := newOutline(t, b.String())
	ed := w.FileEditor()
	line := func(i int) int { return 2 + 33*i }
	for _, c := range []struct{ from, to int }{{40, 5}, {5, 40}, {20, 21}, {21, 20}, {20, 20}} {
		s.caretTo(line(c.from) + 15) // inside F<from>: the band shows it
		s.settle()
		s.pressDecl()
		s.click(s.rowAt(fmt.Sprintf("func F%02d", c.to)), 1)
		s.settle()
		v := ed.TextView()
		if s.caretLine() != line(c.to) || !v.Selections.Main().Empty() {
			t.Fatalf("%v: caret on line %d", c, s.caretLine())
		}
		top, bot, viewH, ok := ed.RowInView(v.Selections.Main().Head)
		_, band, banded := ed.StickyBand()
		t.Logf("%v: row %v..%v, band %v %v", c, top, bot, banded, band.Max.Y)
		if !ok || top < 0 || bot > viewH || banded && top < band.Max.Y-0.5 {
			t.Fatalf("%v: the landing row %v..%v of %v, band %v %v", c, top, bot, viewH, banded, band)
		}
	}
}

// Sides (tabs job A): the list hangs inside the file side's width, a press
// on the other side while it is open only closes it (nothing moves there,
// the keys stay), and a row's jump puts the keys in the file side. A
// narrower file side keeps the width order.
func TestOutlineSides(t *testing.T) {
	long := strings.Replace(outlineGo, "func Last", "func ThisIsAVeryLongFunctionNameThatWouldBeWiderThanAQuarterOfTheWindowForSure", 1)
	for _, split := range []float32{0.25, 0.5} {
		w, _, s := newOutline(t, long)
		w.split = split
		s.size.X = 1600
		s.settle()
		s.caretTo(5)
		s.pressDecl()
		if !w.dropdown.open() || w.lay.dropR.Max.X > w.fileTitleRect().Max.X || w.lay.dropR.Min.X < w.fileTitleRect().Min.X {
			t.Fatalf("split %v: the list %v outside the file side %v", split, w.lay.dropR, w.fileTitleRect())
		}
		rv := w.reviewRect()
		p := port.Point{X: rv.Min.X + rv.Dx()/2, Y: w.lay.dropR.Min.Y + 20}
		focus := w.Focus()
		s.click(p, 1)
		s.frame()
		if w.dropdown.open() || w.Focus() != focus {
			t.Fatalf("split %v: a press on the other side: list %v, focus %q to %q", split, w.dropdown.open(), focus, w.Focus())
		}
		w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: 'R', Mods: port.ModCmd | port.ModAlt}) // the keys to the review side
		s.frame()
		s.pressDecl()
		s.click(s.rowAt("type Box"), 1)
		s.frame()
		if w.Focus() != "file" || s.caretLine() != 9 {
			t.Fatalf("split %v: the jump left the keys in %q, caret line %d", split, w.Focus(), s.caretLine())
		}
		l := w.lay.fileHead
		t.Logf("split %v (side %v px): crumbs %d name %q decl %q", split, w.fileTitleRect().Dx(), len(l.Crumbs), l.Name.Text, l.Decl.Text)
		if l.Name.W == 0 || len(l.Crumbs) > 0 && l.Decl.W == 0 {
			t.Fatalf("split %v: order broken: %+v", split, l)
		}
	}
}
