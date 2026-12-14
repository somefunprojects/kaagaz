package ui

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

func revPointerCharCmdClick(r *hovRig, p port.Point) {
	r.ev(port.PointerEvent{Kind: port.PointerPress, Pos: p, Button: port.ButtonPrimary, Clicks: 1, Mods: port.ModCmd})
	r.ev(port.PointerEvent{Kind: port.PointerRelease, Pos: p, Button: port.ButtonPrimary, Mods: port.ModCmd})
	r.w.loaders.Wait()
}

// Finding 2 (Attack B, BIG, of this change — passes on afd85a8ce, fails on 26acd1ae0):
// defPress now passes the name's start s (from nameUnder) to w.definition
// instead of the pointer's offset off. w.definition calls nameAt(tv.Text, s),
// which reads only refWindow (256) bytes either side of its argument and rejects
// words cut short by the window. For any identifier of length 256..511 bytes
// followed by punctuation (e.g. "()"), cmd-hover in the middle underlines it and
// shows a pointing hand, yet cmd-click at the exact same point refuses with
// "No symbol at cursor to find the definition of".
func TestZZRevPointerCharDefPressLongIdentCutByRefWindow(t *testing.T) {
	longName := "Long_" + strings.Repeat("a", 295) // 300 bytes: in [refWindow=256, 2*refWindow=512)
	src := "package a\n\nfunc A() {\n\t" + longName + "()\n}\n"
	r := newHovRig(t, map[string]string{"a.go": src})
	r.size = port.Point{X: 3000, Y: 400}
	r.hframe()

	var looked atomic.Int32
	var gotName string
	r.w.SetDef(func(_ context.Context, req DefRequest) (wire.LookupResult, error) {
		gotName = req.Name
		looked.Add(1)
		return wire.LookupResult{}, nil
	})

	mid := r.on(longName+"()", 150) // middle of the 300-byte identifier
	r.ev(port.PointerEvent{Kind: port.PointerMove, Pos: mid, Mods: port.ModCmd})
	if r.w.defHover.ed == nil || r.w.defHover.to-r.w.defHover.from != len(longName) {
		t.Fatalf("premise: cmd-hover did not underline 300-byte identifier at middle: %+v", r.w.defHover)
	}

	revPointerCharCmdClick(r, mid)
	if looked.Load() != 1 || gotName != longName {
		t.Fatalf("cmd-click at middle of 300-byte identifier (underlined by cmd-hover): looked=%d nameLen=%d msg=%q (want 1, %d)",
			looked.Load(), len(gotName), r.w.Message(), len(longName))
	}
}
