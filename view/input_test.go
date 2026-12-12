package view

import (
	"errors"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/selection"
)

func TestDefaultKeymapLoadsClean(t *testing.T) {
	l, err := NewKeymapLayer(DemoKeymap, MacKeymap)
	if err != nil {
		t.Fatal(err)
	}
	if sh := l.Shadowed(); len(sh) != 0 {
		t.Errorf("shadowed bindings in the defaults: %v", sh)
	}
}

func TestKeymapLoadErrors(t *testing.T) {
	for name, bad := range map[string][]Binding{
		"unknown command":     {{Keys: "cmd-q", Command: "no.such"}},
		"unknown modifier":    {{Keys: "hyper-q", Command: "edit.undo"}},
		"unknown key":         {{Keys: "cmd-nokey", Command: "edit.undo"}},
		"unknown context key": {{Keys: "cmd-z", Command: "edit.undo", When: "tuesday"}},
		"bad condition":       {{Keys: "cmd-z", Command: "edit.undo", When: "focus &&"}},
		"no keys":             {{Keys: "", Command: "edit.undo"}},
		"undeclared argument": {{Keys: "cmd-z", Command: "edit.undo", Args: Args{Text: "x"}}},
		"undeclared extra":    {{Keys: "cmd-z", Command: "edit.insert", Args: Args{Text: "x", Extra: map[string]string{"register": "a"}}}},
	} {
		if _, err := NewKeymapLayer(Source{Name: "t", Bindings: bad}); err == nil {
			t.Errorf("%s: loaded", name)
		}
	}
}

func problems(err error) (out []Problem) {
	if j, ok := err.(interface{ Unwrap() []error }); ok {
		for _, e := range j.Unwrap() {
			var p Problem
			if errors.As(e, &p) {
				out = append(out, p)
			}
		}
	}
	return out
}

func TestKeymapConflictsAreDecidedExactly(t *testing.T) {
	load := func(bs ...Binding) ([]Problem, error) {
		_, err := NewKeymapLayer(Source{Name: "t", Bindings: bs})
		return problems(err), err
	}
	// same keys, conditions that can hold together: ambiguous, whatever the order
	ps, _ := load(
		Binding{Keys: "escape", Command: "select.collapse", When: "multiCursor"},
		Binding{Keys: "escape", Command: "edit.undo", When: "hasSelection"})
	if len(ps) != 1 || ps[0].Kind != Ambiguous || ps[0].Index != 0 {
		t.Errorf("overlapping conditions: %v", ps)
	}
	// conditions that exclude each other: fine
	for _, pair := range [][2]string{
		{"readOnly", "!readOnly"},
		{"view == editor", "view == review"},
		{"view == editor && !readOnly", "view != editor || readOnly"},
		{"hasSelection && multiCursor", "!(hasSelection && multiCursor)"},
	} {
		if _, err := load(Binding{Keys: "cmd-x", Command: "clipboard.cut", When: pair[0]}, Binding{Keys: "cmd-x", Command: "clipboard.copy", When: pair[1]}); err != nil {
			t.Errorf("%q / %q: %v", pair[0], pair[1], err)
		}
	}
	for _, pair := range [][2]string{
		{"", ""}, {"readOnly", ""}, {"view != editor", "view != review"}, {"focus || readOnly", "!focus"},
	} {
		if ps, _ := load(Binding{Keys: "cmd-x", Command: "clipboard.cut", When: pair[0]}, Binding{Keys: "cmd-x", Command: "clipboard.copy", When: pair[1]}); len(ps) != 1 {
			t.Errorf("%q / %q: not reported", pair[0], pair[1])
		}
	}
	// a key that is a binding and also starts a sequence
	ps, _ = load(Binding{Keys: "cmd-k", Command: "edit.undo"}, Binding{Keys: "cmd-k cmd-s", Command: "file.save"})
	if len(ps) != 1 || ps[0].Kind != PrefixConflict {
		t.Errorf("prefix conflict: %v", ps)
	}
	if _, err := load(Binding{Keys: "cmd-k", Command: "edit.undo", When: "readOnly"}, Binding{Keys: "cmd-k cmd-s", Command: "file.save", When: "!readOnly"}); err != nil {
		t.Errorf("prefix with exclusive conditions: %v", err)
	}
}

