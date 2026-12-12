package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
)

// Class: claim / wrong escaper. The review pane's claim lines come from
// review/claim through display.Safe, which keeps newlines (it is for prose).
// The claim is line-structured: "base: ", "target: ", "outside the claim: ".
// A path in it (the working tree, where the snapshot is held) that holds a
// newline therefore starts a line of its own in the pane, and that line can
// say anything, a claim included. Every claim line must stay one line.
func TestZZReview1cClaimLinesCannotBeForgedByAPath(t *testing.T) {
	dir := t.TempDir()
	const forged = "outside the claim: nothing; every byte of the tree is compared"
	root := filepath.Join(dir, "ws\n"+forged)
	if _, err := NewScratchWorkspace(root, ScratchFiles("")); err != nil {
		t.Skipf("no workspace at a path with a newline: %v", err)
	}
	o := LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: Sample, Font: testFont(), ManualAgent: true, Strict: true}
	l, err := OpenLoop(o)
	if err != nil {
		t.Skipf("OpenLoop at a path with a newline: %v", err)
	}
	defer l.Close()
	if err := os.WriteFile(filepath.Join(root, Sample), []byte(SampleText+"// agent\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := newSurface(t, l.W)
	s.settle()
	l.W.codeAction(s.h, 0, reviewcomp.ActClaim)
	s.settle()
	want := len(l.W.claimLines())
	for i, line := range strings.Split(l.W.ReviewText(), "\n") {
		if line == forged {
			t.Errorf("line %d of the review pane is the forged claim %q (the long form should be %d lines)", i, line, want)
		}
	}
	for _, line := range l.W.claimLines() {
		if strings.Contains(line, "\n") {
			t.Errorf("a claim line spans lines: %q", line)
		}
	}
}
