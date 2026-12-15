package reviewdoc

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitsource"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
)

func nfoh1TestRepo(t *testing.T) (string, func(args ...string), func(path, body string)) {
	t.Helper()
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := testgit.Command(root, args...)
		cmd.Env = testgit.Env(
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(path, body string) {
		t.Helper()
		p := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root, git, write
}

// SMALL (new on this branch): byFiles (review/reviewdoc/bycalls.go) sets
// at[it] = -1 for every item with a KindAdd excerpt, without checking that
// it is an added Go file (it.OldPath == "" and .go). As a result:
//  1. A copied Go file (Status == Copied, OldPath != "", headed "whole file"
//     not "file added") has its "whole file" row moved ahead of its functions,
//     unlike on editor.
//  2. An added non-Go file whose hunk triggers a Decisions suspicion (e.g.
//     README.md with exec.Command) has its "whole file · changed" row moved
//     ahead of the suspicious hunk row, unlike on editor.
func TestZZNFOH1ByCallsLeavesCopiedAndNonGoOrderUnchanged(t *testing.T) {
	t.Run("copied_go_file", func(t *testing.T) {
		root, git, write := nfoh1TestRepo(t)
		bigGo := "package p\n\nimport \"fmt\"\n\ntype Orig struct {\n\tA int\n\tB string\n}\n\nfunc UseOrig(o Orig) {\n\tfmt.Println(o.A, o.B)\n}\n"
		write("orig.go", bigGo)
		git("init", "-q")
		git("add", "-A")
		git("commit", "-qm", "base")

		write("orig.go", bigGo+"\nfunc Extra() {}\n")
		write("copy.go", bigGo)
		git("add", "-A")
		git("commit", "-qm", "copy")

		cs, err := changeset.Load(context.Background(), root, "HEAD~1", "HEAD", changeset.Options{})
		if err != nil {
			t.Fatal(err)
		}
		l, err := ledger.Build(gounits.Split(cs))
		if err != nil {
			t.Fatal(err)
		}
		d, err := Build(l, nil, Options{Lens: ByCalls, LensReadsNoMarks: true})
		if err != nil {
			t.Fatal(err)
		}
		addIdx, fnIdx := -1, -1
		for i, it := range d.Items {
			if it.NewPath != "copy.go" {
				continue
			}
			if it.Header.Status != changeset.Copied {
				t.Fatalf("premise: copy.go status=%v, want Copied", it.Header.Status)
			}
			if len(it.Excerpts) == 1 && it.Excerpts[0].Kind == changeset.KindAdd {
				addIdx = i
			}
			if slices.Contains(it.Decls, "func UseOrig") {
				fnIdx = i
			}
		}
		if addIdx < 0 || fnIdx < 0 {
			t.Fatalf("premise: missing copy.go items (addIdx=%d, fnIdx=%d)", addIdx, fnIdx)
		}
		if addIdx < fnIdx {
			t.Fatalf("copied Go file copy.go: KindAdd (\"whole file\") at %d moved ahead of func UseOrig at %d", addIdx, fnIdx)
		}
	})

	t.Run("added_nongo_with_suspicion", func(t *testing.T) {
		root, git, write := nfoh1TestRepo(t)
		write("base.txt", "base\n")
		git("init", "-q")
		git("add", "-A")
		git("commit", "-qm", "base")

		write("README.md", "# Title\n\nexec.Command(\"sh\")\n")

		cs, err := changeset.Load(context.Background(), root, "HEAD", "", changeset.Options{Git: gitsource.Git})
		if err != nil {
			t.Fatal(err)
		}
		l, err := ledger.Build(gounits.Split(cs))
		if err != nil {
			t.Fatal(err)
		}
		d, err := Build(l, nil, Options{Lens: ByCalls, LensReadsNoMarks: true})
		if err != nil {
			t.Fatal(err)
		}
		addIdx, hunkIdx := -1, -1
		for i, it := range d.Items {
			if it.NewPath != "README.md" {
				continue
			}
			if len(it.Excerpts) == 1 && it.Excerpts[0].Kind == changeset.KindAdd {
				addIdx = i
			}
			if len(it.Excerpts) == 1 && it.Excerpts[0].Kind == changeset.KindHunk {
				hunkIdx = i
			}
		}
		if addIdx < 0 || hunkIdx < 0 {
			t.Fatalf("premise: missing README.md items (addIdx=%d, hunkIdx=%d)", addIdx, hunkIdx)
		}
		if addIdx < hunkIdx {
			t.Fatalf("added non-Go file README.md: KindAdd (\"whole file\") at %d moved ahead of suspicious hunk at %d", addIdx, hunkIdx)
		}
	})
}
