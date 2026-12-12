package reviewdoc

// Reviewer's attacks on Stage 0 (a mark settles only its items; the marks
// store is written behind): equivalence with a full build under what the
// builder's own suite does not mix in (a FileStore with a slow writer,
// SetOptions to a lens or a collapse and back, ReloadWith with facts,
// reloads running concurrently with marks), and the disk afterwards.

import (
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
)

// revSlowWriter makes every write of path sleep up to max (a slow disk).
func revSlowWriter(t *testing.T, path string, seed int64, max time.Duration) {
	t.Helper()
	var mu sync.Mutex
	r := rand.New(rand.NewSource(seed))
	onWriteErr(t, path, func() error {
		mu.Lock()
		d := time.Duration(r.Int63n(int64(max)))
		mu.Unlock()
		time.Sleep(d)
		return nil
	})
}

// fromDisk is the full build of l and o from what the file at path holds
// (a fresh process reading it: no writer's queue).
func fromDisk(t *testing.T, path string, l *ledger.Ledger, o Options) *Doc {
	t.Helper()
	all, err := (&FileStore{path: path}).read()
	if err != nil {
		t.Fatal(err)
	}
	d, err := Build(l, all, o)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestZZRevStage0EquivFileStoreOptionsFacts(t *testing.T) {
	seeds := 12
	for seed := int64(1); seed <= int64(seeds); seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			r := rand.New(rand.NewSource(seed * 104729))
			broken := seed%4 == 0
			ls := []*ledger.Ledger{equivScene(t, seed, 0, broken), equivScene(t, seed, 1, broken), equivScene(t, seed, 2, broken)}
			path := filepath.Join(t.TempDir(), "marks.json")
			revSlowWriter(t, path, seed, 3*time.Millisecond)
			st := NewFileStore(path)
			t.Cleanup(func() { st.Flush(10 * time.Second) })
			facts := &wsfacts.Facts{IndexKnown: true, Branch: "main"}
			lens := func(in []*Item) []*Item { slices.Reverse(in); return in }
			collapse := func(it *Item) bool { return it.Content[0]%3 == 0 }
			opts := []Options{{}, {Task: "t"}, {Lens: lens}, {Collapse: collapse}, {Lens: lens, Collapse: collapse}}
			s, err := Open(st, ls[0], opts[0])
			if err != nil {
				t.Fatal(err)
			}
			clock := time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)
			s.now = func() time.Time { clock = clock.Add(time.Second); return clock }
			cur := 0
			for step := 0; step < 60; step++ {
				d := s.Doc()
				it := d.Items[r.Intn(len(d.Items))]
				var what string
				switch k := r.Intn(14); {
				case k < 4:
					what, _ = "mark", s.Mark(it.Content)
				case k < 6:
					what, _ = "unread", s.Mark(it.Content)
				case k < 8:
					what, _ = "unmark", s.Unmark(it.Content)
				case k < 9:
					what = "dismiss"
					for _, m := range d.Marks {
						if it2, ok := d.Item(m.Content); !ok || it2.Mark == nil {
							s.Dismiss(m.Content)
							break
						}
					}
				case k < 10:
					var bulk []ContentID
					for _, x := range d.Items {
						if r.Intn(3) == 0 {
							bulk = append(bulk, x.Content)
						}
					}
					what = fmt.Sprintf("bulk of %d", len(bulk))
					s.MarkAll(bulk)
				case k < 11:
					o := opts[r.Intn(len(opts))]
					s.mu.Lock()
					o.Facts = s.opt.Facts
					s.mu.Unlock()
					what = "options"
					if err := s.SetOptions(o); err != nil {
						t.Fatal(err)
					}
				case k < 12:
					cur = r.Intn(len(ls))
					f := facts
					if r.Intn(2) == 0 {
						f = nil
					}
					what = "reloadwith"
					if err := s.ReloadWith(ls[cur], f); err != nil {
						t.Fatal(err)
					}
				default:
					// a reload running while marks are made
					cur = r.Intn(len(ls))
					what = "concurrent reload"
					done := make(chan error, 1)
					go func(l *ledger.Ledger) { done <- s.Reload(l) }(ls[cur])
					for j := 0; j < 5; j++ {
						dd := s.Doc()
						x := dd.Items[r.Intn(len(dd.Items))]
						switch r.Intn(3) {
						case 0:
							s.Mark(x.Content)
						case 1:
							s.Mark(x.Content)
						default:
							s.Unmark(x.Content)
						}
					}
					if err := <-done; err != nil {
						t.Fatal(err)
					}
				}
				equalDocs(t, fmt.Sprintf("step %d (%s)", step, what), s.Doc(), fullOf(t, s, st))
			}
			if err := st.Flush(10 * time.Second); err != nil {
				t.Fatal(err)
			}
			s.mu.Lock()
			l, o := s.l, s.opt
			s.mu.Unlock()
			equalDocs(t, "the file, read by a fresh process", s.Doc(), fromDisk(t, path, l, o))
		})
	}
}

