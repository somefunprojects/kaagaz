package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// A .go file named README.go or license_check.go is Go source code, not Docs;
// pathkind.IsDoc matches docNames with any extension or prefix without
// excluding .go, putting real code into a group the reader skips.
func TestZZHydKindsGoFileNotDocs(t *testing.T) {
	r := newDefRigOf(t, map[string]string{
		"README.go":        "package a\n\nfunc CheckLicense() {}\n",
		"license_check.go": "package a\n\nfunc Call() { CheckLicense() }\n",
	})
	r.showHitsAt([]wire.Ref{refLine("README.go", 3), refLine("license_check.go", 3)}, [][]int{{6}, {15}}, 12)
	hs := strings.Join(mbHeads(r), "\n")
	if strings.Contains(hs, "lane: Docs") || !strings.Contains(hs, "lane: Code · 2 files, 2 hits") {
		t.Fatalf("Go source files put in Docs instead of Code:\n%s", hs)
	}
}

// COPYING.LESSER is a license document (not code); moving results grouping to
// pathkind.Kind dropped COPYING* from Docs without updating pathkind.
func TestZZHydKindsCopyingLesserIsDocs(t *testing.T) {
	if got := classify("COPYING.LESSER"); got != classDocs {
		t.Fatalf("classify(%q) = %s, want Docs", "COPYING.LESSER", classNames[got])
	}
}