func TestKeymapSourcesLayer(t *testing.T) {
	user := Source{Name: "user", Bindings: []Binding{
		{Keys: "cmd-d", Command: "edit.newline"},                    // overrides the base
		{Keys: "cmd-a", Command: ""},                                // unbinds it
		{Keys: "cmd-z", Command: "edit.redo", When: "hasSelection"}, // overrides in one context only
	}}
	l, err := NewKeymapLayer(user, MacKeymap)
	if err != nil {
		t.Fatal(err)
	}
	sh := l.Shadowed()
	if len(sh) != 2 || sh[0].Source != "mac" || sh[0].Keys != "cmd-D" || sh[1].Keys != "cmd-A" { // overridden, and unbound
		t.Errorf("shadowed: %v", sh)
	}
	x := newHarness(t, "ab")
	x.ed.Input = l
	x.cmd('D', 0)
	x.wantText("\nab")
	x.cmd('A', 0)
	x.wantSel("1")
	x.frame() // the change painted: one press undoes it (R60 N2)
	x.cmd('Z', 0)
	x.wantText("ab")
	x.cmd('Z', 0) // nothing selected: the base's redo is not reached, its undo is
	x.frame()
	x.cmd('Z', port.ModShift)
	x.wantText("\nab")
}

func TestKeysResolveToCommands(t *testing.T) {
	x := newHarness(t, "foo bar\n\tbaz\n")
	x.key(port.KeyRight, port.ModAlt)
	x.wantSel("3")
	x.key(port.KeyRight, port.ModAlt|port.ModShift)
	x.wantSel("3>7")
	x.key(port.KeyEscape, 0) // bound only while something is selected
	x.wantSel("7")
	if c := x.ed.Input.Claims(port.Stroke{Key: port.KeyEscape}, x.ed.context()); c != ClaimNo {
		t.Error("escape claimed with nothing to collapse")
	}
	x.key(port.KeyBackspace, port.ModAlt)
	x.wantText("foo \n\tbaz\n")
	x.frame()
	x.cmd('z', 0) // the rune's case does not matter
	x.wantText("foo bar\n\tbaz\n")
	x.frame()
	x.cmd('Z', port.ModShift)
	x.wantText("foo \n\tbaz\n")
	x.key(port.KeyDown, 0)
	x.key(port.KeyTab, port.ModShift)
	x.wantText("foo \nbaz\n")
	x.key(port.KeyF2, 0)
	if !strings.Contains(x.text(), "// agent edit #1") {
		t.Error("F2 did not run the agent")
	}
}

func TestSequences(t *testing.T) {
	x := newHarness(t, "abc")
	x.cmd('K', 0)
	p := x.ed.Input.Pending()
	if p.Keys != "cmd-K" || len(p.Next) != 1 || p.Next[0] != (Continuation{"cmd-S", "file.saveOverwrite"}) {
		t.Errorf("pending %+v", p)
	}
	if s, _ := x.ed.StatusText(); !strings.Contains(s, "cmd-K …") {
		t.Errorf("status %q does not show the pending keys", s)
	}
	x.cmd('S', 0)
	x.doc.WaitSave()
	if st, why := x.doc.Status(); st != SaveFailed || why != "no file name" {
		t.Errorf("cmd-K cmd-S did not run file.saveOverwrite: state %d %q", st, why)
	}
	if x.ed.Input.Pending().Keys != "" {
		t.Error("still pending")
	}
	// a sequence broken by another key runs nothing, eats that key and says so
	x.cmd('K', 0)
	x.key(port.KeyRight, 0)
	x.wantSel("0")
	if !strings.Contains(x.ed.Message(), "cmd-K right is not bound") {
		t.Errorf("message %q", x.ed.Message())
	}
	x.key(port.KeyRight, 0)
	x.wantSel("1")
	// a pointer press or losing focus cancels
	x.cmd('K', 0)
	x.click(0, 0, 1, 0)
	if x.ed.Input.Pending().Keys != "" {
		t.Error("a click did not cancel the pending keys")
	}
	// three strokes
	l, err := NewKeymapLayer(Source{Name: "t", Bindings: []Binding{{Keys: "ctrl-x r t", Command: "edit.insert", Args: Args{Text: "!"}}}})
	if err != nil {
		t.Fatal(err)
	}
	x.ed.Input = l
	x.ed.Event(x.host, port.Stroke{Key: port.KeyRune, Rune: 'x', Mods: port.ModCtrl})
	x.ed.Event(x.host, port.Stroke{Key: port.KeyRune, Rune: 'r'})
	x.ed.Event(x.host, port.Stroke{Key: port.KeyRune, Rune: 't'})
	x.wantText("!abc")
}

