package lookup_test

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup/fakels"

	. "github.com/somefunprojects/kaagaz/index/lookup"
)

// rev-lookup-a: a root go.work that does not `use .` makes gopls's view a
// go.work view over the used modules only; the root module's files are not
// workspace packages and gopls does not search them for References. The
// coverage pass treats every file whose nearest go.mod is the root's as
// covered without consulting go.work, so the result claims coverage it does
// not have (not Partial, root files missing from NotCovered).
func TestZZRevLookupAGoWorkWithoutRootModuleClaimsCoverage(t *testing.T) {
	f := newFx(t, map[string]string{
		"go.work":     "go 1.26\n\nuse ./used\n",
		"used/go.mod": "module example.com/used\n\ngo 1.26\n",
		"used/u.go":   "package used\n\nfunc U() {}\n",
	})
	f.ls.Any = &fakels.Reply{Answer: Answer{Locs: []Loc{f.loc("used/u.go", 3, 6)}, Build: "darwin/arm64"}}
	res := f.lookup(Request{Kind: KindRefs, Pos: &Pos{Path: "used/u.go", Line: 3, Col: 6}})
	// b-cut (R49b): NotCovered is a count; the root module's a.go and
	// a_test.go must be counted, never claimed searched.
	if !res.Partial || res.NotCovered != 2 || !strings.Contains(strings.Join(res.Notes, "\n"), "go.work") {
		t.Fatalf("root module not in go.work's use list, yet claimed searched: Partial=%v NotCovered=%d notes=%q",
			res.Partial, res.NotCovered, res.Notes)
	}
}
