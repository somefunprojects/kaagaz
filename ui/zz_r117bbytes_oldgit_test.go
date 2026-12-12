package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// R117 B review, question 6: a file tab's change marks came from the
// object reader (changeset.BaseFile), which needs no git program. Since
// R117 B they come from the workspace's gitlist Lister, which refuses a
// git older than 2.36 (gitlist.MinVersion): Debian 11 (2.30), Ubuntu
// 20.04 (2.25), Xcode 13's (2.32). On such a machine the marks a person
// saw before are gone. The promise was "nothing a person sees changes".
// Here: a git on PATH that says it is 2.30 and is otherwise the real one.
func TestZZR117BBytesMarksWithOldGit(t *testing.T) {
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	ls := strings.Join(chgLines(30, "\n"), "")
	now := strings.Replace(ls, "line 3\n", "line three\n", 1)
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	head, err := NewScratchWorkspace(root, map[string]string{"a.go": ls})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(now), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nfor a in \"$@\"; do if [ \"$a\" = version ] || [ \"$a\" = --version ]; then echo 'git version 2.30.2'; exit 0; fi; done\nexec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	l, err := OpenLoop(LoopOptions{Root: root, Base: head, StateDir: filepath.Join(dir, "state"), Open: "a.go", Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	s := newSurface(t, l.W)
	s.settle()
	if got := chgMarked(l.W); got != "L4-L4" {
		t.Errorf("marks with git 2.30 on PATH: %q, want %q (as the object reader gave before R117 B)", got, "L4-L4")
	}
}
