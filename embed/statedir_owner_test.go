package embed

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/loadbudget"
)

// The promise of StateDir's owner (owner.go), per file: nothing of an
// older Editor lands after anything a newer one wrote or read; Done
// seals; a New after Done owns StateDir at once.

// park parks the first job that reaches its final step on dir for what,
// until the returned release; entered is closed when it is parked.
func park(t *testing.T, dir, what string) (entered chan struct{}, release func()) {
	t.Helper()
	entered = make(chan struct{})
	rel := make(chan struct{})
	var once, in sync.Once
	release = func() { once.Do(func() { close(rel) }) }
	var armed atomic.Bool
	armed.Store(true)
	h := func(d, w string) {
		if d != dir || w != what || !armed.CompareAndSwap(true, false) {
			return
		}
		in.Do(func() { close(entered) })
		<-rel
	}
	stateJobHook.Store(&h)
	t.Cleanup(func() {
		release()
		stateJobHook.Store(nil)
	})
	return entered, release
}

func readSession(t *testing.T, dir string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "session.json"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func waitDone(t *testing.T, ed *Editor) {
	t.Helper()
	select {
	case <-ed.Done():
	case <-time.After(15 * time.Second):
		t.Fatal("Done never closed")
	}
}

// An old Editor's session write that had not started at Done (its final
// capture waiting on an earlier write) never lands after a newer Editor
// read and wrote session.json.
func TestOwnerOldSessionWriteNotStartedAtDoneNeverLandsAfterNew(t *testing.T) {
	root, dir := stateRoot(t)
	r1 := newRig(t, Options{Root: root, StateDir: dir, CloseWait: 50 * time.Millisecond})
	r1.open("a.go", Lines{})
	r1.settle()
	r1.ed.state.wmu.Lock() // an earlier write of the session, slow
	var once sync.Once
	unlock := func() { once.Do(func() { r1.ed.state.wmu.Unlock() }) }
	t.Cleanup(unlock)
	closeOK(t, r1.ed)
	waitDone(t, r1.ed)

	start := time.Now()
	r2 := newRig(t, Options{Root: root, StateDir: dir})
	if took := time.Since(start); took > loadbudget.Budget(300*time.Millisecond) {
		t.Errorf("New after Done took %v", took)
	}
	if r2.ed.state == nil {
		t.Fatal("New after Done got no StateDir")
	}
	r2.open("b.go", Lines{})
	r2.closeNow()
	want := readSession(t, dir)
	if !strings.Contains(want, "b.go") {
		t.Fatalf("premise: the newer editor's session.json %s", want)
	}
	unlock() // the old Editor's final write goes on: refused (sealed)
	time.Sleep(300 * time.Millisecond)
	if got := readSession(t, dir); got != want {
		t.Fatalf("the old editor's session.json landed after the newer editor's:\nnewer: %s\nnow:   %s", want, got)
	}
}

// An old Editor's session write past its last look when Done came lands
// before a newer Editor reads: the newer New does not wait for it on the
// host's thread, and reads what it wrote.
func TestOwnerOldSessionWriteUnderWayAtDoneLandsBeforeNewReads(t *testing.T) {
	root, dir := stateRoot(t)
	r1 := newRig(t, Options{Root: root, StateDir: dir, CloseWait: 50 * time.Millisecond})
	r1.open("a.go", Lines{})
	r1.open("c.go", Lines{})
	r1.settle()
	entered, release := park(t, r1.ed.state.dir, "session.json")
	closeOK(t, r1.ed)
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("premise: Close's session write never reached its rename")
	}
	waitDone(t, r1.ed)
	if err := r1.ed.Err(); !errors.Is(err, ErrNotKept) || !strings.Contains(err.Error(), "maybe kept") {
		t.Errorf("Err at Done = %v, want ErrNotKept saying session.json maybe kept", err)
	}

	start := time.Now()
	r2 := newRig(t, Options{Root: root, StateDir: dir})
	if took := time.Since(start); took > loadbudget.Budget(300*time.Millisecond) {
		t.Errorf("New waited %v on the host's thread for the old editor's write", took)
	}
	select {
	case <-r2.ed.ready:
		t.Fatal("the newer editor read StateDir while the old editor's write was under way")
	case <-time.After(200 * time.Millisecond):
	}
	release()
	select {
	case <-r2.ed.ready:
	case <-time.After(10 * time.Second):
		t.Fatal("the newer editor never read StateDir")
	}
	if r2.ed.state == nil {
		t.Fatal("the newer editor keeps nothing")
	}
	if got := strings.Join(r2.ed.reserve, ","); !strings.Contains(got, "a.go") || !strings.Contains(got, "c.go") {
		t.Fatalf("the newer editor read tabs %q, want the old editor's last write (a.go, c.go)", got)
	}
}

