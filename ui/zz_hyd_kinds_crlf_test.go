package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// Hits near the end of a multi-line raw string or block comment in a CRLF Go
// file must still land under Comments and Strings: go/scanner strips \r from
// token literals, so goscan.Literals's len(t.lit) span falls short by one byte
// per \r\n inside the literal.
func TestZZHydKindsCRLFRawStringAndBlockComment(t *testing.T) {
	crlfRaw := "package a\r\n\r\nvar s = `line1\r\nline2\r\nline3\r\nFoo`\r\n"
	crlfBlock := "package a\r\n\r\n/* line1\r\nline2\r\nline3\r\nline4\r\nFoo */\r\n"
	r := newDefRigOf(t, map[string]string{
		"raw.go":   crlfRaw,
		"block.go": crlfBlock,
	})
	r.showHitsAt([]wire.Ref{refLine("raw.go", 6), refLine("block.go", 7)}, [][]int{{1}, {1}}, 3)
	hs := strings.Join(mbHeads(r), "\n")
	if strings.Contains(hs, "lane: Code") || !strings.Contains(hs, "lane: Comments and Strings · 2 files, 2 hits") {
		t.Fatalf("CRLF raw string / block comment hits misclassified:\n%s", hs)
	}
}
