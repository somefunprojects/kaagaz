package ui

import (
	"context"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// SMALL: a stale workspace-symbol answer jumps to a wrong place without a
// word. jumpSymbolWS (symbol.go, the openThen callback) takes sym.Line as
// given, clamps it to the file's line count and jumps to that line's start;
// nothing checks that sym.Name is declared there (definition's `spells`
// does this for cmd-B). An index built before b.go gained two lines says
// Beta is on line 2; Enter lands on a blank line and says nothing. A line
// past the end lands on the last line, also silently.
func TestZZRevMultieditSymbolStaleLineJumpsWithoutAWord(t *testing.T) {
	for _, tc := range []struct {
		name string
		line int
	}{
		{"shifted", 2}, // the index's line before two lines were added above Beta
		{"past_end", 40},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{
				"a.go": "package a\nfunc Alpha() {}\n",
				"b.go": "package b\n\n\nfunc Beta() {}\n\nvar x = 1\n",
			}
			w, s := newFind(t, files)
			line := tc.line
			w.SetSymbols(func(ctx context.Context, query string, limit int) (WorkspaceSymbols, error) {
				return WorkspaceSymbols{
					Symbols: []WorkspaceSymbol{{Name: "Beta", Kind: "func", Path: "b.go", Line: line, Col: 6}},
					Total:   1,
				}, nil
			})
			w.Run(s.h, CmdSymbolWorkspace)
			s.until("ws symbols loaded", func() bool {
				s.frame()
				rs, _ := w.SymbolWorkspaceRows()
				return len(rs) == 1
			})
			before := w.Message()
			s.press(port.KeyEnter, 0)
			s.until("opened b.go", func() bool {
				s.frame()
				return w.Summary().File == "b.go" || w.Message() != before
			})
			s.settle()
			onBeta := w.Summary().File == "b.go" && s.caretLine() == 3
			said := w.Message() != before && strings.Contains(w.Message(), "Beta")
			if !onBeta && !said {
				t.Fatalf("stale symbol line %d: caret on line %d of %s (Beta is on 0-based line 3), message %q",
					line, s.caretLine(), w.Summary().File, w.Message())
			}
		})
	}
}
