package ui

import (
	"context"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/wire"
)

// The strip's "(+N notes)" counts the distinct notes not shown. The index puts
// its fallback first in Notes as well as in Fallback (lookup.fromIndex), so the
// fallback must be said once and not counted again.
func TestZZNotesCount(t *testing.T) {
	const fb = "gopls off for this repo"
	const idx = "definitions from Go files only (go/parser), matched by name"
	const walk = "walked: 3 files"
	aGo := "package a\n\nfunc A() {\n\tHelper()\n}\n"
	cases := []struct {
		name     string
		kind     LookKind
		layer    string
		fallback string
		notes    []string
		want     string // d.said exactly
	}{
		// fail on editor: the fallback in Notes counted again
		{"FallbackOnly", LookDef, wire.LayerIndex, fb, []string{fb}, fb},
		{"FallbackPlusOne", LookDef, wire.LayerIndex, fb, []string{fb, idx}, fb + " (+1 notes)"},
		{"FallbackPlusTwo", LookRefs, wire.LayerIndex, fb, []string{fb, idx, walk}, fb + " (+2 notes)"},
		{"FallbackAgainLater", LookDef, wire.LayerIndex, fb, []string{fb, idx, fb}, fb + " (+1 notes)"},
		{"FallbackNotFirst", LookDef, wire.LayerIndex, fb, []string{idx, fb}, fb + " (+1 notes)"},
		// neighbours, unchanged
		{"FallbackNotInNotes", LookDef, wire.LayerIndex, fb, []string{idx}, fb + " (+1 notes)"},
		{"NoFallbackTwo", LookDef, wire.LayerIndex, "", []string{idx, walk}, idx + " (+1 notes)"},
		{"NoFallbackEmpties", LookDef, wire.LayerIndex, "", []string{"", idx, ""}, idx},
		{"LooksLikeFallback", LookDef, wire.LayerIndex, fb, []string{fb, fb + " ", "Gopls off for this repo"}, fb + " (+2 notes)"},
		{"Gopls", LookRefs, wire.LayerGopls, "", []string{"note one", "note two"}, "note one (+1 notes)"},
		{"Nothing", LookDef, wire.LayerIndex, "", nil, ""},
		{"DefsOnly", LookRefs, wire.LayerIndex, lookup.NoteRefsElsewhere, []string{lookup.NoteRefsElsewhere, idx}, idx},
		{"DefsOnlyWalk", LookRefs, wire.LayerIndex, lookup.NoteRefsElsewhere, []string{lookup.NoteRefsElsewhere, idx, walk}, idx + " (+1 notes)"},
	}
	w, _, s := gatedWorkspace(t, map[string]string{"a.go": aGo, "b.go": "package a\n\nfunc Helper() {}\n"})
	s.settle()
	q := w.askedNow()["a.go"]
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			notes := append([]string(nil), c.notes...)
			fn := func(context.Context, DefRequest) (wire.LookupResult, error) {
				return wire.LookupResult{Layer: c.layer, Fallback: c.fallback, Notes: notes}, nil
			}
			r := DefRequest{Path: "a.go", Line: 4, Col: 2, Name: "Helper", Kind: c.kind}
			d := w.defAsk(context.Background(), fn, r, q, true)
			if d.said != c.want {
				t.Errorf("said = %q, want %q", d.said, c.want)
			}
			if strings.Count(d.said, c.fallback) > 1 && c.fallback != "" {
				t.Errorf("fallback said twice: %q", d.said)
			}
			for i, n := range c.notes { // the result is not changed under the caller
				if notes[i] != n {
					t.Errorf("Notes[%d] = %q after defAsk, was %q", i, notes[i], n)
				}
			}
		})
	}
}

// Find implementations off gopls names the fallback as its reason, once.
func TestZZNotesCountImplWhy(t *testing.T) {
	const fb = "gopls off for this repo"
	aGo := "package a\n\nfunc A() {\n\tHelper()\n}\n"
	w, _, s := gatedWorkspace(t, map[string]string{"a.go": aGo})
	s.settle()
	q := w.askedNow()["a.go"]
	fn := func(context.Context, DefRequest) (wire.LookupResult, error) {
		return wire.LookupResult{Layer: wire.LayerIndex, Fallback: fb, Notes: []string{fb, "other"}}, nil
	}
	d := w.defAsk(context.Background(), fn, DefRequest{Path: "a.go", Line: 4, Col: 2, Name: "Helper", Kind: LookImpl}, q, true)
	if want := "Find implementations needs gopls; " + fb; d.why != want {
		t.Errorf("why = %q, want %q", d.why, want)
	}
	if want := fb + " (+1 notes)"; d.said != want {
		t.Errorf("said = %q, want %q", d.said, want)
	}
}
