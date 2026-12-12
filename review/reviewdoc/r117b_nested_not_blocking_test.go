package reviewdoc

import (
	"context"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/gitguard"
	"github.com/somefunprojects/kaagaz/review/gitsource"
	"github.com/somefunprojects/kaagaz/review/gounits"
)

// Front's ruling: an untracked nested repository, and a .git git does not
// take for a repository, are shown and cannot be marked, but sit outside
// Total (Progress.NotExamined), as the .git metadata row: with every
// tickable item ticked the review is done.
func TestR117bNestedNotExaminedStillDone(t *testing.T) {
	dir, base := zzHidRepo(t, map[string]string{"a.txt": "a\n"}, nil)
	zzHidGit(t, dir, "init", "-q", "nested")
	zzHidWrite(t, dir, "nested/n.txt", "n\n")
	zzHidWrite(t, dir, "x/y/.git/payload.sh", "evil\n")
	zzHidWrite(t, dir, "a.txt", "a, edited\n")
	cs, err := changeset.Load(context.Background(), dir, base, "", changeset.Options{Git: gitsource.Git, BaseBlobs: gitguard.Blobs})
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(NewMemStore(), build(t, gounits.Split(cs)), Options{})
	if err != nil {
		t.Fatal(err)
	}
	var not int
	for _, it := range s.Doc().Items {
		if it.Unmarkable == claim.NotExamined {
			not++
			if it.State != Unmarkable {
				t.Errorf("%s: state %v, want Unmarkable", it.NewPath, it.State)
			}
			continue
		}
		if it.State != Unmarkable {
			if err := s.Mark(it.Content); err != nil {
				t.Fatalf("mark %v: %v", it.Content, err)
			}
		}
	}
	p := s.Doc().Progress()
	if not != 2 || p.NotExamined != 2 || !p.Done() || p.Unmarkable != 0 {
		t.Errorf("not examined items %d, Progress %+v (done %v): want the nested repository and the stray .git outside Total and the review done (%s)", not, p, p.Done(), p)
	}
}

// What keeps blocking: an unreadable file, and a tree not examined for any
// other reason, stay in Total and cannot be marked.
func TestR117bNestedOnlyItsKindLeavesTotal(t *testing.T) {
	for _, tc := range []struct {
		kind   changeset.Kind
		detail string
		out    bool
	}{
		{changeset.KindUnexamined, changeset.NestedRepoDetail, true},
		{changeset.KindUnexamined, changeset.StrayGitDetail, true},
		{changeset.KindUnexamined, "folders past 4096 empty ones not looked through for a .git; its content is unknown", false},
		{changeset.KindUnexamined, "the base did not examine this tree: x", false},
		{changeset.KindUnreadable, changeset.NestedRepoDetail, false},
		{changeset.KindNested, "repository metadata (.git) added", false},
	} {
		got := unmarkable([]Excerpt{{Kind: tc.kind, Detail: tc.detail}}) == claim.NotExamined
		if got != tc.out {
			t.Errorf("%v %q: outside Total %v, want %v", tc.kind, tc.detail, got, tc.out)
		}
	}
}
