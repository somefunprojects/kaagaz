package embed

// Review of fl12-a: uses Editor.base, so it is not in zz_rev12a_base_test.go
// (which also builds at 4decee0).

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// BIG. `git branch -m` deletes the old ref, creates the new one and only then
// repoints HEAD: for about 5 ms HEAD names no branch. A harness that renames
// the agent's branch as it opens the editor gets the empty tree for the
// Editor's whole life: every file is new and the agent's deletions are gone
// from the review. cmd-R cannot cure it.
func TestZZRev12aBranchRenameIsNotUnborn(t *testing.T) {
	repo := rev12aRepo(t)
	wt := filepath.Join(t.TempDir(), "agent")
	rev12aGit(t, repo, "worktree", "add", "-q", "-b", "t3/new-thread", wt)
	head := rev12aGit(t, wt, "rev-parse", "HEAD")
	for i := range 40 {
		to := []string{"t3/review-item-a", "t3/new-thread"}[i%2]
		done := make(chan error, 1)
		go func() {
			_, err := rev12aTry(wt, "branch", "-M", to)
			done <- err
		}()
		var eds []*Editor
		var rigs []*rig
		for running := true; running; {
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
				running = false
			default:
				rr := &rig{t: t, h: &host{t: t}, m: &fakeMaker{}}
				ed, err := newEditor(Options{Root: wt, Deliver: rr.h.deliver, OnEvent: rr.h.onEvent}, rr.m.make)
				if err != nil {
					t.Fatal(err)
				}
				rr.ed = ed
				eds, rigs = append(eds, ed), append(rigs, rr)
				time.Sleep(500 * time.Microsecond)
			}
		}
		var caught *Editor
		var r *rig
		for j, ed := range eds {
			if caught == nil && strings.HasPrefix(ed.base, rev12aEmptyTree) {
				caught, r = ed, rigs[j]
				continue
			}
			closeOK(t, ed)
			<-ed.Done()
		}
		if caught == nil {
			continue
		}
		defer func() { caught.Close(); <-caught.Done() }()
		// the rename is over and the agent deletes a file
		rev12aGit(t, wt, "rm", "-q", "doomed.go")
		rev12aGit(t, wt, "commit", "-q", "-m", "delete")
		if err := caught.Attach(1); err != nil {
			t.Fatal(err)
		}
		r.sf = r.m.last()
		r.open("a.go", Lines{})
		s := rev12aText(r)
		t.Fatalf("rename %d: HEAD was commit %.12s before and after, the Editor's base is the empty tree (doomed.go listed: %v):\n%s",
			i, head, strings.Contains(s, "] doomed.go  deleted"), rev12aFirst(s))
	}
}
