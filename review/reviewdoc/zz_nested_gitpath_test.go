package reviewdoc

import (
	"context"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitguard"
	"github.com/somefunprojects/kaagaz/review/gitsource"
	"github.com/somefunprojects/kaagaz/review/gounits"
)

// R117 B nested, round 2 (review lead, 2026-12-08): the promise of
// TestZZXfamNestedStrayGitHeadHidesExaminableFileInWalk on the path every
// caller uses (Options.Git). A folder whose .git git does not take for a
// repository (a stray .git/HEAD, a .git file whose gitdir names nothing)
// hides nothing: every file git status lists beside it is a row that is
// counted, can be ticked, and keeps the review from done until it is.
func TestZZNestedGitPathStrayGitHidesNothing(t *testing.T) {
	for _, tc := range []struct {
		name string
		git  func(t *testing.T, dir, d string)
	}{
		{"stray .git/HEAD", func(t *testing.T, dir, d string) {
			zzHidWrite(t, dir, d+"/.git/HEAD", "ref: refs/heads/main\n")
		}},
		{"gitdir to nowhere", func(t *testing.T, dir, d string) {
			zzHidWrite(t, dir, d+"/.git", "gitdir: /nonexistent/path/to/gitdir\n")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// new/ is untracked; old/ is tracked, its file changed.
			dir, base := zzHidRepo(t, map[string]string{"a.txt": "a\n", "old/kept.go": "package old\n"}, nil)
			tc.git(t, dir, "new")
			tc.git(t, dir, "old")
			zzHidWrite(t, dir, "new/code.go", "package sub\n\nfunc Real() int { return 1 }\n")
			zzHidWrite(t, dir, "old/kept.go", "package old\n\nfunc Changed() {}\n")
			out := zzHidGit(t, dir, "status", "--porcelain", "-uall")
			want := []string{"new/code.go", "old/kept.go"}
			for _, p := range want {
				if !strings.Contains(out, p) {
					t.Fatalf("premise: git status does not list %s: %q", p, out)
				}
			}
			cs, err := changeset.Load(context.Background(), dir, base, "", changeset.Options{Git: gitsource.Git, BaseBlobs: gitguard.Blobs})
			if err != nil {
				t.Fatal(err)
			}
			d, err := Build(build(t, gounits.Split(cs)), nil, Options{})
			if err != nil {
				t.Fatal(err)
			}
			for _, p := range want {
				found := false
				for _, it := range d.Items {
					if it.NewPath == p {
						found = true
						if it.Unmarkable != "" {
							t.Errorf("%s (git status lists it) cannot be marked: %q", p, it.Unmarkable)
						}
					}
				}
				if !found {
					t.Errorf("%s (git status lists it) is no row", p)
				}
			}
			if pr := d.Progress(); pr.Total < len(want) || pr.Done() {
				t.Errorf("Progress %+v (Done %v): want both files counted and the review not done", pr, pr.Done())
			}
			if t.Failed() {
				for _, it := range d.Items {
					t.Logf("item %q unmarkable %q", it.NewPath, it.Unmarkable)
				}
			}
		})
	}
}
