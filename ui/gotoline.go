package ui

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// Go to line (ctrl-G): a kind of the input slot (find.go), over the file
// pane. Enter goes to N or N:C (columns in characters, as the header's
// "Ln, Col" counts them); a place out of range is clamped and said in one
// line; a bad input moves nothing and says why. The jump is one step of
// back (CmdMbBack), as a definition's.

const inputGoto inputKind = 4

// gotoNotHere is ctrl-G's answer outside the file pane (a refusal: its
// to-do after the colon, refusal).
const gotoNotHere = "Go to line: file pane only — open the file"

// openGoto is ctrl-G: the slot at the top of the file pane, empty; again
// while open: its text selected; over another kind, that one closes first
// (as esc). Elsewhere it says why not.
func (w *Workspace) openGoto(h port.Host) bool {
	if w.inp != nil && w.inp.kind == inputGoto {
		w.inp.ed.SelectRange(paneHost{h}, 0, len(w.inp.ed.Text()))
		return true
	}
	if p := w.target(); !w.HasFile() || (p != paneLeft || !w.focusIs(kindFile)) && (w.inp == nil || w.inp.pane != paneLeft) {
		w.say("%s", gotoNotHere) // and an open box stays as it is
		return false
	}
	w.closeInput(h, true)
	w.openInput(h, inputGoto, paneLeft, "")
	w.syncFocus(h)
	return true
}

// gotoGo is enter in the slot: the keys go back to the file pane and its
// caret, alone, to the place the box names.
func (w *Workspace) gotoGo(h port.Host) {
	typed := w.inp.ed.Text()
	w.closeInput(h, true)
	ed := w.cur.ed
	at, said, err := gotoPlace(ed.TextView().Text, typed)
	if err != nil {
		w.say("%s", err)
		return
	}
	if m := ed.Selections(); len(m.Ranges()) > 1 || !m.Main().Empty() || m.Main().Head != at {
		w.jumpTo(h, ed, at, at)
	} else {
		w.quietly(func() { w.jumpTo(h, ed, at, at) }) // nothing moves: no step back that goes nowhere
	}
	if head := ed.Selections().Main().Head; head != at {
		// a column inside a character (a combining mark's base): the
		// caret stops before or after it
		text := ed.TextView().Text
		ls := text.LineStart(text.OffsetToPoint(head).Line)
		_, col, _ := strings.Cut(typed, ":")
		said = append(said, fmt.Sprintf("Column %s mid-character — moved to column %d", strings.TrimSpace(col), text.OffsetToRune(head)-text.OffsetToRune(ls)+1))
	}
	if len(said) > 0 {
		w.say("%s", strings.Join(said, "; "))
	}
}

// lineCol is what the box takes: "N" or "N:C", blanks around either.
var lineCol = regexp.MustCompile(`^\s*(\d+)\s*(?::\s*(\d+)\s*)?$`)

// gotoPlace is the offset in text that typed names, clamped, with what the
// clamping says. A number too big to hold is past any end.
func gotoPlace(text rope.Rope, typed string) (at int, said []string, err error) {
	m := lineCol.FindStringSubmatch(typed)
	if typed = strings.TrimSpace(typed); typed == "" {
		return 0, nil, errors.New("Enter a line number or line:column")
	} else if m == nil {
		return 0, nil, fmt.Errorf("Invalid line number %q (use N or N:C)", clip(typed, 40))
	}
	num := func(s string) int {
		if v, err := strconv.Atoi(s); err == nil {
			return v
		}
		return math.MaxInt
	}
	line, n := num(m[1]), text.LineCount()
	switch {
	case line < 1:
		said, line = append(said, "Jumped to line 1"), 1
	case line > n:
		said, line = append(said, fmt.Sprintf("Line %s past end of file — moved to line %d", strings.TrimLeft(m[1], "0"), n)), n
	}
	ls, le := text.LineStart(line-1), text.LineEnd(line-1)
	r0, at := text.OffsetToRune(ls), ls
	switch col, chars := num(m[2]), text.OffsetToRune(le)-r0; {
	case m[2] == "":
	case col < 1:
		said = append(said, "Jumped to column 1")
	case col-1 > chars:
		said, at = append(said, fmt.Sprintf("Column %s past end of line %d — moved to column %d", strings.TrimLeft(m[2], "0"), line, chars+1)), le
	default:
		at = text.RuneToOffset(r0 + col - 1)
	}
	return at, said, nil
}
