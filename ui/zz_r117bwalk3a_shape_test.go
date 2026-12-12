package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// R117 B 3a review (fresh reviewer, Opus 5.5). Pairing ruling: "rows never
// change shape under the person": a similarity pair found late applies at
// the next reload, never by merging two rows already shown. 3a has no test
// of it. Here: many moved-and-edited files (similarity pairing work), one
// load, watched frame by frame with no disk change and no reload asked
// after it. Every item shown at any frame must still be shown at the end
// (growth while the load runs is allowed; a "deleted a" and an "added b"
// that turn into one "renamed a → b" are not). KEEP today (pairs are made
// inside Load); 3b must keep it with similarity pairing off the UI thread.
func TestZZR117bWalk3aRowsNeverChangeShapeUnderThePerson(t *testing.T) {
	const n = 150
	base := map[string]string{"keep.go": "package keep\n"}
	for i := range n {
		var b strings.Builder
		for j := range 30 {
			fmt.Fprintf(&b, "file %d distinct line %d of its own text\n", i, j)
		}
		base[fmt.Sprintf("old/f%03d.txt", i)] = b.String()
	}
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	commit, err := NewScratchWorkspace(root, base)
	if err != nil {
		t.Fatal(err)
	}
	for i := range n {
		p := fmt.Sprintf("old/f%03d.txt", i)
		if err := os.Remove(filepath.Join(root, filepath.FromSlash(p))); err != nil {
			t.Fatal(err)
		}
		fcWrite(t, root, fmt.Sprintf("new/g%03d.txt", i), strings.Replace(base[p], "line 7 ", "line seven ", 1))
	}
	fcWrite(t, root, "old/stay.txt", "keeps old/ from being emptied\n")
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Base: commit, Open: "keep.go", Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s := newSurface(t, l.W)
	l.W.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()

	seen := map[string]int{} // item title -> first frame it was shown
	frame := 0
	look := func() {
		frame++
		for _, it := range l.W.ReviewItems() {
			if _, ok := seen[it.Title]; !ok {
				seen[it.Title] = frame
			}
		}
	}
	l.W.Run(s.h, CmdReviewPane)
	l.W.Run(s.h, CmdReviewReload)
	for end := time.Now().Add(30 * time.Second); ; {
		s.frame()
		look()
		if !l.W.Busy() && !l.W.rv.loading && !l.W.codeBuilding() && l.W.rv.shown != nil && len(l.W.ReviewItems()) > 0 {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("the review did not load: %q", l.W.Message())
		}
		time.Sleep(time.Millisecond)
	}
	// A late pairing pass would land here: the probe's worst case under
	// the 2^20 cap was ~1.2 s, so watch 2 s with no disk change.
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); {
		s.frame()
		look()
		time.Sleep(5 * time.Millisecond)
	}
	final := map[string]bool{}
	renamed := 0
	for _, it := range l.W.ReviewItems() {
		if !final[it.Title] && strings.HasPrefix(it.Title, "old/f") && strings.Contains(it.Title, " → new/g") {
			renamed++ // a renamed file can be more than one item (its move, its hunk): count its title once
		}
		final[it.Title] = true
	}
	var gone []string
	for title, at := range seen {
		if !final[title] {
			gone = append(gone, fmt.Sprintf("%q (shown from frame %d)", title, at))
		}
	}
	if len(gone) > 0 {
		t.Errorf("%d shown items changed shape with no reload (of %d seen, %d at the end); e.g. %s",
			len(gone), len(seen), len(final), strings.Join(gone[:min(len(gone), 4)], ", "))
	}
	if renamed != n {
		t.Errorf("%d renamed items at the end, want %d (every moved-and-edited file paired, titled old → new)", renamed, n)
	}
}
