package changeset

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// These tests pin the rule that a path which disappears or is replaced
// between its listing and its read is "changed during scan", never
// "unreadable" (DECISIONS "A path that goes away mid-walk"), in the pass's
// files and directories and inside a .git unit; and the bound on the
// repeats. The tree is changed at a seam of the walk (testHookBeforeOpen),
// never by timing.

// vanishTree makes a small git repository with a nested .git directory.
func vanishTree(t *testing.T) string {
	t.Helper()
	r := newRepoT(t)
	for p, c := range map[string]string{
		"a.txt":            "a\n",
		"sub/b.txt":        "b\n",
		"sub/deeper/c.txt": "c\n",
	} {
		r.write(p, c)
	}
	r.commit()
	for p, c := range map[string]string{
		"nested/.git/HEAD":          "ref: refs/heads/main\n",
		"nested/.git/objects/x/y":   "obj\n",
		"nested/file.txt":           "n\n",
		"nested/.git/refs/heads/mn": "4567\n",
	} {
		r.write(p, c)
	}
	return r.dir
}

// TestUnreadableStaysUnreadable: an object that is still the one listed and
// cannot be opened is unreadable, not a change (the rule does not hide
// permission errors as churn). Inside a nested .git it is neither: repository
// internals are not reviewed content (ruling B-a), and the unit stays a
// .git unit.
func TestUnreadableStaysUnreadable(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads everything")
	}
	dir := vanishTree(t)
	for _, p := range []string{"sub/b.txt", "nested/.git/objects/x/y"} {
		full := filepath.Join(dir, filepath.FromSlash(p))
		if err := os.Chmod(full, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(full, 0o644) })
	}
	cs, err := Load(context.Background(), dir, "HEAD", "", Options{Git: testGit})
	if err != nil {
		t.Fatal(err)
	}
	_, m := cs.Manifests()
	if e := m.Entries["sub/b.txt"]; e.Type != TypeUnreadable {
		t.Errorf("sub/b.txt: %v %q, want unreadable", e.Type, e.Detail)
	}
	// on git's list an untracked nested repository is one row, never read
	// inside (R117 B): neither it nor anything below it is unreadable
	for p, e := range m.Entries {
		if strings.HasPrefix(p, "nested/") && e.Type == TypeUnreadable {
			t.Errorf("%s: unreadable inside a nested .git: %q", p, e.Detail)
		}
	}
}
