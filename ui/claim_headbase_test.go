package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/gitsource"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
)

// R23: an id read through refs (Config.BaseRef) is claimed by that name,
// the same before a document is shown and in the document's base row, which
// removed-line comments are labelled by.
func TestClaimOfBaseReadThroughRefs(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	head, err := NewScratchWorkspace(root, ScratchFiles(""))
	if err != nil {
		t.Fatal(err)
	}
	before := (&Workspace{cfg: Config{Root: root, Base: head, BaseRef: "HEAD"}}).claim()

	l, err := OpenLoop(LoopOptions{Root: root, Base: head, StateDir: filepath.Join(dir, "state"), Open: Sample, Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	l.W.cfg.BaseRef = "HEAD" // before the first frame, so before the first load
	if err := os.WriteFile(filepath.Join(root, Sample), []byte(SampleText+"// agent\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := newSurface(t, l.W)
	s.settle()
	doc := l.W.rv.shown
	if doc == nil {
		t.Fatalf("no document: %s", l.W.ReviewText())
	}
	var row claim.Claim
	for _, r := range doc.Rows {
		if b, ok := r.(*reviewdoc.BaseRow); ok {
			row = b.Claim()
		}
	}
	if a, b := before.Base, row.Base; a.ID != b.ID || a.Spec != b.Spec || a.ByName != b.ByName || a.Source != b.Source {
		t.Fatalf("before shown %+v, the base row %+v", a, b)
	}
	// The base's age (R120) is read with the commit, so a claim made before
	// any load cannot state it; the name must match, the age may only follow.
	short := func(c claim.Claim) string { c.Base.Time = 0; return claim.Short(c, display.SafeLine) }
	if short(before) != short(row) {
		t.Fatalf("before shown %q, the base row %q", short(before), short(row))
	}
	if got, want := doc.BaseLabel(), claim.BaseName(before, func(s string) string { return s }); got != want || !strings.Contains(got, "via refs HEAD") {
		t.Fatalf("removed lines are labelled %q, want %q", got, want)
	}
	plain, err := changeset.Load(context.Background(), root, head, "", changeset.Options{Git: gitsource.Git})
	if err != nil || plain.Base.Manifest != doc.Scope {
		t.Fatalf("marks are keyed by %q, by the id alone %q (%v)", doc.Scope, plain.Base.Manifest, err)
	}
	l.W.codeAction(s.h, 0, reviewcomp.ActClaim)
	long := l.W.ReviewText()
	if !strings.Contains(long, "commit="+head) || !strings.Contains(long, "source=B") ||
		!strings.Contains(long, "spec=HEAD was resolved through refs") || strings.Contains(long, "proved complete") {
		t.Fatalf("the long claim:\n%s", long)
	}
}

func TestNoBaseIsAPlainSentence(t *testing.T) {
	root := filepath.Join(t.TempDir(), "ws")
	if _, err := NewScratchWorkspace(root, ScratchFiles("")); err != nil {
		t.Fatal(err)
	}
	if ws := workspaceOf(Config{Root: root, NoBase: "x", BaseRef: "HEAD"}); ws.Base != "" {
		t.Fatalf("HELLO states a base there is none of: %q", ws.Base)
	}
}