// The host removes StateDir after Done and makes it again: a write of the
// old Editor under way then never appears in the new folder.
func TestOwnerRemadeFolderNeverGetsTheOldWrite(t *testing.T) {
	root, dir := stateRoot(t)
	r1 := newRig(t, Options{Root: root, StateDir: dir, CloseWait: 50 * time.Millisecond})
	r1.open("a.go", Lines{})
	r1.settle()
	entered, release := park(t, r1.ed.state.dir, "session.json")
	closeOK(t, r1.ed)
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("premise: Close's session write never reached its rename")
	}
	waitDone(t, r1.ed)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}

	r2 := newRig(t, Options{Root: root, StateDir: dir}) // makes the folder again: another owner
	if r2.ed.state == nil {
		t.Fatal("New on the re-made folder got no StateDir (waited on the old folder's owner)")
	}
	r2.open("b.go", Lines{})
	r2.closeNow()
	want := readSession(t, dir)
	release()
	time.Sleep(300 * time.Millisecond)
	if got := readSession(t, dir); got != want {
		t.Fatalf("the old folder's write landed in the re-made folder:\nnewer: %s\nnow:   %s", want, got)
	}
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), "session.json.tmp") {
			t.Errorf("a temporary file of the old write in the re-made folder: %s", e.Name())
		}
	}
}

// New, Close of the newer one, New again, all while the old Editor's
// write is under way: none waits on the host's thread; the last reads
// after the old write, the closed one keeps nothing and writes nothing.
func TestOwnerNewCloseNewWhileOldWriteStuck(t *testing.T) {
	root, dir := stateRoot(t)
	r1 := newRig(t, Options{Root: root, StateDir: dir, CloseWait: 50 * time.Millisecond})
	r1.open("a.go", Lines{})
	r1.settle()
	entered, release := park(t, r1.ed.state.dir, "session.json")
	closeOK(t, r1.ed)
	<-entered
	waitDone(t, r1.ed)

	r2 := newRig(t, Options{Root: root, StateDir: dir})
	r2.closeNow()
	start := time.Now()
	r3 := newRig(t, Options{Root: root, StateDir: dir})
	if took := time.Since(start); took > loadbudget.Budget(300*time.Millisecond) {
		t.Errorf("New again waited %v on the host's thread", took)
	}
	release()
	select {
	case <-r3.ed.ready:
	case <-time.After(10 * time.Second):
		t.Fatal("the third editor never read StateDir")
	}
	if r3.ed.state == nil || !strings.Contains(strings.Join(r3.ed.reserve, ","), "a.go") {
		t.Fatalf("the third editor read %v (state %v), want the old editor's a.go", r3.ed.reserve, r3.ed.state != nil)
	}
	if r2.ed.state != nil {
		t.Errorf("the closed second editor got StateDir")
	}
}

