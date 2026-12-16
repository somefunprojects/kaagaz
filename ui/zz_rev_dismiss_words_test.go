package ui

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
)

// From origin wip/review/rev-dismiss-newer 6cfc23953 (round 1 BIG 1 of
// t3/dismiss-keeps-newer-doc, Gemini Neon): the test as written. It calls
// findDismissBannerID (zz_rev_patch_painted_truth_test.go).

// TestZZRevDismissNewerZeroItemNoChangesLine attacks ActDismiss computing
// o := w.codeOptions() BEFORE cv.src.Dismiss(o) clears s.changed, then
// storing cv.words = cv.wordsNow(w) AFTER cv.src.Dismiss(o) clears s.changed.
//
// On a 0-item review showing a "gone" banner, o.Claim gets "Changes since ..."
// (because s.changed != ""), while cv.words records "No changes yet." (after
// s.changed is cleared). When Dismiss's build commits, beginCode sees
// cv.doc == w.rv.shown && cv.words == wordsNow(w) and never rebuilds, leaving
// the settled 0-item composite permanently painting "Changes since ..."
// instead of "No changes yet." (violating R77 and ppoSettledIsWhole).
func TestZZRevDismissNewerZeroItemNoChangesLine(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	baseA := "package a\n\nfunc a0() int {\n\treturn 1\n}\n"
	if _, err := NewScratchWorkspace(root, map[string]string{
		"open.txt": "open\n",
		"a/a.go":   baseA,
	}); err != nil {
		t.Fatal(err)
	}
	fcWrite(t, root, "a/a.go", "package a\n\nfunc a0() int {\n\treturn 2\n}\n")
	l, err := OpenLoop(LoopOptions{
		Root:        root,
		Base:        "HEAD",
		StateDir:    filepath.Join(dir, "state"),
		Open:        "open.txt",
		Font:        testFont(),
		ManualAgent: true,
		Strict:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	w := l.W
	s := newSurface(t, w)
	s.until("doc0 loaded with 1 item", func() bool {
		return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil &&
			len(w.rv.shown.Items) == 1 && w.ReviewComposite().Doc == w.rv.shown
	})
	for range 3 {
		s.frame()
	}

	// Revert a/a.go to match HEAD so doc1 has 0 items and a "gone" banner.
	doc0 := w.rv.shown
	fcWrite(t, root, "a/a.go", baseA)
	w.reviewDirty.Store(true)
	s.until("doc1 loaded with 0 items and banner", func() bool {
		return !w.Busy() && !w.rv.loading && !w.codeBuilding() && !w.rv.again && !w.rv.againNext &&
			!w.rv.looking && !w.rv.lookAgain && !w.reviewDirty.Load() &&
			w.rv.shown != nil && w.rv.shown != doc0 && len(w.rv.shown.Items) == 0 &&
			w.ReviewComposite().Doc == w.rv.shown
	})
	for range 3 {
		s.frame()
	}
	bannerID := findDismissBannerID(t, w)

	// Press OK on the "gone" banner and let the workspace settle.
	w.codeAction(s.h, bannerID, reviewcomp.ActDismiss)
	ppoSettle(t, w, s)
	for range 3 {
		s.frame()
	}

	got := heads(w)
	if !slices.Contains(got, claim.NoChanges) {
		t.Errorf("after OK on 0-item gone banner, settled composite missing %q (got heads %q)", claim.NoChanges, got)
	}
	ppoSettledIsWhole(t, w, s)
}
