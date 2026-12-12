package reviewdoc

import (
	"context"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/gitsource"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
)

// Cross-family review of 75fd84017 (nested not blocking / NotExamined):
// Promise: the count and the header are true and progress is not held back by
// rows the review cannot examine, and nothing examinable is hidden in that
// count.

// TestZZXfamNestedStrayGitHeadHidesExaminableFileInWalk checks that an
// untracked folder containing a real examinable Go file alongside a stray
// .git/HEAD (without objects/ or refs/, which git does NOT treat as a nested
// repository and whose files `git add` will commit) is not hidden inside
// Progress.NotExamined with Done()==true on changeset.Load's walk path.
func TestZZXfamNestedStrayGitHeadHidesExaminableFileInWalk(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(dir string)
	}{
		{
			name: "strayDotGitWithHeadOnly",
			setup: func(dir string) {
				zzHidWrite(t, dir, "sub/.git/HEAD", "ref: refs/heads/main\n")
				zzHidWrite(t, dir, "sub/code.go", "package sub\n\nfunc Real() int { return 1 }\n")
			},
		},
		{
			name: "brokenGitdirFile",
			setup: func(dir string) {
				zzHidWrite(t, dir, "sub/.git", "gitdir: /nonexistent/path/to/gitdir\n")
				zzHidWrite(t, dir, "sub/code.go", "package sub\n\nfunc Real() int { return 1 }\n")
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, base := zzHidRepo(t, map[string]string{"a.txt": "a\n"}, nil)
			tc.setup(dir)

			// Verify git itself sees sub/code.go as a normal untracked file (not a nested repo).
			out := zzHidGit(t, dir, "status", "--porcelain", "-uall")
			if !strings.Contains(out, "?? sub/code.go") {
				t.Fatalf("premise: git status did not list sub/code.go as untracked: %q", out)
			}

			// Default changeset.Load (walk path, Options.Git == nil) must not hide
			// sub/code.go inside NotExamined and report the review Done.
			cs, err := changeset.Load(context.Background(), dir, base, "", changeset.Options{Git: gitsource.Git})
			if err != nil {
				t.Fatal(err)
			}
			d, err := Build(build(t, gounits.Split(cs)), nil, Options{})
			if err != nil {
				t.Fatal(err)
			}
			p := d.Progress()
			hasCode := false
			for _, it := range d.Items {
				if it.NewPath == "sub/code.go" && it.Unmarkable == "" {
					hasCode = true
				}
			}
			if !hasCode || p.Total == 0 || p.Done() {
				t.Errorf("examinable file sub/code.go (listed by git status) was hidden in NotExamined: hasCode=%v Progress=%+v Done=%v",
					hasCode, p, p.Done())
			}
		})
	}
}

// TestZZXfamNestedMultiExcerptHidesBlockingChange checks that an item holding
// a NestedRepoDetail (or StrayGitDetail) excerpt alongside another examinable
// or unreadable excerpt is NOT excluded from Progress.Total as NotExamined.
// Today unmarkable() returns claim.NotExamined on the first matching excerpt
// without checking remaining excerpts (unlike wsfacts, which checks len==1).
func TestZZXfamNestedMultiExcerptHidesBlockingChange(t *testing.T) {
	baseRev := changeset.Rev{ID: "base", Tree: "0123456789abcdef0123456789abcdef01234567", Manifest: "m-base"}
	targetRev := changeset.Rev{ID: "worktree"}

	for _, tc := range []struct {
		name   string
		second changeset.Change
	}{
		{
			name:   "withExaminableAdd",
			second: changeset.Change{Kind: changeset.KindAdd, Path: "sub/real.go", New: []byte("package sub\n")},
		},
		{
			name:   "withUnreadable",
			second: changeset.Change{Kind: changeset.KindUnreadable, Path: "sub/secret.go", Detail: "permission denied"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cs := &changeset.ChangeSet{
				Base:   baseRev,
				Target: targetRev,
				Files: []*changeset.FileChange{
					{
						Status:  changeset.WorktreeOnly,
						NewPath: "sub/",
						Changes: []changeset.Change{
							{Kind: changeset.KindUnexamined, Path: "sub/", Detail: changeset.NestedRepoDetail},
							tc.second,
						},
						Units: [][]int{{0, 1}},
					},
				},
			}
			l, err := ledger.Build(cs)
			if err != nil {
				t.Fatal(err)
			}
			d, err := Build(l, nil, Options{})
			if err != nil {
				t.Fatal(err)
			}
			p := d.Progress()
			if p.Total == 0 || p.Done() || p.NotExamined != 0 {
				t.Errorf("item with NestedRepoDetail + %s was hidden in NotExamined (Unmarkable=%q, Progress=%+v, Done=%v)",
					tc.name, d.Items[0].Unmarkable, p, p.Done())
			}
		})
	}
}

// TestZZXfamNestedProgressStringKeepsTornAndInternals checks that when
// Total==0, Lapsed==0 and NotExamined>0, Progress.String() does not drop Torn
// (which makes Done()==false) or Internals.
func TestZZXfamNestedProgressStringKeepsTornAndInternals(t *testing.T) {
	t.Run("Torn", func(t *testing.T) {
		p := Progress{Complete: true, NotExamined: 1, Torn: true}
		if p.Done() {
			t.Fatal("premise: a torn review must not be Done")
		}
		got := p.String()
		if !strings.Contains(got, "working tree changed") || !strings.Contains(got, "1 not examined") {
			t.Errorf("Progress.String() = %q: dropped Torn warning when NotExamined==1 and Total==0", got)
		}
	})
	t.Run("Internals", func(t *testing.T) {
		p := Progress{Complete: true, NotExamined: 1, Internals: 1}
		got := p.String()
		if !strings.Contains(got, claim.Internals) || !strings.Contains(got, "1 not examined") {
			t.Errorf("Progress.String() = %q: dropped .git internals when NotExamined==1 and Total==0", got)
		}
	})
}
