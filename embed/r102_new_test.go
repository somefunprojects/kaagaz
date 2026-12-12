package embed

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/diskguard"
)

// TestR102NewListsNoDirectory: the host calls New on its UI thread. The
// root's and StateDir's spellings as the disk lists them (every directory
// above each is listed: a wide temp or home directory made New 41-60 ms)
// are found off it. New itself touches StateDir's own few files, the lock,
// the repository's HEAD and the comments journal named by the root's
// spelling with its links followed (no listing), so State counts the
// drafts the moment New returns. The workspace still gets the disk's
// spelling of the root.
func TestR102NewListsNoDirectory(t *testing.T) {
	if !diskguard.Armed() {
		t.Skip("the guard is armed in TestMain")
	}
	root := localRoot(t)
	state := filepath.Join(t.TempDir(), "state")
	r0 := newRig(t, Options{Root: root, StateDir: state})
	r0.comment("a.go", Lines{From: 3, To: 3}, "kept")
	r0.closeNow()

	diskguard.Take() // what came before: no UI mark is open between tests
	const mark = "New (TestR102NewListsNoDirectory)"
	var ed *Editor
	var err error
	fm := &fakeMaker{}
	h := &host{t: t}
	done := diskguard.UI(mark)
	diskguard.Allow(func() { // seen here, not a failure of the run
		ed, err = newEditor(Options{Root: root, StateDir: state, Deliver: h.deliver, OnEvent: h.onEvent}, fm.make)
	})
	done()
	hits := diskguard.Take()
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{t: t, ed: ed, h: h, m: fm}
	t.Cleanup(func() {
		r95Close(ed)
		<-ed.Done()
	})
	stateReal, err := filepath.EvalSymlinks(state) // New uses StateDir as the disk resolves it
	if err != nil {
		t.Fatal(err)
	}
	inState := func(p string) bool {
		return strings.HasPrefix(p, state+string(filepath.Separator)) || strings.HasPrefix(p, stateReal+string(filepath.Separator))
	}
	for _, hit := range hits {
		switch {
		case hit.In != mark:
			t.Errorf("a disk call under another mark: %s %s inside %s\n%s", hit.Op, hit.Path, hit.In, hit.Stack)
		case hit.Op == "readdir" || hit.Op == "walk" || hit.Op == "evalsymlinks":
			t.Errorf("New lists on the host's thread: %s %s\n%s", hit.Op, hit.Path, hit.Stack)
		case hit.Op == "glob" && !inState(hit.Path):
			t.Errorf("New globs outside StateDir: %s", hit.Path)
		}
	}
	if d := ed.State().Drafts; d != 1 {
		t.Errorf("State().Drafts %d the moment New returned, want 1 (the journal's)", d)
	}
	if err := ed.Attach(1); err != nil {
		t.Fatal(err)
	}
	r.sf = fm.last()
	select {
	case <-ed.ready: // loadBook: the root's spelling as the disk lists it
	case <-time.After(20 * time.Second):
		t.Fatal("not ready in 20 s")
	}
	want, err := comments.Canonical(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := ed.realRoot(); got != want {
		t.Fatalf("the workspace's root %q, want the disk's spelling %q", got, want)
	}
	r.open(filepath.Join(want, "a.go"), Lines{}) // by the disk's spelling
	r.open(filepath.Join(root, "b.go"), Lines{}) // by the host's
}
