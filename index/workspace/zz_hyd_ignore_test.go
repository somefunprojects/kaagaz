package workspace_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/testgit"
)

func TestZZHydLinkedWorktreeIgnore(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	root := t.TempDir()
	home := filepath.Join(root, "home")
	xdg := filepath.Join(root, "xdg")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(xdg, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("GIT_CONFIG_GLOBAL", "")
	os.Unsetenv("GIT_CONFIG_GLOBAL")

	gitEnv := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "XDG_CONFIG_HOME=" + xdg, "GIT_CONFIG_NOSYSTEM=1"}
	runGit := func(dir string, args ...string) {
		t.Helper()
		cmd := testgit.Command(dir, args...)
		cmd.Env = gitEnv
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	mainDir := filepath.Join(root, "main")
	if err := os.MkdirAll(mainDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(mainDir, "init", "-q", "-b", "main", ".")
	if err := os.WriteFile(filepath.Join(mainDir, "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(mainDir, "-c", "user.name=t", "-c", "user.email=t@e", "add", "a.go")
	runGit(mainDir, "-c", "user.name=t", "-c", "user.email=t@e", "commit", "-q", "-m", "init")

	wtDir := filepath.Join(root, "wt")
	runGit(mainDir, "worktree", "add", "-q", "-b", "wt", wtDir)

	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[core]\n\texcludesFile = ~/global-ign\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "global-ign"), []byte("*.tmp\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mainDir, ".git", "info", "exclude"), []byte("secret.txt\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtDir, ".gitignore"), []byte("!keep.tmp\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"drop.tmp":   "x",
		"keep.tmp":   "x",
		"secret.txt": "x",
		"open.txt":   "x",
	} {
		if err := os.WriteFile(filepath.Join(wtDir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	ws, err := workspace.Open(t.Context(), wtDir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ws.Refresh(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{".gitignore", "a.go", "keep.tmp", "open.txt"}
	if got := s.Paths(); !reflect.DeepEqual(got, want) {
		t.Fatalf("paths = %q, want %q", got, want)
	}
	if !s.Ignored("drop.tmp") || !s.Ignored("secret.txt") || s.Ignored("keep.tmp") {
		t.Fatalf("unexpected Ignored verdicts: drop=%v secret=%v keep=%v",
			s.Ignored("drop.tmp"), s.Ignored("secret.txt"), s.Ignored("keep.tmp"))
	}
}
