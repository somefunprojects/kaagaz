package changeset_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// R117 B 3b fix review: "local git settings changed" is recorded by the
// repository's common folder. Two worktrees of one repository share it,
// but a relative core.hooksPath (husky's ".husky/_", ".githooks") names a
// different folder in each, as does each worktree's own top. Reviewing
// the second worktree in the same session, with nothing changed, must not
// say the settings changed (a warning on all session is no warning).
func TestZZR117b3bFixSecondWorktreeSaysNoSettingsChange(t *testing.T) {
	f := newWalkFix(t)
	f.git("config", "core.hooksPath", ".githooks")
	f.writeMode(".githooks/pre-commit", "#!/bin/sh\nexit 0\n", 0o755)
	f.write("a.txt", "a\n")
	f.commit()
	wt := filepath.Join(t.TempDir(), "wt")
	f.git("worktree", "add", "-q", "-b", "other", wt)
	if real, err := filepath.EvalSymlinks(wt); err == nil {
		wt = real
	}
	g := &walkFix{t: t, dir: wt}
	f.write("a.txt", "b\n")
	g.write("a.txt", "c\n")
	if text := docText(walkDoc(t, f.load())); strings.Contains(text, "local git settings changed") {
		t.Fatalf("first worktree, first load says it:\n%s", text)
	}
	if _, err := os.Stat(filepath.Join(wt, ".githooks", "pre-commit")); err != nil {
		t.Fatal(err)
	}
	if text := docText(walkDoc(t, g.load())); strings.Contains(text, "local git settings changed") {
		t.Errorf("second worktree of the same repository, nothing changed, says local git settings changed:\n%s", text)
	}
}

// Open question 2: everyday config writes say nothing; a watched value
// set through include.path, changed in the included file, is said.
func TestZZR117b3bFixConfigWritesAndInclude(t *testing.T) {
	f := newWalkFix(t)
	inc := filepath.Join(t.TempDir(), "extra.cfg")
	if err := os.WriteFile(inc, []byte("[core]\n\thooksPath = /nonexistent/one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.git("config", "include.path", inc)
	f.write("a.txt", "a\n")
	f.commit()
	f.write("a.txt", "b\n")
	said := func() bool { return strings.Contains(docText(walkDoc(t, f.load())), "local git settings changed") }
	if said() {
		t.Fatal("first load says it")
	}
	f.git("remote", "add", "up", t.TempDir())
	f.git("config", "user.email", "other@example.com")
	f.git("config", "branch.main.remote", "up")
	f.git("config", "branch.main.merge", "refs/heads/main")
	f.git("config", "pull.rebase", "true")
	if said() {
		t.Fatal("remote add, user.email, upstream and pull.rebase say local git settings changed")
	}
	if err := os.WriteFile(inc, []byte("[core]\n\thooksPath = /nonexistent/two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !said() {
		t.Error("core.hooksPath changed in an included file: not said")
	}
}

// Open question 2: a core.hooksPath set in the global config is read.
func TestZZR117b3bFixGlobalHooksPathRead(t *testing.T) {
	glob := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(glob, []byte("[core]\n\thooksPath = /nonexistent/one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", glob)
	f := newWalkFix(t)
	f.write("a.txt", "a\n")
	f.commit()
	f.write("a.txt", "b\n")
	said := func() bool { return strings.Contains(docText(walkDoc(t, f.load())), "local git settings changed") }
	if said() {
		t.Fatal("first load says it")
	}
	if err := os.WriteFile(glob, []byte("[core]\n\thooksPath = /nonexistent/two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !said() {
		t.Error("global core.hooksPath changed: not said")
	}
}
