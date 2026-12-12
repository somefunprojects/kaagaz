package ui

// Review 6, claim (B): "refs are never a default base ...; exit codes and
// wording never say more" and "the first output line names the base's
// source" (R22.2).
// Repro: start dt on a working tree without a base (LoopOptions.Base ""):
// the session base is whatever HEAD names in the tree's refs (ui/loop.go),
// and the window says "proved complete" without one word about where the
// base came from.

import (
	"strings"
	"testing"
)

// OVERCLAIM (wording, source B as a silent default): the editor's review
// pane takes its base from refs by default and never names the source.
func TestZZReview6_EditorTakesRefsAsDefaultBaseAndDoesNotSayIt(t *testing.T) {
	l, _ := newLoop(t) // Base: "" -> changeset.Head: resolved through refs
	defer l.Close()
	s := newSurface(t, l.W)
	s.play(DemoScript(l))
	s.settle()
	s.c.keep = true
	s.frame()
	shown := strings.Join(s.c.texts, "\n") + "\n" + l.W.ReviewText()
	names := false
	for _, w := range []string{"refs", "object store", "hostile", "source B", "HEAD"} {
		if strings.Contains(shown, w) {
			names = true
		}
	}
	if !names {
		claim := ""
		for _, line := range strings.Split(shown, "\n") {
			if strings.Contains(line, "complete") {
				claim = line
				break
			}
		}
		t.Errorf("the base is the commit HEAD names in the tree's refs (a default, R22.2 forbids it), and nothing the window "+
			"or the review text shows names the base's source; it does show: %q", claim)
	}
}
