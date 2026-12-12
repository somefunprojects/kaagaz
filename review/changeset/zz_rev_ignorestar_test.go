package changeset

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Reviewer test (ignore-rules-complete): random trees and
// .gitignore files built from "**" forms the builder's oracle does not
// generate (glued "a**", "**b", "x/**", "/**/", "***"), with negations and
// dir-only rules, against git ls-files.
var starSegs = []string{"**", "a**", "**b", "a**b", "***", "*", "a*", "?b", "[ab]*", "d", "a", "ab", "b"}

func genStarPattern(rnd *rand.Rand) string {
	var b strings.Builder
	if rnd.Intn(3) == 0 {
		b.WriteString("!")
	}
	if rnd.Intn(4) == 0 {
		b.WriteString("/")
	}
	for i, n := 0, 1+rnd.Intn(3); i < n; i++ {
		if i > 0 {
			b.WriteString("/")
		}
		b.WriteString(starSegs[rnd.Intn(len(starSegs))])
	}
	if rnd.Intn(3) == 0 {
		b.WriteString("/")
	}
	return b.String()
}

func TestZZRevStarStarOracle(t *testing.T) {
	needGit(t)
	e := hermetic(t)
	seed := time.Now().UnixNano()
	if v := os.Getenv("ZZ_STAR_SEED"); v != "" {
		fmt.Sscan(v, &seed)
	}
	t.Logf("seed %d (ZZ_STAR_SEED repeats it)", seed)
	rnd := rand.New(rand.NewSource(seed))
	names := []string{"a", "ab", "b", "d", "axb", "ba"}
	n := 150
	if testing.Short() {
		n = 40
	}
	fails := 0
	for iter := 0; iter < n && fails < 3; iter++ {
		dir := e.newIgnRepo(t)
		var fill func(rel string, depth int)
		fill = func(rel string, depth int) {
			for _, nm := range names {
				if rnd.Intn(3) != 0 {
					continue
				}
				p := filepath.Join(dir, rel, nm)
				if depth < 3 && rnd.Intn(2) == 0 {
					os.MkdirAll(p, 0o755)
					fill(filepath.Join(rel, nm), depth+1)
				} else {
					os.WriteFile(p, nil, 0o644)
				}
			}
		}
		fill("", 0)
		var gi strings.Builder
		for i := 0; i < 1+rnd.Intn(4); i++ {
			gi.WriteString(genStarPattern(rnd) + "\n")
		}
		os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(gi.String()), 0o644)
		git := e.gitIgnored(t, dir)
		bw := diffVerdicts(git, rulesWalk(t, dir, NewIgnoreRules(nil, ignRepo(dir))))
		bl := diffVerdicts(git, labelsOf(t, dir))
		if len(bw) > 0 || len(bl) > 0 {
			fails++
			t.Errorf("iteration %d: .gitignore %q\nsearch walk:\n  %s\nreview labels:\n  %s", iter, gi.String(),
				strings.Join(bw, "\n  "), strings.Join(bl, "\n  "))
		}
	}
}
