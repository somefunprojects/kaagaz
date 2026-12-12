package lookup_test

import (
	"testing"

	. "github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/fakels"
)

// rev-click BIG: cmd-click sends a buffer position (InBuffer) for an
// unsaved file. When gopls does not answer (off, slow, crashed, not Go,
// not fed), the index layer reads that position in the file's saved text
// (index.IdentAt on the disk snapshot) and answers the definition of
// whatever name sits there on disk. The person added two lines at the top
// of a.go and cmd-clicked ItemIDs (buffer line 7 col 6); on disk line 7
// col 6 is Use, so the answer is Use's definition and the editor jumps
// there with the strip saying "definition of ItemIDs".
func TestZZRevClickBufferPosReadOnDiskWhenGoplsOff(t *testing.T) {
	for _, name := range []string{"gopls off", "gopls errors"} {
		f := newFx(t, nil)
		if name == "gopls off" {
			f = openFx(t, f.root, nil)
		} else {
			f.ls.Any = &fakels.Reply{Err: ErrOff}
		}
		// buffer: "// new\n// new\n" + aGo; line 7 is "type ItemIDs []ItemID"
		res := f.lookup(Request{Kind: KindDef, Pos: &Pos{Path: "a.go", Line: 7, Col: 6},
			Dirty: map[string]int64{"a.go": 3}})
		for _, h := range res.Hits {
			if h.Path == "a.go" && h.Line == 7 {
				t.Errorf("%s: buffer position a.go:7:6 (ItemIDs) answered from disk text: hit %s:%d:%d is Use's definition (fallback %q, notes %q)",
					name, h.Path, h.Line, h.Col, res.Fallback, res.Notes)
			}
		}
	}
}
