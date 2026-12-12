package reviewdoc

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/ledger"
)

// r1Repo is a fixture git repository in a temporary directory. Review 1
// tests use it to get change sets from the real loader (commit to commit,
// so no working-tree filter plays a part).
type r1Repo struct {
	t   *testing.T
	dir string
}

func r1NewRepo(t *testing.T) *r1Repo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	r := &r1Repo{t: t, dir: t.TempDir()}
	r.git("init", "-q", "-b", "main")
	return r
}

func (r *r1Repo) git(args ...string) string {
	r.t.Helper()
	cmd := testgit.Command(r.dir, args...)
	cmd.Env = testgit.Env(
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=r1", "GIT_AUTHOR_EMAIL=r1@example.invalid",
		"GIT_COMMITTER_NAME=r1", "GIT_COMMITTER_EMAIL=r1@example.invalid",
		"GIT_AUTHOR_DATE=2026-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2026-01-01T00:00:00Z")
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// commit writes files (path to bytes) and commits everything.
func (r *r1Repo) commit(files map[string]string) string {
	r.t.Helper()
	for p, data := range files {
		full := filepath.Join(r.dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			r.t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(data), 0o644); err != nil {
			r.t.Fatal(err)
		}
	}
	r.git("-c", "core.autocrlf=false", "add", "-A")
	r.git("-c", "core.autocrlf=false", "commit", "-q", "--allow-empty", "-m", "c")
	return r.git("rev-parse", "HEAD")
}

func (r *r1Repo) ledger(base, target string) *ledger.Ledger {
	r.t.Helper()
	cs, err := changeset.Load(context.Background(), r.dir, base, target, changeset.Options{})
	if err != nil {
		r.t.Fatal(err)
	}
	l, err := ledger.Build(cs)
	if err != nil {
		r.t.Fatal(err)
	}
	return l
}

// doc builds the document of the change from base to target and requires
// its proof (ledger.Verify included) to hold, so that what a test then
// finds wrong is wrong in a document that calls itself complete.
func (r *r1Repo) doc(base, target string) *Doc {
	r.t.Helper()
	d, err := Build(r.ledger(base, target), nil, Options{})
	if err != nil {
		r.t.Fatal(err)
	}
	if !d.Complete() {
		err := d.Covered()
		r.t.Fatalf("fixture document not proved: %v", err)
	}
	return d
}

func r1Dump(t *testing.T, d *Doc) {
	t.Helper()
	for _, row := range d.Rows {
		t.Logf("%s", Text(RowLines(row)))
	}
}

// r1Item returns the one item whose title holds titlePart.
func r1Item(t *testing.T, d *Doc, titlePart string) *Item {
	t.Helper()
	var found *Item
	for _, it := range d.Items {
		if strings.Contains(it.Header.Title, titlePart) {
			if found != nil {
				t.Fatalf("two items for %q", titlePart)
			}
			found = it
		}
	}
	if found == nil {
		r1Dump(t, d)
		t.Fatalf("no item for %q", titlePart)
	}
	return found
}

// r1Position returns the index of it among the document's items.
func r1Position(d *Doc, it *Item) int {
	for i, other := range d.Items {
		if other == it {
			return i
		}
	}
	return -1
}
