package gitlist

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

// rev2Commit commits one new file on the current branch and returns its id.
func rev2Commit(t *testing.T, dir, name string) string {
	t.Helper()
	mbWrite(t, dir, name+".go", "package a\n\nvar X = \""+name+"\"\n")
	mbGit(t, dir, "add", ".")
	mbGit(t, dir, "commit", "-q", "-m", name)
	return mbGit(t, dir, "rev-parse", "HEAD")
}

// rev2Nearer is the round-2 fixture: origin/main at m1 (first candidate),
// local main at l one commit ahead (nearer), HEAD on feat from l.
func rev2Nearer(t *testing.T) (dir, m1, l string) {
	t.Helper()
	dir, m1 = mbInitRepo(t, "main")
	mbGit(t, dir, "update-ref", "refs/remotes/origin/main", m1)
	l = rev2Commit(t, dir, "unpushed")
	mbGit(t, dir, "switch", "-q", "-c", "feat")
	rev2Commit(t, dir, "feat")
	return dir, m1, l
}

func rev2Want(t *testing.T, res DefaultBaseResult, err error, id, spec string) {
	t.Helper()
	if err != nil {
		t.Fatalf("ResolveBase: %v", err)
	}
	if res.ID != id || res.Kind != BaseMergeBase || res.Spec() != spec {
		t.Fatalf("got %+v (Spec %q), want %s %q", res, res.Spec(), id, spec)
	}
}

// A later candidate that is a symbolic ref to a nearer branch counts, by the
// name it is reached through.
func TestZZRev2NearestSymbolicRef(t *testing.T) {
	dir, _, l := rev2Nearer(t)
	mbGit(t, dir, "branch", "-m", "main", "trunk")
	mbGit(t, dir, "symbolic-ref", "refs/heads/main", "refs/heads/trunk")
	res, err := DefaultBase(context.Background(), dir, Options{})
	rev2Want(t, res, err, l, "merge base with main")
}

// Two later candidates exist (so the for-each-ref --contains step runs) and the
// nearer one is a symbolic ref: it must still be found.
func TestZZRev2NearestSymbolicRefContainsStep(t *testing.T) {
	dir, m1, l := rev2Nearer(t)
	mbGit(t, dir, "branch", "-m", "main", "trunk")
	mbGit(t, dir, "symbolic-ref", "refs/heads/main", "refs/heads/trunk")
	mbGit(t, dir, "update-ref", "refs/remotes/origin/master", m1) // a second, older later candidate
	res, err := DefaultBase(context.Background(), dir, Options{})
	rev2Want(t, res, err, l, "merge base with main")
}

// All candidates packed (none loose).
func TestZZRev2NearestPackedRefs(t *testing.T) {
	dir, m1, l := rev2Nearer(t)
	mbGit(t, dir, "update-ref", "refs/heads/master", m1)
	mbGit(t, dir, "pack-refs", "--all", "--prune")
	res, err := DefaultBase(context.Background(), dir, Options{})
	rev2Want(t, res, err, l, "merge base with main")
}

// A ref that points at an annotated tag of a commit (a remote-tracking ref
// fetched from a tag, say) is a candidate the rule already has: as the first
// candidate it is peeled (cand^{commit}) and used. As a later candidate it
// must count the same way, or which base wins depends on the order alone.
func TestZZRev2NearestRefAtTagObject(t *testing.T) {
	setup := func(t *testing.T) (string, string) {
		dir, _, l := rev2Nearer(t)
		mbGit(t, dir, "branch", "-D", "main")
		mbGit(t, dir, "tag", "-a", "-m", "t", "tl", l)
		mbGit(t, dir, "update-ref", "refs/remotes/origin/master", mbGit(t, dir, "rev-parse", "refs/tags/tl"))
		return dir, l
	}
	t.Run("as first candidate", func(t *testing.T) {
		dir, l := setup(t)
		mbGit(t, dir, "update-ref", "-d", "refs/remotes/origin/main")
		res, err := DefaultBase(context.Background(), dir, Options{})
		rev2Want(t, res, err, l, "merge base with origin/master")
	})
	t.Run("as later candidate", func(t *testing.T) {
		dir, l := setup(t) // origin/main at m1 stays first, older
		res, err := DefaultBase(context.Background(), dir, Options{})
		rev2Want(t, res, err, l, "merge base with origin/master")
	})
}

// rev2Wrap is a git that runs the real one, except that the subcommand sub
// runs action instead.
func rev2Wrap(t *testing.T, sub, action string) string {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	return fakeGit(t, `for a in "$@"; do if [ "$a" = "`+sub+`" ]; then `+action+`; fi; done
exec '`+real+`' "$@"`)
}

// Any failure in the nearest-base step but a cancel keeps the first
// candidate's merge base: the load never fails because of the step.
func TestZZRev2NearestFailureKeepsFirst(t *testing.T) {
	for _, c := range []struct{ name, action string }{
		{"cat-file exits 128", "echo boom >&2; exit 128"},
		{"cat-file prints garbage", "cat >/dev/null; echo 'not a line'; exit 0"},
		{"cat-file times out", "exec /bin/sleep 30"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir, m1, _ := rev2Nearer(t)
			limitScales(t, "git cat-file", func(limit time.Duration, mark string, held func(error) bool) {
				git := rev2Wrap(t, "cat-file", `: >"`+mark+`"; `+c.action)
				res, err := DefaultBase(context.Background(), dir, Options{Git: git, Timeout: limit})
				if held(err) {
					rev2Want(t, res, err, m1, "merge base with origin/main")
				}
			})
		})
	}
}

// A cancel during the step is a cancel: no base is invented from a half-done
// step, and the error says so.
func TestZZRev2NearestCancelMidStep(t *testing.T) {
	for _, at := range []string{"git cat-file", "git merge-base#2"} {
		t.Run(at, func(t *testing.T) {
			dir, _, _ := rev2Nearer(t)
			if _, err := DefaultBase(context.Background(), dir, Options{}); err != nil { // warm the version check
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var mu sync.Mutex
			seen := map[string]int{}
			res, err := DefaultBase(ctx, dir, Options{started: func(what string, _ int) {
				mu.Lock()
				defer mu.Unlock()
				seen[what]++
				key := what
				if seen[what] > 1 {
					key = what + "#" + string(rune('0'+seen[what]))
				}
				if key == at {
					cancel()
				}
			}})
			if err == nil {
				t.Fatalf("cancelled at %s, got a base %+v and no error", at, res)
			}
			if !errors.Is(err, context.Canceled) && ctx.Err() == nil {
				t.Fatalf("err %v is not a cancel", err)
			}
		})
	}
}

// With no later candidate there is nothing to look up: no git call is spent
// on the step (round 1 returned before any; one empty cat-file is a process
// per load, per caller of ResolveBase).
func TestZZRev2NearestNoLaterCandidateNoCall(t *testing.T) {
	dir, _ := mbInitRepo(t, "master") // master is the last candidate
	mbGit(t, dir, "switch", "-q", "-c", "feat")
	rev2Commit(t, dir, "feat")
	if _, err := DefaultBase(context.Background(), dir, Options{}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var calls []string
	res, err := DefaultBase(context.Background(), dir, Options{started: func(what string, _ int) {
		mu.Lock()
		calls = append(calls, what)
		mu.Unlock()
	}})
	if err != nil || res.Kind != BaseMergeBase {
		t.Fatalf("got %+v, %v", res, err)
	}
	for _, c := range calls {
		if c == "git cat-file" {
			t.Fatalf("a cat-file with nothing to look up: %s", strings.Join(calls, ", "))
		}
	}
}
