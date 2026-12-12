package embed

// Review of fl12-a (Options.Base "" is the commit HEAD named at New).
// Self-contained, so that it can be run at 4decee0 too.

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/port"
)

const rev12aEmptyTree = "4b825dc642cb"

func rev12aTry(dir string, args ...string) (string, error) {
	out, err := testgit.Command(dir, append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid",
		"-c", "commit.gpgsign=false"}, args...)...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func rev12aGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := rev12aTry(dir, args...)
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return out
}

func rev12aWrite(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// rev12aRepo is a repository of one commit: a.go, b.go and doomed.go.
func rev12aRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	d := localRoot(t)
	rev12aWrite(t, filepath.Join(d, "doomed.go"), "package a\n")
	rev12aGit(t, d, "init", "-q", "-b", "main")
	rev12aGit(t, d, "add", ".")
	rev12aGit(t, d, "commit", "-q", "-m", "base")
	return d
}

func rev12aText(r *rig) string {
	r.t.Helper()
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

func rev12aFirst(s string) string {
	first, _, _ := strings.Cut(s, "\n")
	return first
}

// BIG. Damage that git refuses ("fatal: ...") is read as an unborn branch,
// against HeadID's doc and DECISIONS ("damaged ... never the empty tree").
func TestZZRev12aDamagedRefsAreNotUnborn(t *testing.T) {
	linked := func(t *testing.T, repo string) (wt, gitDir string) {
		wt = filepath.Join(t.TempDir(), "wt")
		rev12aGit(t, repo, "worktree", "add", "-q", "-b", "wt", wt)
		return wt, filepath.Join(repo, ".git", "worktrees", "wt")
	}
	packed := func(t *testing.T, repo string) string {
		rev12aGit(t, repo, "pack-refs", "--all", "--prune")
		return filepath.Join(repo, ".git", "packed-refs")
	}
	for name, spoil := range map[string]func(t *testing.T, repo string) string{
		"packed-refs garbage": func(t *testing.T, repo string) string {
			rev12aWrite(t, packed(t, repo), "garbage\n")
			return repo
		},
		"packed-refs cut short": func(t *testing.T, repo string) string {
			p := packed(t, repo)
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			rev12aWrite(t, p, string(b[:len(b)-4]))
			return repo
		},
		"packed-refs a dangling link": func(t *testing.T, repo string) string {
			p := packed(t, repo)
			if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("gone", p); err != nil {
				t.Fatal(err)
			}
			return repo
		},
		"branch file garbage over 4096 bytes": func(t *testing.T, repo string) string {
			rev12aWrite(t, filepath.Join(repo, ".git", "refs", "heads", "main"), strings.Repeat("\x00", 5000))
			return repo
		},
		"commondir empty": func(t *testing.T, repo string) string {
			wt, gd := linked(t, repo)
			rev12aWrite(t, filepath.Join(gd, "commondir"), "")
			return wt
		},
		"commondir names a directory that is not there": func(t *testing.T, repo string) string {
			wt, gd := linked(t, repo)
			rev12aWrite(t, filepath.Join(gd, "commondir"), filepath.Join(repo, "moved-away")+"\n")
			return wt
		},
		"refs directory gone": func(t *testing.T, repo string) string {
			if err := os.RemoveAll(filepath.Join(repo, ".git", "refs")); err != nil {
				t.Fatal(err)
			}
			return repo
		},
		"a worktree's own ref unreadable": func(t *testing.T, repo string) string {
			if os.Geteuid() == 0 {
				t.Skip("root reads anything")
			}
			wt, gd := linked(t, repo)
			rev12aGit(t, wt, "update-ref", "refs/worktree/x", "HEAD")
			rev12aGit(t, wt, "symbolic-ref", "HEAD", "refs/worktree/x")
			p := filepath.Join(gd, "refs", "worktree", "x") // HeadID asks again under the common directory
			if err := os.Chmod(p, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(p, 0o644) })
			return wt
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := spoil(t, rev12aRepo(t))
			if out, err := rev12aTry(root, "rev-parse", "--verify", "HEAD"); err == nil {
				t.Fatalf("the case is no damage: git reads HEAD as %s", out)
			}
			if err := os.Remove(filepath.Join(root, "doomed.go")); err != nil {
				t.Fatal(err)
			}
			r := newRig(t, Options{Root: root})
			r.open("a.go", Lines{})
			if s := rev12aText(r); !strings.HasPrefix(s, "Review unavailable:") {
				t.Fatalf("damage was taken for an unborn branch (doomed.go listed: %v):\n%s", strings.Contains(s, "] doomed.go  deleted"), rev12aFirst(s))
			}
		})
	}
}

