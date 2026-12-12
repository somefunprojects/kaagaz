package embed

// Seventh review of G (R84): the table "The comment key's guard: placed" in
// ui/DECISIONS.md, attacked row by row and for the events it leaves out.

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// rev7Keyed: after the frame painted, the comment key must open a box and the
// comment must reach Deliver as want. A refusal here is a refusal in ordinary
// use (promise 6).
func (p *ev12) rev7Keyed(how string, want ev12Want) {
	p.t.Helper()
	p.settle()
	p.commentKey()
	if !p.composing() {
		p.t.Fatalf("REFUSED IN ORDINARY USE: %s, the frame painted, then the comment key: %q", how, p.note())
	}
	p.say(g84Words)
	p.send()
	p.wantOne(want)
}

// Rows "someone else's edit on the caret's lines: clear" and "below: none".
// The person selects lines 5-6 the usual way: a drag from the start of line
// 5 to the start of line 7. The comment names lines 5-6 (comments.linesOf:
// an end at a line's start is not that line). othersFollow counts the
// caret's lines from Main().To()'s line, line 7, so the agent's edit of line
// 7 (a line the comment does not name, polled in and painted) clears placed,
// and the key refuses: "an agent editing other lines" is ordinary use.
func TestZZRev7gLineSelectionAgentEditsNextLineThenKey(t *testing.T) {
	root, head := r4Roots()[0].mk(t)
	p := ev12New(t, root, head, "")
	p.into(ev12File, r4File)
	a, _ := p.seeLine(5, "bodyE")
	b, _ := p.seeLine(7, "bodyG")
	p.drag(a, b)
	p.settle()
	p.agent(r4File, replaceLine(r4Now, 7, "bodyG agent"))
	p.rev7Keyed("drag lines 5-6 (to the start of line 7), the agent edits line 7",
		ev12Want{path: r4File, first: 5, last: 6, quote: "bodyE\nbodyF\n", body: g84Words})
}

// The same selection made with the keyboard: press the start of line 5,
// shift-down twice.
func TestZZRev7gShiftDownSelectionAgentEditsNextLineThenKey(t *testing.T) {
	root, head := r4Roots()[0].mk(t)
	p := ev12New(t, root, head, "")
	p.into(ev12File, r4File)
	p.r5PressStart(5, "bodyE")
	p.sf.key(port.KeyDown, port.ModShift)
	p.sf.key(port.KeyDown, port.ModShift)
	p.settle()
	p.agent(r4File, replaceLine(r4Now, 7, "bodyG agent"))
	p.rev7Keyed("shift-down twice from the start of line 5, the agent edits line 7",
		ev12Want{path: r4File, first: 5, last: 6, quote: "bodyE\nbodyF\n", body: g84Words})
}

// Row "someone else's edit below (starting after the last line's break):
// none". A file with no line break at its end; the caret on its last line.
// The agent appends a line: the disk merge (merge3, line by line) puts
// "\nnew" at the end of the caret's line, before no break, so the edit
// starts inside the caret's lines although it changes none of their text.
// The key refuses after the frame painted the new line below.
func TestZZRev7gAgentAppendsLineBelowLastLineThenKey(t *testing.T) {
	const name = "src/n.go"
	base := "package n\n\nvar a = 1\nvar b = 2"
	root, head := ev12Repo(t, map[string]string{name: base}, map[string]string{name: base})
	p := ev12New(t, root, head, "")
	p.into(ev12File, name)
	p.press(p.r4Line(4, "var b = 2"), 1, 0)
	p.settle()
	p.agent(name, base+"\nvar c = 3")
	p.rev7Keyed("caret on the last line, the agent appends a line below it",
		ev12Want{path: name, first: 4, last: 4, quote: "var b = 2", body: g84Words})
}

// Gap the builder named: a jump the person asks for other than cmd-J sets
// placed at once (setSel), so the key acts on a caret no frame painted. Two
// items in the review, a short window: the person presses line 10 of the
// first, then next item (cmd-alt-J) and the comment key in one turn of the UI
// goroutine (no frame between). Promise 5, as cmd-J is held to it
// (TestZZRev6gCommentJumpUnseenThenKey): refuse, or comment on what was
// painted under the caret (line 10 of src/m.go).
func TestZZRev7gNextItemUnseenThenKey(t *testing.T) {
	const second = "src/z.go"
	zBase, zNow := "package z\n\nvar old = 1\n", "package z\n\nvar now = 1\n"
	root, head := ev12Repo(t, map[string]string{r4File: r4Base, second: zBase}, map[string]string{r4File: r4Now, second: zNow})
	p := ev12New(t, root, head, "", ev12Size(700, 260))
	p.into(ev12Review, r4File)
	at, _ := p.see("target new", 0)
	p.press(port.Point{X: at.X + 10, Y: at.Y}, 1, 0)
	p.settle()
	p.r6Both(port.KeyEvent{Key: port.KeyF5, Mods: port.ModAlt}, port.KeyEvent{Key: port.KeyRune, Rune: 'C', Mods: port.ModCtrl | port.ModAlt})
	if !p.composing() {
		if p.note() == "" {
			t.Error("SILENT: the comment key did nothing and said nothing")
		}
		return
	}
	p.say(g84Words)
	p.send()
	for _, g := range p.deliveries() {
		for _, it := range g.Items {
			if strings.Contains(it.Body, g84Words) && (it.Path != r4File || it.Lines != (Lines{10, 10})) {
				t.Errorf("UNSEEN JUMP COMMENTED ON: line 10 of %s was painted under the caret; next item jumped unpainted and the key sent %s:%v %q", r4File, it.Path, it.Lines, it.Quote)
			}
		}
	}
}
