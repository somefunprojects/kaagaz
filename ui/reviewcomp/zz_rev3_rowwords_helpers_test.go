package reviewcomp

import (
	"context"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// rev3Repo is a fixture: files and links written, a base committed.
type rev3Repo struct {
	t    *testing.T
	root string
}

func newRev3Repo(t *testing.T) *rev3Repo { return &rev3Repo{t: t, root: t.TempDir()} }

func (r *rev3Repo) write(rel, s string, m os.FileMode) {
	r.t.Helper()
	p := filepath.Join(r.root, rel)
	_ = os.Remove(p)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), m); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rev3Repo) link(target, rel string) {
	r.t.Helper()
	_ = os.Remove(filepath.Join(r.root, rel))
	if err := os.Symlink(target, filepath.Join(r.root, rel)); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rev3Repo) git(args ...string) string {
	r.t.Helper()
	cmd := testgit.Command(r.root, append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// pane loads the change set against base and returns the notice rows of
// each path, under More and expanded.
func (r *rev3Repo) pane(base string, o changeset.Options) (more, all map[string][]string) {
	r.t.Helper()
	o.Git = diskGit
	cs, err := changeset.Load(context.Background(), r.root, base, "", o)
	if err != nil {
		r.t.Fatal(err)
	}
	l, err := ledger.Build(gounits.Split(cs))
	if err != nil {
		r.t.Fatal(err)
	}
	sess, err := reviewdoc.Open(reviewdoc.NewMemStore(), l, reviewdoc.Options{})
	if err != nil {
		r.t.Fatal(err)
	}
	src := New(&dirBuffers{t: r.t, root: r.root, docs: map[string]*view.Document{}})
	r.t.Cleanup(src.Close)
	more = notesOf(src.Update(sess.Doc(), Options{ClaimMore: claim.More}))
	all = notesOf(src.Update(sess.Doc(), Options{ClaimMore: ""}))
	return more, all
}

// rows is every head cell's text of the pane (notices and item heads).
func (r *rev3Repo) heads(base string, o changeset.Options) []string {
	r.t.Helper()
	o.Git = diskGit
	cs, err := changeset.Load(context.Background(), r.root, base, "", o)
	if err != nil {
		r.t.Fatal(err)
	}
	l, err := ledger.Build(gounits.Split(cs))
	if err != nil {
		r.t.Fatal(err)
	}
	sess, err := reviewdoc.Open(reviewdoc.NewMemStore(), l, reviewdoc.Options{})
	if err != nil {
		r.t.Fatal(err)
	}
	src := New(&dirBuffers{t: r.t, root: r.root, docs: map[string]*view.Document{}})
	r.t.Cleanup(src.Close)
	var out []string
	for _, more := range []string{claim.More, ""} {
		snap := src.Update(sess.Doc(), Options{ClaimMore: more})
		for i := range snap.Len() {
			if vi := snap.Item(i); vi.Head != nil {
				for _, c := range vi.Head.Cells {
					out = append(out, c.Text)
				}
			}
		}
	}
	return out
}
