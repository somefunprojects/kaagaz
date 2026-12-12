package lookup_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index/internal/fixture"
	. "github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/fakels"
)

// TestZZNameMemoSameJudgement: finish names each path once per call
// (finish.go); a path answered twice is judged exactly as it is alone, for
// a path inside, one outside, one through a symlinked spelling of the
// root, an in-tree symlink, a gitignored file, a gone file, an External
// one, and the root in another case.
func TestZZNameMemoSameJudgement(t *testing.T) {
	f := newFx(t, map[string]string{
		".gitignore": "gen/\n",
		"gen/z.go":   "package gen\n\nvar _ ItemID\n",
		"b.go":       aGo,
	})
	if err := os.Symlink(filepath.Join(f.root, "b.go"), filepath.Join(f.root, "ln.go")); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "rootlink")
	if err := os.Symlink(f.root, link); err != nil {
		t.Fatal(err)
	}
	goroot, _ := filepath.EvalSymlinks(t.TempDir())
	fixture.Write(t, goroot, map[string]string{"src/fmt/print.go": "package fmt\n\nfunc Println() {}\n"})
	SetGoEnv(f.svc, goroot, "")
	upper := strings.ToUpper(f.root[:len(f.root)-2]) + f.root[len(f.root)-2:] + "/a.go"
	locs := []Loc{
		f.loc("a.go", 3, 6),
		f.loc("a.go", 5, 6), // a second line in the same path
		{Path: filepath.Join(link, "a.go"), Line: 3, Col: 6},
		f.loc("ln.go", 3, 6),
		f.loc("gen/z.go", 3, 7),
		f.loc("gone.go", 3, 6),
		{Path: "/etc/hosts", Line: 1, Col: 1},
		{Path: upper, Line: 3, Col: 6},
		{Path: filepath.Join(goroot, "src/fmt/print.go"), Line: 3, Col: 6},
	}
	ask := func(ls ...Loc) *Result {
		f.ls.Any = &fakels.Reply{Answer: Answer{Locs: ls, Build: "darwin/arm64"}}
		return f.lookup(Request{Kind: KindRefs, Pos: &Pos{Path: "a.go", Line: 3, Col: 6}, Limit: 1000})
	}
	var wantHits strings.Builder
	wantDropped := 0
	for _, l := range locs {
		one, two := ask(l), ask(l, l)
		var twice strings.Builder
		for _, line := range strings.SplitAfter(hitsString(one), "\n") {
			if line != "" {
				twice.WriteString(line + line)
			}
		}
		if got := hitsString(two); got != twice.String() || two.Dropped != 2*one.Dropped || two.Partial != one.Partial || two.Stale != one.Stale || two.Outside != 2*one.Outside {
			t.Errorf("%s twice: hits\n%s dropped %d outside %d partial %v stale %v; alone: hits\n%s dropped %d outside %d partial %v stale %v",
				l.Path, got, two.Dropped, two.Outside, two.Partial, two.Stale, hitsString(one), one.Dropped, one.Outside, one.Partial, one.Stale)
		}
		wantHits.WriteString(hitsString(one))
		wantDropped += one.Dropped
	}
	// every case is exercised: hits inside, External, and drops
	all := ask(locs...)
	if all.Dropped != wantDropped || len(all.Hits) != strings.Count(wantHits.String(), "\n") || wantDropped < 4 || len(all.Hits) < 3 {
		t.Errorf("all at once: hits\n%s dropped %d; one at a time: hits\n%s dropped %d", hitsString(all), all.Dropped, wantHits.String(), wantDropped)
	}
	t.Logf("hits\n%sdropped %d notes %q", hitsString(all), all.Dropped, all.Notes)
}
