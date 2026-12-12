package comments

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func setTestUserConfigDir(t *testing.T) string {
	t.Helper()
	base := t.TempDir()
	switch runtime.GOOS {
	case "darwin":
		t.Setenv("HOME", base)
		cfg := filepath.Join(base, "Library", "Application Support")
		ok(t, os.MkdirAll(cfg, 0o700))
		return cfg
	default:
		t.Setenv("XDG_CONFIG_HOME", base)
		return base
	}
}

func TestRenameSidecar_PerUserMigratesCommentsAndDrafts(t *testing.T) {
	cfg := setTestUserConfigDir(t)
	root := filepath.Join(t.TempDir(), "ws")
	ok(t, os.Mkdir(root, 0o700))

	old := must(OpenWorkspace(root, PerUser{Dir: filepath.Join(cfg, "doctalk", "comments")}, testOptions()))(t)
	buf := newBuf("alpha\nbeta\n")
	must(old.Attach("a.go", buf))(t)
	must(old.Add("a.go", sel(buf, 0, 5), "comment before rename", Human))(t)
	must(old.Add("a.go", sel(buf, 6, 10), "draft before rename", Human))(t)
	ok(t, old.Close())

	b := must(OpenWorkspace(root, PerUser{}, testOptions()))(t)
	defer b.Close()
	if got := len(b.List("")); got != 2 {
		t.Fatalf("migrated comments = %d, want 2", got)
	}
	if got := len(b.Draft()); got != 2 {
		t.Fatalf("migrated drafts = %d, want 2", got)
	}
}

func TestRenameSidecar_InWorkspaceMigratesCommentsAndDrafts(t *testing.T) {
	root := t.TempDir()
	old := must(OpenWorkspace(root, oldWorkspaceLoc{}, testOptions()))(t)
	buf := newBuf("alpha\nbeta\n")
	must(old.Attach("a.go", buf))(t)
	must(old.Add("a.go", sel(buf, 0, 5), "shared comment", Human))(t)
	must(old.Add("a.go", sel(buf, 6, 10), "shared draft", Human))(t)
	ok(t, old.Close())

	b := must(OpenWorkspace(root, InWorkspace{}, testOptions()))(t)
	defer b.Close()
	if got := len(b.List("")); got != 2 {
		t.Fatalf("migrated comments = %d, want 2", got)
	}
	if got := len(b.Draft()); got != 2 {
		t.Fatalf("migrated drafts = %d, want 2", got)
	}
	if _, err := os.Stat(filepath.Join(root, ".kaagaz", "comments.jsonl")); err != nil {
		t.Fatalf("new sidecar not created: %v", err)
	}
}

func TestRenameSidecar_DoesNotClobberExistingKaagaz(t *testing.T) {
	root := t.TempDir()
	old := must(OpenWorkspace(root, oldWorkspaceLoc{}, testOptions()))(t)
	buf := newBuf("alpha\n")
	must(old.Attach("a.go", buf))(t)
	must(old.Add("a.go", sel(buf, 0, 5), "old comment", Human))(t)
	ok(t, old.Close())

	// Pre-create a kaagaz sidecar with newer content.
	cur := must(OpenWorkspace(root, InWorkspace{}, testOptions()))(t)
	// First open migrated old comment; add a second comment and close.
	must(cur.Attach("a.go", buf))(t)
	must(cur.Add("a.go", sel(buf, 0, 5), "new comment", Human))(t)
	ok(t, cur.Close())

	reopened := must(OpenWorkspace(root, InWorkspace{}, testOptions()))(t)
	defer reopened.Close()
	if got := len(reopened.List("")); got != 2 {
		t.Fatalf("reopened comments = %d, want 2 (must not overwrite newer kaagaz sidecar)", got)
	}
}

func TestRenameSidecar_LockedLegacyReturnsErrLocked(t *testing.T) {
	root := t.TempDir()
	old := must(OpenWorkspace(root, oldWorkspaceLoc{}, testOptions()))(t)
	defer old.Close()
	buf := newBuf("alpha\n")
	must(old.Attach("a.go", buf))(t)
	must(old.Add("a.go", sel(buf, 0, 5), "live old process", Human))(t)

	if _, err := OpenWorkspace(root, InWorkspace{}, testOptions()); !errors.Is(err, ErrLocked) {
		t.Fatalf("OpenWorkspace while legacy sidecar is locked: err = %v, want ErrLocked", err)
	}
}
