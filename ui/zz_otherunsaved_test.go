package ui

// Front ruling 2026-12-10 (a): a gopls hit counted in another editor's
// unsaved text comes Stale with Fed -1 (lookup.FedMoved). In a file clean
// here, open or not, it is refused as changed, never jumped to; the same
// hit without the mark jumps.

import (
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

func TestOtherEditorsTextRefusedAsChanged(t *testing.T) {
	for _, open := range []bool{false, true} {
		for _, moved := range []bool{false, true} {
			r := newDefRigOf(t, lineFiles())
			if open {
				r.openTab("b.go")
			}
			hit := lineHit("b.go", 3, lineSrc)
			if moved {
				hit.Stale, hit.Fed = true, -1
			}
			a := r.click("Helper")
			a.answer <- wire.LookupResult{Layer: wire.LayerGopls, Stale: moved, Groups: []wire.HitGroup{{Hits: []wire.LookupHit{hit}}}}
			r.settle()
			msg := r.w.Message()
			switch {
			case moved && (r.w.cur.path != "a.go" || msg != "not shown: changed"):
				t.Errorf("open %v, in another editor's text: at %s, %q; want not shown: changed", open, r.w.cur.path, msg)
			case !moved:
				r.wantAt("b.go", "Helper")
			}
		}
	}
}
