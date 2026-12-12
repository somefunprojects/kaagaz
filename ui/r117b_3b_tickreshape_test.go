package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
)

// R117 B 3b, item 7 (the front's ruling on late pairs, 2026-12-06): a
// tick on "added b" or on "deleted a" never silently becomes a tick on
// "renamed a → b". R115: a tick holds a content hash per side and lapses
// when the text shown changes; the renamed item shows a's side beside b's
// (a late pair is never of equal bytes: those pair exactly in the load),
// so each tick lapses, with the lapsed-mark row. A late pair and a pair
// that comes because the other file came (here) reshape the item the same
// way; this one does it without timing.
func TestR117b3bTickAcrossReshapeLapses(t *testing.T) {
	var a, b strings.Builder
	for i := range 30 {
		a.WriteString("line " + strings.Repeat("x", i%7) + " of the moved file\n")
	}
	b.WriteString(strings.Replace(a.String(), "line xxx of", "line three of", 1))
	for _, ticked := range []string{"added", "deleted"} {
		t.Run(ticked, func(t *testing.T) {
			base := map[string]string{"keep.go": "package keep\n", "a.txt": a.String()}
			disk := map[string]string{"keep.go": "package keep\n\nvar K = 1\n"}
			if ticked == "added" {
				disk["b.txt"] = b.String() // a stays: b is added
			}
			l, s := chgLoop(t, base, disk, "keep.go")
			w := l.W
			root := w.cfg.Root
			if ticked == "deleted" {
				if err := os.Remove(filepath.Join(root, "a.txt")); err != nil {
					t.Fatal(err)
				}
				reloadReview(t, w, s)
			}
			path := map[string]string{"added": "b.txt", "deleted": "a.txt"}[ticked] // the item's title
			snap := w.ReviewComposite()
			var tickedOne bool
			for _, it := range snap.Doc.Items {
				if it.Header.Title != path {
					continue
				}
				head, ok := snap.Head(it.Content)
				if !ok {
					t.Fatalf("premise: no head for %s", path)
				}
				w.codeAction(s.h, head, reviewcomp.ActMark)
				s.frame()
				tickedOne = true
			}
			if !tickedOne || w.Summary().Reviewed == 0 {
				t.Fatalf("premise: %s %s not ticked: items %q", ticked, path, itemTitles(w))
			}
			// the other half comes: the next load pairs them
			if ticked == "added" {
				if err := os.Remove(filepath.Join(root, "a.txt")); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(filepath.Join(root, "b.txt"), []byte(b.String()), 0o644); err != nil {
				t.Fatal(err)
			}
			reloadReview(t, w, s)
			var renamed bool
			for _, it := range w.ReviewComposite().Doc.Items {
				renamed = renamed || it.Header.Title == "a.txt → b.txt"
			}
			sum := w.Summary()
			if !renamed {
				t.Fatalf("premise: not renamed a.txt → b.txt:\n%s", w.ReviewText())
			}
			if sum.Reviewed != 0 || sum.Lapsed == 0 {
				t.Errorf("the tick on %s %s after the pair: reviewed %d, lapsed %d (want 0 and the lapsed row)\n%s", ticked, path, sum.Reviewed, sum.Lapsed, w.ReviewText())
			}
		})
	}
}

func reloadReview(t *testing.T, w *Workspace, s *surface) {
	t.Helper()
	n := w.rv.loads
	w.Run(s.h, CmdReviewReload)
	s.until("the reload", func() bool { return w.rv.loads > n && !w.Busy() })
	s.settle()
}

func itemTitles(w *Workspace) []string {
	var out []string
	for _, it := range w.ReviewComposite().Doc.Items {
		out = append(out, it.Header.Title)
	}
	return out
}
