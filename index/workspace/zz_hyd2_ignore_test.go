package workspace_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index/internal/fixture"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

func TestZZHyd2UnreadableIgnoreSourceTwoWalksOneNote(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads anything")
	}
	home := t.TempDir()
	xdg := filepath.Join(home, "xdg")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("GIT_CONFIG_GLOBAL", "")
	os.Unsetenv("GIT_CONFIG_GLOBAL")

	main := filepath.Join(t.TempDir(), "main")
	fixture.MainRepo(t, main)
	fixture.Write(t, main, map[string]string{
		"a.go":              "package a\n",
		".git/info/exclude": "a.go\n",
	})
	excl := filepath.Join(main, ".git", "info", "exclude")
	if err := os.Chmod(excl, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(excl, 0o644) })

	ws, err := workspace.Open(t.Context(), main)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		s, err := ws.Refresh(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(s.Skipped.IgnoreNotes) != 1 {
			t.Fatalf("walk %d: IgnoreNotes = %q, want 1 note", i+1, s.Skipped.IgnoreNotes)
		}
		if got := s.Skipped.Short(); strings.Count(got, "info/exclude") != 1 {
			t.Fatalf("walk %d: Short() = %q, want exactly 1 mention of info/exclude", i+1, got)
		}
	}
}
