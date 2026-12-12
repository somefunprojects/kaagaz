package ui

import (
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// agentInsert applies an agent edit inserting text before the first
// occurrence of before in a.go.
func revOutlineAgentInsert(t *testing.T, w *Workspace, before, text string) {
	t.Helper()
	doc := w.DocumentOf("a.go")
	snap := doc.Buf.Snapshot()
	at := strings.Index(snap.Text().String(), before)
	if at < 0 {
		t.Fatalf("no %q in a.go", before)
	}
	cs, _ := change.New(snap.Text().Len(), change.Replace{Start: at, End: at, Text: text})
	if _, err := doc.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
}

// BIG (R60a / R84 "no press sequence may loop"; "a click is never refused
// because something else changed"): an agent streaming into a line that
// is no declaration of the list (the body of func Last, below every row)
// on every frame makes every row press re-read and never jump. Five
// clicks on "func Last", each on a freshly painted list, must land once.
func TestRevOutlineAgentStreamNeverLetsARowJump(t *testing.T) {
	w, _, s := newOutline(t, outlineGo)
	s.caretTo(5)
	s.pressDecl()
	for i := range 5 {
		revOutlineAgentInsert(t, w, "_ = x", "y") // the agent's next token, as it streams
		s.click(s.rowAt("func Last"), 1)
		s.frame() // the list as re-read is painted: the person clicks what they see
		if l := w.FileEditor().TextView(); strings.HasPrefix(l.Text.Line(s.caretLine()).String(), "func Last") {
			return
		}
		if !w.dropdown.open() {
			t.Fatalf("click %d: the list closed without a jump", i)
		}
	}
	t.Fatalf("five clicks on a painted row during an agent stream below it never jumped (said %q)", w.Message())
}

// SMALL/BIG (promise 3, R84 "a click resolves against the rows as
// painted"): after a stale press re-reads the list, a second press before
// the new list is painted takes the new row at that index, a declaration
// the person never saw there. The painted row was "func Last"; the press
// must land there or nowhere, never on "func (Box) Width".
func TestRevOutlinePressBeforeRereadPaintJumpsUnseen(t *testing.T) {
	w, _, s := newOutline(t, outlineGo)
	s.caretTo(5)
	s.pressDecl()
	p := s.rowAt("func Last") // as painted
	revOutlineAgentInsert(t, w, "// Width", "func Added() {}\n\n")
	s.click(p, 1) // stale: re-read, no jump
	s.click(p, 1) // a second, separate click before any frame
	s.frame()
	v := w.FileEditor().TextView()
	got := v.Text.Line(s.caretLine()).String()
	if !strings.HasPrefix(got, "func Last") && s.caretLine() != 5+2 {
		t.Fatalf("a press on the painted %q landed on %q, a row never painted there", "func Last", got)
	}
}

// SMALL: when the re-read finds no outline (the text grew past
// godecl.MaxBytes), the list closes, yet the sentence says it is read
// again: a false sentence about what the screen shows.
func TestRevOutlineClosedYetSaysReadAgain(t *testing.T) {
	w, _, s := newOutline(t, outlineGo)
	s.caretTo(5)
	s.pressDecl()
	p := s.rowAt("func Last")
	revOutlineAgentInsert(t, w, "var x", "// "+strings.Repeat("z", 9<<20)+"\n")
	s.click(p, 1)
	if !w.dropdown.open() && strings.Contains(w.Message(), "read again") {
		t.Fatalf("the list closed, yet it says %q", w.Message())
	}
}

// SMALL (latent; the comment's own rule): Unbound must leave out only a
// command no preset gives a key. A command with no standalone key but a
// JetBrains key (R86 plans JetBrains cmd-F12 for outline.show; any key here) whose key
// the host keeps is unbound in that host and must be listed; the filter
// reads standalone only.
func TestRevOutlineUnboundHidesAPresetKeyedCommand(t *testing.T) {
	was := slices.Clone(commandTable)
	defer func() { commandTable = was }()
	for i := range commandTable {
		if commandTable[i].id == CmdOutline {
			commandTable[i].jetbrains = []string{"cmd-alt-shift-U"}
		}
	}
	f12, ok := ParseKey("cmd-alt-shift-U")
	if !ok {
		t.Fatal("key")
	}
	k, err := HostKeymap(PresetJetBrains, nil, []port.Stroke{f12})
	if err != nil {
		t.Fatal(err)
	}
	if len(k.Keys(CmdOutline)) != 0 {
		t.Fatalf("the reserved key stayed: %v", k.Keys(CmdOutline))
	}
	if !slices.Contains(k.Unbound(), CmdOutline) {
		t.Fatalf("the host keeps JetBrains' key for %s, yet Unbound %v does not say so", CmdOutline, k.Unbound())
	}
}