func TestNoKeymapSeesKeysDuringComposition(t *testing.T) {
	x := newHarness(t, "ab")
	x.ed.ReplaceText(0, 0, "n")
	x.ed.SetMarkedRange(0, 1)
	if x.ed.context()["composing"] != "true" {
		t.Error("context does not say composing")
	}
	x.key(port.KeyBackspace, 0)
	x.key(port.KeyEscape, 0)
	x.key(port.KeyEnter, 0)
	x.frame()
	x.cmd('Z', 0)
	x.wantText("nab") // every key was the input method's
	x.ed.ReplaceText(0, 1, "你")
	x.ed.SetMarkedRange(0, 0)
	x.key(port.KeyBackspace, 0)
	x.wantText("ab")
}

func TestCommandResults(t *testing.T) {
	x := newHarness(t, "ab\n")
	for _, tc := range []struct {
		name string
		want Result
	}{
		{"cursor.charLeft", Failed}, // at the start: the motion cannot move
		{"cursor.charRight", Done},
		{"select.collapse", NotApplicable},
		{"select.charRight", Done},
		{"select.collapse", Done},
		{"edit.undo", Failed},
		{"delete.charRight", Done},
		{"cursor.docEnd", Failed}, // already there
		{"delete.charRight", Failed},
		{"select.addNextOccurrence", Done},   // selects the word
		{"select.addNextOccurrence", Failed}, // there is no other "ab"
	} {
		if got := x.doArgs(tc.name, Args{}); got != tc.want {
			t.Errorf("%s: result %d, want %d (text %q, selection %s)", tc.name, got, tc.want, x.text(), x.sel())
		}
	}
	// count is universal: a command that does not declare it is repeated
	if c, _ := LookupCommand("edit.newline"); c.declares("count") {
		t.Fatal("edit.newline declares count: pick another command for this test")
	}
	x = newHarness(t, "ab")
	x.do("cursor.charRight")
	x.doArgs("edit.newline", Args{Count: 3})
	x.wantText("a\n\n\nb")
	x.doArgs("cursor.charLeft", Args{Count: 2})
	x.wantSel("2")
	if _, err := x.ed.Exec(x.host, "edit.undo", Args{Text: "x"}); err == nil {
		t.Error("an undeclared argument was accepted")
	}
	if _, err := x.ed.Exec(x.host, "no.such", Args{}); err == nil {
		t.Error("an unknown command ran")
	}
}

// modalLayer is a different input layer, to show that one can be swapped
// in and what the host gives it: letters are commands, digits are counts,
// "d" is an operator that reads the text and selection, computes its span
// with a motion from the shared table, and edits in one undo group.
type modalLayer struct {
	count   int
	pending rune
}

func (m *modalLayer) Claims(port.Stroke, Context) Claim { return ClaimNo }
func (m *modalLayer) Key(port.Stroke, LayerHost)        {}
func (m *modalLayer) Reset()                            { m.count, m.pending = 0, 0 }
func (m *modalLayer) Pending() PendingInfo {
	if m.pending == 0 {
		return PendingInfo{}
	}
	return PendingInfo{Keys: string(m.pending)}
}
func (m *modalLayer) Context(set func(k, v string)) {
	set("modal.mode", "normal")
}

var modalMotions = map[rune]string{'l': "charRight", 'h': "charLeft", 'w': "wordRight", 'j': "lineDown", '$': "lineEnd"}

