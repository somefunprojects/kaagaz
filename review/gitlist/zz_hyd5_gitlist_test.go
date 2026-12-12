package gitlist

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestZZHyd5CoreIgnoreCaseFalseOnCaseInsensitiveDisk checks Claim (1):
// when core.ignorecase=false on a case-insensitive disk, Foo.txt and
// foo.txt are two different tracked files in git. Deleting Foo.txt from
// the index while foo.txt is added with different content must leave
// Foo.txt as Deleted, not turn it into a phantom NoLongerTracked row.
func TestZZHyd5CoreIgnoreCaseFalseOnCaseInsensitiveDisk(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "Foo.txt", "base\n")
	commitAll(t, dir)

	if _, err := os.Lstat(filepath.Join(dir, "foo.txt")); err != nil {
		t.Skip("case-sensitive file system")
	}

	git(t, dir, "config", "core.ignorecase", "false")
	git(t, dir, "rm", "-q", "--cached", "Foo.txt")
	if err := os.Remove(filepath.Join(dir, "Foo.txt")); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "foo.txt", "completely different content\nmore lines\n")
	git(t, dir, "add", "foo.txt")

	_, res := list(t, dir, Options{})
	rFoo := rowOf(res, "Foo.txt")
	rfoo := rowOf(res, "foo.txt")
	if rfoo == nil || rfoo.Status != Added {
		t.Fatalf("foo.txt = %+v; want Added", rfoo)
	}
	if rFoo == nil || rFoo.Status != Deleted || rFoo.NoLongerTracked() {
		t.Fatalf("Foo.txt = %+v; want Deleted (not NoLongerTracked) when core.ignorecase=false on case-insensitive disk", rFoo)
	}
}

// TestZZHyd5NameKeyCaseAndNormalizationTurkishI checks Claim (1):
// names differing only in case AND Unicode normalization (e.g. İ U+0130
// vs i + combining dot above U+0069 U+0307) on macOS APFS must not
// produce a phantom NoLongerTracked row.
func TestZZHyd5NameKeyCaseAndNormalizationTurkishI(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS APFS normalization/case test")
	}
	dir := newRepo(t)
	git(t, dir, "config", "core.ignorecase", "true")
	git(t, dir, "config", "core.precomposeunicode", "true")

	oldName := "\u0130.txt"  // İ (NFC)
	newName := "i\u0307.txt" // i + combining dot above (NFD)
	write(t, dir, oldName, strings.Repeat("line\n", 5))
	commitAll(t, dir)

	if _, err := os.Lstat(filepath.Join(dir, newName)); err != nil {
		t.Skipf("disk does not fold %q to %q: %v", oldName, newName, err)
	}

	git(t, dir, "rm", "-q", "--cached", oldName)
	if err := os.Rename(filepath.Join(dir, oldName), filepath.Join(dir, newName)); err != nil {
		t.Fatal(err)
	}

	_, res := list(t, dir, Options{})
	if r := rowOf(res, oldName); r == nil || r.Status != Deleted || r.NoLongerTracked() {
		t.Fatalf("%q = %+v (rows: %+v); want Deleted, not NoLongerTracked", oldName, r, res.Rows)
	}
}

// TestZZHyd5PartialCloneRenamedLocalBase checks Claim (3):
// in a partial clone where diff.blobsMissing is true, a renamed file
// whose base blob IS local should be counted (not left Uncounted).
func TestZZHyd5PartialCloneRenamedLocalBase(t *testing.T) {
	src := newRepo(t)
	write(t, src, "missing.txt", "m1\nm2\n")
	write(t, src, "local_old.txt", "l1\nl2\nl3\n")
	commitAll(t, src)
	git(t, src, "tag", "base")
	git(t, src, "config", "uploadpack.allowFilter", "true")

	d := filepath.Join(t.TempDir(), "c")
	git(t, src, "clone", "-q", "--filter=blob:none", "--no-checkout", "file://"+src, d)

	// Materialize only local_old.txt's base blob; leave missing.txt's base blob missing.
	blobPath := filepath.Join(t.TempDir(), "local_old")
	if err := os.WriteFile(blobPath, []byte("l1\nl2\nl3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, d, "hash-object", "-w", blobPath)

	write(t, d, "missing.txt", "m1\nm2\nm3\n")
	write(t, d, "local_new.txt", "l1\nl2\nl3\nl4\n")
	git(t, d, "add", "missing.txt", "local_new.txt")

	_, res := list(t, d, Options{})
	if !res.BlobsMissing {
		t.Fatalf("BlobsMissing = false; want true")
	}
	r := rowOf(res, "local_new.txt")
	if r == nil || r.Status != Renamed || r.OldPath != "local_old.txt" {
		t.Fatalf("local_new.txt = %+v; want Renamed from local_old.txt", r)
	}
	if !r.Counted || r.Added != 1 || r.Deleted != 0 {
		t.Fatalf("local_new.txt = %+v; want Counted=true Added=1 Deleted=0 (base blob is local)", r)
	}
}

// TestZZHyd5BatchCheckOutputCut checks Claim (3):
// when `git cat-file --batch-check` output is cut by MaxOutput,
// objectsPresent / CountPending must not silently treat the remaining
// blobs as missing without returning an error.
func TestZZHyd5BatchCheckOutputCut(t *testing.T) {
	dir := newRepo(t)
	var rows []Row
	for i := range 10 {
		name := fmt.Sprintf("f%d.txt", i)
		write(t, dir, name, fmt.Sprintf("line%d\n", i))
		rows = append(rows, Row{Path: name, Status: Deleted})
	}
	commitAll(t, dir)
	base := strings.TrimSpace(git(t, dir, "rev-parse", "HEAD"))

	for i := range 10 {
		name := fmt.Sprintf("f%d.txt", i)
		rows[i].BaseID = strings.TrimSpace(git(t, dir, "rev-parse", "HEAD:"+name))
		git(t, dir, "rm", "-q", name)
	}

	// 10 lines of `cat-file --batch-check` are ~480 bytes; MaxOutput=250
	// allows New()'s rev-parse (--show-toplevel) while cutting batch-check.
	l, err := New(context.Background(), dir, Options{MaxOutput: 250})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	res := &Result{
		Rows:         rows,
		BlobsMissing: true,
		pendingBase:  base,
	}
	counts, err := l.CountPending(context.Background(), res)
	if err == nil {
		t.Fatalf("CountPending returned nil error with cut cat-file --batch-check output (counts=%v); want error", counts)
	}
}