// Quit right after a mark: Flush (Close) returns only when the mark is in
// the file, even when the write was already under way with an older set.
func TestZZRevStage0QuitRightAfterAMark(t *testing.T) {
	path := filepath.Join(t.TempDir(), "marks.json")
	revSlowWriter(t, path, 3, 20*time.Millisecond)
	s, st := behindSession(t, path, 12)
	d := s.Doc()
	for i, it := range d.Items {
		s.Mark(it.Content)
		if i == len(d.Items)/2 {
			time.Sleep(5 * time.Millisecond) // a write under way with the first half
		}
	}
	last := d.Items[len(d.Items)-1].Content
	s.Unmark(last)
	if err := st.Flush(FlushWait); err != nil {
		t.Fatal(err)
	}
	got := fileMarks(t, path, d.Scope)
	if len(got) != len(d.Items)-1 {
		t.Fatalf("the file holds %d marks after Flush, want %d", len(got), len(d.Items)-1)
	}
	if _, ok := got[last]; ok {
		t.Fatal("the unmark made just before quitting is not in the file")
	}
}

// The state directory deleted under the editor: the write fails, said
// once; the marks stay in the session; once the directory is back, Flush
// (Close) writes those made since, in order.
func TestZZRevStage0DirectoryDeletedUnderIt(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "marks.json")
	s, st := behindSession(t, path, 13)
	d := s.Doc()
	s.Mark(d.Items[0].Content)
	if err := st.Flush(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	s.Mark(d.Items[1].Content)
	err := st.Flush(5 * time.Second)
	if !errors.Is(err, ErrMarksNotWritten) {
		t.Fatalf("Flush with the directory gone = %v, want ErrMarksNotWritten", err)
	}
	if f := st.Failure(); f == nil {
		t.Fatal("the failure is not said")
	}
	if f := st.Failure(); f != nil {
		t.Fatalf("the failure is said twice: %v", f)
	}
	s.Mark(d.Items[2].Content)
	if it, _ := s.Doc().Item(d.Items[1].Content); !(it.State == Reviewed) {
		t.Fatal("the mark made while the directory was gone is not in the session")
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := st.Flush(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	// mark 0 was in the file the directory took with it: a write merges
	// with what is there (as before Stage 0), so only 1 and 2 come back
	got := fileMarks(t, path, d.Scope)
	for i := 1; i < 3; i++ {
		if _, ok := got[d.Items[i].Content]; !ok {
			t.Fatalf("mark %d is not in the file once the directory is back (file: %d marks)", i, len(got))
		}
	}
}

// A failed write leaves no temporary file behind (a full disk: the write
// itself fails after the temporary file is made).
func TestZZRevStage0NoTempFilesLeft(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "marks.json")
	s, st := behindSession(t, path, 14)
	d := s.Doc()
	for _, it := range d.Items {
		s.Mark(it.Content)
	}
	if err := st.Flush(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	s.Unmark(d.Items[0].Content)
	if err := st.Flush(2 * time.Second); !errors.Is(err, ErrMarksNotWritten) {
		t.Fatalf("Flush on a read-only directory = %v", err)
	}
	os.Chmod(dir, 0o700)
	if err := st.Flush(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	ents, _ := os.ReadDir(dir)
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	if len(names) != 1 {
		t.Fatalf("the state directory holds %v, want only marks.json", names)
	}
}
