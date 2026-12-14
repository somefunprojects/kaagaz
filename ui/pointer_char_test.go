package ui

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

// Cmd-click, cmd-hover and the menu's lookups act on a name only with the
// pointer on a glyph of it: the right half of its last character is the
// name; the '(' just after it, though a press there puts the caret at the
// name's end, is not. A cmd-click on no name says the words a cmd-click on
// punctuation or a keyword says.
func TestPointerOnNoCharOfAName(t *testing.T) {
	const noName = "No symbol at cursor to find the definition of"
	r := newHovRig(t, nil)
	var looked atomic.Int32
	r.w.SetDef(func(context.Context, DefRequest) (wire.LookupResult, error) {
		looked.Add(1)
		return wire.LookupResult{}, nil
	})
	lastR := r.on("Helper()", len("Helper")-1)
	lastR.X += 4                             // the r's right half
	paren := r.on("Helper()", len("Helper")) // the '(' and a pixel: the caret goes to Helper's end
	click := func(p port.Point) {
		r.ev(port.PointerEvent{Kind: port.PointerPress, Pos: p, Button: port.ButtonPrimary, Clicks: 1, Mods: port.ModCmd})
		r.ev(port.PointerEvent{Kind: port.PointerRelease, Pos: p, Button: port.ButtonPrimary, Mods: port.ModCmd})
		r.w.loaders.Wait()
	}
	hover := func(p port.Point) defHover {
		r.ev(port.PointerEvent{Kind: port.PointerMove, Pos: p, Mods: port.ModCmd})
		return r.w.defHover
	}
	menuHas := func(p port.Point, id string) bool {
		r.rpress(p)
		defer r.ev(port.Stroke{Key: port.KeyEscape})
		for _, row := range r.w.dropdown.rows {
			if row.name == id {
				return true
			}
		}
		return false
	}

	if dh := hover(lastR); dh.ed == nil || dh.to-dh.from != len("Helper") {
		t.Fatalf("cmd-hover on the right half of Helper's last character: %+v", dh)
	}
	if dh := hover(paren); dh.ed != nil {
		t.Fatalf("cmd-hover on the '(' after Helper resolved %d..%d", dh.from, dh.to)
	}
	click(paren)
	if looked.Load() != 0 || r.w.Message() != noName {
		t.Fatalf("cmd-click on the '(': looked %d, said %q", looked.Load(), r.w.Message())
	}
	click(lastR)
	if looked.Load() != 1 {
		t.Fatalf("cmd-click on Helper's last character looked %d times (%q)", looked.Load(), r.w.Message())
	}
	if !menuHas(lastR, CmdDefinition) {
		t.Fatal("menu on Helper's last character: no Go to definition")
	}
	if menuHas(paren, CmdDefinition) {
		t.Fatal("menu on the '(' after Helper offered Go to definition")
	}
}
