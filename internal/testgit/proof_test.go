package testgit

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type repoSnap struct {
	head     string
	refs     string
	gitFiles map[string][]byte // every file under .git/ (config, HEAD, index, hooks/, info/, refs/, objects/, ...)
	worktree map[string][]byte
}

func cleanProofGitEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "GIT_") && k != "GIT_EXEC_PATH" {
			continue
		}
		env = append(env, kv)
	}
	return append(env,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_AUTHOR_NAME=proof",
		"GIT_AUTHOR_EMAIL=proof@example.invalid",
		"GIT_COMMITTER_NAME=proof",
		"GIT_COMMITTER_EMAIL=proof@example.invalid",
	)
}

func runProofGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", Args(args...)...)
	cmd.Dir = dir
	cmd.Env = cleanProofGitEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("proof git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func walkBytes(t *testing.T, root, skipAbs string) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if skipAbs != "" && p == skipAbs {
			return filepath.SkipDir
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = b
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	return out
}

func snapRepo(t *testing.T, dir string) repoSnap {
	t.Helper()
	gitDir := filepath.Join(dir, ".git")
	return repoSnap{
		head:     strings.TrimSpace(runProofGit(t, dir, "rev-parse", "HEAD")),
		refs:     strings.TrimSpace(runProofGit(t, dir, "for-each-ref", "--format=%(refname) %(objectname)")),
		gitFiles: walkBytes(t, gitDir, ""),
		worktree: walkBytes(t, dir, gitDir),
	}
}

func diffRepoSnap(before, after repoSnap) []string {
	var diffs []string
	if before.head != after.head {
		diffs = append(diffs, fmt.Sprintf("HEAD changed: %s -> %s", before.head, after.head))
	}
	if before.refs != after.refs {
		diffs = append(diffs, fmt.Sprintf("refs changed:\n--- before ---\n%s\n--- after ---\n%s", before.refs, after.refs))
	}
	var gitKeys []string
	seen := map[string]bool{}
	for k := range before.gitFiles {
		seen[k] = true
		gitKeys = append(gitKeys, k)
	}
	for k := range after.gitFiles {
		if !seen[k] {
			gitKeys = append(gitKeys, k)
		}
	}
	slices.Sort(gitKeys)
	var objBefore, objAfter int
	for k := range before.gitFiles {
		if strings.HasPrefix(k, "objects/") {
			objBefore++
		}
	}
	for k := range after.gitFiles {
		if strings.HasPrefix(k, "objects/") {
			objAfter++
		}
	}
	if objBefore != objAfter {
		diffs = append(diffs, fmt.Sprintf(".git/objects count changed: %d -> %d", objBefore, objAfter))
	}
	for _, k := range gitKeys {
		vb, okB := before.gitFiles[k]
		va, okA := after.gitFiles[k]
		switch {
		case !okA:
			diffs = append(diffs, fmt.Sprintf(".git/%s deleted", k))
		case !okB:
			if strings.HasPrefix(k, "objects/") {
				continue // summarized by object count above unless count stayed equal
			}
			diffs = append(diffs, fmt.Sprintf(".git/%s added (len %d)", k, len(va)))
		case !bytes.Equal(vb, va):
			if k == "config" || k == "HEAD" || strings.HasPrefix(k, "hooks/") || strings.HasPrefix(k, "info/") || strings.HasPrefix(k, "refs/") {
				diffs = append(diffs, fmt.Sprintf(".git/%s modified:\n--- before ---\n%s\n--- after ---\n%s", k, vb, va))
			} else {
				diffs = append(diffs, fmt.Sprintf(".git/%s bytes changed (len %d -> %d)", k, len(vb), len(va)))
			}
		}
	}
	// If object count stayed equal, still catch swapped/replaced object paths.
	if objBefore == objAfter {
		for _, k := range gitKeys {
			if !strings.HasPrefix(k, "objects/") {
				continue
			}
			if _, okB := before.gitFiles[k]; !okB {
				diffs = append(diffs, fmt.Sprintf(".git/%s added", k))
			}
		}
	}
	var wtKeys []string
	wtSeen := map[string]bool{}
	for k := range before.worktree {
		wtSeen[k] = true
		wtKeys = append(wtKeys, k)
	}
	for k := range after.worktree {
		if !wtSeen[k] {
			wtKeys = append(wtKeys, k)
		}
	}
	slices.Sort(wtKeys)
	for _, k := range wtKeys {
		vb, okB := before.worktree[k]
		va, okA := after.worktree[k]
		switch {
		case !okA:
			diffs = append(diffs, fmt.Sprintf("worktree file deleted: %s", k))
		case !okB:
			diffs = append(diffs, fmt.Sprintf("worktree file added: %s", k))
		case !bytes.Equal(vb, va):
			diffs = append(diffs, fmt.Sprintf("worktree file modified: %s", k))
		}
	}
	return diffs
}

