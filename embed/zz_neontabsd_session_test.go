package embed

import (
	"slices"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

// rev-tabs-d (BIG): promise 7, "restart restores both sides, keys side,
// orientation, divider share, review open/closed and place".
// With two sides holding different files (a.go in side 0 with the keys, c.go
// in side 1), PutSides carries c.go from side 0 to side 1 via carry(), which
// moves w.kside to side 1 because w.kside == from. PutKeysSide(0) then returns
// early on i != 1, so restart puts the keys in side 1 instead of side 0.
func TestNeonTabsDSessionKeepsKeysSideZero(t *testing.T) {
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.open("a.go", Lines{})
	r.open("c.go", Lines{})
	r.settle()
	r.onWS(func(ws *ui.Workspace, h port.Host) {
		ws.Run(h, ui.CmdTabToSecond) // c.go to side 1
		ws.Run(h, ui.CmdOtherSide)   // keys back in side 0 (a.go)
		if ws.KeysSide() != 0 {
			t.Fatalf("setup: want keys in side 0, got %d", ws.KeysSide())
		}
		if s := ws.TabsState(); len(s) != 2 || !slices.Equal(tabPaths(s[0]), []string{"a.go"}) || !slices.Equal(tabPaths(s[1]), []string{"c.go"}) {
			t.Fatalf("setup: sides %+v", s)
		}
	})
	r.closeNow()

	r2 := newRig(t, Options{Root: root, StateDir: dir})
	defer r2.closeNow()
	r2.reopened()
	r2.settle()
	r2.onWS(func(ws *ui.Workspace, _ port.Host) {
		if got := ws.KeysSide(); got != 0 {
			t.Errorf("keys side after restart: got %d (side 1), want 0 (side 0); sides %+v", got, ws.TabsState())
		}
	})
}
