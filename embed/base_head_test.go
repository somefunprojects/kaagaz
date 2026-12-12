package embed

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/internal/pairwise"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

func baseGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := testgit.Command(dir, append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid",
		"-c", "commit.gpgsign=false"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func baseRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	root := localRoot(t)
	baseGit(t, root, "init", "-q", "-b", "main")
	baseGit(t, root, "add", ".")
	baseGit(t, root, "commit", "-q", "-m", "base")
	return root
}

func baseWrite(t *testing.T, dir, name, text string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// reviewText waits for the review to come to rest and returns its text.
// A review not shown does no work (front, 2026-11-26): the review is shown
// for the read, as a person looks at it, and the keys go back to the file
// side if they were there.
func (r *rig) reviewText() string {
	r.t.Helper()
	// commands asked before (Run) run first: the keys' side read is after them
	ran := make(chan struct{})
	r.ed.cl.do(func(port.Host, *ui.Workspace) { close(ran) })
	select {
	case <-ran:
	case <-time.After(15 * time.Second):
		r.t.Fatal("the editor ran nothing asked of it")
	}
	if r.keysSide() == 0 {
		if err := r.ed.Run(CmdReviewPane); err != nil {
			r.t.Fatal(err)
		}
		waitFor(r.t, "the review shown", func() bool { return r.keysSide() == 1 })
		defer func() {
			if err := r.ed.Run(CmdFilePane); err != nil {
				r.t.Fatal(err)
			}
			waitFor(r.t, "the file side", func() bool { return r.keysSide() == 0 })
		}()
	}
	var s string
	waitFor(r.t, "the review", func() bool {
		done := false
		r.sf.on(func(port.Client, port.Host) {
			ws := r.ed.cl.ws.Load()
			if s = ws.ReviewText(); !ws.Busy() {
				done = !strings.HasPrefix(s, "The review document is being built")
			}
		})
		return done
	})
	return s
}

// Options.Base "" is the commit HEAD named.
func TestEmptyBaseReviewsAgainstHead(t *testing.T) {
	root := baseRepo(t)
	head := baseGit(t, root, "rev-parse", "HEAD")
	baseWrite(t, root, "a.go", strings.Replace(sample, "return 1", "return 11", 1))
	r := newRig(t, Options{Root: root})
	r.open("a.go", Lines{})
	if s := r.reviewText(); !strings.Contains(s, head[:7]) || !strings.Contains(s, "a.go") {
		t.Fatalf("the review does not name HEAD %.7s and list a.go:\n%s", head, s)
	}
}

const noHeadText = "Review unavailable: HEAD could not be resolved to a commit when the editor was made; open the editor again once it can.\n"

// wantBase says what the review's first line must name.
func (r *rig) wantBase(id string, paths ...string) string {
	r.t.Helper()
	s := r.reviewText()
	// A change of the tree seen on focus puts R61's line above the base's.
	first, _, _ := strings.Cut(strings.TrimPrefix(s, claim.Withdrawn+"\n"), "\n")
	okHead := strings.HasPrefix(first, "base "+id[:12]+" · HEAD") || strings.HasPrefix(first, "base "+id[:12]+" · session start")
	if !okHead || strings.Contains(first, "honest") || // editor speak (2026-12-01)
		strings.Contains(s, "proved complete") {
		r.t.Fatalf("first line %q, want the base %.12s · HEAD or session start, no verdict:\n%s", first, id, s)
	}
	for _, p := range paths {
		if !strings.Contains(s, p) {
			r.t.Fatalf("%q is not listed:\n%s", p, s)
		}
	}
	return s
}

// reloadSees writes a file, reloads as cmd-R does, and waits until the
// review lists it: proof that a load ran after whatever came before.
func (r *rig) reloadSees(root, probe string) {
	r.t.Helper()
	baseWrite(r.t, root, probe, "probe\n")
	waitFor(r.t, "a reload that lists "+probe, func() bool {
		if err := r.ed.Run(CmdReviewReload); err != nil {
			r.t.Fatal(err)
		}
		return strings.Contains(r.reviewText(), probe)
	})
}

func (r *rig) closeNow() {
	r.t.Helper()
	r95Close(r.ed) // R95: Close as it closed before, SaveAll first
	select {
	case <-r.ed.Done():
	case <-time.After(20 * time.Second):
		r.t.Fatal("Close did not finish")
	}
}

func TestEmptyBaseListsEveryKindOfChange(t *testing.T) {
	root := baseRepo(t)
	baseWrite(t, root, "gone.go", "package a\n")
	baseWrite(t, root, "staged.go", "package a\n")
	baseWrite(t, root, "sub/été 日本.txt", "un\n")
	baseGit(t, root, "add", ".")
	baseGit(t, root, "commit", "-q", "-m", "more")
	baseGit(t, root, "switch", "-q", "-c", "fonction/été-日本")
	head := baseGit(t, root, "rev-parse", "HEAD")

	baseWrite(t, root, "a.go", sample+"// edited\n")
	baseWrite(t, root, "staged.go", "package a\n\n// staged\n")
	baseWrite(t, root, "added.go", "package a\n")
	baseGit(t, root, "add", "staged.go", "added.go")
	baseGit(t, root, "rm", "-q", "gone.go")
	baseWrite(t, root, "sub/été 日本.txt", "deux\n")
	baseWrite(t, root, "untracked.txt", "new\n")
	r := newRig(t, Options{Root: root})
	r.open("a.go", Lines{})
	s := r.reviewText()
	first, _, _ := strings.Cut(strings.TrimPrefix(s, claim.Withdrawn+"\n"), "\n")
	if !strings.HasPrefix(first, "base "+head[:12]+" · merge base with main") {
		t.Fatalf("first line %q, want base %.12s · merge base with main:\n%s", first, head, s)
	}
	for _, p := range []string{"a.go", "staged.go", "added.go", "gone.go", "sub/été 日本.txt", "untracked.txt"} {
		if !strings.Contains(s, p) {
			t.Fatalf("%q is not listed:\n%s", p, s)
		}
	}
}

func TestEmptyBaseDoesNotFollowHead(t *testing.T) {
	root := baseRepo(t)
	older := baseGit(t, root, "rev-parse", "HEAD")
	baseWrite(t, root, "second.go", "package a\n")
	baseGit(t, root, "add", ".")
	baseGit(t, root, "commit", "-q", "-m", "second")
	base := baseGit(t, root, "rev-parse", "HEAD")
	baseWrite(t, root, "a.go", sample+"// edited\n")
	r := newRig(t, Options{Root: root})
	r.open("a.go", Lines{})
	r.wantBase(base, "a.go")

	// Steps that stay on the default branch (main, no upstream) keep the
	// session-start pin. Off-default-branch steps (switch -c other, detach)
	// follow R25a's merge base rule and are tested in mergebase_test.go.
	for i, step := range []struct {
		do   [][]string
		want string // still listed after it
	}{
		{[][]string{{"commit", "-q", "-am", "the agent's"}}, "a.go"},
		{[][]string{{"commit", "-q", "--amend", "-m", "amended"}}, "a.go"},
		{[][]string{{"pack-refs", "--all", "--prune"}}, "a.go"},
		{[][]string{{"reset", "-q", "--hard", older}}, "second.go"},
	} {
		for _, args := range step.do {
			baseGit(t, root, args...)
		}
		r.ed.Blur()
		r.state("blurred", func(s State) bool { return !s.Focused }) // the event landed
		r.ed.Focus()
		r.state("focused", func(s State) bool { return s.Focused })
		r.wantBase(base)
		probe := fmt.Sprintf("probe%d.txt", i)
		r.reloadSees(root, probe)
		r.wantBase(base, step.want, probe)
		r.open("b.go", Lines{})
		r.open("a.go", Lines{})
		r.wantBase(base)
	}
}

func TestEmptyBaseIsTakenAtNewNotAtOpen(t *testing.T) {
	root := baseRepo(t)
	base := baseGit(t, root, "rev-parse", "HEAD")
	r := newRig(t, Options{Root: root})
	baseWrite(t, root, "a.go", sample+"// the agent was quick\n")
	baseGit(t, root, "commit", "-q", "-am", "before the first Open")
	r.open("b.go", Lines{})
	r.wantBase(base, "a.go")
}

// New while commits land: the base is one of the commits HEAD named, never
// the stale packed one and never the empty tree.
func TestEmptyBaseWhileHeadMoves(t *testing.T) {
	root := baseRepo(t)
	stale := baseGit(t, root, "rev-parse", "HEAD")
	baseGit(t, root, "pack-refs", "--all")
	var ids [2]string
	for i := range ids {
		baseGit(t, root, "commit", "-q", "--allow-empty", "-m", fmt.Sprint(i))
		ids[i] = baseGit(t, root, "rev-parse", "HEAD")
	}
	ref := filepath.Join(root, ".git", "refs", "heads", "main")
	stop, done := make(chan struct{}), make(chan struct{})
	go func() { // as git does: write the lock, rename it over the ref
		defer close(done)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			if os.WriteFile(ref+".lock", []byte(ids[i%2]+"\n"), 0o644) == nil {
				os.Rename(ref+".lock", ref)
			}
		}
	}()
	defer func() { close(stop); <-done }()
	n := 3000
	if testing.Short() {
		n = 600
	}
	for range n {
		id, err := changeset.HeadID(context.Background(), root)
		if err != nil || (id != ids[0] && id != ids[1]) {
			t.Fatalf("read %q (%v) while HEAD moved between %v (stale packed: %s)", id, err, ids, stale)
		}
	}
}

