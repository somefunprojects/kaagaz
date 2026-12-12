package reviewdoc

// Stage 0, promises 3 and 4: the marks store is written behind the person's
// marks. A mark touches no disk on the UI thread; the file always holds a
// prefix of the changes made, in order; a slow disk does not hold Flush
// (Close) past its bound, and says what is not written; a failed write is
// said once and the mark stays; a file another process replaced is merged
// with, a corrupt one never overwritten.

import (
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
)

// onWrite sets the writer's hook for writes of path (others pass) until
// the test ends.
func onWrite(t *testing.T, path string, fn func()) {
	t.Helper()
	onWriteErr(t, path, func() error { fn(); return nil })
}

// onWriteErr is onWrite with fn's error the write's (a full disk).
func onWriteErr(t *testing.T, path string, fn func() error) {
	t.Helper()
	h := func(p string) error {
		if p == path {
			return fn()
		}
		return nil
	}
	storeWriteHook.Store(&h)
	t.Cleanup(func() { storeWriteHook.Store(nil) })
}

// fileMarks is what the file at path holds, read as another process would:
// content id → unread, for scope.
func fileMarks(t *testing.T, path, scope string) map[ContentID]bool {
	t.Helper()
	all, err := (&FileStore{path: path}).read()
	if err != nil {
		t.Fatal(err)
	}
	out := map[ContentID]bool{}
	for _, m := range all {
		if m.Scope == scope {
			out[m.Content] = m.Title == "u"
		}
	}
	return out
}

// zzBit is the 1-bit payload these tests write in a mark's Title (R115: it
// was Mark.Unread, which is gone): "u" for true.
func zzBit(b bool) string {
	if b {
		return "u"
	}
	return ""
}

func sameSet(a, b map[ContentID]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}

func behindSession(t *testing.T, path string, seed int64) (*Session, *FileStore) {
	t.Helper()
	st := NewFileStore(path)
	s, err := Open(st, equivScene(t, seed, 1, false), Options{})
	if err != nil {
		t.Fatal(err)
	}
	return s, st
}

