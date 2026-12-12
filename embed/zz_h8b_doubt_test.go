package embed

import (
	"errors"
	"slices"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// h8: Close with a save in doubt (the text undone to the file's) saves
// again; when that save is in doubt too, the file is named, never "all
// saved".
func TestZZH8bCloseNamesAFileInDoubt(t *testing.T) {
	st := &lostStore{newMemStore(map[string]string{"/mem/ws/a.go": sample})}
	r := newRig(t, Options{Root: "/mem/ws", Store: st})
	r.open("a.go", Lines{})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// mine\n")
	r.sf.chord('S', port.ModCmd)
	r.settle()
	r.sf.chord('Z', port.ModCmd)
	r.settle()
	if !r.ed.State().Dirty || !slices.Equal(r.ed.Unsaved(), []string{"a.go"}) {
		t.Fatalf("a save in doubt: Dirty=%v Unsaved=%v", r.ed.State().Dirty, r.ed.Unsaved())
	}
	rep := r.saveAllClose() // R95: SaveAll, then Close
	if !slices.Contains(rep.unsaved, "a.go") || !errors.Is(rep.err, ErrUnsaved) {
		t.Fatalf("closed with a save in doubt: Unsaved %v, Err %v", rep.unsaved, rep.err)
	}
}