func TestEmptyBaseUnborn(t *testing.T) {
	for format, empty := range map[string]string{
		"sha1":   "4b825dc642cb6eb9a060e54bf8d69288fbee4904",
		"sha256": "6ef19b41225c5369f1c104d45d8d85efa9b057b53b14b4b9b939dd74decc5321",
	} {
		t.Run(format, func(t *testing.T) {
			if _, err := exec.LookPath("git"); err != nil {
				t.Skip("no git")
			}
			root := localRoot(t)
			baseGit(t, root, "init", "-q", "-b", "naissance/été", "--object-format="+format)
			r := newRig(t, Options{Root: root})
			r.open("a.go", Lines{})
			r.wantBase(empty, "a.go", "b.go")
			baseGit(t, root, "add", ".")
			baseGit(t, root, "commit", "-q", "-m", "born")
			r.reloadSees(root, "after.txt")
			r.wantBase(empty, "a.go", "b.go", "after.txt")

			born := baseGit(t, root, "rev-parse", "HEAD")
			r2 := newRig(t, Options{Root: root})
			r2.open("a.go", Lines{})
			r2.wantBase(born, "after.txt")
		})
	}
}

// The accepted narrowing: an orphan branch in a repository with commits.
func TestEmptyBaseOrphanBranchIsRefused(t *testing.T) {
	root := baseRepo(t)
	baseGit(t, root, "pack-refs", "--all", "--prune")
	baseGit(t, root, "checkout", "-q", "--orphan", "fresh")
	r := newRig(t, Options{Root: root})
	r.open("a.go", Lines{})
	if s := r.reviewText(); s != noHeadText {
		t.Fatalf("%q", s)
	}
}

