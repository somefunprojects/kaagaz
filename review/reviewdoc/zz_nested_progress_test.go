package reviewdoc

// Review of R117 B "nested not blocking" (df4a2c242): attacks 1-3 at the
// reviewdoc level. Promise: a row for an untracked nested repository or a
// stray .git is shown, outside Total (Progress.NotExamined), and never keeps
// the review from done; it is counted nowhere as something to review.

import (
	"context"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitguard"
	"github.com/somefunprojects/kaagaz/review/gitsource"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
)

func zzNestLoad(t *testing.T, dir, base string) *changeset.ChangeSet {
	t.Helper()
	cs, err := changeset.Load(context.Background(), dir, base, "", changeset.Options{Git: gitsource.Git, BaseBlobs: gitguard.Blobs})
	if err != nil {
		t.Fatal(err)
	}
	return cs
}

func zzNestMarkAll(t *testing.T, s *Session) {
	t.Helper()
	for _, it := range s.Doc().Items {
		if it.Unmarkable == "" && it.State != Reviewed {
			if err := s.Mark(it.Content); err != nil {
				t.Fatalf("mark %s: %v", it.NewPath, err)
			}
		}
	}
}

// The section heads ("N of M reviewed", the lanes' bars) are part of what
// the reader sees as the count: a nested repository outside Total must be
// outside them too, or the header says "all reviewed" while the section
// says "1 of 2 reviewed" for ever.
func TestZZNestedSectionHeadCountsExcludeNotExamined(t *testing.T) {
	dir, base := zzHidRepo(t, map[string]string{"a.go": "package a\n"}, nil)
	zzHidGit(t, dir, "init", "-q", "nested")
	zzHidWrite(t, dir, "nested/n.txt", "n\n")
	zzHidWrite(t, dir, "a.go", "package a\n\nvar X = 1\n")
	s, err := Open(NewMemStore(), build(t, gounits.Split(zzNestLoad(t, dir, base))), Options{})
	if err != nil {
		t.Fatal(err)
	}
	zzNestMarkAll(t, s)
	d := s.Doc()
	p := d.Progress()
	if !p.Done() || p.NotExamined != 1 {
		t.Fatalf("setup: Progress %+v (done %v), want done with one not examined", p, p.Done())
	}
	items, reviewed := 0, 0
	for _, r := range d.Rows {
		if h, ok := r.(*SectionHeader); ok {
			items += h.Items
			reviewed += h.Reviewed
		}
	}
	if items != p.Total || reviewed != p.Reviewed {
		t.Errorf("section heads count %d items, %d reviewed; the review is done at %d of %d: the not-examined row is still in the sections' count", items, reviewed, p.Reviewed, p.Total)
	}
}

// Workspace facts (review/wsfacts) read the same rows: a nested repository
// is not "too large to examine", and is not a not-known sentence of the
// review (it reaches the reader as a "workspace: not known" line).
func TestZZNestedFactsSayNothingTooLarge(t *testing.T) {
	dir, base := zzHidRepo(t, map[string]string{"a.txt": "a\n"}, nil)
	zzHidGit(t, dir, "init", "-q", "nested")
	zzHidWrite(t, dir, "nested/n.txt", "n\n")
	zzHidWrite(t, dir, "a.txt", "a, edited\n")
	cs := zzNestLoad(t, dir, base)
	f := wsfacts.Gather(context.Background(), cs)
	for _, p := range f.Problems {
		if strings.Contains(p, "too large") || strings.Contains(p, "nested") {
			t.Errorf("a nested repository is a Facts problem, %q: not too large, not unknown", p)
		}
	}
	if len(f.Problems) > 0 {
		t.Errorf("Facts.Problems for an untracked nested repository: %q, want none", f.Problems)
	}
}

// Only a nested repository changed: nothing to tick, and the words must
// still say what is shown and not examined (Progress.String's promise), not
// "nothing to review" with the repository silently dropped from the words.
func TestZZNestedAloneProgressString(t *testing.T) {
	dir, base := zzHidRepo(t, map[string]string{"a.txt": "a\n"}, nil)
	zzHidGit(t, dir, "init", "-q", "nested")
	zzHidWrite(t, dir, "nested/n.txt", "n\n")
	s, err := Open(NewMemStore(), build(t, gounits.Split(zzNestLoad(t, dir, base))), Options{})
	if err != nil {
		t.Fatal(err)
	}
	p := s.Doc().Progress()
	if p.NotExamined != 1 || p.Total != 0 || !p.Done() {
		t.Fatalf("setup: Progress %+v", p)
	}
	if !strings.Contains(p.String(), "1 not examined") {
		t.Errorf("Progress.String %q: with one nested repository and nothing else, it must say \"1 not examined\"", p.String())
	}
}
