package ui

// Fresh review of R103 Stage 0 part 3 (7d29c99e): the accepted fallback
// is "more than 64 files with live code and a reload changing which are
// live". An agent's edit of one file that changes no file's place in the
// review (its item's lines changed, as many; or one line more, the file
// staying where it is) changes nothing of which files are live, and must
// be patched, wherever the file is: before the 64th, past it.

import (
	"os"
	"path/filepath"
	"testing"
)

func TestZZRevInplaceEditPastCapPatched(t *testing.T) {
	for _, c := range []struct {
		name         string
		lines, varnt int
	}{{"same lines", 8, 2}, {"one line more", 9, 1}} {
		t.Run(c.name, func(t *testing.T) {
			g, sc := inplaceRig(t, 150)
			for _, k := range []int{10, 80, 140} { // before the cap, past it
				heads := g.w.codeHeads()
				it := g.w.ReviewComposite().ItemOf(heads[k-1])
				rel := it.NewPath
				order := func() []string { // the first 64 files, in the review's order: the live ones
					var out []string
					seen := map[string]bool{}
					for _, x := range g.w.ReviewComposite().Doc.Items {
						if !seen[x.NewPath] && len(out) < 64 {
							seen[x.NewPath] = true
							out = append(out, x.NewPath)
						}
					}
					return out
				}
				before := order()
				text := gfile(filepath.Dir(rel), rel, 2, 8, 0) + gfunc("F00002", c.lines, c.varnt, rel)
				if err := os.WriteFile(filepath.Join(sc.root, rel), []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
				g.w.reviewDirty.Store(true)
				g.frame()
				g.awaitLoad()
				g.frame()
				building, why := g.w.codeBuilding(), g.w.rv.code.src.Refusal()
				g.rest()
				after := order()
				live := map[string]bool{}
				for _, p := range before {
					live[p] = true
				}
				changed := len(before) != len(after)
				for _, p := range after {
					changed = changed || !live[p]
				}
				if building && !changed {
					t.Errorf("item %d (%s): an agent's edit that changed nothing of which files are live (the first 64) was built whole: %q", k, rel, why)
				}
				t.Logf("item %d: the live files changed %v, built whole %v (%q)", k, changed, building, why)
				// the next edit from the file's original text
				if err := os.WriteFile(filepath.Join(sc.root, rel), []byte(gfile(filepath.Dir(rel), rel, 2, 8, 0)+gfunc("F00002", 8, 1, rel)), 0o644); err != nil {
					t.Fatal(err)
				}
				g.w.reviewDirty.Store(true)
				g.frame()
				g.awaitLoad()
				g.rest()
			}
		})
	}
}
