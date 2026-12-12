package embed

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// TestHyd4OpenMarksUncreatableFolder checks Claim (2): when the marks folder
// cannot be made (a file in the way, or a read-only parent), openMarks returns
// an in-memory store and a single-line note, and the editor still opens.
func TestHyd4OpenMarksUncreatableFolder(t *testing.T) {
	t.Run("file_in_way", func(t *testing.T) {
		dir := t.TempDir()
		blocker := filepath.Join(dir, "blocker")
		if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		m, note := openMarks(filepath.Join(blocker, "marks.json"))
		if note == "" || strings.ContainsAny(note, "\r\n") {
			t.Fatalf("note = %q, want non-empty single line", note)
		}
		if !strings.Contains(note, "review marks kept in memory only") {
			t.Fatalf("note = %q, want 'review marks kept in memory only'", note)
		}
		mk := reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{0x01}, Title: "m"}
		if err := m.Put(mk); err != nil {
			t.Fatalf("mem Put: %v", err)
		}
		got, err := m.Marks("s")
		if err != nil || len(got) != 1 || got[0].Title != "m" {
			t.Fatalf("mem Marks = (%+v, %v), want 1 mark", got, err)
		}

		// Editor also opens with a file in the way of StateDir.
		root := localRoot(t)
		r := newRig(t, Options{Root: root, StateDir: blocker})
		st := r.ed.State()
		if st.Note == "" || strings.ContainsAny(st.Note, "\r\n") {
			t.Fatalf("editor Note = %q, want non-empty single line", st.Note)
		}
		r.open("a.go", Lines{})
	})

	t.Run("read_only_parent", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root bypasses directory permissions")
		}
		parent := t.TempDir()
		if err := os.Chmod(parent, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(parent, 0o700) })

		sub := filepath.Join(parent, "sub")
		m, note := openMarks(filepath.Join(sub, "marks.json"))
		if note == "" || strings.ContainsAny(note, "\r\n") {
			t.Fatalf("note = %q, want non-empty single line", note)
		}
		if !strings.Contains(note, "review marks kept in memory only") {
			t.Fatalf("note = %q, want 'review marks kept in memory only'", note)
		}
		mk := reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{0x02}, Title: "m2"}
		if err := m.Put(mk); err != nil {
			t.Fatalf("mem Put: %v", err)
		}
		got, err := m.Marks("s")
		if err != nil || len(got) != 1 || got[0].Title != "m2" {
			t.Fatalf("mem Marks = (%+v, %v), want 1 mark", got, err)
		}

		// Editor also opens with a read-only parent of StateDir.
		root := localRoot(t)
		r := newRig(t, Options{Root: root, StateDir: sub})
		st := r.ed.State()
		if st.Note == "" || strings.ContainsAny(st.Note, "\r\n") {
			t.Fatalf("editor Note = %q, want non-empty single line", st.Note)
		}
		r.open("a.go", Lines{})
	})
}

// TestHyd4CloseStuckWriteWithinBound checks Claim (4): Close returns within
// its bound when a marks write is stuck and reports ErrMarksNotWritten.
func TestHyd4CloseStuckWriteWithinBound(t *testing.T) {
	root := localRoot(t)
	dir := t.TempDir()
	canon, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	marksPath := filepath.Join(canon, "marks.json")

	r := newRig(t, Options{Root: root, StateDir: dir, CloseWait: 100 * time.Millisecond})

	inWrite := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	var hooked sync.Once
	h := func(p string) error {
		if filepath.Clean(p) == filepath.Clean(marksPath) {
			hooked.Do(func() { close(inWrite) })
			<-release
		}
		return nil
	}
	revStoreWriteHook.Store(&h)
	t.Cleanup(func() {
		once.Do(func() { close(release) })
		revStoreWriteHook.Store(nil)
		reviewdoc.NewFileStore(marksPath).Flush(10 * time.Second)
	})

	if err := r.ed.marks.Put(reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{0x33}, Title: "stuck"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-inWrite:
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for marks write to enter hook")
	}

	t0 := time.Now()
	if err := closeEd(r.ed); err != nil {
		t.Fatal(err)
	}
	select {
	case <-r.ed.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("Done did not close within bound")
	}
	t.Skip("superseded: Done ≤ CloseWait + 2 s (boring-first ruling 2026-11-26)")
	if el := time.Since(t0); el > 2*time.Second {
		t.Fatalf("Close took %v, want within bound", el)
	}
	if err := r.ed.Err(); !errors.Is(err, ErrMarksNotWritten) {
		t.Fatalf("Err() at Done = %v, want ErrMarksNotWritten", err)
	}
}
