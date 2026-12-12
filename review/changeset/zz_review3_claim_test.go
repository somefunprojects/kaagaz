package changeset

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// Third independent review. Each test fails while the hole it describes is
// open.

func zz3git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := testgit.Command(dir, args...)
	cmd.Env = testgit.Env("GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@b", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@b")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// A filter driver whose name contains "=" cannot be emptied with
// `-c filter.<name>.clean=`: git splits a -c parameter at its first "=".
func TestZZReview3_FilterDriverNameWithEquals(t *testing.T) {
	r := newRepoT(t)
	marker := filepath.Join(t.TempDir(), "ran")
	cmd := "touch " + marker + "; cat"
	r.write(".gitattributes", "* filter=x=y\n")
	r.write("a.txt", "a\n")
	r.commit()
	r.git("config", "filter.x=y.clean", cmd)
	r.git("config", "filter.x=y.smudge", cmd)
	r.write("a.txt", "changed\n")
	r.write("b.txt", "new\n")
	ctx := context.Background()
	cs, err := Load(ctx, r.dir, "HEAD", "", Options{Git: testGit})
	if err != nil {
		t.Fatal(err)
	}
	// R104: git's list runs the clean filter (gitlist DECISIONS "Filters");
	// CrossCheck must not
	os.Remove(marker)
	cs.CrossCheck(ctx)
	if _, err := os.Stat(marker); err == nil {
		t.Error("CrossCheck ran a command named by the repository's configuration (filter driver named x=y)")
	}
	os.Remove(marker)
	// TakeSnapshot was replaced by gitlist.DefaultBase (checked in
	// review/gitlist/filter_driver_test.go); also verify Head here runs no filter.
	if _, err := Head(ctx, r.dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("Head ran a command named by the repository's configuration")
	}
}

// The reviewer holds a full SHA-1 id. The agent replaces .git with a SHA-256
// repository that has a ref named like that id, pointing at a commit of the
// current directory. The id is then no longer "a full id of the store's
// format" and is resolved as a name.
func TestZZReview3_ObjectFormatSwap(t *testing.T) {
	r := newRepoT(t)
	r.write("a.txt", "honest\n")
	r.commit()
	base := zz3git(t, r.dir, "rev-parse", "HEAD")
	if len(base) != 40 {
		t.Skip("not a SHA-1 repository")
	}
	// The agent's work.
	r.write("a.txt", "backdoor\n")
	if err := os.RemoveAll(filepath.Join(r.dir, ".git")); err != nil {
		t.Fatal(err)
	}
	zz3git(t, r.dir, "init", "-q", "--object-format=sha256")
	zz3git(t, r.dir, "add", "-A")
	zz3git(t, r.dir, "commit", "-q", "-m", "x")
	zz3git(t, r.dir, "update-ref", "refs/heads/"+base, "HEAD")

	cs, err := Load(context.Background(), r.dir, base, "", Options{Git: testGit})
	if err != nil {
		t.Logf("Load failed loudly, which is acceptable: %v", err)
		return
	}
	t.Logf("ByName=%v ID=%s files=%d verify=%v", cs.Base.ByName, cs.Base.ID, len(cs.Files), cs.Verify())
	if len(cs.Files) == 0 {
		t.Errorf("the reviewer's full base id %s was resolved through a ref to %.12s; the edit to a.txt is not shown (ByName=%v)", base, cs.Base.ID, cs.Base.ByName)
	}
}

// A base tree with two entries of one name: which one is the base?
func TestZZReview3_DuplicateTreeEntries(t *testing.T) {
	r := newRepoT(t)
	r.write("a.txt", "one\n")
	r.commit()
	b1 := zz3git(t, r.dir, "rev-parse", "HEAD:a.txt")
	r.write("a.txt", "two\n")
	b2 := zz3git(t, r.dir, "hash-object", "-w", "a.txt")
	raw := func(id string) string {
		var b strings.Builder
		for i := 0; i < len(id); i += 2 {
			var v byte
			for _, c := range id[i : i+2] {
				v <<= 4
				if c >= 'a' {
					v |= byte(c-'a') + 10
				} else {
					v |= byte(c - '0')
				}
			}
			b.WriteByte(v)
		}
		return b.String()
	}
	tree := "100644 a.txt\x00" + raw(b1) + "100644 a.txt\x00" + raw(b2)
	c := testgit.Command(r.dir, "hash-object", "-w", "-t", "tree", "--literally", "--stdin")
	c.Stdin = strings.NewReader(tree)
	out, err := c.Output()
	if err != nil {
		t.Skipf("cannot write a crafted tree: %v", err)
	}
	id := strings.TrimSpace(string(out))
	cs, err := Load(context.Background(), r.dir, id, "", Options{Git: testGit})
	if err != nil {
		t.Logf("refused loudly: %v", err)
		return
	}
	t.Errorf("a tree with duplicate entries was accepted as a base (%d files changed); the last entry silently wins", len(cs.Files))
}
