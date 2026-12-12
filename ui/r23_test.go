package ui

// Siblings of review 6 (ruling R23), by the fixer: the editor's state
// directory goes through changeset.StateOutside, and with a base from the
// repository the title never says "proved complete".

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
)

func TestR23LoopStateInsideTheTreeRefused(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, ScratchFiles("")); err != nil {
		t.Fatal(err)
	}
	o := LoopOptions{Root: root, StateDir: filepath.Join(root, "sub", "..", ".state"), Open: Sample, Font: testFont(), ManualAgent: true, Strict: true}
	if l, err := OpenLoop(o); err == nil {
		l.Close()
		t.Fatalf("OpenLoop accepted a state directory inside the tree")
	}
}

func TestR23RepositoryBaseNeverProvedComplete(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, ScratchFiles("")); err != nil {
		t.Fatal(err)
	}
	head, err := changeset.Head(context.Background(), root)
	if err != nil || head == "" {
		t.Skipf("the scratch workspace has no commit: %v", err)
	}
	o := LoopOptions{Root: root, Base: head, StateDir: filepath.Join(dir, "state"), Open: Sample, Font: testFont(), ManualAgent: true, Strict: true}
	l, err := OpenLoop(o)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	// The agent changes a file, so that there is something to review.
	if err := os.WriteFile(filepath.Join(root, Sample), []byte(SampleText+"// agent\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := newSurface(t, l.W)
	s.settle()
	cov, _ := l.W.Coverage()
	// The label is the bare commit; the base's age follows it when over two
	// weeks (R120), and the scratch commit's date is fixed in the past.
	label := regexp.MustCompile(`^base ` + head[:12] + `( · [0-9]+ (weeks?|months?|years?) old)?$`)
	if strings.Contains(cov, "proved complete") || strings.Contains(cov, "honest") || !label.MatchString(l.W.baseLabel()) {
		t.Errorf("title with a base from the repository: %q", cov)
	}
	// One short line (review/claim's Short): the commit and the limit.
	first := strings.SplitN(l.W.ReviewText(), "\n", 2)[0]
	if !strings.HasPrefix(first, "base "+head[:12]) || strings.Contains(first, "honest") ||
		strings.Contains(first, "complete against") || strings.Contains(l.W.ReviewText(), head) {
		t.Errorf("the review's first line is not the short claim of the repository base: %q", first)
	}
	// More (the claim row's action) shows the long form in its place: the
	// full id and the source.
	l.W.codeAction(s.h, 0, reviewcomp.ActClaim)
	if text := l.W.ReviewText(); !strings.Contains(text, "commit="+head) || !strings.Contains(text, "source=B") ||
		strings.Contains(text, "proved complete") {
		t.Errorf("after More the review does not show the long claim:\n%s", text)
	}
	l.W.codeAction(s.h, 0, reviewcomp.ActClaim)
	if first := strings.SplitN(l.W.ReviewText(), "\n", 2)[0]; !strings.HasPrefix(first, "base "+head[:12]) {
		t.Errorf("More again does not go back to one line: %q", first)
	}
}
