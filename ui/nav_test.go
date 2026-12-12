package ui

// Back and forward through jumps (nav.go): one history per window.

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

// navLines is n numbered lines: "line 1\n" .. "line n\n".
func navLines(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	return b.String()
}

func newNav(t *testing.T) (*Workspace, *memStore, *surface) {
	t.Helper()
	w, m, s := newMemWorkspace(t, map[string]string{
		"a.go": navLines(300),
		"b.go": navLines(300),
		"c.go": navLines(300),
		"d.go": navLines(10),
	}, "a.go", nil)
	s.c.keep = true
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()
	return w, m, s
}

// at is the file shown and its caret's line (from 1), with the keys' pane.
func navAt(w *Workspace) string {
	text := w.cur.doc.Buf.Snapshot().Text()
	m := w.cur.ed.Selections().Main()
	return fmt.Sprintf("%s:%d %s", w.cur.path, text.OffsetToPoint(m.Head).Line+1, w.Focus())
}

func (s *surface) navGoto(n int) {
	s.t.Helper()
	if !s.w.Run(s.h, CmdGoToLine) {
		s.t.Fatal("no go to line")
	}
	s.typ(fmt.Sprint(n))
	s.press(port.KeyEnter, 0)
	s.settle()
}

func (s *surface) back(want string) {
	s.t.Helper()
	s.w.Run(s.h, CmdNavBack)
	s.settle()
	if got := navAt(s.w); got != want {
		s.t.Fatalf("back: at %s, want %s (%q)", got, want, s.w.Message())
	}
}

func (s *surface) forward(want string) {
	s.t.Helper()
	s.w.Run(s.h, CmdNavForward)
	s.settle()
	if got := navAt(s.w); got != want {
		s.t.Fatalf("forward: at %s, want %s (%q)", got, want, s.w.Message())
	}
}

// inView reports whether the caret's row is wholly in the file pane's view:
// every place back lands on is shown by the jump rule.
func (s *surface) caretInView() bool {
	m := s.w.cur.ed.Selections().Main()
	top, bot, h, ok := s.w.cur.ed.RowInView(m.Head)
	return ok && top >= 0 && bot <= h
}

// go to line, a file opened (a host's Open, quick open's route), and back
// and forward through them; a new jump drops forward.
func TestNavGotoAndFiles(t *testing.T) {
	w, _, s := newNav(t)
	s.navGoto(200)
	s.navGoto(50)
	s.open("b.go")
	s.navGoto(120)
	s.back("b.go:1 file")
	s.back("a.go:50 file")
	if !s.caretInView() {
		t.Fatal("back left the caret out of view")
	}
	s.back("a.go:200 file")
	if !s.caretInView() {
		t.Fatal("back left the caret out of view")
	}
	s.back("a.go:1 file")
	s.forward("a.go:200 file")
	s.forward("a.go:50 file")
	s.forward("b.go:1 file")
	s.forward("b.go:120 file")
	s.w.Run(s.h, CmdNavForward)
	s.settle()
	if navAt(w) != "b.go:120 file" || w.Message() != "no later place to go forward to" {
		t.Fatalf("forward at the end: %s %q", navAt(w), w.Message())
	}
	s.back("b.go:1 file")
	s.back("a.go:50 file")
	s.navGoto(10) // a new jump: forward's places are gone
	if len(w.nav.fwd) != 0 {
		t.Fatalf("forward kept %d places after a new jump", len(w.nav.fwd))
	}
	s.back("a.go:50 file")
	s.forward("a.go:10 file")
}

// a place moved within by arrows: forward returns to where back was pressed.
func TestNavForwardIsWhereBackWasPressed(t *testing.T) {
	w, _, s := newNav(t)
	s.navGoto(100)
	for range 3 {
		s.press(port.KeyDown, 0)
	}
	s.settle()
	if navAt(w) != "a.go:103 file" {
		t.Fatalf("arrows: %s", navAt(w))
	}
	s.back("a.go:1 file")
	s.forward("a.go:103 file")
}

// find's next and previous are jumps; back from the box closes it (as esc).
func TestNavFind(t *testing.T) {
	w, _, s := newNav(t)
	s.navGoto(5)
	w.Run(s.h, CmdFind)
	s.typ("line 250")
	s.press(port.KeyEnter, 0)
	s.settle()
	if !strings.HasPrefix(navAt(w), "a.go:250") {
		t.Fatalf("find: %s", navAt(w))
	}
	s.press(port.KeyEnter, 0) // the next match: none other, it stays
	s.settle()
	s.back("a.go:5 file")
	if w.inp != nil {
		t.Fatal("back left find's box open")
	}
	s.forward("a.go:250 file")
}

