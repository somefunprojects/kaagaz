package gitguard

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := testgit.Command(dir, args...).Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return strings.TrimSpace(string(out))
}

// One cat-file pass: blobs by id in order, a missing id and a tree each
// their own answer, a blob of another size than said stops the read.
func TestBlobs(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			dir := t.TempDir()
			gitT(t, dir, "init", "-q", "--object-format="+format)
			files := map[string]string{"a": "alpha\n", "crlf": "x\r\ny\r\n", "nul": "a\x00b", "empty": ""}
			ids := map[string]string{}
			for p, s := range files {
				if err := os.WriteFile(filepath.Join(dir, p), []byte(s), 0o644); err != nil {
					t.Fatal(err)
				}
				ids[p] = gitT(t, dir, "hash-object", "-w", p)
			}
			gitT(t, dir, "add", ".")
			tree := gitT(t, dir, "write-tree")
			missing := strings.Repeat("0", len(tree))
			gitDir := filepath.Join(dir, ".git")
			ctx := context.Background()

			names := []string{"a", "crlf", "", "nul", "empty", "a"} // "": an id git has not
			var askIDs []string
			var sizes []int64
			for _, p := range names {
				if p == "" {
					askIDs, sizes = append(askIDs, missing), append(sizes, 0)
					continue
				}
				askIDs, sizes = append(askIDs, ids[p]), append(sizes, int64(len(files[p])))
			}
			data, errs, err := Blobs(ctx, gitDir, askIDs, sizes)
			if err != nil {
				t.Fatal(err)
			}
			for i, p := range names {
				switch {
				case p == "" && (errs[i] == nil || errors.Is(errs[i], ErrNotRead)):
					t.Errorf("missing id: %v", errs[i])
				case p != "" && (errs[i] != nil || string(data[i]) != files[p]):
					t.Errorf("%s: %q, %v", p, data[i], errs[i])
				}
			}

			// a tree, then a wrong size: each is its own error and the rest are not read
			data, errs, err = Blobs(ctx, gitDir, []string{ids["a"], tree, ids["a"]}, []int64{6, 0, 6})
			if err == nil || string(data[0]) != "alpha\n" || errs[1] == nil || errors.Is(errs[1], ErrNotRead) || !errors.Is(errs[2], ErrNotRead) {
				t.Errorf("tree: %q %v %v", data, errs, err)
			}
			data, errs, err = Blobs(ctx, gitDir, []string{ids["a"], ids["a"]}, []int64{5, 6})
			if err == nil || data[0] != nil || errs[0] == nil || errors.Is(errs[0], ErrNotRead) || !errors.Is(errs[1], ErrNotRead) {
				t.Errorf("size: %q %v %v", data, errs, err)
			}
			// not a repository: nothing answered
			if _, errs, err := Blobs(ctx, filepath.Join(dir, "nowhere"), []string{ids["a"]}, []int64{6}); err == nil || !errors.Is(errs[0], ErrNotRead) {
				t.Errorf("no repository: %v %v", errs, err)
			}
		})
	}
}