func TestEmptyBaseShapesOfRepository(t *testing.T) {
	// Shapes on the default branch (main, no upstream) keep the session-start pin.
	// Off-default-branch shapes (detached, linked worktree on a feature branch)
	// follow R25a's merge-base rule and are tested in mergebase_test.go.
	for name, shape := range map[string]func(t *testing.T, repo string) Options{
		"packed refs": func(t *testing.T, repo string) Options {
			baseGit(t, repo, "pack-refs", "--all", "--prune")
			return Options{Root: repo}
		},
		"root a subdirectory": func(t *testing.T, repo string) Options {
			baseWrite(t, repo, "pkg/a.go", sample)
			baseGit(t, repo, "add", ".")
			baseGit(t, repo, "commit", "-q", "-m", "pkg")
			return Options{Root: filepath.Join(repo, "pkg")}
		},
		"root through a symlink": func(t *testing.T, repo string) Options {
			link := filepath.Join(t.TempDir(), "link")
			if err := os.Symlink(repo, link); err != nil {
				t.Fatal(err)
			}
			return Options{Root: link}
		},
		"Local given as the Store": func(t *testing.T, repo string) Options {
			return Options{Root: canonicalTestRoot(t, repo), Store: filestore.Local{}}
		},
		"*Local given as the Store": func(t *testing.T, repo string) Options {
			return Options{Root: canonicalTestRoot(t, repo), Store: &filestore.Local{}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			o := shape(t, baseRepo(t))
			head := baseGit(t, o.Root, "rev-parse", "HEAD")
			baseWrite(t, o.Root, "a.go", sample+"// edited\n")
			r := newRig(t, o)
			r.open("a.go", Lines{})
			r.wantBase(head, "a.go")
		})
	}
}

