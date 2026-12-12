package comments

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// Deep review 2026-11-26, rename doctalk -> kaagaz (6b5cd0f8).
//
// The rename moved the default per-user sidecar from
// os.UserConfigDir()/doctalk/comments to os.UserConfigDir()/kaagaz/comments
// (and InWorkspace from .doctalk/ to .kaagaz/) with no migration and no word.
// Every comment and draft written before the upgrade is then lost without a
// word on the next open, which is one of R84's three nevers ("a comment or
// draft lost without a word"). The fix may be a move, a read-through, or a
// refusal that names the old file; this test accepts any of them except
// opening as if there were no comments.
func TestZZRevRename_PerUserSidecarFromDoctalkSurvives(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses XDG_CONFIG_HOME to place os.UserConfigDir")
	}
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	root := filepath.Join(t.TempDir(), "ws")
	ok(t, os.Mkdir(root, 0o700))

	// A Book written by a doctalk build: same layout, old directory name.
	old := must(OpenWorkspace(root, PerUser{Dir: filepath.Join(cfg, "doctalk", "comments")}, testOptions()))(t)
	buf := newBuf("alpha\n")
	must(old.Attach("a.go", buf))(t)
	must(old.Add("a.go", sel(buf, 0, 5), "written before the rename", Human))(t)
	ok(t, old.Close())

	// The same workspace opened by a kaagaz build with the default locator.
	b, err := OpenWorkspace(root, PerUser{}, testOptions())
	if err != nil {
		return // refusing (naming the old sidecar) keeps the promise
	}
	defer b.Close()
	if n := len(b.List("")); n == 0 {
		oldPath, _ := PerUser{Dir: filepath.Join(cfg, "doctalk", "comments")}.Sidecar(root)
		t.Fatalf("the comment written before the rename is gone without a word: kaagaz opened an empty book; old sidecar still at %s", oldPath)
	}
}

// oldWorkspaceLoc is InWorkspace as a doctalk build placed it.
type oldWorkspaceLoc struct{}

func (oldWorkspaceLoc) Sidecar(root string) (string, error) {
	abs, err := Canonical(root)
	if err != nil {
		return "", err
	}
	return filepath.Join(abs, ".doctalk", "comments.jsonl"), nil
}

// InWorkspace sidecars are shared through git, so users who pull a repo
// with .doctalk/comments.jsonl see no comments under kaagaz.
func TestZZRevRename_InWorkspaceSidecarFromDoctalkSurvives(t *testing.T) {
	root := t.TempDir()
	old := must(OpenWorkspace(root, oldWorkspaceLoc{}, testOptions()))(t)
	buf := newBuf("alpha\n")
	must(old.Attach("a.go", buf))(t)
	must(old.Add("a.go", sel(buf, 0, 5), "shared through git before the rename", Human))(t)
	ok(t, old.Close())

	b, err := OpenWorkspace(root, InWorkspace{}, testOptions())
	if err != nil {
		return // refusing (naming .doctalk/) keeps the promise
	}
	defer b.Close()
	if n := len(b.List("")); n == 0 {
		t.Fatalf("comments in %s are gone without a word: kaagaz opened an empty book", filepath.Join(root, ".doctalk", "comments.jsonl"))
	}
}
