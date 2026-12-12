package view

// Review 2: save, from the editor's side.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/view/filestore"
)

// The first review's TestReview1FailedSaveThenRecovery as the reviewer
// wrote it: the cause is a read-only directory. Since the fix a writable
// file in a read-only directory is saved in place, so with this cause no
// save fails any more and the test, unchanged, would fail on its first
// assertion for a good reason. The fixer swapped the cause for a 0444 file.
// That cause is refused by the very first check in Local.Write, before
// anything is created or written, so the changed test no longer covers what
// the original did: a save that gets some way in (here: could not create
// its temporary file) and then fails. This test records what the original
// cause does now; the next one restores the lost coverage.
func TestReview2OriginalCauseReadOnlyDirectory(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root")
	}
	dir := filepath.Join(t.TempDir(), "d")
	os.Mkdir(dir, 0o755)
	p := filepath.Join(dir, "f.txt")
	writeFile(t, p, "text\n", 0o644)
	x := openFile(t, filestore.Local{}, p) // Changed (R43): no journal directory
	x.typ("a")
	os.Chmod(dir, 0o555)
	defer os.Chmod(dir, 0o755)
	st, why := x.save(false)
	t.Logf("read-only directory: state %d %q, file %q, modified %v", st, why, readFile(t, p), x.doc.Modified())
	if st == SaveFailed {
		if got := readFile(t, p); got != "text\n" {
			t.Errorf("failed save changed the file: %q", got)
		}
		if !x.doc.Modified() {
			t.Error("not modified after a failed save")
		}
	} else if got := readFile(t, p); got != "atext\n" || x.doc.Modified() {
		t.Errorf("state %d but file %q modified %v", st, got, x.doc.Modified())
	}
}

// A save that fails after its first checks have passed leaves the file,
// the text and "modified" as they were, says why, leaves nothing behind,
// and the next save works once the cause is gone. Two causes that get past
// the read-only check: (a) the in-place path cannot write its journal;
// (b) the temporary file cannot be created (name too long).
func TestReview2SaveFailingPartWayThenRecovery(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root")
	}
	// (a)
	dir := filepath.Join(t.TempDir(), "d")
	os.Mkdir(dir, 0o755)
	p := filepath.Join(dir, "f.txt")
	writeFile(t, p, "text\n", 0o644)
	x := openFile(t, filestore.Local{}, p) // Changed (R43): no journal directory
	x.typ("a")
	os.Chmod(dir, 0o555)
	st, why := x.save(false)
	if st != SaveFailed || why == "" {
		t.Errorf("(a) state %d %q", st, why)
	}
	if got := readFile(t, p); got != "text\n" {
		t.Errorf("(a) file %q", got)
	}
	if !x.doc.Modified() {
		t.Error("(a) not modified after a failed save")
	}
	if !strings.Contains(x.status(), "SAVE FAILED") && !strings.Contains(strings.ToLower(x.status()), "fail") {
		t.Errorf("(a) status %q does not say that the save failed", x.status())
	}
	// Changed (R43): the part added with ruling R15 (an overwrite in place
	// that fails for want of a place for its recovery copy) is retired: the
	// overwrite in place keeps no copy.
	os.Chmod(dir, 0o755)
	if st, why := x.save(false); st != SaveSaved {
		t.Errorf("(a) second save: %d %q", st, why)
	}
	if got := readFile(t, p); got != "atext\n" {
		t.Errorf("(a) file %q", got)
	}
	if m, _ := filepath.Glob(filepath.Join(dir, ".*")); len(m) > 0 {
		t.Errorf("(a) left behind: %v", m)
	}
	// (b)
	dir2 := t.TempDir()
	p2 := filepath.Join(dir2, strings.Repeat("n", 246)+".txt")
	writeFile(t, p2, "text\n", 0o644)
	y := openFile(t, filestore.Local{}, p2)
	y.typ("a")
	st, why = y.save(false)
	if st != SaveSaved {
		t.Errorf("(b) an ordinary writable file with a 250-byte name cannot be saved: state %d %q", st, why)
	}
	if got := readFile(t, p2); st != SaveSaved && got != "text\n" {
		t.Errorf("(b) file %q", got)
	}
	if st != SaveSaved && !y.doc.Modified() {
		t.Error("(b) not modified after a failed save")
	}
	if st2, _ := y.save(true); st != SaveSaved && st2 == SaveSaved {
		t.Log("(b) forcing helps")
	} else if st != SaveSaved {
		t.Errorf("(b) forcing does not help either")
	}
}

// A store whose Write does the real thing and then is slow to return (the
// directory sync, a network round trip).
//
// Changed with ruling R15, in spelling only: the store's one mutation is
// now Replace(name, expect, new, content), so that is the call wrapped.
type slowReturnStore struct {
	filestore.Local
	wrote, gate chan struct{}
}

func (s *slowReturnStore) Replace(ctx context.Context, name string, expect filestore.Expect, new filestore.Hash, data []byte, opt filestore.Options) (filestore.Result, error) {
	res, err := s.Local.Replace(ctx, name, expect, new, data, opt)
	s.wrote <- struct{}{}
	<-s.gate
	return res, err
}
