package changeset

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"context"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// R117 B 3b re-check (r4), 0d36f0cc2: the blob id taken in hashFile's one
// read equals git's, for SHA-1 and SHA-256, for a file kept and one past
// what is kept (huge), and the empty file; and the walk path asks none.
func TestZZR117b3bR4BlobIDMatchesGit(t *testing.T) {
	dir := t.TempDir()
	files := map[string][]byte{
		"empty": nil,
		"small": []byte("hello\r\nworld\n"),
		"huge":  bytes.Repeat([]byte("0123456789abcdef"), 1<<16), // 1 MiB, past retainMax
	}
	for n, b := range files {
		if err := os.WriteFile(filepath.Join(dir, n), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	w := &walker{top: dir, b: gitobj.NewBudget(context.Background(), 0, 0), retainMax: 1 << 10}
	for _, format := range []struct {
		name string
		n    int
	}{{"sha1", 40}, {"sha256", 64}} {
		for n := range files {
			full := filepath.Join(dir, n)
			e, data, _, id, err := w.hashFileID(full, true, format.n)
			if err != nil {
				t.Fatal(err)
			}
			repo := filepath.Join(t.TempDir(), "r")
			if out, err := testgit.Command("", "init", "-q", "--object-format="+format.name, repo).CombinedOutput(); err != nil {
				t.Fatalf("git init %s: %v %s", format.name, err, out)
			}
			out, err := testgit.Command(repo, "hash-object", "--no-filters", full).Output()
			if err != nil {
				t.Fatalf("git hash-object %s: %v", format.name, err)
			}
			if len(strings.TrimSpace(string(out))) != format.n {
				t.Fatalf("%s: git gave %q", format.name, out)
			}
			if want := strings.TrimSpace(string(out)); id != want {
				t.Errorf("%s %s: id %s, git %s", format.name, n, id, want)
			}
			if n == "huge" && data != nil {
				t.Errorf("huge kept %d bytes", len(data))
			}
			if e.Size != int64(len(files[n])) {
				t.Errorf("%s size %d", n, e.Size)
			}
		}
	}
	if _, _, _, id, _ := w.hashFileID(filepath.Join(dir, "small"), true, 0); id != "" {
		t.Errorf("no id asked, got %q", id)
	}
}
