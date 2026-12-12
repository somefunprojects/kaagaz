package embed

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// stuckReadStore is a store whose calls on one file (its reads, or with
// watch its Watch) wait for release, whatever their context says (a disk
// that does not answer).
type stuckReadStore struct {
	filestore.Store
	name    string
	watch   bool
	entered chan struct{}
	once    sync.Once
	release chan struct{}
}

func (s *stuckReadStore) hold(name string, watch bool) {
	if name != s.name || watch != s.watch {
		return
	}
	s.once.Do(func() { close(s.entered) })
	<-s.release
}

func (s *stuckReadStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	s.hold(name, false)
	return s.Store.Read(ctx, name)
}

func (s *stuckReadStore) Stat(ctx context.Context, name string) (filestore.Identity, error) {
	s.hold(name, false)
	return s.Store.Stat(ctx, name)
}

func (s *stuckReadStore) Watch(name string, fn func(filestore.Identity)) (func(), error) {
	s.hold(name, true)
	return s.Store.Watch(name, fn)
}

// TestDoneBoundWhenClosesWorkIsStuck: Close's work is stuck past Done's
// bound (CloseWait + releaseWait) on a store that does not answer. Done
// closes all the same; Err names each of Close's own writes into StateDir
// not done: session.json and the comments journal's close (ErrNotKept),
// the review marks (ErrMarksNotWritten); and once the store answers, Close's
// work writes neither the session nor the journal into StateDir: Done said
// it was final. A mark queued in the shared marks writer may still land
// (embed DECISIONS: Err said so), so marks.json is not watched.
//
//   - after the session: an Open's read does not answer. Close's work does
//     not wait for it (R105, a host Store: teardownWait): session.json and
//     the journal land, StateDir is let go by Done, Err names the read
//     still out (ErrNotKept: what it was keeping may not be kept), and its
//     late answer writes nothing into StateDir;
//   - before the session: the first file's Watch does not answer, and a
//     mark's write does not answer either. The workspace is made with no
//     file (mailbox #1), so the Watch is a read's like any Open's (a
//     loader's, which Close does not wait for and whose late answer writes
//     nothing): session.json and the journal land; Err names the marks
//     alone. (Before, the first file made the workspace under a lock Close's
//     work took, and session.json and the journal waited behind it.)
func TestDoneBoundWhenClosesWorkIsStuck(t *testing.T) {
	for _, tc := range []struct {
		name          string
		watch, mark   bool
		session, jour bool // Err names session.json, the journal
		notKept       bool // Err is ErrNotKept
		out           bool // a Store call still out at Done: Err names it, StateDir let go
	}{
		{name: "after the session", out: true, notKept: true},
		{name: "before the session", watch: true, mark: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "state")
			release := make(chan struct{})
			var once sync.Once
			let := func() { once.Do(func() { close(release) }) }
			st := &stuckReadStore{Store: newMemStore(map[string]string{"/ws/a.go": "package a\n"}), name: "/ws/a.go",
				watch: tc.watch, entered: make(chan struct{}), release: release}
			m := &fakeMaker{}
			ed, err := newEditor(Options{Root: "/ws", Store: st, StateDir: dir, CloseWait: 50 * time.Millisecond}, m.make)
			if err != nil {
				t.Fatal(err)
			}
			marksPath := filepath.Join(ed.state.dir, "marks.json")
			if tc.mark {
				h := func(p string) error {
					if filepath.Clean(p) == filepath.Clean(marksPath) {
						<-release
					}
					return nil
				}
				revStoreWriteHook.Store(&h)
			}
			defer func() {
				let()
				<-ed.Done()
				if tc.mark {
					revStoreWriteHook.Store(nil)
					reviewdoc.NewFileStore(marksPath).Flush(10 * time.Second)
				}
			}()
			if err := ed.Attach(1); err != nil {
				t.Fatal(err)
			}
			if err := ed.Open("a.go", Lines{}); err != nil {
				t.Fatal(err)
			}
			select {
			case <-st.entered:
			case <-time.After(5 * time.Second):
				t.Fatal("premise: the store's call on a.go never began")
			}
			if tc.mark {
				<-ed.ready // the marks store is set
				if err := ed.marks.Put(reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{0x42}, Title: "stuck"}); err != nil {
					t.Fatal(err)
				}
			}
			ed.CloseDiscard()
			select {
			case <-ed.Done():
			case <-time.After(10 * time.Second):
				t.Fatal("Done never closed while Close's work was stuck on the store")
			}
			at := snapTree(t, dir, "marks.json")
			err = ed.Err()
			says := func(s string) bool { return err != nil && strings.Contains(err.Error(), s) }
			if tc.out {
				select {
				case <-ed.released:
				default:
					t.Error("StateDir not let go at Done")
				}
				if !says("host's Store") {
					t.Errorf("Err does not name the Store call still out (Err = %v)", err)
				}
			}
			if errors.Is(err, ErrNotKept) != tc.notKept {
				t.Errorf("Err is ErrNotKept: %v, want %v (Err = %v)", errors.Is(err, ErrNotKept), tc.notKept, err)
			}
			if says("session.json") != tc.session {
				t.Errorf("Err names session.json: %v, want %v (Err = %v)", says("session.json"), tc.session, err)
			}
			if says("journal") != tc.jour {
				t.Errorf("Err names the comments journal: %v, want %v (Err = %v)", says("journal"), tc.jour, err)
			}
			if errors.Is(err, ErrMarksNotWritten) != tc.mark {
				t.Errorf("Err is ErrMarksNotWritten: %v, want %v (Err = %v)", errors.Is(err, ErrMarksNotWritten), tc.mark, err)
			}
			let() // the store (and the marks' disk) answer: Close's work goes on
			deadline := time.Now().Add(1500 * time.Millisecond)
			for time.Now().Before(deadline) {
				if now := snapTree(t, dir, "marks.json"); now != at {
					t.Fatalf("StateDir changed after Done:\nat Done:\n%s\nlater:\n%s", at, now)
				}
				time.Sleep(20 * time.Millisecond)
			}
		})
	}
}

// snapTree is every file under dir with its size and modification time,
// but those named in skip.
func snapTree(t *testing.T, dir string, skip ...string) string {
	t.Helper()
	var b strings.Builder
	// a skipped file's writer writes through a temp file beside it
	// (reviewdoc's marks: marks.json.tmp…), which is the same write: before,
	// a mark queued before Done landing after it (R111: the marks writer is
	// not fenced) failed "StateDir changed after Done", 6 in 30 on editor
	skipped := func(name string) bool {
		return slices.ContainsFunc(skip, func(s string) bool { return name == s || strings.HasPrefix(name, s+".tmp") })
	}
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || skipped(d.Name()) {
			return nil
		}
		if fi, err := d.Info(); err == nil && !d.IsDir() {
			fmt.Fprintf(&b, "%s %d %d\n", p, fi.Size(), fi.ModTime().UnixNano())
		}
		return nil
	})
	return b.String()
}
