package front

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/internal/testgit"
)

func TestZZHydUnfedOnlyCollapsedDirs(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GOTELEMETRY", "off")

	root := realTemp(t)
	if out, err := testgit.Command("", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	write(t, filepath.Join(root, "go.mod"), "module example.com/t\n\ngo 1.21\n")
	write(t, filepath.Join(root, "a.go"), srcA)
	write(t, filepath.Join(root, ".gitignore"), "ignored/\n")
	write(t, filepath.Join(root, "ignored", "a.go"), "package ignored\n")
	write(t, filepath.Join(root, "ignored", "sub", "b.go"), "package sub\n")
	for i := 0; i < 2001; i++ {
		write(t, filepath.Join(root, "gen", fmt.Sprintf("d%d", i/500), fmt.Sprintf("f%d.go", i)), "package gen\n")
	}

	ws, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := ws.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	diskguard.Arm(io.Discard)
	done := diskguard.UI("unfed")
	files, dirs := unfed(snap)
	done()
	if hits := diskguard.Take(); len(hits) != 0 {
		t.Fatalf("unfed touched disk: %+v", hits[0])
	}
	if files != 0 || dirs != 1 {
		t.Fatalf("unfed = (%d, %d), want (0, 1)", files, dirs)
	}

	fk := newFake(t)
	h := newHooked(t, fk.options())
	ans := h.answer(t, atCall(root))
	if ans.Unfed != 0 || ans.UnfedDirs != 1 {
		t.Fatalf("answer Unfed=%d UnfedDirs=%d, want 0, 1", ans.Unfed, ans.UnfedDirs)
	}
	if !strings.Contains(lookup.NoteUnfed, "not fed to gopls") {
		t.Fatalf("unexpected NoteUnfed %q", lookup.NoteUnfed)
	}
}