// TestProofInheritedGitEnvDoesNotSteerFixtures runs representative git-creating
// tests (including a bare-init fixture in review/wsfacts) and a shell test
// script as subprocesses with GIT_DIR, GIT_WORK_TREE, GIT_INDEX_FILE,
// GIT_OBJECT_DIRECTORY, GIT_COMMON_DIR, and GIT_NAMESPACE pointing at a scratch
// repository, and verifies both that every test passes and that every byte of
// the scratch repository (.git/config, HEAD, index, hooks/, info/, refs/,
// objects/, and the worktree) is untouched.
func TestProofInheritedGitEnvDoesNotSteerFixtures(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}

	makeScratch := func(t *testing.T) (string, repoSnap) {
		t.Helper()
		scratch := t.TempDir()
		runProofGit(t, scratch, "init", "-q", "-b", "main")
		if err := os.WriteFile(filepath.Join(scratch, "sentinel.txt"), []byte("keep me untouched\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runProofGit(t, scratch, "add", "sentinel.txt")
		runProofGit(t, scratch, "commit", "-q", "-m", "scratch initial commit")
		return scratch, snapRepo(t, scratch)
	}

	cases := []struct {
		pkg string
		run string
	}{
		{"./review/gitlist", "^TestDefaultBasePriorityAndRemoteOverLocal$|^TestDefaultBaseDetachedHead$"},
		{"./review/wsfacts", "^TestLocalOnlyRefs$"},
		{"./review/changeset", "^TestR117b3bEverydayConfigWritesSayNothing$"},
		{"./embed", "^TestR61EmbeddedClickBackFromTerminalWithdrawsClaim$|^TestServeAnswersDt$"},
		{"./cmd/kgz", "^TestKgzReviewTextBeforeAttachAndHidden$|^TestANewFileBelowLinksResolvesByItsRealParent$"},
	}

	modes := []struct {
		name  string
		extra func(scratch, gitDir string) []string
	}{
		{
			name: "git_dir_and_index",
			extra: func(scratch, gitDir string) []string {
				return []string{
					"GIT_DIR=" + gitDir,
					"GIT_INDEX_FILE=" + filepath.Join(gitDir, "index"),
				}
			},
		},
		{
			name: "git_dir_work_tree_and_objects",
			extra: func(scratch, gitDir string) []string {
				return []string{
					"GIT_DIR=" + gitDir,
					"GIT_WORK_TREE=" + scratch,
					"GIT_INDEX_FILE=" + filepath.Join(gitDir, "index"),
					"GIT_OBJECT_DIRECTORY=" + filepath.Join(gitDir, "objects"),
					"GIT_COMMON_DIR=" + gitDir,
					"GIT_NAMESPACE=proofns",
				}
			},
		},
	}

	for _, m := range modes {
		t.Run(m.name, func(t *testing.T) {
			scratch, before := makeScratch(t)
			gitDir := filepath.Join(scratch, ".git")
			hostileEnv := append(cleanProofGitEnv(), m.extra(scratch, gitDir)...)

			var runErrs []string
			for _, tc := range cases {
				cmd := exec.Command("go", "test", "-short", "-count=1", tc.pkg, "-run", tc.run)
				cmd.Dir = repoRoot
				cmd.Env = hostileEnv
				out, err := cmd.CombinedOutput()
				if err != nil {
					runErrs = append(runErrs, fmt.Sprintf("%s (%s): %v\n%s", tc.pkg, tc.run, err, string(out)))
				}
			}
			// Also verify a git-using shell test script under scripts/.
			shCmd := exec.Command("bash", filepath.Join(repoRoot, "scripts", "claim_test.sh"))
			shCmd.Dir = repoRoot
			shCmd.Env = hostileEnv
			if out, err := shCmd.CombinedOutput(); err != nil {
				runErrs = append(runErrs, fmt.Sprintf("scripts/claim_test.sh: %v\n%s", err, string(out)))
			}

			after := snapRepo(t, scratch)
			for _, d := range diffRepoSnap(before, after) {
				t.Errorf("scratch repo mutated: %s", d)
			}
			for _, e := range runErrs {
				t.Errorf("subprocess go test failed under inherited GIT_* env:\n%s", e)
			}
		})
	}
}
