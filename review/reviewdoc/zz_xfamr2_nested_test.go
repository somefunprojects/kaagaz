package reviewdoc

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/gitguard"
	"github.com/somefunprojects/kaagaz/review/gitsource"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
)

// Cross-family round-2 review of 682f7a4ed (R117 nested not blocking):
// Promise: a row the review cannot examine (nested repo / stray .git / .git
// internals) is counted outside Total and does not block Done; nothing
// examinable or blocking is ever hidden behind that count.

// TestZZXfamR2NestedGitRmCachedSubmoduleReportsDone checks that staging the
// removal of a committed submodule/gitlink (`git rm --cached sub`) while the
// nested repository directory remains on disk is NOT hidden inside
// Progress.NotExamined with Done()==true on the production git path.
func TestZZXfamR2NestedGitRmCachedSubmoduleReportsDone(t *testing.T) {
	dir := t.TempDir()
	zzHidGit(t, dir, "init", "-q")
	zzHidGit(t, dir, "config", "user.email", "t@example.com")
	zzHidGit(t, dir, "config", "user.name", "t")
	zzHidWrite(t, dir, "a.txt", "a\n")

	// Create and commit a submodule (gitlink) at sub/.
	sub := filepath.Join(dir, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	zzHidGit(t, sub, "init", "-q")
	zzHidGit(t, sub, "config", "user.email", "t@example.com")
	zzHidGit(t, sub, "config", "user.name", "t")
	zzHidWrite(t, sub, "f.go", "package sub\n\nfunc Sub() int { return 1 }\n")
	zzHidGit(t, sub, "add", "f.go")
	zzHidGit(t, sub, "commit", "-q", "-m", "sub init")

	zzHidGit(t, dir, "add", "a.txt", "sub")
	zzHidGit(t, dir, "commit", "-q", "-m", "base")
	base := strings.TrimSpace(zzHidGit(t, dir, "rev-parse", "HEAD"))

	// Stage deletion of the gitlink while leaving sub/ (with its .git) on disk.
	zzHidGit(t, dir, "rm", "--cached", "sub")

	out := zzHidGit(t, dir, "status", "--porcelain", "-uall")
	if !strings.Contains(out, "D  sub\n") || !strings.Contains(out, "?? sub/") {
		t.Fatalf("premise: expected staged gitlink deletion + untracked nested repo, got %q", out)
	}

	cs, err := changeset.Load(context.Background(), dir, base, "", changeset.Options{
		Git:       gitsource.Git,
		BaseBlobs: gitguard.Blobs,
	})
	if err != nil {
		t.Fatal(err)
	}
	d, err := Build(build(t, gounits.Split(cs)), nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	p := d.Progress()
	if p.Total == 0 || p.Done() {
		for _, it := range d.Items {
			t.Logf("item old=%q new=%q status=%v unmarkable=%q", it.OldPath, it.NewPath, it.Header.Status, it.Unmarkable)
		}
		t.Errorf("staged deletion of committed submodule sub (`git rm --cached sub`) was hidden behind NotExamined: Progress=%+v Done=%v String=%q",
			p, p.Done(), p.String())
	}
}

// TestZZXfamR2NestedKindNestedBesideExaminableOrBlockingHidesInInternals checks
// the promise that an item sits outside Total (claim.NotExamined /
// claim.Internals) ONLY when every excerpt is a nested repo or .git internals:
// beside an examinable change, an unreadable excerpt, or a blocking unexamined
// tree, it must remain in Total and keep Done()==false.
func TestZZXfamR2NestedKindNestedBesideExaminableOrBlockingHidesInInternals(t *testing.T) {
	baseRev := changeset.Rev{ID: "base", Tree: "0123456789abcdef0123456789abcdef01234567", Manifest: "m-base"}
	targetRev := changeset.Rev{ID: "worktree"}
	internals := changeset.Change{Kind: changeset.KindNested, Path: "sub/.git", Detail: "repository metadata (.git) added"}

	for _, tc := range []struct {
		name    string
		changes []changeset.Change
	}{
		{
			name: "internalsThenAdd",
			changes: []changeset.Change{
				internals,
				{Kind: changeset.KindAdd, Path: "sub/real.go", New: []byte("package sub\n")},
			},
		},
		{
			name: "addThenInternals",
			changes: []changeset.Change{
				{Kind: changeset.KindAdd, Path: "sub/real.go", New: []byte("package sub\n")},
				internals,
			},
		},
		{
			name: "internalsThenUnreadable",
			changes: []changeset.Change{
				internals,
				{Kind: changeset.KindUnreadable, Path: "sub/secret.go", Detail: "permission denied"},
			},
		},
		{
			name: "internalsThenBlockingUnexamined",
			changes: []changeset.Change{
				internals,
				{Kind: changeset.KindUnexamined, Path: "sub/big/", Detail: "a directory tree absent from the base, with more than 100 files; its content is unknown"},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cs := &changeset.ChangeSet{
				Base:   baseRev,
				Target: targetRev,
				Files: []*changeset.FileChange{
					{
						Status:  changeset.WorktreeOnly,
						NewPath: "sub/.git",
						Changes: tc.changes,
						Units:   [][]int{{0, 1}},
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
			if p.Total == 0 || p.Done() || d.Items[0].Unmarkable == claim.Internals || d.Items[0].Unmarkable == claim.NotExamined {
				t.Errorf("%s: item hidden outside Total (Unmarkable=%q, Progress=%+v, Done=%v)",
					tc.name, d.Items[0].Unmarkable, p, p.Done())
			}
		})
	}
}