// SMALL. A loose ref git reads (an id, then white space past 4096 bytes):
// gitobj's 4096-byte read fails, HeadID's second read (256 MiB) passes, and
// the stale packed id is the base.
func TestZZRev12aFailedReadIsNotTheStalePackedID(t *testing.T) {
	d := rev12aRepo(t)
	rev12aGit(t, d, "pack-refs", "--all")
	rev12aGit(t, d, "commit", "-q", "--allow-empty", "-m", "newer")
	head := rev12aGit(t, d, "rev-parse", "HEAD")
	rev12aWrite(t, filepath.Join(d, ".git", "refs", "heads", "main"), head+"\n"+strings.Repeat(" ", 5000))
	if got := rev12aGit(t, d, "rev-parse", "HEAD"); got != head {
		t.Fatalf("git reads %s", got)
	}
	r := newRig(t, Options{Root: d})
	r.open("a.go", Lines{})
	if s := rev12aText(r); !strings.Contains(s, head[:12]) && !strings.HasPrefix(s, "Review unavailable:") {
		t.Fatalf("git's HEAD is %.12s:\n%s", head, rev12aFirst(s))
	}
}

// SMALL. gitobj says ErrNotExist for a HEAD it may not read; the sentence
// repeats it.
func TestZZRev12aUnreadableHeadIsNotSaidMissing(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads anything")
	}
	d := rev12aRepo(t)
	p := filepath.Join(d, ".git", "HEAD")
	if err := os.Chmod(p, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(p, 0o644) })
	r := newRig(t, Options{Root: d})
	r.open("a.go", Lines{})
	if s := rev12aText(r); strings.Contains(s, "file does not exist") {
		t.Fatalf("HEAD exists and is unreadable, the pane says: %s", s)
	}
}

// SMALL. HeadID reads Join(common, ref) again before it looks at why Ref
// failed: an invalid name with ".." reads any file on the machine (up to
// 256 MiB, at New).
func TestZZRev12aInvalidRefNameReadsNothingOutside(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads anything")
	}
	d := rev12aRepo(t)
	outside := filepath.Join(d, "private")
	rev12aWrite(t, outside, "x")
	if err := os.Chmod(outside, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(outside, 0o644) })
	rev12aWrite(t, filepath.Join(d, ".git", "HEAD"), "ref: refs/../../private\n")
	r := newRig(t, Options{Root: d})
	r.open("a.go", Lines{})
	if s := rev12aText(r); strings.Contains(s, "permission denied") {
		t.Fatalf("a file outside the git directory was opened for an invalid ref name: %s", s)
	}
}