func TestZZStoreBehindAMarkTouchesNoDiskOnTheUIThread(t *testing.T) {
	path := filepath.Join(canonTemp(t), "marks.json")
	// a lapsed mark to dismiss: made on variant 0, its item changed in 1
	s0, st0 := behindSession(t, path, 4)
	_ = s0
	l0 := equivScene(t, 4, 0, false)
	if err := s0.Reload(l0); err != nil {
		t.Fatal(err)
	}
	for _, it := range s0.Doc().Items {
		s0.Mark(it.Content)
	}
	if err := st0.Flush(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	s, st := behindSession(t, path, 4)
	d := s.Doc()
	var lapsed *Mark
	for i := range d.Marks {
		if !d.fr.applies(&d.Marks[i]) {
			lapsed = &d.Marks[i]
		}
	}
	if lapsed == nil {
		t.Fatal("premise: a lapsed mark")
	}
	diskguard.Arm(nil)
	diskguard.Take()
	done := diskguard.UI("Event")
	it := d.Items[0]
	s.Unmark(it.Content)
	s.Mark(it.Content)
	s.Unmark(it.Content)
	s.Mark(it.Content)
	var bulk []ContentID
	for _, x := range d.Items {
		bulk = append(bulk, x.Content)
	}
	s.MarkAll(bulk)
	if err := s.Dismiss(lapsed.Content); err != nil {
		t.Fatal(err)
	}
	_ = s.Doc().Progress()
	_ = st.Failure()
	done()
	hits := diskguard.Take()
	for _, h := range hits {
		if strings.HasPrefix(h.Path, filepath.Dir(path)) {
			t.Fatalf("a mark made a file system call on the UI thread: %s %s (allowed %v)", h.Op, h.Path, h.Allowed)
		}
	}
	if err := st.Flush(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	want := map[ContentID]bool{}
	for _, m := range s.Doc().Marks {
		want[m.Content] = m.Title == "u"
	}
	if got := fileMarks(t, path, d.Scope); !sameSet(got, want) {
		t.Fatalf("file holds %d marks, the session %d", len(got), len(want))
	}
}

// A disk that takes 2 s per write while he marks 100 times, then closes:
// Flush returns at its bound saying how many changes are not written, the
// file holds a prefix (here: none of them), and the writer finishes them
// once the disk answers.
func TestZZStoreBehindSlowDiskBoundsClose(t *testing.T) {
	path := filepath.Join(canonTemp(t), "marks.json")
	s, st := behindSession(t, path, 6)
	d := s.Doc()
	onWrite(t, path, func() { time.Sleep(2 * time.Second) })
	t0 := time.Now()
	for i := 0; i < 100; i++ {
		it := d.Items[i%len(d.Items)]
		if i%3 == 2 {
			s.Unmark(it.Content)
		} else {
			s.Mark(it.Content)
		}
	}
	if el := time.Since(t0); el > time.Second {
		t.Fatalf("100 marks took %v on a slow disk", el)
	}
	t1 := time.Now()
	err := st.Flush(300 * time.Millisecond)
	el := time.Since(t1)
	if !errors.Is(err, ErrMarksNotWritten) || !strings.Contains(err.Error(), "changes not in marks.json after") || el > time.Second {
		t.Fatalf("Flush on a stuck disk: %v after %v", err, el)
	}
	t.Logf("the line: %v", err)
	if got := fileMarks(t, path, d.Scope); len(got) != 0 {
		t.Fatalf("mid-write the file holds %d marks: not a prefix of the changes made (none written yet)", len(got))
	}
	if err := st.Flush(20 * time.Second); err != nil {
		t.Fatal(err)
	}
	want := map[ContentID]bool{}
	for _, m := range s.Doc().Marks {
		want[m.Content] = m.Title == "u"
	}
	if got := fileMarks(t, path, d.Scope); !sameSet(got, want) {
		t.Fatalf("after the disk answered the file holds %d marks, the session %d", len(got), len(want))
	}
}

// Every write's file is the state after some prefix of the changes, the
// prefixes growing; the last write's is all of them.
func TestZZStoreBehindTheFileIsAlwaysAPrefix(t *testing.T) {
	path := filepath.Join(canonTemp(t), "marks.json")
	st := NewFileStore(path)
	r := rand.New(rand.NewSource(1))
	var mu sync.Mutex
	var states []map[ContentID]bool
	cur := map[ContentID]bool{}
	last, bad := 0, ""
	onWrite(t, path, func() {
		got := fileMarks(t, path, "s")
		mu.Lock()
		defer mu.Unlock()
		for k := last; k < len(states); k++ {
			if sameSet(got, states[k]) {
				last = k
				return
			}
		}
		if bad == "" {
			bad = fmt.Sprintf("the file holds %d marks: no prefix from %d of %d changes", len(got), last, len(states))
		}
		time.Sleep(time.Duration(r.Intn(3)) * time.Millisecond)
	})
	mu.Lock()
	states = append(states, map[ContentID]bool{})
	mu.Unlock()
	for i := 0; i < 400; i++ {
		c := ContentID{byte(i % 13)}
		mu.Lock()
		if i%4 == 3 {
			st.Delete("s", c)
			delete(cur, c)
		} else {
			u := i%3 == 0
			st.Put(Mark{Scope: "s", Content: c, Title: zzBit(u)})
			cur[c] = u
		}
		snap := map[ContentID]bool{}
		for k, v := range cur {
			snap[k] = v
		}
		states = append(states, snap)
		mu.Unlock()
		// the premise (several writes, of more than the first change),
		// whatever the writer's speed: every 50 changes the marks wait
		// till the file holds them all, so the writes after see it
		if i%50 == 49 {
			deadline := time.Now().Add(10 * time.Second)
			for !sameSet(fileMarks(t, path, "s"), snap) {
				if time.Now().After(deadline) {
					t.Fatalf("premise: the writer did not write the first %d changes within 10 s", i+1)
				}
				time.Sleep(time.Millisecond)
			}
		}
	}
	if err := st.Flush(20 * time.Second); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if bad != "" {
		t.Fatal(bad)
	}
	if last < 2 {
		t.Fatalf("premise: several writes (the last seen at change %d of %d)", last, len(states))
	}
	t.Logf("writes saw prefixes up to change %d of %d", last, len(states)-1)
	if got := fileMarks(t, path, "s"); !sameSet(got, cur) {
		t.Fatalf("after Flush the file holds %d marks, want the last state's %d", len(got), len(cur))
	}
}

// Mark and unmark one item fast, 1001 times: the disk holds the last.
func TestZZStoreBehindTheLastOfMarkUnmarkWins(t *testing.T) {
	path := filepath.Join(canonTemp(t), "marks.json")
	s, st := behindSession(t, path, 7)
	it := s.Doc().Items[0]
	for i := 0; i < 1001; i++ {
		if i%2 == 0 {
			s.Mark(it.Content)
		} else {
			s.Unmark(it.Content)
		}
	}
	if err := st.Flush(20 * time.Second); err != nil {
		t.Fatal(err)
	}
	got := fileMarks(t, path, s.Doc().Scope)
	if u, ok := got[it.Content]; len(got) != 1 || !ok || u {
		t.Fatalf("the file holds %v, want the item marked reviewed", got)
	}
}

// A write that fails (a read-only directory) is said once per run of
// failures; the marks stay, and are written, all, in order, once a write
// succeeds.
func TestZZStoreBehindAFailedWriteIsSaidOnceAndTheMarkStays(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes a read-only directory")
	}
	dir := canonTemp(t)
	path := filepath.Join(dir, "marks.json")
	s, st := behindSession(t, path, 8)
	d := s.Doc()
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o700)
	if err := s.Mark(d.Items[0].Content); err != nil {
		t.Fatalf("a mark was refused for the disk: %v", err)
	}
	if it, _ := s.Doc().Item(d.Items[0].Content); !(it.State == Reviewed) {
		t.Fatal("the mark is not in the session")
	}
	err := st.Flush(5 * time.Second)
	if !errors.Is(err, ErrMarksNotWritten) || !errors.Is(err, os.ErrPermission) {
		t.Fatalf("Flush = %v, want not written: permission", err)
	}
	f1 := st.Failure()
	if !errors.Is(f1, ErrMarksNotWritten) {
		t.Fatalf("Failure = %v", f1)
	}
	if f := st.Failure(); f != nil {
		t.Fatalf("said twice: %v", f)
	}
	s.Mark(d.Items[1].Content)
	st.Flush(5 * time.Second)
	if f := st.Failure(); f != nil {
		t.Fatalf("the same run of failures said again: %v", f)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	s.Mark(d.Items[2].Content)
	if err := st.Flush(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	got := fileMarks(t, path, d.Scope)
	for _, it := range d.Items[:3] {
		if _, ok := got[it.Content]; !ok {
			t.Fatalf("a mark made while writes failed is not in the file: %v", got)
		}
	}
}

// Another process replaces marks.json between writes: the next write
// keeps its marks (it reads the file first). A corrupt replacement is
// never overwritten, and said.
func TestZZStoreBehindAReplacedFileIsMergedACorruptOneKept(t *testing.T) {
	path := filepath.Join(canonTemp(t), "marks.json")
	s, st := behindSession(t, path, 9)
	d := s.Doc()
	s.Mark(d.Items[0].Content)
	if err := st.Flush(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	foreign := Mark{Scope: d.Scope, Content: ContentID{0xfe}, Title: "theirs"}
	if err := (&FileStore{path: path}).write([]Mark{foreign}); err != nil {
		t.Fatal(err)
	}
	s.Mark(d.Items[1].Content)
	if err := st.Flush(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	got := fileMarks(t, path, d.Scope)
	if _, ok := got[foreign.Content]; !ok {
		t.Fatal("the other process's mark was lost")
	}
	if _, ok := got[d.Items[1].Content]; !ok {
		t.Fatal("our mark is not in the file")
	}
	if err := os.WriteFile(path, []byte("garbage"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.Mark(d.Items[2].Content)
	if err := st.Flush(5 * time.Second); !errors.Is(err, ErrCorruptStore) {
		t.Fatalf("Flush over a corrupt file = %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "garbage" {
		t.Fatal("a corrupt file was overwritten")
	}
	if f := st.Failure(); !errors.Is(f, ErrCorruptStore) {
		t.Fatalf("Failure = %v", f)
	}
}

// A reload of the change set while a write is stuck: marks made meanwhile
// do not wait (neither for the disk nor for the build), and the reload
// does not wait for the stuck write either (R105: nothing waits on it
// unbounded): it lands with every mark, as a full build shows it, and the
// file has them all once the disk answers.
func TestZZStoreBehindReloadWhileAWriteIsStuck(t *testing.T) {
	path := filepath.Join(canonTemp(t), "marks.json")
	s, st := behindSession(t, path, 10)
	d := s.Doc()
	release := make(chan struct{})
	var once sync.Once
	onWrite(t, path, func() { <-release })
	defer once.Do(func() { close(release) })
	s.Mark(d.Items[0].Content)
	time.Sleep(20 * time.Millisecond) // the writer is in its write, holding the file
	reloaded := make(chan error, 1)
	go func() { reloaded <- s.Reload(equivScene(t, 10, 0, false)) }()
	for i, it := range d.Items {
		t0 := time.Now()
		if i%2 == 0 {
			s.Mark(it.Content)
		} else {
			s.Mark(it.Content)
		}
		_ = s.Doc().Progress()
		if el := time.Since(t0); el > 200*time.Millisecond {
			t.Fatalf("a mark during a stuck write and a reload took %v", el)
		}
	}
	select {
	case err := <-reloaded:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the reload waited for a stuck write")
	}
	equalDocs(t, "after the reload, the write still stuck", s.Doc(), fullOf(t, s, st))
	once.Do(func() { close(release) })
	if err := st.Flush(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	want := map[ContentID]bool{}
	for _, m := range s.Doc().Marks {
		want[m.Content] = m.Title == "u"
	}
	if got := fileMarks(t, path, s.Doc().Scope); !sameSet(got, want) {
		t.Fatalf("the file holds %d marks, the session %d", len(got), len(want))
	}
}

// Sleep while a write is stuck (Flush gives up), then New on the same
// state directory (a new FileStore of the path): the new store sees every
// mark of the old, queues behind its changes, and the file ends with all
// of them, in order. Two stores of one path in one process (a second
// editor on the StateDir) are one queue.
func TestZZStoreBehindSleepWhileAWriteIsStuck(t *testing.T) {
	path := filepath.Join(canonTemp(t), "marks.json")
	s1, st1 := behindSession(t, path, 11)
	d := s1.Doc()
	release := make(chan struct{})
	onWrite(t, path, func() { <-release })
	for _, it := range d.Items[:3] {
		s1.Mark(it.Content)
	}
	s1.Unmark(d.Items[1].Content)
	if err := st1.Flush(100 * time.Millisecond); !errors.Is(err, ErrMarksNotWritten) {
		t.Fatalf("Sleep's flush on a stuck disk = %v", err)
	}
	t0 := time.Now()
	s2, st2 := behindSession(t, path, 11) // New, the write still stuck: it does not wait for it
	if el := time.Since(t0); el > 2*time.Second {
		t.Fatalf("New waited %v for a stuck write", el)
	}
	close(release)
	for _, i := range []int{0, 2} {
		if it, _ := s2.Doc().Item(d.Items[i].Content); !(it.State == Reviewed) {
			t.Fatalf("the woken session lost mark %d", i)
		}
	}
	if it, _ := s2.Doc().Item(d.Items[1].Content); it.State == Reviewed {
		t.Fatal("the woken session lost an unmark")
	}
	s2.Unmark(d.Items[0].Content)
	s2.Mark(d.Items[3].Content)
	if err := st2.Flush(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	got := fileMarks(t, path, d.Scope)
	want := map[ContentID]bool{d.Items[2].Content: false, d.Items[3].Content: false}
	if !sameSet(got, want) {
		t.Fatalf("the file holds %v, want %v", got, want)
	}
	if err := st1.Flush(time.Second); err != nil {
		t.Fatalf("the slept store still has changes: %v", err)
	}
}

// A write that fails while more changes queue behind it: the retried
// write applies them in the order made (the failed ones first): a mark,
// then its unmark, ends unmarked.
func TestZZStoreBehindAFailedWriteKeepsTheOrder(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes a read-only directory")
	}
	dir := canonTemp(t)
	path := filepath.Join(dir, "marks.json")
	s, st := behindSession(t, path, 12)
	d := s.Doc()
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	onWrite(t, path, func() { once.Do(func() { close(entered); <-release }) })
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o700)
	x := d.Items[0].Content
	s.Mark(x)
	<-entered // the write of the mark is under way, and will fail
	s.Unmark(x)
	s.Mark(d.Items[1].Content)
	close(release)
	if err := st.Flush(5 * time.Second); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("Flush = %v, want the permission failure", err)
	}
	os.Chmod(dir, 0o700)
	if err := st.Flush(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	got := fileMarks(t, path, d.Scope)
	if _, ok := got[x]; ok || len(got) != 1 {
		t.Fatalf("the file holds %v: the unmark was written before its mark", got)
	}
}

// flushed is st, flushed when the test ends, before its TempDir is
// removed (the writer works behind the test: a temporary file it makes
// while the directory is removed fails the removal).
func flushed(t testing.TB, st *FileStore) *FileStore {
	t.Cleanup(func() { st.Flush(10 * time.Second) })
	return st
}

// A full disk (ENOSPC on every write): marks go on at once and stay, the
// failure is said once, Flush (Close) returns at once with the exported
// error naming the count and ENOSPC, never hangs; the old file is kept;
// once space is back the next write has every change.
func TestZZStoreBehindAFullDisk(t *testing.T) {
	path := filepath.Join(canonTemp(t), "marks.json")
	s, st := behindSession(t, path, 13)
	d := s.Doc()
	s.Mark(d.Items[0].Content)
	if err := st.Flush(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(path)
	var full atomic.Bool
	full.Store(true)
	onWriteErr(t, path, func() error {
		if full.Load() {
			return &os.PathError{Op: "write", Path: path, Err: syscall.ENOSPC}
		}
		return nil
	})
	t0 := time.Now()
	for i := 0; i < 50; i++ {
		s.Mark(d.Items[i%len(d.Items)].Content)
		s.Unmark(d.Items[(i+1)%len(d.Items)].Content)
	}
	if el := time.Since(t0); el > time.Second {
		t.Fatalf("100 marks on a full disk took %v", el)
	}
	t1 := time.Now()
	err := st.Flush(FlushWait)
	if !errors.Is(err, ErrMarksNotWritten) || !errors.Is(err, syscall.ENOSPC) || time.Since(t1) > FlushWait+500*time.Millisecond {
		t.Fatalf("Flush on a full disk: %v after %v", err, time.Since(t1))
	}
	t.Logf("the line: %v", err)
	if f := st.Failure(); !errors.Is(f, syscall.ENOSPC) {
		t.Fatalf("Failure = %v", f)
	}
	if f := st.Failure(); f != nil {
		t.Fatalf("said twice: %v", f)
	}
	if b, _ := os.ReadFile(path); string(b) != string(before) {
		t.Fatal("the file changed while the disk was full")
	}
	want := map[ContentID]bool{}
	for _, m := range s.Doc().Marks {
		want[m.Content] = m.Title == "u"
	}
	full.Store(false)
	if err := st.Flush(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	if got := fileMarks(t, path, d.Scope); !sameSet(got, want) {
		t.Fatalf("after space came back the file holds %d marks, the session %d", len(got), len(want))
	}
}

// Marks while changes are made and written: every read is the state after
// some prefix of the changes, holding at least every change made before the
// read began (none is lost or reordered by a write landing mid-read).
func TestZZStoreBehindMarksReadsAPrefixWhileWriting(t *testing.T) {
	path := filepath.Join(canonTemp(t), "marks.json")
	st := flushed(t, NewFileStore(path))
	// a large file (another scope's marks): reads and writes take long
	// enough to overlap
	var other []Mark
	for i := 0; i < 1500; i++ {
		other = append(other, Mark{Scope: "other", Content: ContentID{1, byte(i), byte(i >> 8)}, Title: "x"})
	}
	st.PutAll(other)
	if err := st.Flush(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	states := []map[ContentID]bool{{}}
	cur := map[ContentID]bool{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 400; i++ {
			c := ContentID{byte(i % 7)}
			mu.Lock()
			if i%3 == 2 {
				st.Delete("s", c)
				delete(cur, c)
			} else {
				st.Put(Mark{Scope: "s", Content: c, Title: zzBit(i%2 == 0)})
				cur[c] = i%2 == 0
			}
			snap := map[ContentID]bool{}
			for k, v := range cur {
				snap[k] = v
			}
			states = append(states, snap)
			mu.Unlock()
			time.Sleep(500 * time.Microsecond)
		}
	}()
	reads := 0
	for running := true; running; reads++ {
		select {
		case <-done:
			running = false
		default:
		}
		mu.Lock()
		lo := len(states) - 1
		mu.Unlock()
		ms, err := st.Marks("s")
		if err != nil {
			t.Fatal(err)
		}
		got := map[ContentID]bool{}
		for _, m := range ms {
			got[m.Content] = m.Title == "u"
		}
		mu.Lock()
		hi := len(states) - 1
		ok := false
		for k := lo; k <= hi && !ok; k++ {
			ok = sameSet(got, states[k])
		}
		mu.Unlock()
		if !ok {
			<-done
			t.Fatalf("read %d: Marks gave %v, the state after no prefix from %d to %d", reads, got, lo, hi)
		}
	}
	st.w.mu.Lock()
	writes := st.w.starts
	st.w.mu.Unlock()
	t.Logf("%d reads during %d writes", reads, writes)
}

// onRead sets Marks' read hook for path, the first time at when only.
func onRead(t *testing.T, path, when string, fn func()) {
	t.Helper()
	var once sync.Once
	h := func(p, w string) {
		if p == path && w == when {
			once.Do(fn)
		}
	}
	storeReadHook.Store(&h)
	t.Cleanup(func() { storeReadHook.Store(nil) })
}

// Writes landing during Marks' read, forced: (1) between its look at the
// changes not yet written and its read, two writes land (A and B, then A
// removed and C put): it must not lay the old changes on the newer file
// ({A, B, C} is no state); (2) after its read, the write under way lands:
// it must not lose that write's change (A).
func TestZZStoreBehindMarksAcrossAWriteLanding(t *testing.T) {
	A, B, C := ContentID{0xa}, ContentID{0xb}, ContentID{0xc}
	set := func(cs ...ContentID) map[ContentID]bool {
		m := map[ContentID]bool{}
		for _, c := range cs {
			m[c] = false
		}
		return m
	}
	read := func(t *testing.T, st *FileStore) map[ContentID]bool {
		ms, err := st.Marks("s")
		if err != nil {
			t.Fatal(err)
		}
		got := map[ContentID]bool{}
		for _, m := range ms {
			got[m.Content] = m.Title == "u"
		}
		return got
	}
	t.Run("two writes before the read", func(t *testing.T) {
		path := filepath.Join(canonTemp(t), "marks.json")
		st := flushed(t, NewFileStore(path))
		hold := make(chan struct{})
		var first sync.Once
		onWrite(t, path, func() { first.Do(func() { <-hold }) })
		st.Put(Mark{Scope: "s", Content: A})
		for { // the writer holds A in its write
			st.w.mu.Lock()
			n := len(st.w.taking)
			st.w.mu.Unlock()
			if n > 0 {
				break
			}
			time.Sleep(time.Millisecond)
		}
		st.Put(Mark{Scope: "s", Content: B})
		onRead(t, path, "before", func() {
			close(hold)
			st.Flush(5 * time.Second)
			st.Delete("s", A)
			st.Put(Mark{Scope: "s", Content: C})
			st.Flush(5 * time.Second)
		})
		got := read(t, st)
		if !sameSet(got, set(A, B)) && !sameSet(got, set(B)) && !sameSet(got, set(B, C)) {
			t.Fatalf("Marks gave %v: the state after no prefix of the changes", got)
		}
	})
	t.Run("the write under way lands after the read", func(t *testing.T) {
		path := filepath.Join(canonTemp(t), "marks.json")
		st := flushed(t, NewFileStore(path))
		hold := make(chan struct{})
		var first sync.Once
		onWrite(t, path, func() { first.Do(func() { <-hold }) })
		st.Put(Mark{Scope: "s", Content: A})
		for {
			st.w.mu.Lock()
			n := len(st.w.taking)
			st.w.mu.Unlock()
			if n > 0 {
				break
			}
			time.Sleep(time.Millisecond)
		}
		onRead(t, path, "after", func() {
			close(hold)
			st.Flush(5 * time.Second)
		})
		if got := read(t, st); !sameSet(got, set(A)) {
			t.Fatalf("Marks gave %v: lost the mark made before it was called", got)
		}
	})
}

// canonTemp is t.TempDir() as the disk spells it (macOS: /var is
// /private/var): the writer is keyed and hooked by the canonical path
// (canonicalStorePath), so a test's write hook names it so.
func canonTemp(t testing.TB) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// One non-ASCII state directory reached by three names (NFC, NFD, and a
// symbolic link): one writer, so a change made under one name after a
// change stuck on the disk under another lands after it, in order.
func TestZZStoreBehindOneDirManyNamesIsOneQueue(t *testing.T) {
	base := canonTemp(t)
	nfc, nfd := "état-日本", "état-日本"
	if err := os.Mkdir(filepath.Join(base, nfc), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(base, nfd)); err != nil {
		t.Skip("this volume tells NFC from NFD: two directories")
	}
	link := filepath.Join(canonTemp(t), "link")
	if err := os.Symlink(filepath.Join(base, nfd), link); err != nil {
		t.Fatal(err)
	}
	names := []string{filepath.Join(base, nfc, "marks.json"), filepath.Join(base, nfd, "marks.json"), filepath.Join(link, "marks.json")}
	stores := []*FileStore{NewFileStore(names[0]), NewFileStore(names[1]), NewFileStore(names[2])}
	for i := 1; i < 3; i++ {
		if stores[i].w != stores[0].w {
			t.Fatalf("%q and %q have two writers", names[0], names[i])
		}
	}
	release := make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	onWrite(t, stores[0].w.store.path, func() { <-release })
	x := Mark{Scope: "s", Content: ContentID{7}}
	stores[0].Put(x)
	time.Sleep(20 * time.Millisecond) // stuck in its write
	xu := x
	xu.Title = "u" // R115: the 1-bit payload was Unread
	stores[1].Put(xu)
	stores[2].Delete("s", ContentID{8})
	stores[2].Put(Mark{Scope: "s", Content: ContentID{9}})
	if err := stores[2].Flush(100 * time.Millisecond); !errors.Is(err, ErrMarksNotWritten) {
		t.Fatalf("Flush behind a stuck write = %v", err)
	}
	once.Do(func() { close(release) })
	if err := stores[1].Flush(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	got := fileMarks(t, names[2], "s")
	if u, ok := got[x.Content]; !ok || !u || len(got) != 2 {
		t.Fatalf("the file holds %v: the order of the changes made under three names is lost", got)
	}
}

// A full disk in the middle of a bulk mark: the bulk is taken whole in the
// session at once, the failure wakes the UI once (OnFailure) and is said
// once, and the whole bulk is written when space comes back.
func TestZZStoreBehindAFullDiskMidBulkWakesOnce(t *testing.T) {
	path := filepath.Join(canonTemp(t), "marks.json")
	s, st := behindSession(t, path, 15)
	d := s.Doc()
	var wakes atomic.Int32
	stop := st.OnFailure(func() { wakes.Add(1) })
	defer stop()
	var full atomic.Bool
	n := 0
	onWriteErr(t, path, func() error {
		if n++; n == 2 {
			full.Store(true) // the disk fills during the bulk's writes
		}
		if full.Load() {
			return &os.PathError{Op: "write", Path: path, Err: syscall.ENOSPC}
		}
		return nil
	})
	half := len(d.Items) / 2
	for _, it := range d.Items[:half] {
		s.Mark(it.Content)
		time.Sleep(time.Millisecond)
	}
	var bulk []ContentID
	for _, it := range d.Items[half:] {
		bulk = append(bulk, it.Content)
	}
	if _, err := s.MarkAll(bulk); err != nil {
		t.Fatal(err)
	}
	if err := st.Flush(time.Second); !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("Flush on the full disk = %v", err)
	}
	s.Mark(d.Items[0].Content) // more failing writes: the same run
	st.Flush(time.Second)
	if w := wakes.Load(); w != 1 {
		t.Fatalf("woken %d times for one run of failures, want 1", w)
	}
	if f := st.Failure(); !errors.Is(f, syscall.ENOSPC) {
		t.Fatalf("Failure = %v", f)
	}
	for _, it := range d.Items {
		if x, _ := s.Doc().Item(it.Content); !(x.State == Reviewed) {
			t.Fatal("a mark of the bulk is not in the session")
		}
	}
	full.Store(false)
	if err := st.Flush(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	if got := fileMarks(t, path, d.Scope); len(got) != len(s.Doc().Marks) {
		t.Fatalf("after space came back the file holds %d marks, the session %d", len(got), len(s.Doc().Marks))
	}
	stop()
	full.Store(true)
	s.Unmark(d.Items[0].Content)
	st.Flush(time.Second)
	if w := wakes.Load(); w != 1 {
		t.Fatalf("woken after stop: %d", w)
	}
}

// Manager's ruling (Stage 0, round 3): a store follows the file it
// resolved; a symbolic link re-pointed while the editor runs is not
// followed, and Marks reads that same file, never the link's new target.
func TestZZStoreBehindMarksReadsTheFileTheWriterWrites(t *testing.T) {
	base := canonTemp(t)
	r1, r2 := filepath.Join(base, "r1"), filepath.Join(base, "r2")
	os.Mkdir(r1, 0o700)
	os.Mkdir(r2, 0o700)
	link := filepath.Join(base, "link")
	if err := os.Symlink(r1, link); err != nil {
		t.Fatal(err)
	}
	st := flushed(t, NewFileStore(filepath.Join(link, "marks.json")))
	st.Put(Mark{Scope: "s", Content: ContentID{1}})
	if err := st.Flush(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	// re-point the link at r2, which holds another file
	other := Mark{Scope: "s", Content: ContentID{2}}
	if err := (&FileStore{path: filepath.Join(r2, "marks.json")}).write([]Mark{other}); err != nil {
		t.Fatal(err)
	}
	os.Remove(link)
	if err := os.Symlink(r2, link); err != nil {
		t.Fatal(err)
	}
	st.Put(Mark{Scope: "s", Content: ContentID{3}})
	if err := st.Flush(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	ms, err := st.Marks("s")
	if err != nil {
		t.Fatal(err)
	}
	got := map[ContentID]bool{}
	for _, m := range ms {
		got[m.Content] = m.Title == "u"
	}
	if !sameSet(got, fileMarks(t, filepath.Join(r1, "marks.json"), "s")) || len(got) != 2 {
		t.Fatalf("Marks gave %v; the writer's file (r1) holds %v", got, fileMarks(t, filepath.Join(r1, "marks.json"), "s"))
	}
	if _, ok := fileMarks(t, filepath.Join(r2, "marks.json"), "s")[ContentID{3}]; ok {
		t.Fatal("a change went to the link's new target")
	}
}

// Round 4: OpenFileStore makes a missing marks folder, then resolves the
// path once; a store made later through a symbolic link to that folder is
// the same writer. A folder that cannot be made is an error (the caller
// keeps marks in memory, one line).
func TestZZStoreBehindOpenMakesTheFolderAndResolvesOnce(t *testing.T) {
	base := canonTemp(t)
	path := filepath.Join(base, "a", "b", "marks.json")
	st, err := OpenFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(filepath.Dir(path)); err != nil || !fi.IsDir() {
		t.Fatalf("the folder was not made: %v", err)
	}
	if err := os.Symlink(filepath.Join(base, "a", "b"), filepath.Join(base, "l")); err != nil {
		t.Fatal(err)
	}
	via, err := OpenFileStore(filepath.Join(base, "l", "marks.json"))
	if err != nil || via.w != st.w {
		t.Fatalf("a store through a link to the folder has another writer (%v)", err)
	}
	if os.Geteuid() != 0 {
		ro := filepath.Join(base, "ro")
		os.Mkdir(ro, 0o500)
		defer os.Chmod(ro, 0o700)
		if _, err := OpenFileStore(filepath.Join(ro, "x", "marks.json")); err == nil {
			t.Fatal("a folder that cannot be made gave no error")
		}
	}
}