// edits above the place, by the person and by an agent, and a truncation
// below it: back lands on the same text, or the end.
func TestNavFollowsEdits(t *testing.T) {
	w, _, s := newNav(t)
	s.navGoto(100) // the place left: line 100
	s.navGoto(1)
	s.typ("person\n") // a line above it, typed
	doc := w.cur.doc
	snap := doc.Buf.Snapshot()
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: 0, End: 0, Text: "agent\nagent\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := doc.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	s.back("a.go:103 file")
	text := doc.Buf.Snapshot().Text()
	if l := text.LineStart(text.OffsetToPoint(w.cur.ed.Selections().Main().Head).Line); !strings.HasPrefix(text.Slice(l, l+8).String(), "line 100") {
		t.Fatalf("back is on %q, not line 100", text.Slice(l, l+8).String())
	}
	// truncated below the place: the end
	s.navGoto(250)
	s.navGoto(2)
	snap = doc.Buf.Snapshot()
	cut := snap.Text().LineStart(10)
	cs, err = change.New(snap.Text().Len(), change.Replace{Start: cut, End: snap.Text().Len()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := doc.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	w.Run(s.h, CmdNavBack)
	s.settle()
	if h := w.cur.ed.Selections().Main().Head; h != doc.Buf.Snapshot().Text().Len() {
		t.Fatalf("back into a truncated file: caret %d, want the end %d", h, doc.Buf.Snapshot().Text().Len())
	}
}

// 150 jumps: 100 kept; back at the start says one line.
func TestNavCap(t *testing.T) {
	w, _, s := newNav(t)
	for i := range 150 {
		s.navGoto(i%280 + 2)
	}
	if n := len(w.nav.back) + len(w.nav.fwd); n != navCap {
		t.Fatalf("%d places kept, want %d", n, navCap)
	}
	for range navCap {
		w.Run(s.h, CmdNavBack)
	}
	s.settle()
	if navAt(w) != "a.go:51 file" { // the 51st jump left line 51 (the 50 before it dropped)
		t.Fatalf("the oldest kept: %s", navAt(w))
	}
	w.Run(s.h, CmdNavBack)
	if w.Message() != "no earlier place to go back to" {
		t.Fatalf("back at the start: %q", w.Message())
	}
}

// presses before the next frame (key repeat) each take a step.
func TestNavKeyRepeat(t *testing.T) {
	w, _, s := newNav(t)
	for _, n := range []int{10, 20, 30, 40} {
		s.navGoto(n)
	}
	for range 3 {
		w.Event(s.h, port.KeyEvent{Key: port.KeyRune, Rune: '-', Mods: port.ModCtrl})
	}
	s.settle()
	if navAt(w) != "a.go:10 file" {
		t.Fatalf("three presses: %s", navAt(w))
	}
	w.Event(s.h, port.KeyEvent{Key: port.KeyRune, Rune: '-', Mods: port.ModCtrl | port.ModShift})
	s.settle()
	if navAt(w) != "a.go:20 file" {
		t.Fatalf("forward: %s", navAt(w))
	}
}

// results: a file entered from them (its tab), back to the results as
// they were, forward to the file; a file entered in place (undo's) and
// back; results closed are skipped.
func TestNavMultibuffer(t *testing.T) {
	w, _, s := newNav(t)
	if err := w.OpenMultibuffer(s.h, []string{"b.go:100-110", "c.go:200-210"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	res := w.listResults()
	if !w.mbEnter(s.h, res, 0) {
		t.Fatal("no file entered")
	}
	s.settle()
	if w.Focus() != "file" || w.cur.path != "b.go" {
		t.Fatalf("enter: %s %s", w.Focus(), w.cur.path)
	}
	at := navAt(w)
	w.Run(s.h, CmdNavBack)
	s.settle()
	if w.Focus() != "results" || w.listResults() != res {
		t.Fatalf("back did not show the results: %s", w.Focus())
	}
	s.forward(at)
	w.Run(s.h, CmdNavBack) // the results, again
	s.settle()
	s.back("a.go:1 file") // where they were opened from
}

// a definition: back to the click, forward to the name; back while it is
// asked for drops it (R72: the person moved on) and nothing races.
func TestNavDefinition(t *testing.T) {
	r := newDefRig(t)
	a := r.click("Helper")
	a.answer <- defAt("b.go")
	r.settle()
	r.wantAt("b.go", "Helper")
	r.back("a.go:4 file")
	r.w.Run(r.h, CmdNavForward)
	r.settle()
	if r.w.cur.path != "b.go" || r.selected() != "Helper" {
		t.Fatalf("forward: %s %q", r.w.cur.path, r.selected())
	}
	r.back("a.go:4 file")

	b := r.click("Other")
	r.w.Event(r.h, port.KeyEvent{Key: port.KeyRune, Rune: '-', Mods: port.ModCtrl}) // back, while it is asked
	r.frame()
	b.answer <- defAt("c.go")
	r.settle()
	if r.w.cur.path == "c.go" {
		t.Fatal("the definition landed after back")
	}
}

// back from inside the comment box: the box's words kept as a draft.
func TestNavFromCommentBox(t *testing.T) {
	w, _, s := newNav(t)
	s.navGoto(100)
	w.Run(s.h, CmdComment)
	s.settle()
	if w.comp == nil {
		t.Fatal("no comment box")
	}
	s.typ("half a thought")
	w.Event(s.h, port.KeyEvent{Key: port.KeyRune, Rune: '-', Mods: port.ModCtrl})
	s.settle()
	if w.comp != nil && w.target() == paneComposer {
		t.Fatal("the box kept the keys")
	}
	if navAt(w) != "a.go:1 file" {
		t.Fatalf("back from the box: %s", navAt(w))
	}
	found := false
	for _, v := range w.cfg.Book.List("a.go") {
		found = found || strings.Contains(v.Body, "half a thought")
	}
	if !found && (w.comp == nil || !strings.Contains(w.comp.ed.Text(), "half a thought")) {
		t.Fatal("the box's words were lost")
	}
}

// the keys: nav.back and nav.forward under each preset and standalone;
// mb.back is nav.back for a host's Bind and Run.
func TestNavKeys(t *testing.T) {
	key := func(spec string) port.Stroke {
		s, ok := ParseKey(spec)
		if !ok {
			t.Fatalf("bad key %q", spec)
		}
		return s
	}
	vs, jb, sa := PresetKeymap(PresetVSCode), PresetKeymap(PresetJetBrains), StandaloneKeymap()
	for _, c := range []struct {
		k    Keymap
		key  string
		want string
	}{
		{vs, "ctrl-minus", CmdNavBack}, {vs, "ctrl-shift-minus", CmdNavForward},
		{jb, "cmd-[", CmdNavBack}, {jb, "cmd-alt-left", CmdNavBack}, {jb, "cmd-]", CmdNavForward}, {jb, "cmd-alt-right", CmdNavForward},
		{jb, "ctrl-minus", ""}, {jb, "ctrl-shift-minus", ""}, // the stopgap gone
		{vs, "cmd-alt-left", ""}, {vs, "cmd-alt-right", ""}, // VS Code's previous / next tab (the tabs manager's), not back
		{sa, "ctrl-minus", CmdNavBack}, {sa, "ctrl-shift-minus", CmdNavForward},
	} {
		if got := c.k.Command(key(c.key)); got != c.want && !(c.want == "" && got != CmdNavBack && got != CmdNavForward) {
			t.Errorf("%s: %q, want %q", c.key, got, c.want)
		}
	}
	k, err := HostKeymap(PresetVSCode, map[string][]port.Stroke{"mb.back": {key("ctrl-alt-shift-B")}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if k.Command(key("ctrl-alt-shift-B")) != CmdNavBack {
		t.Fatal("a Bind of mb.back is not nav.back's")
	}
	if _, err := HostKeymap(PresetVSCode, map[string][]port.Stroke{"mb.back": {key("ctrl-alt-shift-B")}, CmdNavBack: {key("ctrl-alt-shift-N")}}, nil); err == nil {
		t.Fatal("mb.back and nav.back bound both")
	}
	w, _, s := newNav(t)
	s.navGoto(80)
	w.Run(s.h, "mb.back")
	s.settle()
	if navAt(w) != "a.go:1 file" {
		t.Fatalf("Run(mb.back): %s", navAt(w))
	}
}

// a host's Open at lines is a jump; back returns, forward goes again.
func TestNavOpenAtLines(t *testing.T) {
	w, _, s := newNav(t)
	s.navGoto(30)
	if err := w.Open(s.h, "b.go", &wire.LineRange{From: 150, To: 150}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if navAt(w) != "b.go:150 file" && !strings.HasPrefix(navAt(w), "b.go:15") {
		t.Fatalf("open at lines: %s", navAt(w))
	}
	at := navAt(w)
	s.back("a.go:30 file")
	s.forward(at)
}

// a closed file's places let go of its buffer (they keep numbers).
func TestNavClosedLetsGo(t *testing.T) {
	w, _, s := newNav(t)
	s.navGoto(40)
	buf := w.cur.doc.Buf
	s.open("b.go")
	if err := w.CloseFile(s.h, "a.go"); err != nil {
		t.Fatal(err)
	}
	s.settle()
	for _, p := range append(append([]navPlace(nil), w.nav.back...), w.nav.fwd...) {
		if p.buf == buf || p.itemBuf == buf {
			t.Fatal("a closed file's buffer kept by the history")
		}
	}
	w.Run(s.h, CmdNavBack) // a.go is closed: passed over, nothing else
	s.settle()
	if w.cur.path != "b.go" || w.tabs["a.go"] != nil {
		t.Fatalf("back read the closed a.go: %s", w.cur.path)
	}
}

// two results tabs: back between them; one closed is skipped.
func TestNavResultsTabs(t *testing.T) {
	w, _, s := newNav(t)
	if err := w.OpenMultibuffer(s.h, []string{"b.go:100-110"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	first := w.listResults()
	if err := w.openResults(s.h, byLookup, "other", []mbExcerpt{{spec: "c.go:5-9", path: "c.go", ranges: first.xs[0].ranges}}, false); err != nil {
		t.Fatal(err)
	}
	s.settle()
	second := w.listResults()
	if second == first {
		t.Fatal("premise: one results tab")
	}
	w.Run(s.h, CmdNavBack)
	s.settle()
	if w.listResults() != first || w.Focus() != "results" {
		t.Fatal("back did not show the first results")
	}
	w.Run(s.h, CmdNavForward)
	s.settle()
	if w.listResults() != second {
		t.Fatal("forward did not show the second results")
	}
	w.closeResults(s.h, w.resultsTab(first), false)
	s.settle()
	s.back("a.go:1 file") // the first results' place skipped
}

// reopen: three tabs closed come back newest first, each at its caret;
// one deleted from the disk meanwhile is skipped with one line; with none
// left one line says so.
func TestReopenClosedTabs(t *testing.T) {
	w, m, s := newNav(t)
	s.open("b.go")
	s.navGoto(20)
	s.open("c.go")
	s.navGoto(30)
	s.open("a.go")
	s.navGoto(10)
	s.open("d.go") // a fourth tab, so the last close has a neighbour
	for _, n := range []string{"b.go", "c.go", "a.go"} {
		if err := w.CloseFile(s.h, n); err != nil {
			t.Fatal(err)
		}
		s.settle()
	}
	w.Run(s.h, CmdTabReopen)
	s.settle()
	if navAt(w) != "a.go:10 file" {
		t.Fatalf("first reopen: %s", navAt(w))
	}
	m.mu.Lock()
	delete(m.files, memRoot+"/c.go")
	m.mu.Unlock()
	w.Run(s.h, CmdTabReopen) // c.go is gone: skipped, b.go reopened
	s.settle()
	if navAt(w) != "b.go:20 file" || w.tabs["c.go"] != nil {
		t.Fatalf("second reopen: %s, c.go held %v (%q)", navAt(w), w.tabs["c.go"] != nil, w.Message())
	}
	w.Run(s.h, CmdTabReopen)
	s.settle()
	if w.Message() != "no closed tab to reopen" {
		t.Fatalf("nothing left: %q", w.Message())
	}
}

// a tab closed with its unsaved edits discarded (R85b) reopens with the
// disk's text, never the discarded edits; key repeat reopens one per press.
func TestReopenAfterDiscard(t *testing.T) {
	w, s := newTabs(t, "a.go", "b.go", "c.go")
	b := s.open("b.go")
	b.ed.ReplaceText(0, 0, "typed ")
	s.settle()
	s.key("cmd-W")
	s.settle()
	s.discardPrompt()
	if w.tabs["b.go"] != nil {
		t.Fatal("premise: b.go closed")
	}
	s.open("c.go")
	if err := w.CloseFile(s.h, "c.go"); err != nil {
		t.Fatal(err)
	}
	s.settle()
	s.key("cmd-shift-T")
	s.key("cmd-shift-T") // before the next frame
	s.settle()
	bt, ct := w.tabs["b.go"], w.tabs["c.go"]
	if bt == nil || ct == nil || w.fileTab(bt) == nil || w.fileTab(ct) == nil {
		t.Fatalf("two presses: b.go %v, c.go %v", bt != nil, ct != nil)
	}
	if got := bt.doc.Buf.Snapshot().Text().String(); got != "one\ntwo\n" {
		t.Fatalf("reopened with %q, want the disk's", got)
	}
}

// the reopen key per preset: VS Code and standalone cmd-shift-T, JetBrains none.
func TestReopenKeys(t *testing.T) {
	k, _ := ParseKey("cmd-shift-T")
	if PresetKeymap(PresetVSCode).Command(k) != CmdTabReopen || StandaloneKeymap().Command(k) != CmdTabReopen {
		t.Fatal("cmd-shift-T is not reopen")
	}
	if len(PresetKeymap(PresetJetBrains).Keys(CmdTabReopen)) != 0 {
		t.Fatal("JetBrains has a reopen key")
	}
}

// quick open's (and the crumbs') way to a file is a jump.
func TestNavQuickOpen(t *testing.T) {
	w, _, s := newNav(t)
	s.navGoto(70)
	w.openFile(s.h, memRoot+"/c.go", "c.go", true)
	s.settle()
	if w.cur.path != "c.go" {
		t.Fatalf("quick open: %s", w.cur.path)
	}
	s.back("a.go:70 file")
	s.forward("c.go:1 file")
}

// fifty agent Opens with no input of the person's between are one step:
// one back returns to where the person was (the manager's ruling).
func TestNavAgentFlood(t *testing.T) {
	w, _, s := newNav(t)
	s.navGoto(77)
	for i := range 50 {
		f := []string{"b.go", "c.go", "a.go"}[i%3]
		if err := w.Open(s.h, f, &wire.LineRange{From: i + 2, To: i + 2}); err != nil {
			t.Fatal(err)
		}
	}
	s.settle()
	s.back("a.go:77 file")
	w.Run(s.h, CmdNavForward)
	s.settle()
	if len(w.nav.fwd) != 0 {
		t.Fatal("more than one step forward")
	}
	// an Open after a key of the person's is a step of its own
	s.navGoto(5) // in the file the last Open showed
	at := navAt(w)
	_ = w.Open(s.h, "b.go", &wire.LineRange{From: 9, To: 9})
	s.settle()
	s.back(at)
}

// back and forward never read a file from disk (the ruling after
// rev-keys-nav2): a place in a closed file is passed over, one line says
// so and names the reopen key; the places stay in the history, and
// reopening the tab makes them reachable again.
func TestNavSkipsClosedFiles(t *testing.T) {
	w, _, s := newNav(t)
	s.navGoto(10) // places: a:1, a:10, b:1, b:20, c:1; here c:30
	s.open("b.go")
	s.navGoto(20)
	s.open("c.go")
	s.navGoto(30)
	if err := w.CloseFile(s.h, "b.go"); err != nil {
		t.Fatal(err)
	}
	s.settle()
	s.back("c.go:1 file")
	s.back("a.go:10 file")                                                                      // b:20 and b:1 passed over
	if w.Message() != "skipped b.go, closed; cmd-shift-T reopens it" || w.tabs["b.go"] != nil { // never read: no document for it
		t.Fatalf("back over closed b.go: %q, b.go held %v", w.Message(), w.tabs["b.go"] != nil)
	}
	s.forward("c.go:1 file") // forward passes them over too
	if !strings.HasPrefix(w.Message(), "skipped b.go, closed") {
		t.Fatalf("forward: %q", w.Message())
	}
	s.forward("c.go:30 file")
	s.back("c.go:1 file")
	w.Run(s.h, CmdTabReopen) // b.go again: its places are reachable
	s.settle()
	if w.cur.path != "b.go" {
		t.Fatalf("reopen: %s", w.cur.path)
	}
	s.back("c.go:1 file")
	s.back("b.go:20 file")
	s.back("b.go:1 file")
	s.back("a.go:10 file")
}

// held back before a frame over closed files: each press passes them
// over, none reads, none erases them.
func TestNavRepeatOverClosedFiles(t *testing.T) {
	w, _, s := newNav(t)
	s.navGoto(10)
	s.open("b.go")
	s.navGoto(20)
	s.open("c.go")
	if err := w.CloseFile(s.h, "b.go"); err != nil {
		t.Fatal(err)
	}
	s.settle()
	back := port.KeyEvent{Key: port.KeyRune, Rune: '-', Mods: port.ModCtrl}
	for range 3 {
		w.Event(s.h, back) // a:10, a:1, then nothing
	}
	s.settle()
	if navAt(w) != "a.go:1 file" || w.Message() != "no earlier place to go back to" {
		t.Fatalf("three backs: %s %q", navAt(w), w.Message())
	}
	s.forward("a.go:10 file")
	s.forward("c.go:1 file") // b.go's places passed over again, still kept
	if !strings.HasPrefix(w.Message(), "skipped b.go, closed") {
		t.Fatalf("forward: %q", w.Message())
	}
}
