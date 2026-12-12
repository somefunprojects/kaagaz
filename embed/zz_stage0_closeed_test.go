package embed

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// flushMarksAtCleanup waits, when the test ends and before its TempDir is
// removed, for the writes a marks store made outside an Editor still has
// under way (reviewdoc writes behind; an Editor's Close waits for its own).
func flushMarksAtCleanup(t testing.TB, m reviewdoc.Store) {
	if b, ok := m.(reviewdoc.Behind); ok {
		t.Cleanup(func() { b.Flush(10 * time.Second) })
	}
}

// closeEd is Close for the Stage 0 reviewer tests (zz_rev_stage0,
// zz_hyd_marks_close, zz_hyd4_marks), written before editor retired it
// (71edf62f): R105 makes Close wait for input under way itself, so there is
// no transient error left to retry; the error is the caller's to judge.
func closeEd(ed *Editor) error { return ed.Close() }

// Done comes after Close's own writes into StateDir (embed DECISIONS) once
// Close's work is in them: a marks write slowed 500 ms, CloseWait 100 ms
// (it ends while Close's work flushes the marks, past the view and the
// Deliver): Done closes after the write, marks.json holds the mark,
// session.json is there, and nothing in StateDir changes after Done.
func TestStage0DoneAfterCloseWritesStateDir(t *testing.T) {
	for i := 0; i < 3; i++ {
		root, dir := stateRoot(t)
		r := newRig(t, Options{Root: root, StateDir: dir, CloseWait: 100 * time.Millisecond})
		r.open("a.go", Lines{})
		r.settle()
		canon, err := filepath.EvalSymlinks(dir)
		if err != nil {
			t.Fatal(err)
		}
		slow := func(p string) error {
			if filepath.Dir(p) == canon {
				time.Sleep(500 * time.Millisecond)
			}
			return nil
		}
		revStoreWriteHook.Store(&slow)
		if err := r.ed.marks.Put(reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{9}, Title: "pending"}); err != nil {
			t.Fatal(err)
		}
		t0 := time.Now()
		if err := r.ed.Close(); err != nil {
			t.Fatal(err)
		}
		select {
		case <-r.ed.Done():
		case <-time.After(10 * time.Second):
			t.Fatal("Done never closed")
		}
		el := time.Since(t0)
		revStoreWriteHook.Store(nil)
		snap := func() map[string]string {
			out := map[string]string{}
			ents, _ := os.ReadDir(dir)
			for _, e := range ents {
				if fi, err := e.Info(); err == nil {
					out[e.Name()] = fmt.Sprint(fi.Size(), fi.ModTime().UnixNano())
				}
			}
			return out
		}
		at := snap()
		if _, ok := at["session.json"]; !ok {
			t.Fatalf("run %d: session.json not written at Done (after %v): %v", i, el, at)
		}
		ms, err := reviewdoc.NewFileStore(filepath.Join(dir, "marks.json")).Marks("s")
		if err != nil || len(ms) != 1 {
			t.Fatalf("run %d: marks at Done (after %v) %v %v, want the pending mark", i, el, ms, err)
		}
		time.Sleep(150 * time.Millisecond)
		if later := snap(); !maps.Equal(at, later) {
			t.Fatalf("run %d: StateDir changed after Done (after %v):\n at %v\nlater %v", i, el, at, later)
		}
	}
}

// R105 (audit manager's condition on the gate above): Done never waits on
// the host's Deliver. With a Deliver that never returns and CloseWait 200
// ms, Done closes at about CloseWait, not CloseWait + releaseWait.
func TestStage0DoneNeverWaitsOnADeliver(t *testing.T) {
	loadbudget.Watch(t)
	root, dir := stateRoot(t)
	block := make(chan struct{})
	defer close(block)
	entered := make(chan struct{}, 1)
	r := newRig(t, Options{Root: root, StateDir: dir, CloseWait: 200 * time.Millisecond})
	r.h.answer = func(int, Batch) (Reach, error) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-block
		return HandedOver, nil
	}
	r.open("a.go", Lines{})
	r.comment("a.go", Lines{From: 4, To: 4}, "why")
	if err := r.ed.Send(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("Deliver never called")
	}
	t0 := time.Now()
	if err := r.ed.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-r.ed.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("Done never closed")
	}
	if el := time.Since(t0); el > loadbudget.Budget(200*time.Millisecond+releaseWait/2) {
		t.Fatalf("Done after %v with the Deliver hung: it waited on the host (R105), CloseWait 200ms", el)
	}
}
