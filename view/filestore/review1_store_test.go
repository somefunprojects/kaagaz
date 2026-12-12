package filestore

// Review 1: attacks on Local. Each failing test states one defect.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

var bg = context.Background()

// The conditional write trusts equal size and modification time without
// reading. Another program that rewrites the file with content of the same
// length and puts the time back (rsync -t, tar, git checkout within one
// tick of a coarse clock, any tool that preserves times) is overwritten
// without ErrChanged, although the identity holds the hash that would
// have told.
func TestReview1SameSizeSameTimeChangeIsOverwritten(t *testing.T) {
	name := filepath.Join(t.TempDir(), "f.txt")
	os.WriteFile(name, []byte("AAAA\n"), 0o644)
	_, seen, err := Local{}.Read(bg, name)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(name, []byte("BBBB\n"), 0o644)
	os.Chtimes(name, seen.ModTime, seen.ModTime)
	_, err = Local{}.Write(bg, name, []byte("mine\n"), &seen)
	if !errors.Is(err, ErrChanged) {
		got, _ := os.ReadFile(name)
		t.Errorf("a same-size rewrite with the old mtime was not noticed: Write returned %v, file now %q; the other program's %q is gone", err, got, "BBBB\n")
	}
}

// A file the user may not write (mode 0444) is replaced all the same,
// because rename only needs the directory. An editor must refuse or ask.
func TestReview1ReadOnlyFileIsReplaced(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root")
	}
	name := filepath.Join(t.TempDir(), "ro.txt")
	os.WriteFile(name, []byte("protected\n"), 0o444)
	_, seen, _ := Local{}.Read(bg, name)
	_, err := Local{}.Write(bg, name, []byte("changed\n"), &seen)
	got, _ := os.ReadFile(name)
	if err == nil {
		t.Errorf("a 0444 file was overwritten without complaint: now %q", got)
	}
}

// A writable file in a directory the user cannot write to (a shared or
// system directory) cannot be saved at all: the temp file cannot be
// created. There is no fallback to writing in place.
func TestReview1WritableFileInReadOnlyDirectory(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root")
	}
	dir := filepath.Join(t.TempDir(), "d")
	os.Mkdir(dir, 0o755)
	name := filepath.Join(dir, "f.txt")
	os.WriteFile(name, []byte("old\n"), 0o644)
	_, seen, _ := Local{}.Read(bg, name)
	os.Chmod(dir, 0o555)
	defer os.Chmod(dir, 0o755)
	// Changed expectation (ruling R15): there is no automatic in-place
	// write any more. The save is refused with the reason, nothing is
	// touched, and the explicit overwrite, which the user is offered, saves
	// the file. "Cannot be saved at all" is still a failure.
	_, err := Local{}.Write(bg, name, []byte("new\n"), &seen)
	got, _ := os.ReadFile(name)
	if !errors.Is(err, ErrNeedsOverwrite) {
		t.Errorf("a writable file in a read-only directory: %v, want a refusal that offers the overwrite in place", err)
	}
	if string(got) != "old\n" {
		t.Errorf("refused write changed the file: %q", got)
	}
	l := Local{} // Changed (R43): no journal directory
	res, err := l.write(bg, name, []byte("new\n"), &seen, Options{Overwrite: true})
	got, _ = os.ReadFile(name)
	if err != nil || res.How != Overwritten || string(got) != "new\n" {
		t.Errorf("a writable file in a read-only directory cannot be saved: %v (how %d, file %q)", err, res.How, got)
	}
	m, _ := filepath.Glob(filepath.Join(dir, ".*"))
	if len(m) > 0 {
		t.Errorf("temp files left: %v", m)
	}
}

// A dangling symbolic link: the write must create the link's target, not
// replace the link with a regular file.
func TestReview1DanglingSymlink(t *testing.T) {
	dir := t.TempDir()
	link, target := filepath.Join(dir, "link.txt"), filepath.Join(dir, "target.txt")
	if err := os.Symlink("target.txt", link); err != nil {
		t.Skip(err)
	}
	_, seen, err := Local{}.Read(bg, link)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (Local{}).Write(bg, link, []byte("data\n"), &seen); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the dangling link was replaced by a regular file")
	}
	if got, _ := os.ReadFile(target); string(got) != "data\n" {
		t.Errorf("the link's target holds %q", got)
	}
}