func canonicalTestRoot(t *testing.T, p string) string {
	c, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestEmptyBaseWhereThereIsNoReview(t *testing.T) {
	plain := newRig(t, Options{Root: localRoot(t)})
	plain.open("a.go", Lines{})
	if s := plain.reviewText(); s != "Review unavailable: this folder is not in a git work tree.\n" {
		t.Fatalf("not a repository: %q", s)
	}

	root := canonicalTestRoot(t, baseRepo(t))
	r := newRig(t, Options{Root: root, Store: newMemStore(map[string]string{filepath.Join(root, "a.go"): sample})})
	if r.ed.base != "" || r.ed.baseRef != "" || r.ed.noBase != "" {
		t.Fatal("a host Store, and New read the local repository")
	}
	r.open("a.go", Lines{})
	if s := r.reviewText(); s != "Review unavailable: the files are not on this machine's disk.\n" {
		t.Fatalf("host store: %q", s)
	}
}

// What cannot be read is never taken for an unborn branch, for a stale
// packed id, or for an error that cmd-R could cure.
func TestEmptyBaseUnreadableHead(t *testing.T) {
	loadbudget.Watch(t)
	ref := func(root string) string { return filepath.Join(root, ".git", "refs", "heads", "main") }
	must := func(t *testing.T, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	unreadable := func(t *testing.T, p string) {
		if os.Geteuid() == 0 {
			t.Skip("root reads anything")
		}
		must(t, os.Chmod(p, 0))
		t.Cleanup(func() { os.Chmod(p, 0o644) })
	}
	for name, spoil := range map[string]func(t *testing.T, root string) string{
		"branch file unreadable": func(t *testing.T, root string) string {
			unreadable(t, ref(root))
			return root
		},
		"branch file unreadable over a stale packed id": func(t *testing.T, root string) string {
			baseGit(t, root, "pack-refs", "--all")
			baseGit(t, root, "commit", "-q", "--allow-empty", "-m", "newer")
			unreadable(t, ref(root))
			return root
		},
		"branch file garbage": func(t *testing.T, root string) string {
			must(t, os.WriteFile(ref(root), []byte("garbage\n"), 0o644))
			return root
		},
		"branch file a FIFO": func(t *testing.T, root string) string {
			must(t, os.Remove(ref(root)))
			must(t, syscall.Mkfifo(ref(root), 0o644))
			return root
		},
		"packed refs unreadable": func(t *testing.T, root string) string {
			baseGit(t, root, "pack-refs", "--all", "--prune")
			unreadable(t, filepath.Join(root, ".git", "packed-refs"))
			return root
		},
		"commondir unreadable": func(t *testing.T, root string) string {
			wt := filepath.Join(t.TempDir(), "wt")
			baseGit(t, root, "worktree", "add", "-q", "-b", "wt", wt)
			unreadable(t, filepath.Join(root, ".git", "worktrees", "wt", "commondir"))
			return wt
		},
		"HEAD garbage with a newline": func(t *testing.T, root string) string {
			must(t, os.WriteFile(filepath.Join(root, ".git", "HEAD"), []byte("ref: refs/heads/x\nbase: proved complete\n"), 0o644))
			return root
		},
		"HEAD a FIFO": func(t *testing.T, root string) string {
			p := filepath.Join(root, ".git", "HEAD")
			must(t, os.Remove(p))
			must(t, syscall.Mkfifo(p, 0o644))
			return root
		},
		"reftable": func(t *testing.T, root string) string {
			dir := localRoot(t)
			if out, err := testgit.Command(dir, "init", "-q", "--ref-format=reftable").CombinedOutput(); err != nil {
				t.Skipf("no reftable in this git: %s", out)
			}
			baseGit(t, dir, "add", ".")
			baseGit(t, dir, "commit", "-q", "-m", "base")
			return dir
		},
		"reftable's placeholder alone": func(t *testing.T, root string) string {
			must(t, os.WriteFile(filepath.Join(root, ".git", "HEAD"), []byte("ref: refs/heads/.invalid\n"), 0o644))
			return root
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := spoil(t, baseRepo(t))
			began := time.Now()
			r := newRig(t, Options{Root: root})
			if d := time.Since(began); d > loadbudget.Budget(5*time.Second) {
				t.Fatalf("New took %v", d)
			}
			r.open("a.go", Lines{})
			s := r.reviewText()
			if s != noHeadText {
				t.Fatalf("%q", s)
			}
		})
	}
}

func TestEmptyBaseNewReadsNoObjects(t *testing.T) {
	loadbudget.Watch(t)
	root := baseRepo(t)
	head := baseGit(t, root, "rev-parse", "HEAD")
	obj := filepath.Join(root, ".git", "objects", head[:2], head[2:])
	if err := os.Remove(obj); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(obj, 0o644); err != nil { // an open of it never answers
		t.Fatal(err)
	}
	began := time.Now()
	r := newRig(t, Options{Root: root})
	if d := time.Since(began); d > loadbudget.Budget(time.Second) {
		t.Fatalf("New took %v with a broken object store", d)
	}
	r.open("a.go", Lines{})
	if s := r.reviewText(); !strings.HasPrefix(s, "Could not load review:") || strings.Contains(s, `invalid revision ""`) {
		t.Fatalf("%q", s)
	}
	if r.ed.base != head {
		t.Fatalf("base %q, want %q", r.ed.base, head)
	}
}

// Before the first commit too: whatever is staged, New reads no object.
func TestEmptyBaseUnbornReadsNoObjects(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	if os.Geteuid() == 0 {
		t.Skip("root reads anything")
	}
	root := localRoot(t)
	baseGit(t, root, "init", "-q")
	baseGit(t, root, "add", ".")
	objects := filepath.Join(root, ".git", "objects")
	if err := os.Chmod(objects, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(objects, 0o755) })
	if id, err := changeset.HeadID(context.Background(), root); err != nil || id != "4b825dc642cb6eb9a060e54bf8d69288fbee4904" {
		t.Fatalf("%q, %v", id, err)
	}
}

// The base's commit is pruned: the review keeps what it shows, it does not
// move to the new HEAD.
func TestEmptyBasePrunedWhileOpen(t *testing.T) {
	root := baseRepo(t)
	base := baseGit(t, root, "rev-parse", "HEAD")
	baseWrite(t, root, "a.go", sample+"// edited\n")
	r := newRig(t, Options{Root: root})
	r.open("a.go", Lines{})
	r.wantBase(base, "a.go")
	baseGit(t, root, "commit", "-q", "-a", "--amend", "-m", "amended")
	baseGit(t, root, "reflog", "expire", "--expire=now", "--expire-unreachable=now", "--all")
	baseGit(t, root, "prune", "--expire=now")
	if err := r.ed.Run(CmdReviewReload); err != nil {
		t.Fatal(err)
	}
	r.reviewText() // the reload runs when the review is shown
	waitFor(t, "the failed reload said", func() bool {
		var msg string
		r.sf.on(func(port.Client, port.Host) { msg = r.ed.cl.ws.Load().Message() })
		return strings.Contains(msg, "Could not reload review")
	})
	r.wantBase(base, "a.go")
}

