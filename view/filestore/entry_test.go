package filestore

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The directory entry check (ruling after
// TestZZNeon2R102IDLinkToReplacedDirRetargetWritesWrongFile): a name read
// through a folder link that is retargeted before the save resolves to
// another file, possibly of identical content, so the conditional replace
// on the hash alone would write it. Replace, given the entry the name
// resolved to when it was read, refuses with ErrOtherFile unless the name
// resolves to that same entry now: the parent folder's (dev, inode), the
// final name, the real path. A replace by rename of the file itself (our
// saves, git checkout, formatters) keeps the entry: no refusal.
func TestReplaceRefusesAnotherEntry(t *testing.T) {
	ctx := context.Background()
	top := t.TempDir()
	const same = "same content\n"
	for _, d := range []string{"other", "third"} {
		if err := os.Mkdir(filepath.Join(top, d), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(top, d, "a.go"), []byte(same), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link := func(target string) {
		t.Helper()
		_ = os.Remove(filepath.Join(top, "dir"))
		if err := os.Symlink(target, filepath.Join(top, "dir")); err != nil {
			t.Skip(err)
		}
	}
	name := filepath.Join(top, "dir", "a.go")
	var l Local

	link("other")
	_, id, err := l.Read(ctx, name)
	if err != nil || !id.Exists {
		t.Fatalf("read: %+v %v", id, err)
	}
	if id.Entry.IsZero() || id.Entry.Name != "a.go" || !strings.HasSuffix(id.Entry.Path, filepath.Join("other", "a.go")) {
		t.Fatalf("the read gave no entry, or the wrong one: %+v", id.Entry)
	}
	e, _ := id.Expect()
	if e.Entry != id.Entry {
		t.Fatalf("Expect does not carry the entry: %+v", e)
	}

	// Another program replaces other/a.go by rename (a formatter): the
	// file's inode changes, its entry does not.
	tmp := filepath.Join(top, "other", ".a.go.tmp")
	if err := os.WriteFile(tmp, []byte(same), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, filepath.Join(top, "other", "a.go")); err != nil {
		t.Fatal(err)
	}
	_, id2, err := l.Read(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	if id2.Ino == id.Ino {
		t.Log("the rename kept the inode (unusual filesystem); the entry check is still what is tested")
	}
	if id2.Entry != id.Entry {
		t.Fatalf("a replace by rename changed the entry: %+v, was %+v", id2.Entry, id.Entry)
	}
	edited := []byte("edited\n")
	res, err := l.Replace(ctx, name, e, sha256.Sum256(edited), edited, Options{})
	if err != nil {
		t.Fatalf("a save to the same entry after a rename of the file was refused: %v", err)
	}
	if res.Now.Entry != id.Entry {
		t.Errorf("the save's identity names another entry: %+v", res.Now.Entry)
	}

	// The folder link is retargeted: the name now resolves to third/a.go,
	// which holds the very bytes expected.
	if err := os.WriteFile(filepath.Join(top, "other", "a.go"), []byte(same), 0o644); err != nil {
		t.Fatal(err)
	}
	link("third")
	e.Hash = sha256.Sum256([]byte(same))
	_, err = l.Replace(ctx, name, e, sha256.Sum256(edited), edited, Options{})
	if !errors.Is(err, ErrOtherFile) {
		t.Fatalf("a save after the link was retargeted: %v, want ErrOtherFile", err)
	}
	if !strings.Contains(err.Error(), "now points to a different file") {
		t.Errorf("the refusal does not say it plainly: %q", err)
	}
	if b, _ := os.ReadFile(filepath.Join(top, "third", "a.go")); string(b) != same {
		t.Fatalf("third/a.go was written: %q", b)
	}

	// A new file: the entry is the parent folder's and the name.
	nu := filepath.Join(top, "dir", "new.go")
	link("other")
	_, idn, err := l.Read(ctx, nu)
	if err != nil || idn.Exists || idn.Entry.IsZero() {
		t.Fatalf("a missing file's read gave no entry: %+v %v", idn, err)
	}
	en, _ := idn.Expect()
	link("third")
	_, err = l.Replace(ctx, nu, en, sha256.Sum256(edited), edited, Options{})
	if !errors.Is(err, ErrOtherFile) {
		t.Fatalf("a new file's save after its folder link was retargeted: %v, want ErrOtherFile", err)
	}
	if _, err := os.Stat(filepath.Join(top, "third", "new.go")); err == nil {
		t.Fatal("third/new.go was created")
	}
	link("other")
	if _, err := l.Replace(ctx, nu, en, sha256.Sum256(edited), edited, Options{}); err != nil {
		t.Fatalf("a new file's save to its own folder was refused: %v", err)
	}

	// No entry expected (a store that gives none): no check, as before.
	e0 := Expect{Hash: sha256.Sum256(edited)}
	if _, err := l.Replace(ctx, nu, e0, sha256.Sum256([]byte("x\n")), []byte("x\n"), Options{}); err != nil {
		t.Fatalf("a replace with no entry expected: %v", err)
	}
}