// A hard link: both names must still be one file after a save.
func TestReview1HardLinkIsBroken(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt")
	os.WriteFile(a, []byte("old\n"), 0o644)
	if err := os.Link(a, b); err != nil {
		t.Skip(err)
	}
	_, seen, _ := Local{}.Read(bg, a)
	// Changed expectation (ruling R15): the save is refused rather than
	// silently written in place; both names are untouched. The explicit
	// overwrite then writes the one file both names share.
	if _, err := (Local{}).Write(bg, a, []byte("new\n"), &seen); !errors.Is(err, ErrNeedsOverwrite) {
		t.Fatalf("a hard-linked file: %v, want a refusal that offers the overwrite in place", err)
	}
	for _, n := range []string{a, b} {
		if got, _ := os.ReadFile(n); string(got) != "old\n" {
			t.Errorf("refused, yet %s holds %q", n, got)
		}
	}
	if _, err := (Local{}).write(bg, a, []byte("new\n"), &seen, Options{Overwrite: true}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(b); string(got) != "new\n" {
		t.Errorf("the other name of a hard-linked file still holds %q (DECISIONS 17 admits this)", got)
	}
	if got, _ := os.ReadFile(a); string(got) != "new\n" {
		t.Errorf("the saved name holds %q", got)
	}
}

// Things that must hold and do: modes, relative symlink chains, a
// directory, a missing file created meanwhile, no temp files left, a
// touched file is not "changed".
func TestReview1LocalHolds(t *testing.T) {
	dir := t.TempDir()
	for _, mode := range []os.FileMode{0o600, 0o640, 0o755, 0o664} {
		name := filepath.Join(dir, "m.txt")
		os.Remove(name)
		os.WriteFile(name, []byte("x"), mode)
		os.Chmod(name, mode)
		_, seen, _ := Local{}.Read(bg, name)
		if _, err := (Local{}).Write(bg, name, []byte("y"), &seen); err != nil {
			t.Fatal(err)
		}
		if fi, _ := os.Stat(name); fi.Mode().Perm() != mode {
			t.Errorf("mode %o became %o", mode, fi.Mode().Perm())
		}
	}
	// chain of relative links in another directory
	sub := filepath.Join(dir, "sub")
	os.Mkdir(sub, 0o755)
	real := filepath.Join(sub, "real.txt")
	os.WriteFile(real, []byte("r"), 0o644)
	os.Symlink("real.txt", filepath.Join(sub, "l1"))
	os.Symlink(filepath.Join("sub", "l1"), filepath.Join(dir, "l2"))
	_, seen, _ := Local{}.Read(bg, filepath.Join(dir, "l2"))
	if _, err := (Local{}).Write(bg, filepath.Join(dir, "l2"), []byte("via link"), &seen); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(real); string(got) != "via link" {
		t.Errorf("link chain: target holds %q", got)
	}
	for _, l := range []string{filepath.Join(sub, "l1"), filepath.Join(dir, "l2")} {
		if fi, _ := os.Lstat(l); fi.Mode()&os.ModeSymlink == 0 {
			t.Errorf("%s is no longer a link", l)
		}
	}
	// a file that appears between "missing" and the save
	nf := filepath.Join(dir, "new.txt")
	_, seen, _ = Local{}.Read(bg, nf)
	os.WriteFile(nf, []byte("theirs"), 0o644)
	if _, err := (Local{}).Write(bg, nf, []byte("ours"), &seen); !errors.Is(err, ErrChanged) {
		t.Errorf("a file created meanwhile was overwritten: %v", err)
	}
	// touched only
	tf := filepath.Join(dir, "t.txt")
	os.WriteFile(tf, []byte("same"), 0o644)
	_, seen, _ = Local{}.Read(bg, tf)
	os.Chtimes(tf, time.Now().Add(time.Hour), time.Now().Add(time.Hour))
	if _, err := (Local{}).Write(bg, tf, []byte("ours"), &seen); err != nil {
		t.Errorf("a touched file counts as changed: %v", err)
	}
	// cancelled context
	ctx, cancel := context.WithCancel(bg)
	cancel()
	_, seen, _ = Local{}.Read(bg, tf)
	if _, err := (Local{}).Write(ctx, tf, []byte("never"), &seen); err == nil {
		t.Errorf("a cancelled write went through")
	}
	if got, _ := os.ReadFile(tf); string(got) != "ours" {
		t.Errorf("cancelled write changed the file: %q", got)
	}
	m, _ := filepath.Glob(filepath.Join(dir, ".*"))
	if len(m) > 0 {
		t.Errorf("temp files left: %v", m)
	}
	_ = runtime.GOOS
}