// SMALL. packedRef splits the whole file outside the 2 s guard, on New's
// caller: 64 MiB of newlines took 1.2 s and over 1 GiB; the limit is 256 MiB.
func TestZZRev12aHugeBrokenPackedRefsAtNew(t *testing.T) {
	t.Skip("listed, not fixed: a 64 MB broken packed-refs takes ~1.2 s at New; the fix is in gitobj.packedRef (RISK row 7) (twelfth manager, 2026-11-23; see notes/NEXT.md)")
	d := rev12aRepo(t)
	rev12aWrite(t, filepath.Join(d, ".git", "HEAD"), "ref: refs/heads/none\n")
	const size = 16 << 20
	if err := os.WriteFile(filepath.Join(d, ".git", "packed-refs"), bytes.Repeat([]byte("\n"), size), 0o644); err != nil {
		t.Fatal(err)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	ed, err := newEditor(Options{Root: d}, (&fakeMaker{}).make)
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	closeOK(t, ed)
	<-ed.Done()
	if got := after.TotalAlloc - before.TotalAlloc; got > 14*size {
		t.Fatalf("New allocated %d MiB for a %d MiB packed-refs (%dx)", got>>20, size>>20, got/size)
	}
}

// SMALL. The empty tree is claimed as a commit; nothing has that commit.
// The words are older (Base "HEAD" in an unborn repository), and are now the
// default in every new repository.
func TestZZRev12aEmptyTreeIsNotCalledACommit(t *testing.T) {
	t.Skip("listed, not fixed (older): the claim calls the empty tree a commit (twelfth manager, 2026-11-23; see notes/NEXT.md)")
	for _, base := range []string{"", "HEAD"} {
		t.Run("Base="+base, func(t *testing.T) {
			if _, err := exec.LookPath("git"); err != nil {
				t.Skip("no git")
			}
			d := localRoot(t)
			rev12aGit(t, d, "init", "-q", "-b", "main")
			r := newRig(t, Options{Root: d, Base: base})
			r.open("a.go", Lines{})
			if s := rev12aFirst(rev12aText(r)); strings.Contains(s, "commit "+rev12aEmptyTree) {
				t.Fatalf("a repository without commits: %q", s)
			}
		})
	}
}

// SMALL. git accepts a .git that is a link to the git directory; gitTop
// does too, findRepo does not.
func TestZZRev12aDotGitSymlink(t *testing.T) {
	t.Skip("listed, not fixed (older): a .git symlink is refused, which is said and shows nothing false (twelfth manager, 2026-11-23; see notes/NEXT.md)")
	d := rev12aRepo(t)
	gd := filepath.Join(t.TempDir(), "g")
	if err := os.Rename(filepath.Join(d, ".git"), gd); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(gd, filepath.Join(d, ".git")); err != nil {
		t.Fatal(err)
	}
	head := rev12aGit(t, d, "rev-parse", "HEAD")
	for _, base := range []string{"", head} {
		r := newRig(t, Options{Root: d, Base: base})
		r.open("a.go", Lines{})
		if s := rev12aText(r); !strings.Contains(s, head[:12]) || strings.HasPrefix(s, "Review unavailable:") {
			t.Errorf("Base %.12q: git reads %.12s, the pane says:\n%s", base, head, s)
		}
	}
}

// SMALL. The base is frozen but the repository is found again at each load:
// a git init inside a subdirectory Root of an unborn repository silently
// narrows the review to that subdirectory.
func TestZZRev12aNestedInitDoesNotNarrowTheReview(t *testing.T) {
	t.Skip("listed, not fixed (older): a nested git init narrows the review (twelfth manager, 2026-11-23; see notes/NEXT.md)")
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	top := localRoot(t)
	rev12aGit(t, top, "init", "-q", "-b", "main")
	rev12aWrite(t, filepath.Join(top, "app", "a.go"), sample)
	rev12aWrite(t, filepath.Join(top, "outside.txt"), "agent\n")
	root := filepath.Join(top, "app")
	r := newRig(t, Options{Root: root})
	r.open("a.go", Lines{})
	if s := rev12aText(r); !strings.Contains(s, "outside.txt") {
		t.Fatalf("the review of the work tree lacks outside.txt:\n%s", rev12aFirst(s))
	}
	rev12aGit(t, root, "init", "-q", "-b", "main") // as scaffolding tools do
	rev12aWrite(t, filepath.Join(root, "probe.txt"), "p\n")
	var s string
	waitFor(t, "a reload", func() bool {
		if err := r.ed.Run(CmdReviewReload); err != nil {
			t.Fatal(err)
		}
		time.Sleep(100 * time.Millisecond)
		s = rev12aText(r)
		var msg string
		r.sf.on(func(port.Client, port.Host) { msg = r.ed.cl.ws.Load().Message() })
		return strings.Contains(s, "probe.txt") || strings.Contains(msg, "review not reloaded")
	})
	if !strings.Contains(s, "outside.txt") {
		t.Fatalf("outside.txt left the review without a word:\n%s", rev12aFirst(s))
	}
}
