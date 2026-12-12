package embed

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
)

// Attack 2 & 3: embed.New rejects relative and tilde roots before loadBook;
// trailing slashes, /./, chained symlinks, and wrong-case symlink ancestors
// pass comments.Canonical's exact answer into ui.Config.Root and unify all
// file spellings to one tab.
func TestZZNeon4FileidrootRewritesAndChainedSymlinks(t *testing.T) {
	for _, bad := range []string{"", "proj", "./proj", "~/proj"} {
		if ed, err := New(Options{Root: bad}); err == nil {
			if cerr := ed.Close(); cerr != nil {
				t.Errorf("Close(%q): %v", bad, cerr)
			}
			t.Fatalf("New(Root=%q) succeeded, want error", bad)
		}
	}

	base := t.TempDir()
	realBase, err := comments.Canonical(base)
	if err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(realBase, "Parent")
	proj := filepath.Join(parent, "Proj")
	if err := os.MkdirAll(filepath.Join(proj, "Dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, "Dir", "a.go"), []byte(sample), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("Dir", "a.go"), filepath.Join(proj, "rel.go")); err != nil {
		t.Skip(err)
	}
	if err := os.Symlink(filepath.Join(proj, "Dir", "a.go"), filepath.Join(proj, "abs.go")); err != nil {
		t.Fatal(err)
	}
	via1 := filepath.Join(parent, "Via1")
	if err := os.Symlink(proj, via1); err != nil {
		t.Fatal(err)
	}
	via2 := filepath.Join(parent, "Via2")
	if err := os.Symlink(via1, via2); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		root string
	}{
		{"chained_symlink_trailing_slash", via2 + string(filepath.Separator)},
		{"chained_symlink_dot", filepath.Join(via2, ".") + string(filepath.Separator)},
	}
	if _, err := os.Stat(filepath.Join(realBase, "parent", "via2")); err == nil {
		cases = append(cases, struct {
			name string
			root string
		}{"wrong_case_parent_and_symlink_trailing_slash", filepath.Join(realBase, "parent", "via2") + string(filepath.Separator)})
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, Options{Root: tc.root})
			waitReady(t, r.ed)
			if !r.ed.realCanon {
				t.Fatalf("realCanon = false, want true")
			}
			if r.ed.real != proj {
				t.Fatalf("real = %q, want %q", r.ed.real, proj)
			}
			r.open("Dir/a.go", Lines{})
			r.open("rel.go", Lines{})
			r.open("abs.go", Lines{})
			r.open(filepath.Join(via2, "Dir", "a.go"), Lines{})
			r.open(filepath.Join(proj, "Dir", "a.go"), Lines{})
			if _, err := os.Stat(filepath.Join(proj, "dir", "A.go")); err == nil {
				r.open("dir/A.go", Lines{})
			}
			r.settle()
			tabs := tabPaths(r.tabs())
			if len(tabs) != 1 || tabs[0] != "Dir/a.go" {
				t.Fatalf("tabs = %v, want [Dir/a.go]", tabs)
			}
		})
	}
}