func (m *modalLayer) Text(s string, h LayerHost) {
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			m.count = m.count*10 + int(r-'0')
			continue
		case r == 'd' && m.pending == 0:
			m.pending = 'd'
			continue
		case modalMotions[r] != "" && m.pending == 'd': // operator × motion
			mo, _ := h.Motion(modalMotions[r])
			c := h.MotionCtx(m.count)
			pos := h.Snapshot().Selections.Main().Head
			to, ok := pos, true
			for range max(1, m.count) {
				if to, ok = mo.Fn(c, to); !ok {
					break
				}
			}
			if ok { // an operator does nothing when its motion fails
				sel, _ := selection.New(0, selection.Range{Anchor: pos, Head: to})
				h.SetSelections(sel)
				s := h.BeginEdit("delete")
				h.Exec("delete.charRight", Args{})
				h.Exec("edit.insert", Args{Text: "_"})
				s.End()
			}
		case modalMotions[r] != "":
			h.Exec("cursor."+modalMotions[r], Args{Count: m.count})
		}
		m.count, m.pending = 0, 0
	}
}

func TestAnotherInputLayer(t *testing.T) {
	RegisterContextKey("modal.mode")
	x := newHarness(t, "one two three four\nb\nc\nd\ne\n")
	x.ed.Input = &modalLayer{}
	if x.ed.context()["modal.mode"] != "normal" {
		t.Error("the layer's context key is missing")
	}
	x.typ("3l")
	x.wantSel("3")
	x.typ("2w")
	x.wantSel("13")
	x.typ("d$") // delete to the end of the line, leave a mark: one undo step
	x.wantText("one two three_\nb\nc\nd\ne\n")
	x.typ("d$") // at the end of the line the motion fails: nothing happens
	x.wantText("one two three_\nb\nc\nd\ne\n")
	x.typ("3j")
	x.wantSel("20")
	x.key(port.KeyBackspace, 0) // this layer claims no keys
	x.wantText("one two three_\nb\nc\nd\ne\n")
	x.do("edit.undo")
	x.wantText("one two three four\nb\nc\nd\ne\n")
}

func TestMotionsAreUsableWithoutAView(t *testing.T) {
	x := newHarness(t, "alpha beta\ngamma\n")
	x.ed.sync()
	c := &MotionCtx{Text: x.ed.text, Count: 1}
	if got, ok := Motions["wordRight"].Fn(c, 0); got != 5 || !ok {
		t.Errorf("wordRight %d %v", got, ok)
	}
	if got, ok := Motions["lineDown"].Fn(c, 3); got != 14 || !ok { // no layout: the byte column
		t.Errorf("lineDown %d %v", got, ok)
	}
	if _, ok := Motions["charLeft"].Fn(c, 0); ok {
		t.Error("charLeft at the start did not fail")
	}
	if _, ok := Motions["docEnd"].Fn(c, 17); ok {
		t.Error("docEnd at the end did not fail")
	}
	if Motions["lineDown"].Kind != Linewise || Motions["charLeft"].Kind != Exclusive || !Motions["docStart"].Jump {
		t.Error("motion kinds")
	}
	word, line := TextObjects["word"].Fn, TextObjects["line"].Fn
	if r, ok := word(c, selection.Caret(7), false); !ok || r != (selection.Range{Anchor: 6, Head: 10}) {
		t.Errorf("word object %+v", r)
	}
	r, _ := line(c, selection.Caret(7), false)
	if r != (selection.Range{Anchor: 0, Head: 11}) {
		t.Errorf("line object %+v", r)
	}
	if r, _ = line(c, r, false); r != (selection.Range{Anchor: 0, Head: 11}) { // whole lines already: the same lines
		t.Errorf("line object again %+v", r)
	}
	if r, _ := line(c, selection.Caret(7), true); r != (selection.Range{Anchor: 0, Head: 10}) {
		t.Errorf("inner line %+v", r)
	}
}

func TestEveryCommandRuns(t *testing.T) {
	names := Commands()
	if len(names) < 50 {
		t.Fatalf("only %d commands", len(names))
	}
	for _, n := range names {
		x := newHarness(t, "\tfoo bar foo\n  second line\nthird\n")
		x.setSel(1, selection.Caret(2), selection.Range{Anchor: 5, Head: 8})
		x.host.clip = "clip"
		c, _ := LookupCommand(n)
		a := Args{Count: 2}
		if c.declares("text") {
			a.Text = "T"
		}
		x.doArgs(n, a)
		x.doc.WaitSave()
		x.frame()
		if c.Doc == "" || !strings.Contains(n, ".") {
			t.Errorf("%s: no doc, or not namespace.name", n)
		}
	}
}
