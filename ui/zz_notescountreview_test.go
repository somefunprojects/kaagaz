package ui

import (
	"context"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// TestZZNotesCountReviewDuplicateNonFallbackNote checks that "(+N notes)" on
// the definition/references status strip counts distinct unshown notes even when
// a lookup result repeats a non-fallback note in Notes. defAsk currently drops
// only notes equal to v.Fallback, so repeated entries in v.Notes are still
// counted as extra notes (pre-existing on editor; no current in-repo producer
// emits duplicate non-fallback notes).
func TestZZNotesCountReviewDuplicateNonFallbackNote(t *testing.T) {
	aGo := "package a\n\nfunc A() {\n\tHelper()\n}\n"
	bGo := "package a\n\nfunc Helper() {}\n"
	at := strings.Index(aGo, "Helper")

	cases := []struct {
		name     string
		fallback string
		notes    []string
		wantTail string
	}{
		{
			name:     "NoFallbackRepeatedNote",
			fallback: "",
			notes:    []string{"same note", "same note"},
			wantTail: " · same note",
		},
		{
			name:     "FallbackAndRepeatedOtherNote",
			fallback: "gopls off for this repo",
			notes:    []string{"gopls off for this repo", "other note", "other note"},
			wantTail: " · gopls off for this repo (+1 notes)",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, _, s := gatedWorkspace(t, map[string]string{"a.go": aGo, "b.go": bGo})
			s.settle()
			w.SetDef(func(context.Context, DefRequest) (wire.LookupResult, error) {
				return wire.LookupResult{
					Layer:    wire.LayerIndex,
					Fallback: tc.fallback,
					Notes:    append([]string(nil), tc.notes...),
					Groups:   []wire.HitGroup{{Group: "code", Count: 1, Hits: []wire.LookupHit{{Path: "b.go", Line: 3, Col: 6}}}},
				}, nil
			})
			w.FileEditor().SetSelection(at, at)
			if !w.Run(s.h, CmdDefinition) {
				t.Fatal("CmdDefinition returned false")
			}
			s.settle()
			msg := w.Message()
			want := "definition of Helper: b.go:3" + tc.wantTail
			if msg != want {
				t.Fatalf("strip = %q, want %q", msg, want)
			}
		})
	}
}