// Attack 1 & 2: when comments.Canonical returns a non-nil error (e.g. a
// non-searchable 0000 ancestor makes EvalSymlinks fail with EACCES, or a
// symlink loop fails with ELOOP), embed must keep realCanon=false so
// makeWorkspace falls back to fileid.New instead of NewCanonical.
func TestZZNeon4FileidrootCanonicalErrorFallsBackToNew(t *testing.T) {
	t.Run("symlink_loop", func(t *testing.T) {
		base := t.TempDir()
		a := filepath.Join(base, "loopA")
		b := filepath.Join(base, "loopB")
		if err := os.Symlink(b, a); err != nil {
			t.Skip(err)
		}
		if err := os.Symlink(a, b); err != nil {
			t.Fatal(err)
		}
		r := newRig(t, Options{Root: a})
		waitReady(t, r.ed)
		if r.ed.realCanon {
			t.Fatal("symlink loop root set realCanon=true, want false")
		}
		if r.ed.real != filepath.Clean(a) {
			t.Fatalf("real = %q, want fallback %q", r.ed.real, filepath.Clean(a))
		}
	})

	t.Run("unsearchable_ancestor_restored_before_makeWorkspace", func(t *testing.T) {
		base := t.TempDir()
		realBase, err := comments.Canonical(base)
		if err != nil {
			t.Fatal(err)
		}
		locked := filepath.Join(realBase, "locked")
		proj := filepath.Join(locked, "Proj")
		if err := os.MkdirAll(proj, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(proj, "a.go"), []byte(sample), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("a.go", filepath.Join(proj, "link.go")); err != nil {
			t.Skip(err)
		}
		via := filepath.Join(locked, "via")
		if err := os.Symlink(proj, via); err != nil {
			t.Fatal(err)
		}
		other, state := stateRoot(t)
		release := olderHoldsStateDir(t, other, state)
		seedSweepDelay(t, state)

		r := newRig(t, Options{Root: via, StateDir: state, CloseWait: 50 * time.Millisecond})

		if err := os.Chmod(locked, 0o000); err != nil {
			release()
			t.Skip(err)
		}
		defer os.Chmod(locked, 0o755)
		if _, err := filepath.EvalSymlinks(via); err == nil {
			_ = os.Chmod(locked, 0o755)
			release()
			t.Skip("running as root or chmod 0000 did not deny EvalSymlinks")
		}

		restoredBeforeReady := make(chan bool, 1)
		go func() {
			<-r.ed.rooted
			_ = os.Chmod(locked, 0o755)
			select {
			case <-r.ed.ready:
				restoredBeforeReady <- false
			default:
				restoredBeforeReady <- true
			}
		}()

		release()
		waitReady(t, r.ed)
		if !<-restoredBeforeReady {
			t.Fatal("premise: ancestor chmod 0755 missed the window between rooted and ready")
		}
		if r.ed.realCanon {
			t.Fatal("Canonical error still set realCanon=true, want false")
		}
		// Because realCanon=false, makeWorkspace ran fileid.New(via) after
		// locked became 0755, resolving via -> Proj and unifying a.go & link.go.
		r.open("a.go", Lines{})
		r.open("link.go", Lines{})
		r.settle()
		tabs := tabPaths(r.tabs())
		if len(tabs) != 1 || tabs[0] != "a.go" {
			t.Fatalf("tabs after fallback to fileid.New = %v, want [a.go]", tabs)
		}
	})
}

// Attack 4: inside an embed workspace created with RootCanonical=true, a
// same-mtime-tick case-only rename inside the workspace is still resolved anew
// (R108) and opens under the new on-disk spelling.
func TestZZNeon4FileidrootSameTickRenameInsideEmbed(t *testing.T) {
	base := t.TempDir()
	realBase, err := comments.Canonical(base)
	if err != nil {
		t.Fatal(err)
	}
	proj := filepath.Join(realBase, "Proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, "a.go"), []byte(sample), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(proj, "A.go")); err != nil {
		t.Skip("case-sensitive volume")
	}
	via := filepath.Join(realBase, "via")
	if err := os.Symlink(proj, via); err != nil {
		t.Skip(err)
	}

	r := newRig(t, Options{Root: via})
	waitReady(t, r.ed)
	if !r.ed.realCanon {
		t.Fatal("expected realCanon=true")
	}

	di, err := os.Stat(proj)
	if err != nil {
		t.Fatal(err)
	}
	before := di.ModTime()
	if err := os.Rename(filepath.Join(proj, "a.go"), filepath.Join(proj, "A.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(proj, before, before); err != nil {
		t.Fatal(err)
	}

	r.open("a.go", Lines{})
	r.open("A.go", Lines{})
	r.settle()
	tabs := tabPaths(r.tabs())
	if len(tabs) != 1 || tabs[0] != "A.go" {
		t.Fatalf("after same-tick rename inside embed: tabs = %v, want [A.go]", tabs)
	}
}
