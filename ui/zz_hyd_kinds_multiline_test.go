package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// A literal search match (Width > 0) that starts inside a string literal and
// crosses a newline into code on the next line must stay in Code; inLiterals
// clamps b = min(b, le) to the first line, hiding the rest of the match.
func TestZZHydKindsMultilineLiteralOutOfString(t *testing.T) {
	r := newDefRigOf(t, map[string]string{
		"a.go": "package a\nvar s = `Foo`\nfunc Bar() {}\n",
		"b.go": "package a\nfunc Other() {}\n",
	})
	// Match starts at `Foo` (line 2 col 10) and spans "Foo`\nfunc Bar" (13 bytes) into code on line 3.
	r.showHitsAt([]wire.Ref{refLine("a.go", 2), refLine("b.go", 2)}, [][]int{{10}, {6}}, len("Foo`\nfunc Bar"))
	hs := strings.Join(mbHeads(r), "\n")
	if strings.Contains(hs, "Comments and Strings") || !strings.Contains(hs, "lane: Code · 2 files, 2 hits") {
		t.Fatalf("multi-line literal match running out of string put in Comments and Strings:\n%s", hs)
	}
}