func TestHostBaseIsUntouched(t *testing.T) {
	for _, spec := range []string{"id", "HEAD", "main"} {
		t.Run(spec, func(t *testing.T) {
			root := baseRepo(t)
			base := baseGit(t, root, "rev-parse", "HEAD")
			given := spec
			if spec == "id" {
				given = base
			}
			baseWrite(t, root, "a.go", sample+"// edited\n")
			r := newRig(t, Options{Root: root, Base: given})
			r.open("b.go", Lines{})
			check := func(id string) {
				t.Helper()
				first, _, _ := strings.Cut(r.reviewText(), "\n")
				want := "base " + id[:12] // editor speak (2026-12-01): the name after the id
				if spec != "id" {
					want += " · " + spec
				}
				if !strings.HasPrefix(first, want) || strings.Count(first, " · ") != map[bool]int{true: 1, false: 2}[spec == "id"] {
					t.Fatalf("%q, want %q", first, want)
				}
			}
			check(base)
			baseGit(t, root, "commit", "-q", "-am", "moved")
			r.reloadSees(root, "probe.txt")
			if spec != "id" { // a name follows its ref, as before
				base = baseGit(t, root, "rev-parse", "HEAD")
			}
			check(base)
		})
	}
}

func TestEmptyBaseServed(t *testing.T) {
	root := baseRepo(t)
	base := baseGit(t, root, "rev-parse", "HEAD")
	baseWrite(t, root, "a.go", sample+"// edited\n")
	r := newRig(t, Options{Root: root})
	l := inproc.Listen("embed-base")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := r.ed.Serve(ctx, l, ServeOptions{Workspace: "ws"}); err != nil {
		t.Fatal(err)
	}
	baseGit(t, root, "commit", "-q", "-am", "before Open")
	r.open("a.go", Lines{})
	r.wantBase(base, "a.go")
	for i := range 2 {
		c, err := dial(t, l, "ws", 10*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if got := c.Workspace().Base; got != base {
			t.Fatalf("HELLO %d states base %q, want %q", i, got, base)
		}
		v, err := c.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
		okHead := strings.HasPrefix(v.Text, "base "+base[:12]+" · HEAD") || strings.HasPrefix(v.Text, "base "+base[:12]+" · session start")
		if err != nil || !okHead || !strings.Contains(v.Text, "a.go") {
			t.Fatalf("review text %d: %v\n%s", i, err, v.Text)
		}
		baseGit(t, root, "commit", "-q", "--allow-empty", "-m", "again")
		r.reloadSees(root, fmt.Sprintf("p%d.txt", i))
	}
}

func TestTwoEditorsKeepTheirOwnBases(t *testing.T) {
	root := baseRepo(t)
	first := baseGit(t, root, "rev-parse", "HEAD")
	a := newRig(t, Options{Root: root})
	baseWrite(t, root, "a.go", sample+"// edited\n")
	baseGit(t, root, "commit", "-q", "-am", "between")
	second := baseGit(t, root, "rev-parse", "HEAD")
	b := newRig(t, Options{Root: root})
	baseWrite(t, root, "b.go", "package a\n\nvar B = 3\n")
	a.open("a.go", Lines{})
	b.open("b.go", Lines{})
	a.wantBase(first, "a.go", "b.go")
	if s := b.wantBase(second, "b.go"); strings.Contains(s, "// edited") {
		t.Fatalf("the second editor lists the first's change:\n%s", s)
	}
	b.closeNow()
	a.reloadSees(root, "probe.txt")
	a.wantBase(first, "a.go")
}

func TestEmptyBaseUnsavedEditAndAgentEdit(t *testing.T) {
	root := baseRepo(t)
	base := baseGit(t, root, "rev-parse", "HEAD")
	baseWrite(t, root, "b.go", "package a\n\nvar B = 3\n")
	r := newRig(t, Options{Root: root})
	if err := r.ed.Open("a.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	baseWrite(t, root, "during.txt", "written while the first load runs\n")
	r.state("a.go", func(s State) bool { return s.Path == "a.go" })
	r.sf.typeText("// not saved\n")
	r.state("unsaved", func(s State) bool { return len(r.ed.Unsaved()) == 1 })
	r.wantBase(base, "b.go")
	r.reloadSees(root, "probe.txt")
	r.wantBase(base, "b.go", "during.txt")
	if u := r.ed.Unsaved(); len(u) != 1 || u[0] != "a.go" {
		t.Fatalf("the unsaved edit: %v", u)
	}
}

func TestEmptyBaseCloseWhileLoading(t *testing.T) {
	root := baseRepo(t)
	for i := range 30 {
		baseWrite(t, root, fmt.Sprintf("f%d.txt", i), strings.Repeat("line\n", 2000))
	}
	var wg sync.WaitGroup
	for i := range 24 {
		r := newRig(t, Options{Root: root})
		if err := r.ed.Open("a.go", Lines{}); err != nil {
			t.Fatal(err)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			time.Sleep(time.Duration(i) * 3 * time.Millisecond)
			closeOK(t, r.ed)
		}()
	}
	wg.Wait()
}

func TestEmptyBaseChangedSinceLoaded(t *testing.T) {
	root := baseRepo(t)
	base := baseGit(t, root, "rev-parse", "HEAD")
	baseWrite(t, root, "a.go", sample+"// edited\n")
	r := newRig(t, Options{Root: root})
	r.open("a.go", Lines{})
	r.ed.Focus()
	r.state("focused", func(s State) bool { return s.Focused })
	r.wantBase(base, "a.go")
	coverage := func() (s string) {
		r.sf.on(func(port.Client, port.Host) { s, _ = r.ed.cl.ws.Load().Coverage() })
		return
	}
	waitFor(t, "the counts", func() bool { return strings.Contains(coverage(), " open") })
	r.sf.Blur()
	r.state("blurred", func(s State) bool { return !s.Focused }) // the event landed
	baseWrite(t, root, "b.go", "package a\n\nvar B = 3\n")
	r.ed.Focus()
	r.reviewText() // the review hidden looks at nothing (2026-11-26): shown, it looks at the tree
	waitFor(t, "the claim withdrawn", func() bool { return strings.Contains(coverage(), claim.ChangedSinceLoaded) })
	if s := r.reviewText(); !strings.Contains(s, claim.Withdrawn) || !strings.Contains(s, base[:12]) {
		t.Fatalf("%s", s)
	}
}

func TestEmptyBaseWritesNothing(t *testing.T) {
	root := baseRepo(t)
	baseWrite(t, root, "a.go", sample+"// edited\n")
	tree := func() []byte {
		var b bytes.Buffer
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			fi, err := d.Info()
			if err != nil {
				return err
			}
			fmt.Fprintf(&b, "%s %v %d %v\n", p, fi.Mode(), fi.Size(), fi.ModTime().UnixNano())
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	before := tree()
	r := newRig(t, Options{Root: root})
	r.open("a.go", Lines{})
	r.reviewText()
	r.closeNow()
	if !bytes.Equal(before, tree()) {
		t.Fatal("the work tree or its .git was written")
	}
}

// A directory where the branch's file would be, or a file where one of its
// directories would be, is no branch file, as it is to git.
func TestEmptyBaseBranchPathTakenByAnother(t *testing.T) {
	for name, shape := range map[string]func(t *testing.T, root string) string{
		"packed branch, leftover directory": func(t *testing.T, root string) string {
			baseGit(t, root, "pack-refs", "--all", "--prune")
			if err := os.MkdirAll(filepath.Join(root, ".git", "refs", "heads", "main"), 0o755); err != nil {
				t.Fatal(err)
			}
			return baseGit(t, root, "rev-parse", "HEAD")
		},
		"orphan main/x beside main": func(t *testing.T, root string) string {
			baseGit(t, root, "checkout", "-q", "--orphan", "main/x")
			return "" // refused: the repository has commits
		},
		"orphan feature beside feature/x": func(t *testing.T, root string) string {
			baseGit(t, root, "branch", "feature/x")
			baseGit(t, root, "checkout", "-q", "--orphan", "feature")
			return "" // refused: the repository has commits
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := baseRepo(t)
			want := shape(t, root)
			baseWrite(t, root, "a.go", sample+"// edited\n")
			r := newRig(t, Options{Root: root})
			r.open("a.go", Lines{})
			if want != "" {
				r.wantBase(want, "a.go")
			} else if s := r.reviewText(); s != noHeadText {
				t.Fatalf("%q", s)
			}
		})
	}
}

// headOracle holds HeadID's answer to what git says: the commit git reads
// as HEAD, a refusal, or the empty tree where git shows no history (no
// commit a ref or reflog names).
func headOracle(t *testing.T, root string) string {
	t.Helper()
	id, err := changeset.HeadID(context.Background(), root)
	switch id {
	case "":
		if err == nil {
			t.Fatal("no id and no error")
		}
		return "refused"
	case "4b825dc642cb6eb9a060e54bf8d69288fbee4904", "6ef19b41225c5369f1c104d45d8d85efa9b057b53b14b4b9b939dd74decc5321":
		out, err := testgit.Command(root, "rev-list", "--all", "--reflog").Output()
		if err != nil || len(bytes.TrimSpace(out)) != 0 {
			t.Fatalf("the empty tree, and there are commits (%v):\n%s", err, out)
		}
		return "unborn"
	}
	if head := baseGit(t, root, "rev-parse", "HEAD"); id != head {
		t.Fatalf("%s, and git reads HEAD as %s", id, head)
	}
	return "commit"
}

func TestEmptyBaseEveryWayHeadFailsToResolve(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	fresh := func(t *testing.T, args ...string) string {
		d := localRoot(t)
		baseGit(t, d, append([]string{"init", "-q", "-b", "naissance/été-日本"}, args...)...)
		return d
	}
	put := func(t *testing.T, root, name, text string) { baseWrite(t, root, ".git/"+name, text) }
	try := func(root string, args ...string) {
		testgit.Command(root, append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...).Run()
	}
	drop := func(t *testing.T, root string, names ...string) {
		for _, n := range names {
			if err := os.RemoveAll(filepath.Join(root, ".git", filepath.FromSlash(n))); err != nil {
				t.Fatal(err)
			}
		}
	}
	link := func(t *testing.T, root, name, to string) {
		if err := os.Symlink(to, filepath.Join(root, ".git", filepath.FromSlash(name))); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name, want string
		make       func(t *testing.T) string
	}{
		{"fresh", "unborn", func(t *testing.T) string { return fresh(t) }},
		{"fresh, sha256", "unborn", func(t *testing.T) string { return fresh(t, "--object-format=sha256") }},
		{"fresh, staged", "unborn", func(t *testing.T) string {
			d := fresh(t)
			baseWrite(t, d, "big.txt", strings.Repeat("big\n", 1<<18))
			baseWrite(t, d, "empty", "")
			baseGit(t, d, "add", ".")
			baseGit(t, d, "write-tree")
			return d
		}},
		{"fresh, staged, sha256", "unborn", func(t *testing.T) string {
			d := fresh(t, "--object-format=sha256")
			baseGit(t, d, "add", ".")
			return d
		}},
		{"fresh, a remote named", "unborn", func(t *testing.T) string {
			d := fresh(t)
			baseGit(t, d, "remote", "add", "origin", "/nowhere")
			baseGit(t, d, "status", "--short")
			return d
		}},
		{"fresh, reflogs off", "unborn", func(t *testing.T) string {
			d := fresh(t)
			baseGit(t, d, "config", "core.logallrefupdates", "false")
			baseGit(t, d, "add", ".")
			return d
		}},
		{"fresh, empty refs directories", "unborn", func(t *testing.T) string {
			d := fresh(t)
			if err := os.MkdirAll(filepath.Join(d, ".git", "refs", "heads", "agent", "x"), 0o755); err != nil {
				t.Fatal(err)
			}
			return d
		}},
		{"fresh, first commit refused by a hook", "unborn", func(t *testing.T) string {
			d := fresh(t)
			baseGit(t, d, "add", ".")
			put(t, d, "hooks/pre-commit", "#!/bin/sh\nexit 1\n")
			if err := os.Chmod(filepath.Join(d, ".git", "hooks", "pre-commit"), 0o755); err != nil {
				t.Fatal(err)
			}
			try(d, "commit", "-qm", "no")
			return d
		}},
		{"fresh, separate git dir", "unborn", func(t *testing.T) string {
			return fresh(t, "--separate-git-dir="+filepath.Join(t.TempDir(), "gd"))
		}},
		{"fresh, orphan worktree", "unborn", func(t *testing.T) string {
			wt := filepath.Join(t.TempDir(), "wt")
			baseGit(t, fresh(t), "worktree", "add", "-q", "--orphan", "-b", "agent", wt)
			return wt
		}},
		{"fresh, first commit's lock", "refused", func(t *testing.T) string {
			d := fresh(t)
			put(t, d, "refs/heads/naissance/x.lock", "")
			return d
		}},
		{"fresh, gc packed the staged", "refused", func(t *testing.T) string {
			d := fresh(t)
			baseGit(t, d, "add", ".")
			baseGit(t, d, "gc", "--quiet")
			return d
		}},
		{"fresh, a commit no ref names", "unborn", func(t *testing.T) string {
			d := fresh(t)
			baseGit(t, d, "add", ".")
			baseGit(t, d, "commit-tree", baseGit(t, d, "write-tree"), "-m", "dangling")
			return d
		}},
		{"fresh, half-written object", "unborn", func(t *testing.T) string {
			d := fresh(t)
			put(t, d, "objects/ab/tmp_obj_x", "x")
			return d
		}},
		{"fetched into by a remote's name", "refused", func(t *testing.T) string {
			d := fresh(t)
			baseGit(t, d, "remote", "add", "origin", baseRepo(t))
			baseGit(t, d, "fetch", "-q", "origin")
			return d
		}},
		{"clone under way", "refused", func(t *testing.T) string {
			d := fresh(t)
			put(t, d, "HEAD", "ref: refs/heads/.invalid\n")
			return d
		}},
		{"clone under way, pack arriving", "refused", func(t *testing.T) string {
			d := fresh(t)
			put(t, d, "HEAD", "ref: refs/heads/.invalid\n")
			put(t, d, "objects/pack/tmp_pack_x", "PACK")
			return d
		}},
		{"branch and packed locks", "commit", func(t *testing.T) string {
			d := baseRepo(t)
			put(t, d, "refs/heads/main.lock", "")
			put(t, d, "packed-refs.lock", "")
			put(t, d, "HEAD.lock", "")
			return d
		}},
		{"non-ASCII branch, packed, sha256", "commit", func(t *testing.T) string {
			d := fresh(t, "--object-format=sha256")
			baseGit(t, d, "add", ".")
			baseGit(t, d, "commit", "-q", "-m", "c")
			baseGit(t, d, "pack-refs", "--all", "--prune")
			return d
		}},
		{"gc", "commit", func(t *testing.T) string {
			d := baseRepo(t)
			baseGit(t, d, "gc", "--quiet")
			return d
		}},
		{"clone", "commit", func(t *testing.T) string {
			src, d := baseRepo(t), filepath.Join(t.TempDir(), "c")
			baseGit(t, src, "clone", "-q", "--shared", src, d)
			return d
		}},
		{"rebase stopped", "commit", func(t *testing.T) string {
			d := baseRepo(t)
			baseGit(t, d, "switch", "-q", "-c", "side")
			baseWrite(t, d, "a.go", "side\n")
			baseGit(t, d, "commit", "-qam", "side")
			baseGit(t, d, "switch", "-q", "main")
			baseWrite(t, d, "a.go", "main\n")
			baseGit(t, d, "commit", "-qam", "main")
			baseGit(t, d, "switch", "-q", "side")
			try(d, "rebase", "main")
			return d
		}},
		{"orphan", "refused", func(t *testing.T) string {
			d := baseRepo(t)
			baseGit(t, d, "checkout", "-q", "--orphan", "fresh")
			return d
		}},
		{"branch renamed, HEAD not yet", "refused", func(t *testing.T) string {
			d := baseRepo(t)
			drop(t, d, "refs/heads/main")
			return d
		}},
		{"history, its objects lost", "refused", func(t *testing.T) string {
			d := baseRepo(t)
			drop(t, d, "refs/heads/main", "objects")
			put(t, d, "objects/info/.keep", "")
			drop(t, d, "objects/info/.keep")
			return d
		}},
		{"branch file empty (a crash)", "refused", func(t *testing.T) string {
			d := baseRepo(t)
			put(t, d, "refs/heads/main", "")
			return d
		}},
		{"branch names the empty tree", "refused", func(t *testing.T) string {
			d := baseRepo(t)
			put(t, d, "refs/heads/main", "4b825dc642cb6eb9a060e54bf8d69288fbee4904\n")
			return d
		}},
		{"detached at the empty tree", "refused", func(t *testing.T) string {
			d := baseRepo(t)
			put(t, d, "HEAD", "4b825dc642cb6eb9a060e54bf8d69288fbee4904\n")
			return d
		}},
		{"branch file a FIFO over a packed id", "refused", func(t *testing.T) string {
			d := baseRepo(t)
			baseGit(t, d, "pack-refs", "--all", "--prune")
			if err := syscall.Mkfifo(filepath.Join(d, ".git", "refs", "heads", "main"), 0o644); err != nil {
				t.Fatal(err)
			}
			return d
		}},
		{"branch file a dangling link over a packed id", "refused", func(t *testing.T) string {
			d := baseRepo(t)
			baseGit(t, d, "pack-refs", "--all", "--prune")
			link(t, d, "refs/heads/main", "gone")
			return d
		}},
		{"HEAD deleted", "refused", func(t *testing.T) string {
			d := fresh(t)
			drop(t, d, "HEAD")
			return d
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := headOracle(t, c.make(t)); got != c.want {
				t.Fatalf("%s, want %s", got, c.want)
			}
		})
	}
}

// Every combination of lost records over the shapes of a repository with a
// commit: never the empty tree while a ref, packed-refs or the reflog is left
// (history with all three destroyed is outside the promise).
func TestEmptyBaseLostRecordsAreNeverUnborn(t *testing.T) {
	lose := []string{"refs/heads/main", "packed-refs", "logs", "COMMIT_EDITMSG", "config", "index"}
	shapes := []string{"loose", "packed", "gc"}
	// Under -short, a pairwise set over the shape and each record lost or not
	// (7 axes); the full product runs without -short. A cell with no history
	// left is skipped below, so it is not owed: a loose repository holds
	// refs/heads/main and logs, a packed or gc'd one packed-refs and logs.
	// Audit (-short): one assertion, the HeadID check; every kept cell reaches
	// it (cells with no history left are not kept).
	var keep func(...int) bool // nil at full size: every cell runs
	if testing.Short() {
		sizes := []int{len(shapes)}
		for range lose {
			sizes = append(sizes, 2)
		}
		keep = pairwise.Keep(sizes, func(i []int) bool {
			held := []int{1, 2}
			if shapes[i[0]] == "loose" {
				held = []int{0, 2}
			}
			return i[1+held[0]] == 0 || i[1+held[1]] == 0
		})
	}
	for si, shape := range shapes {
		for set := range 1 << len(lose) {
			if keep != nil {
				idx := []int{si}
				for b := range lose {
					idx = append(idx, set>>b&1)
				}
				if !keep(idx...) {
					continue
				}
			}
			root := baseRepo(t)
			switch shape {
			case "packed":
				baseGit(t, root, "pack-refs", "--all", "--prune")
			case "gc":
				baseGit(t, root, "gc", "--quiet")
			}
			var gone []string
			for i, n := range lose {
				if set&(1<<i) != 0 {
					gone = append(gone, n)
					if err := os.RemoveAll(filepath.Join(root, ".git", filepath.FromSlash(n))); err != nil {
						t.Fatal(err)
					}
				}
			}
			left := false // what still shows history
			for _, n := range lose[:3] {
				if _, err := os.Lstat(filepath.Join(root, ".git", filepath.FromSlash(n))); err == nil {
					left = true
				}
			}
			if !left {
				continue
			}
			id, err := changeset.HeadID(context.Background(), root)
			empty := []string{"4b825dc642cb6eb9a060e54bf8d69288fbee4904", "6ef19b41225c5369f1c104d45d8d85efa9b057b53b14b4b9b939dd74decc5321"}
			if slices.Contains(empty, id) || id == "" && err == nil {
				t.Fatalf("%s without %v: %q %v", shape, gone, id, err)
			}
		}
	}
}
