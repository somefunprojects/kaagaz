package view

import (
	"fmt"
	"sort"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// Args are a command's arguments. A command reads only the ones it
// declares in Params; the keymap loader refuses a binding that passes
// another.
type Args struct {
	Count int               // "count": repeat count; 0 means 1
	Text  string            // "text"
	Extra map[string]string // the rare rest, by parameter name
}

// ParamKind is the type of a declared parameter.
type ParamKind uint8

const (
	ParamInt ParamKind = iota
	ParamString
	ParamRune
	ParamBool
	ParamEnum
)

// Param declares one argument a command reads.
type Param struct {
	Name     string
	Kind     ParamKind
	Optional bool
}

// Result is what a command reports.
type Result uint8

const (
	// Done: the command did what it is for.
	Done Result = iota
	// Failed: it applies here but could not do it (a motion at the edge of
	// the text, an edit to a read-only file, an undo that was refused). A
	// macro stops; an operator does nothing.
	Failed
	// NotApplicable: there was nothing for it to act on (collapse with one
	// caret). A key bound to it falls through to the next binding.
	NotApplicable
)

// CmdFlags describe a command to dispatchers, recorders and palettes.
type CmdFlags uint8

const (
	// FlagEdits commands change the text as the human; they fail on a
	// read-only document without running.
	FlagEdits CmdFlags = 1 << iota
	// FlagMotion commands only move or extend selections.
	FlagMotion
	// FlagQuiet commands do not bring the main caret into view afterwards
	// (copying, saving, select all, the agent's edits).
	FlagQuiet
	// FlagRepeatable commands are what "repeat the last change" repeats.
	FlagRepeatable
	// FlagJump commands leave the place they came from far behind.
	FlagJump
)

// Ctx is what a running command gets: the editor and the host of the
// event that invoked it.
type Ctx struct {
	Ed   *Editor
	Host port.Host
}

// Command is one named action. Everything the editor can do to its text or
// selection from the keyboard is a Command in the one table below; input
// layers only choose names and arguments.
type Command struct {
	Name   string // namespace.verbNoun, stable
	Doc    string
	Params []Param
	Flags  CmdFlags
	Run    func(cx *Ctx, a Args) Result
}

func (c *Command) declares(name string) bool {
	for _, p := range c.Params {
		if p.Name == name {
			return true
		}
	}
	return false
}

// checkArgs reports an argument the command does not declare. A count is
// always allowed: a command that does not declare it is repeated.
func (c *Command) checkArgs(a Args) error {
	if a.Text != "" && !c.declares("text") {
		return fmt.Errorf("command %s takes no text", c.Name)
	}
	for k := range a.Extra {
		if !c.declares(k) {
			return fmt.Errorf("command %s takes no argument %q", c.Name, k)
		}
	}
	return nil
}

var commandTable = map[string]*Command{}

// Register adds a command to the table. A name can be registered once.
func Register(c Command) {
	if _, dup := commandTable[c.Name]; dup || c.Name == "" || c.Run == nil {
		panic("view: bad or duplicate command " + c.Name)
	}
	commandTable[c.Name] = &c
}

// Commands returns the names of all commands, sorted.
func Commands() []string {
	out := make([]string, 0, len(commandTable))
	for n := range commandTable {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// LookupCommand returns the command with this name.
func LookupCommand(name string) (Command, bool) {
	c, ok := commandTable[name]
	if !ok {
		return Command{}, false
	}
	return *c, true
}

// Exec runs a command by name. The error is for a name or argument that
// does not exist; what the command made of its job is the Result.
func (e *Editor) Exec(h port.Host, name string, a Args) (Result, error) {
	cmd, ok := commandTable[name]
	if !ok {
		return Failed, fmt.Errorf("view: no command %q", name)
	}
	if err := cmd.checkArgs(a); err != nil {
		return Failed, err
	}
	e.sync()
	e.host = h
	e.msg = ""
	e.goalKeep = false
	if name != "select.expand" && name != "select.shrink" && cmd.Flags&(FlagMotion|FlagEdits) != 0 {
		e.grow = nil // another move or edit ends a run of expands
	}
	// A command is not the input method's: it ends a composition before it
	// looks at the selection, so it never types into a suspended cursor's
	// range.
	e.endComposition()
	if name != "edit.undo" && name != "edit.redo" { // an undo leaves only what its selection is on (undoNow)
		defer e.autoLeave()
	}
	undoGen := e.slot.gen
	var res Result
	if cmd.Flags&FlagEdits != 0 && e.snap.ReadOnly() {
		e.msg, res = "not edited", Failed
	} else {
		cx := &Ctx{Ed: e, Host: h}
		n := 1
		if !cmd.declares("count") { // count is universal: the dispatcher repeats
			n, a.Count = max(1, a.Count), 0
		}
		for i := 0; i < n; i++ {
			if res = cmd.Run(cx, a); res != Done {
				break
			}
		}
	}
	if e.slot.gen == undoGen {
		e.slot.Cancel()
	}
	if !e.goalKeep {
		e.goalsOK = false
	}
	if cmd.Flags&FlagQuiet != 0 {
		e.restartBlink()
		h.Invalidate()
	} else if res != NotApplicable {
		e.touched(h, e.keyMargin())
		if (name == "edit.undo" || name == "edit.redo") && res == Done {
			e.revealJump = true
		}
	}
	if e.caretPut != nil && name != "select.collapse" && (cmd.Flags&FlagMotion != 0 || res == Done && cmd.Flags&FlagEdits != 0) { // esc leaves the caret where it was
		e.caretPut()
	}
	return res, nil
}

// motionCtx is the editor's text as motions see it.
func (e *Editor) motionCtx(count int) *MotionCtx {
	c := &MotionCtx{Text: e.text, lines: e.lt(), Count: max(1, count), PageLines: 1, LineStep: e.shownStep}
	if e.shaper != nil {
		c.OffAtX = e.offAtX
		c.PageLines = max(1, int(e.viewH()/e.lineH)-2)
	}
	if e.wrapW > 0 {
		c.Rows = &RowNav{Move: e.rowMove, Bounds: func(pos int) (int, int, bool, bool) {
			start, end, soft := e.rowBounds(pos)
			return start, end, soft, e.isUp(pos)
		}}
	}
	if e.proseOn() {
		c.ContentStart = e.proseContentStart
		if e.shaper != nil {
			c.PageMove = e.prosePageMove
		}
	}
	return c
}

// runMotion moves every range's head by m; without extend the ranges
// collapse onto it. Each range keeps its own sticky x for as long as
// vertical motions follow one another. It fails if nothing changed.
func (e *Editor) runMotion(m Motion, a Args, extend bool) Result {
	c := e.motionCtx(a.Count)
	if m.Vertical && e.shaper != nil && (!e.goalsOK || len(e.goals) != len(e.rs)) {
		e.goals = e.goals[:0]
		for _, r := range e.rs {
			e.goals = append(e.goals, e.caretX(r.Head))
		}
	}
	rs := e.sel.Ranges()
	changed := false
	var ups []int // heads left at the end of a soft-wrapped row
	for i, r := range rs {
		h := r.Head
		c.Up = false
		switch {
		case m.Vertical:
			if i < len(e.goals) {
				c.GoalX = e.goals[i]
			}
			var ok bool
			h, ok = m.Fn(c, h)
			changed = changed || (ok && c.Rows != nil) // the same offset, on the other side of a soft break
		case !extend && !r.Empty() && m.Collapse < 0:
			h = r.From()
		case !extend && !r.Empty() && m.Collapse > 0:
			h = r.To()
		default:
			for range c.Count {
				c.Up = false
				to, ok := m.Fn(c, h)
				if !ok {
					break
				}
				h = to
			}
		}
		nr := selection.Caret(h)
		if extend {
			nr = selection.Range{Anchor: r.Anchor, Head: h}
		}
		if c.Up {
			ups = append(ups, h)
		}
		changed = changed || nr != r
		rs[i] = nr
	}
	e.setSel(e.sel.MainIndex(), rs...)
	e.setUp(ups...)
	if m.Vertical {
		e.goalsOK = e.shaper != nil && len(e.rs) == len(e.goals)
		e.goalKeep = e.goalsOK
	}
	if m.Page != 0 && e.shaper != nil { // move the view with the caret
		e.caretPin = caretPin{}
		e.scrollBy(Units(m.Page*c.Count*c.PageLines) * e.rowU())
	}
	if !changed {
		return Failed
	}
	return Done
}

// deleteMotion deletes each selection, or for a caret the text between it
// and where m takes it.
func (e *Editor) deleteMotion(m Motion, a Args) Result {
	c := e.motionCtx(a.Count)
	any := false
	ok := e.replaceEach(buffer.GroupAuto, func(_ int, r selection.Range) (int, int, string) {
		if !r.Empty() {
			any = true
			return r.From(), r.To(), ""
		}
		if m.Name == "charLeft" && c.Count == 1 {
			if al, ok := e.autoAt(r.Head); ok && al.prose && r.Head == al.end() && e.autoHolds(al) {
				any = true
				return al.at, al.end(), ""
			}
		}
		o := r.Head
		for range c.Count {
			to, ok := m.Fn(c, o)
			if !ok {
				break
			}
			o = to
		}
		any = any || o != r.Head
		return min(o, r.Head), max(o, r.Head), ""
	})
	return result(ok && any)
}

// selectObject replaces every range by the text object around it.
func (e *Editor) selectObject(o TextObject) Result {
	c := e.motionCtx(1)
	rs := e.sel.Ranges()
	any := false
	for i, r := range rs {
		if nr, ok := o.Fn(c, r, false); ok {
			rs[i], any = nr, true
		}
	}
	e.setSel(e.sel.MainIndex(), rs...)
	return result(any)
}

func result(ok bool) Result {
	if ok {
		return Done
	}
	return Failed
}

var (
	pCount = Param{Name: "count", Kind: ParamInt, Optional: true}
	pText  = Param{Name: "text", Kind: ParamString}
	pPlain = Param{Name: "plain", Kind: ParamBool, Optional: true}
)

func init() {
	for _, m := range Motions {
		jump := CmdFlags(0)
		if m.Jump {
			jump = FlagJump
		}
		Register(Command{Name: "cursor." + m.Name, Doc: "move every cursor: " + m.Name, Params: []Param{pCount}, Flags: FlagMotion | jump,
			Run: func(cx *Ctx, a Args) Result { return cx.Ed.runMotion(m, a, false) }})
		Register(Command{Name: "select." + m.Name, Doc: "extend every selection: " + m.Name, Params: []Param{pCount}, Flags: FlagMotion | jump,
			Run: func(cx *Ctx, a Args) Result { return cx.Ed.runMotion(m, a, true) }})
		if !m.Vertical {
			Register(Command{Name: "delete." + m.Name, Doc: "delete the selection, or from each cursor: " + m.Name, Params: []Param{pCount},
				Flags: FlagEdits | FlagRepeatable,
				Run:   func(cx *Ctx, a Args) Result { return cx.Ed.deleteMotion(m, a) }})
		}
	}
	for _, o := range TextObjects {
		Register(Command{Name: "select." + o.Name, Doc: "select around every cursor: " + o.Name, Flags: FlagMotion,
			Run: func(cx *Ctx, _ Args) Result { return cx.Ed.selectObject(o) }})
	}
	edit := FlagEdits | FlagRepeatable
	for _, c := range []Command{
		{Name: "edit.insert", Doc: "type text at every cursor, replacing the selections", Params: []Param{pText}, Flags: edit,
			Run: func(cx *Ctx, a Args) Result { return result(cx.Ed.insert(a.Text, buffer.GroupAuto)) }},
		{Name: "edit.newline", Doc: "break the line at every cursor, keeping the line's indentation (one more level after { ( [)", Params: []Param{pPlain}, Flags: edit,
			Run: func(cx *Ctx, a Args) Result { return result(cx.Ed.newline(a.Extra["plain"] == "true")) }},
		{Name: "edit.tab", Doc: "indent the selected lines if a selection spans lines, else type one indent", Flags: edit,
			Run: func(cx *Ctx, _ Args) Result { return result(cx.Ed.tab()) }},
		{Name: "edit.indent", Doc: "indent every selected line one level", Flags: edit,
			Run: func(cx *Ctx, _ Args) Result { return result(cx.Ed.indentLines(false)) }},
		{Name: "edit.outdent", Doc: "remove one level of indentation from every selected line", Flags: edit,
			Run: func(cx *Ctx, _ Args) Result { return result(cx.Ed.indentLines(true)) }},
		{Name: "edit.toggleComment", Doc: "comment out the selected lines with the file's line comment, or uncomment them when all are", Flags: edit,
			Run: func(cx *Ctx, _ Args) Result { return result(cx.Ed.toggleComment()) }},
		{Name: "edit.moveLineUp", Doc: "move the selected lines up one line (one undo step; nothing at the first line)", Flags: edit,
			Run: func(cx *Ctx, _ Args) Result { return cx.Ed.moveLines(true) }},
		{Name: "edit.moveLineDown", Doc: "move the selected lines down one line (one undo step; nothing at the last line)", Flags: edit,
			Run: func(cx *Ctx, _ Args) Result { return cx.Ed.moveLines(false) }},
		{Name: "edit.duplicate", Doc: "copy each selection after itself, or each cursor's line below it; the selections go onto the copy", Flags: edit,
			Run: func(cx *Ctx, _ Args) Result { return cx.Ed.duplicate() }},
		{Name: "edit.copyLineDown", Doc: "copy the selected lines below them; the selections go onto the copy", Flags: edit,
			Run: func(cx *Ctx, _ Args) Result { return cx.Ed.copyLines(false) }},
		{Name: "edit.copyLineUp", Doc: "copy the selected lines above them; the selections go onto the copy", Flags: edit,
			Run: func(cx *Ctx, _ Args) Result { return cx.Ed.copyLines(true) }},
		{Name: "edit.deleteLine", Doc: "delete the selected lines", Flags: edit,
			Run: func(cx *Ctx, _ Args) Result { return cx.Ed.deleteLines() }},
		{Name: "edit.insertLineBelow", Doc: "open an indented line below the selected lines", Flags: edit,
			Run: func(cx *Ctx, _ Args) Result { return cx.Ed.insertLine(false) }},
		{Name: "edit.insertLineAbove", Doc: "open an indented line above the selected lines", Flags: edit,
			Run: func(cx *Ctx, _ Args) Result { return cx.Ed.insertLine(true) }},
		{Name: "edit.undo", Doc: "undo the human's latest group of edits", Flags: FlagEdits,
			Run: func(cx *Ctx, _ Args) Result { return result(cx.Ed.undo(false)) }},
		{Name: "edit.redo", Doc: "redo the human's latest undo", Flags: FlagEdits,
			Run: func(cx *Ctx, _ Args) Result { return result(cx.Ed.undo(true)) }},
		{Name: "edit.paste", Doc: "insert text as pasted (one line per cursor when they match)", Params: []Param{pText}, Flags: edit,
			Run: func(cx *Ctx, a Args) Result { return result(cx.Ed.paste(a.Text)) }},
		{Name: "clipboard.paste", Doc: "ask the host for the clipboard; it arrives as edit.paste", Flags: FlagQuiet,
			Run: func(cx *Ctx, _ Args) Result { cx.Host.RequestPaste(); return Done }},
		{Name: "clipboard.copy", Doc: "copy the selections, or the cursor's line", Flags: FlagQuiet,
			Run: func(cx *Ctx, _ Args) Result { cx.Ed.copy(cx.Host); return Done }},
		{Name: "clipboard.cut", Doc: "cut the selections, or the cursor's line", Flags: FlagEdits,
			Run: func(cx *Ctx, _ Args) Result { return result(cx.Ed.cut(cx.Host)) }},
		{Name: "select.all", Doc: "select the whole text", Flags: FlagMotion | FlagQuiet,
			Run: func(cx *Ctx, _ Args) Result {
				cx.Ed.setSel(0, selection.Range{Anchor: 0, Head: cx.Ed.text.Len()})
				return Done
			}},
		{Name: "select.collapse", Doc: "several cursors become the first one (the one they were added to); one selection becomes a caret", Flags: FlagMotion,
			Run: func(cx *Ctx, _ Args) Result {
				e := cx.Ed
				m := e.sel.Main()
				switch {
				case len(e.rs) > 1:
					e.setSel(0, e.sel.First())
				case !m.Empty():
					e.setSel(0, selection.Caret(m.Head))
				default:
					return NotApplicable
				}
				return Done
			}},
		{Name: "select.addNextOccurrence", Doc: "select the word at the caret, then add a cursor at the next occurrence", Flags: FlagMotion,
			Run: func(cx *Ctx, _ Args) Result { return result(cx.Ed.addNext()) }},
		{Name: "select.addCursorAbove", Doc: "add a cursor on the line above", Flags: FlagMotion,
			Run: func(cx *Ctx, _ Args) Result { return result(cx.Ed.addCursorVert(-1)) }},
		{Name: "select.addCursorBelow", Doc: "add a cursor on the line below", Flags: FlagMotion,
			Run: func(cx *Ctx, _ Args) Result { return result(cx.Ed.addCursorVert(1)) }},
		{Name: "file.save", Doc: "save the text you see (R39: your text wins over a change on disk that was not brought in yet)", Flags: FlagQuiet,
			Run: func(cx *Ctx, _ Args) Result { return cx.Ed.saveKey(false) }},
		{Name: "file.saveOverwrite", Doc: "save; the same as file.save (kept for the binding)", Flags: FlagQuiet,
			Run: func(cx *Ctx, _ Args) Result { return cx.Ed.saveKey(true) }},
		{Name: "file.overwriteInPlace", Doc: "after a save was refused because the file cannot be replaced: write into the file itself (not crash-safe)", Flags: FlagQuiet,
			Run: func(cx *Ctx, _ Args) Result { return cx.Ed.said(cx.Ed.Doc.overwriteInPlaceSaying()) }},
		{Name: "file.reload", Doc: "replace the text by what is on disk (one undo takes it back; a read-only tab has none)", Flags: FlagQuiet,
			Run: func(cx *Ctx, _ Args) Result {
				if err := cx.Ed.Doc.TryReload(); err != nil {
					cx.Ed.Say(err.Error()) // one line, never a silent refusal (ErrSaveUnderWay: "reload after the save ends")
					return Failed
				}
				return Done
			}},
		{Name: "agent.simulateEdit", Doc: "the stand-in agent inserts a block above the viewport", Flags: FlagQuiet,
			Run: func(cx *Ctx, _ Args) Result { return result(cx.Ed.agentEdit()) }},
		{Name: "agent.undoTurn", Doc: "undo the agent's latest turn, keeping the human's edits", Flags: FlagQuiet,
			Run: func(cx *Ctx, _ Args) Result { return result(cx.Ed.undoAgentTurn()) }},
		{Name: "view.toggleScrollAnchoring", Doc: "turn scroll anchoring off or on, to feel the difference", Flags: FlagQuiet,
			Run: func(cx *Ctx, _ Args) Result { cx.Ed.pixelMode = !cx.Ed.pixelMode; return Done }},
		{Name: "view.toggleWrap", Doc: "turn soft wrap on or off", Flags: FlagQuiet,
			Run: func(cx *Ctx, _ Args) Result { cx.Ed.Wrap = !cx.Ed.Wrap; return Done }},
	} {
		Register(c)
	}
}

// ---------------------------------------------------------------- events

// context is the key/value set bindings are conditioned on: the view's own
// keys, then whatever the input layer adds.
func (e *Editor) context() Context {
	c := Context{"view": "editor"}
	c.SetBool("focus", e.focused)
	c.SetBool("multiCursor", len(e.rs) > 1)
	c.SetBool("readOnly", e.snap.ReadOnly())
	c.SetBool("composing", e.markS != e.markE)
	has := false
	for _, r := range e.rs {
		has = has || !r.Empty()
	}
	c.SetBool("hasSelection", has)
	e.Input.Context(func(k, v string) { c[k] = v })
	return c
}

// KeyContext is the context the editor's own bindings are conditioned on
// (context), for a caller judging a key before the editor sees it.
func (e *Editor) KeyContext() Context {
	e.sync()
	return e.context()
}

func (e *Editor) Event(h port.Host, ev port.Event) {
	if _, ok := ev.(port.KeyRelease); ok {
		return // a key let go is no act of the text view's (its undo counts acts)
	}
	if e.shaper == nil { // no frame yet: nothing is laid out
		switch ev := ev.(type) {
		case port.FocusEvent:
			e.focused = ev.Focused
		case port.ScrollEvent: // the person's scroll wins over a pending jump; the first frame scrolls by it
			if ev.Delta.Y != 0 {
				e.ScrolledVertically()
			}
			if !e.embedded { // a List scrolls its items itself
				e.preScroll += ToUnits(float64(ev.Delta.Y))
			}
		}
		return
	}
	e.sync()
	e.host = h
	defer e.undoAct(ev)()
	defer e.autoLeave()
	if _, key := ev.(port.Stroke); key {
		// a key ends a drag of the scrollbar: the thumb stops following the
		// pointer until the next press (one owner of the scroll a frame:
		// the hold and the reveal, while an undo is pending)
		e.grip.on, e.grip.reaim = false, false
	}
	switch ev := ev.(type) {
	case port.FocusEvent:
		e.focused = ev.Focused
		if !ev.Focused {
			e.grip.on, e.grip.reaims = false, 0 // a drag of the scrollbar ends with the focus
			e.caretPin = caretPin{}
			e.grow = nil
			e.Input.Reset()
			e.endComposition()
		}
		e.restartBlink()
		h.Invalidate()
	case port.ScrollEvent:
		if ev.Delta.Y != 0 {
			e.ScrolledVertically() // the person's scroll wins over a jump not yet shown
		}
		e.scrollBy(ToUnits(float64(ev.Delta.Y)))
		e.edge.redo = e.gesture.on || e.btnDragging() // a wheel during a drag: the range follows the row under the pointer
		if e.wrapW == 0 {
			e.scrollX = max(0, e.scrollX+float64(ev.Delta.X)) // the upper bound is applied at paint
		}
		h.Invalidate()
	case port.PointerEvent:
		if ev.Kind == port.PointerPress {
			e.Input.Reset()
		}
		e.pointer(h, ev)
	case port.PasteEvent:
		e.Exec(h, "edit.paste", Args{Text: ev.Text})
	case port.Stroke:
		// While an input-method composition is open, every key belongs to
		// it: no keymap or layer sees any, Escape included.
		if e.markS != e.markE {
			if ev.Key == port.KeyEscape { // the way out of a composition the input method never closes
				e.endComposition()
				h.Invalidate()
			}
			return
		}
		if e.Input.Claims(ev, e.context()) == ClaimNo {
			return
		}
		e.Input.Key(ev, layerHost{e, h})
		h.Invalidate() // a pending sequence shows in the status strip
	}
}

// saveKey is file.save: Save, and the strip says why when a save with
// nothing of the person's to write was refused (nothingOfYours).
func (e *Editor) saveKey(force bool) Result { return e.said(e.Doc.saveSaying(force)) }

// said is a save command's result; why, when it was refused for having
// nothing of the person's, goes on the strip.
func (e *Editor) said(ok bool, why string) Result {
	if why != "" {
		e.msg = why
	}
	return result(ok)
}
