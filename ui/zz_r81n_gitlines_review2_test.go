package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// R81N review 2 (ruling A, 2026-12-07): a line number the review sends an
// agent is git's and the buffer's ("\n" only). kgz review places, for a file
// whose base holds lone CRs before the change, must cite the changed line
// where git and the editor have it: "a\rb\rc\nd\ne\n" -> e changed is line 3
// on both sides (git diff says @@ -3 +3 @@), not the diff's line 5.
func TestZZR81NReview2PlacesCiteGitLines(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	base := "a\rb\rc\nd\ne\n"
	if _, err := NewScratchWorkspace(root, map[string]string{"f.txt": base, "other.txt": "x\n"}); err != nil {
		t.Fatal(err)
	}
	r := &orderRig{root: root}
	o := LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "other.txt", Font: testFont(), ManualAgent: true, Strict: true}
	l, err := OpenLoop(o)
	if err != nil {
		t.Fatal(err)
	}
	r.foldRig = foldRig{t: t, l: l, o: o, w: l.W, s: newSurface(t, l.W)}
	r.ctl = NewControl(l.W, wire.NewHub(nil))
	t.Cleanup(func() { r.l.Close() })
	r.s.settle()
	if err := os.WriteFile(filepath.Join(root, "f.txt"), []byte("a\rb\rc\nd\nE\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.w.Run(r.s.h, CmdReviewPane)
	r.reload()
	got := r.places()
	for _, want := range []string{"\nbase:f.txt:3\t", "\nf.txt:3\t"} {
		if !strings.Contains("\n"+got, want) {
			t.Errorf("places:\n%s\nwant a stop citing %q (git's line 3; the diff counts each lone CR as a line)", got, strings.TrimSpace(want))
		}
	}
}
