// Promise 3: Per file in StateDir, nothing of an older editor lands after
// anything a newer editor wrote or read; reads and writes go through the
// owner's folder handle (os.Root), so a deleted-and-remade folder at the same
// path is isolated from any editor registered on the deleted folder.
package embed

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// TestZZNeon8OldEditorReadsRemadeFolderSessionAndMarks checks Promise 3 when
// E2 registers on StateDir D1 while E1's session.json write is still under way
// past Done, and the host then removes D1 and remakes D2 at the same path for
// E3. When E1's write finishes and E2's loadState runs on D1's owner queue,
// openState reads session.json by path (gitobj.ReadRegular) instead of through
// D1's os.Root, leaking D2's session.json into E2 (and racing E3 outside D2's
// owner queue). If D1's os.Root.OpenRoot(".") also fails on the removed folder,
// openMarksIn falls back to OpenResolvedFileStore by path, letting E2 write
// marks straight into D2.
func TestZZNeon8OldEditorReadsRemadeFolderSessionAndMarks(t *testing.T) {
	t.Skip("manager ruling 2026-11-27 (front): known-open — StateDir deleted and remade at the same path while an editor lives")
	root, dir := stateRoot(t)
	r1 := newRig(t, Options{Root: root, StateDir: dir, CloseWait: 50 * time.Millisecond})
	r1.open("a.go", Lines{})
	r1.settle()

	entered, release := park(t, r1.ed.state.dir, "session.json")
	closeOK(t, r1.ed)
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("premise: E1 session.json write never reached finalStep")
	}
	waitDone(t, r1.ed)

	// E2 registers on D1's owner while E1's write is parked (New returns at
	// once with errNotYet and waits off the host thread for E1's write).
	r2 := newRig(t, Options{Root: root, StateDir: dir, CloseWait: 50 * time.Millisecond})

	// Host deletes D1 and remakes a fresh folder D2 at the same path.
	if err := os.RemoveAll(dir); err != nil {
		t.Fatalf("RemoveAll: %v", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	// E3 owns the remade folder D2 and writes b.go + a D2 mark.
	r3 := newRig(t, Options{Root: root, StateDir: dir, CloseWait: 50 * time.Millisecond})
	r3.open("b.go", Lines{})
	r3.settle()
	m3 := reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{0x33}, Title: "d2-mark"}
	if err := r3.ed.marks.Put(m3); err != nil {
		t.Fatal(err)
	}
	closeOK(t, r3.ed)
	waitDone(t, r3.ed)
	if err := r3.ed.Err(); err != nil {
		t.Fatalf("E3 Err() = %v", err)
	}

	// Unpark E1's write in D1; E2 now runs loadState on D1's owner queue.
	release()
	select {
	case <-r2.ed.ready:
	case <-time.After(10 * time.Second):
		t.Fatal("E2 never became ready after E1's write finished")
	}

	// E2 belonged to deleted folder D1: it must NOT have read D2's session.json
	// ("b.go") by path.
	if slices.Contains(r2.ed.reserve, "b.go") {
		t.Errorf("Promise 3: E2 (registered on deleted D1) read remade folder D2's session.json by path: reserve=%v", r2.ed.reserve)
	}

	// E2 must also NOT write marks into remade folder D2.
	m2 := reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{0x22}, Title: "leaked-from-d1-e2"}
	if err := r2.ed.marks.Put(m2); err != nil {
		t.Fatal(err)
	}
	closeOK(t, r2.ed)
	waitDone(t, r2.ed)

	marksPath := filepath.Join(dir, "marks.json")
	ms, err := reviewdoc.NewFileStore(marksPath).Marks("s")
	if err != nil {
		t.Fatalf("reading D2 marks.json: %v", err)
	}
	for _, m := range ms {
		if m.Content == m2.Content {
			t.Errorf("Promise 3: E2 (registered on deleted D1) wrote mark %q into remade folder D2", m.Title)
		}
	}
}
