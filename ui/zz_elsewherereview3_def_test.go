package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

// elsewhereDefResult is a definition answered in a second process: the
// index's by name, gopls in the other window (index/lookup elsewhere, a
// click's walk word last).
func elsewhereDefResult(hits ...wire.LookupHit) wire.LookupResult {
	why := lookup.ErrElsewhere.Error()
	return wire.LookupResult{
		Layer:    wire.LayerIndex,
		Fallback: why,
		Notes:    []string{why, "definitions from Go files only (go/parser), matched by name", lookup.NoteWalkedElsewhere},
		Groups:   []wire.HitGroup{{Group: "code", Count: len(hits), Hits: hits}},
	}
}

// TestZZElsewhereReview3DefSaysElsewhere: cmd-B in the second process. The
// only words saying the answer is the index's by name, gopls being in the
// other window, are the strip note's " · " tail, and the key line cuts the
// note there (Workspace.refusal). At 800 to 1400 px with two panes the
// screen says "no definition found for localVar" (gopls would have found
// it) or "definition of Helper: b.go:3" (a by-name guess, said as gopls's).
func TestZZElsewhereReview3DefSaysElsewhere(t *testing.T) {
	for _, c := range []struct {
		name  string
		files map[string]string
		sym   string
		hits  []wire.LookupHit
	}{
		{"no definition", map[string]string{"a.go": "package p\n\nfunc use() int {\n\tlocalVar := 1\n\treturn localVar\n}\n"}, "localVar", nil},
		{"one definition", landFiles(), "Helper", []wire.LookupHit{declB}},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, x := range []float32{800, 1024, 1400} {
				r := newRefsRig(t, c.files)
				a := r.run(CmdDefinition, c.sym)
				a.answer <- elsewhereDefResult(c.hits...)
				r.settle()
				r.size = port.Point{X: x, Y: 600}
				ok := false
				var said []string
				for _, s := range r.paintAt(8) {
					if strings.Contains(s, "other window") || strings.Contains(s, "gopls") || strings.Contains(s, "by name") {
						ok = true
					}
					if strings.Contains(s, "definition") {
						said = append(said, s)
					}
				}
				if !ok {
					t.Errorf("%v px, two panes: nothing painted says gopls is elsewhere or by name (msg %q); painted %q", x, r.w.Message(), said)
				}
			}
		})
	}
}