// The owner's `lock` is the newest Editor's: an older Editor letting go
// later (its Close's work unstuck) does not let go of it.
func TestOwnerOldReleaseKeepsTheNewerEditorsLock(t *testing.T) {
	dir := t.TempDir()
	e1 := &Editor{ctx: context.Background()}
	leave1, err := e1.take(dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	e1.letGo()
	e1.hold.seal() // Done
	e2 := &Editor{ctx: context.Background()}
	leave2, err := e2.take(dir, 0)
	if err != nil {
		t.Fatalf("New after Done: %v", err)
	}
	leave1() // the old Editor's release, late
	if _, err := (comments.OS{}).Lock(filepath.Join(dir, "lock")); !errors.Is(err, comments.ErrLocked) {
		t.Fatalf("lock after the old editor's late release = %v, want held (ErrLocked)", err)
	}
	leave2()
	unlock, err := (comments.OS{}).Lock(filepath.Join(dir, "lock"))
	if err != nil {
		t.Fatalf("lock after the last editor let go: %v", err)
	}
	unlock()
}

// The journal: an old append past its look when Done came lands before
// a newer Editor's read; an old append after Done is refused; the
// newer's appends are never cut by the old one.
func TestOwnerJournalOldAppendVersusNewer(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "comments", "x", "comments.jsonl")
	open := func(h *holder) *stateJournal {
		var j *stateJournal
		if err := h.onQueue("open", func() {
			var err error
			if j, err = h.journal(name); err != nil {
				t.Fatal(err)
			}
			if _, _, err := j.Load(); err != nil {
				t.Fatal(err)
			}
			j.direct.Store(false)
		}); err != nil {
			t.Fatal(err)
		}
		return j
	}
	e1 := &Editor{ctx: context.Background()}
	if _, err := e1.take(dir, 0); err != nil {
		t.Fatal(err)
	}
	h1 := e1.hold
	j1 := open(h1)
	if err := j1.Append([]byte(`"r1"`)); err != nil {
		t.Fatal(err)
	}
	entered, release := park(t, h1.o.dir, "comments.jsonl")
	appended := make(chan error, 1)
	go func() { appended <- j1.Append([]byte(`"r2"`)) }()
	<-entered
	e1.letGo()
	h1.seal() // Done

	e2 := &Editor{ctx: context.Background()}
	h2, err := e2.register(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := h2.await(context.Background(), handNow, 0); !errors.Is(err, errHanding) {
		t.Fatalf("await on the host's thread with a write under way = %v, want errHanding at once", err)
	}
	read := make(chan [][]byte, 1)
	go func() {
		if err := h2.await(context.Background(), 5*time.Second, 5*time.Second); err != nil {
			t.Error(err)
		}
		j2 := open(h2)
		recs, _, _ := j2.Load()
		read <- recs
		if err := j2.Append([]byte(`"r4"`)); err != nil {
			t.Error(err)
		}
		read <- nil
	}()
	select {
	case <-read:
		t.Fatal("the newer editor read the journal while the old append was under way")
	case <-time.After(loadbudget.Budget(150 * time.Millisecond)):
	}
	release()
	if err := <-appended; err != nil {
		t.Fatalf("the old append under way: %v", err)
	}
	recs := <-read
	if len(recs) != 2 || string(recs[1]) != `"r2"` {
		t.Fatalf("the newer editor read %q, want r1, r2", recs)
	}
	<-read
	if err := j1.Append([]byte(`"r3"`)); !errors.Is(err, errSealed) {
		t.Fatalf("the old editor's append after Done = %v, want errSealed", err)
	}
	data, _ := os.ReadFile(name)
	if string(data) != "\"r1\"\n\"r2\"\n\"r4\"\n" {
		t.Fatalf("journal %q", data)
	}
	h2.leave()
}

// A panic in a job is reported and is that job's error; the queue goes on.
func TestOwnerPanicInAJobLeavesTheQueue(t *testing.T) {
	dir := t.TempDir()
	e1 := &Editor{ctx: context.Background()}
	leave, err := e1.take(dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer leave()
	h := e1.hold
	var reported atomic.Bool
	h.report = func(string, any, []byte) { reported.Store(true) }
	if err := h.do("boom", func(func() bool) error { panic("boom") }); err == nil || !reported.Load() {
		t.Fatalf("a panicking job: err %v, reported %v", err, reported.Load())
	}
	ran := false
	if err := h.do("next", func(func() bool) error { ran = true; return nil }); err != nil || !ran {
		t.Fatalf("the next job: err %v ran %v", err, ran)
	}
}
