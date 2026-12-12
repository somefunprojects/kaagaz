package comments

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// faultFS is the real file system with a fault at one chosen step. A step is
// any call that changes the disk: creating a file, Write, Sync, Truncate,
// Rename, Remove, SyncDir.
//
//   - errOnce: that step fails (a Write after writing half) and the rest work.
//   - errForever: that step and every later one fail: the disk is full or gone.
//   - crash: the process dies in that step (a Write after writing half);
//     every later call fails. The test then opens the directory afresh.
//   - powerLoss: as crash, and the journal loses everything after its last
//     Sync, as the machine losing power would do to it.
//
// Sync itself only counts and records sizes: the crash is simulated, so the
// real fsync is not needed (and it is slow).
type faultFS struct {
	OS
	mode   faultMode
	failAt int
	step   int
	dead   bool
	synced map[string]int64 // file name -> size at its last Sync
	sizes  map[string]int64 // file name -> bytes written through this FS
	open   []*faultFile
}

type faultMode int

const (
	noFault faultMode = iota
	errOnce
	errForever
	crash
	powerLoss
)

func (m faultMode) String() string {
	return [...]string{"none", "error once", "error from then on", "crash", "power loss"}[m]
}

var errInjected = fmt.Errorf("injected: %w", syscall.ENOSPC)

// hit counts one step and says whether it must fail.
func (f *faultFS) hit() bool {
	if f.dead {
		return true
	}
	f.step++
	switch {
	case f.failAt == 0 || f.step < f.failAt:
		return false
	case f.step == f.failAt:
		f.dead = f.mode == crash || f.mode == powerLoss
		return true
	}
	return f.mode == errForever
}

type faultFile struct {
	fs   *faultFS
	f    *os.File
	name *string // follows renames
}

func (f *faultFS) OpenAppend(name string, create, excl bool) (File, error) {
	if excl && f.hit() { // only creating the temporary file changes the disk
		return nil, errInjected
	}
	if f.dead {
		return nil, errInjected
	}
	file, err := f.OS.OpenAppend(name, create, excl)
	if err != nil {
		return nil, err
	}
	info, _ := file.(*os.File).Stat()
	if _, known := f.sizes[name]; !known {
		f.sizes[name], f.synced[name] = info.Size(), info.Size()
	}
	n := name
	ff := &faultFile{fs: f, f: file.(*os.File), name: &n}
	f.open = append(f.open, ff)
	return ff, nil
}

func (f *faultFile) Write(p []byte) (int, error) {
	if f.fs.hit() {
		if f.fs.step == f.fs.failAt && len(p) > 1 { // the failing step itself: half gets out
			n, _ := f.f.Write(p[:len(p)/2])
			f.fs.sizes[*f.name] += int64(n)
			return n, errInjected
		}
		return 0, errInjected
	}
	n, err := f.f.Write(p)
	f.fs.sizes[*f.name] += int64(n)
	return n, err
}

func (f *faultFile) Sync() error {
	if f.fs.hit() {
		return errInjected
	}
	f.fs.synced[*f.name] = f.fs.sizes[*f.name]
	return nil
}

func (f *faultFile) Truncate(size int64) error {
	if f.fs.hit() {
		return errInjected
	}
	f.fs.sizes[*f.name] = size
	f.fs.synced[*f.name] = min(f.fs.synced[*f.name], size)
	return f.f.Truncate(size)
}

func (f *faultFile) Close() error { return f.f.Close() }

func (f *faultFS) Rename(from, to string) error {
	if f.hit() {
		return errInjected
	}
	if err := f.OS.Rename(from, to); err != nil {
		return err
	}
	f.sizes[to], f.synced[to] = f.sizes[from], f.synced[from]
	delete(f.sizes, from)
	delete(f.synced, from)
	for _, ff := range f.open {
		if *ff.name == from {
			*ff.name = to
		}
	}
	return nil
}

func (f *faultFS) Remove(name string) error {
	if f.hit() {
		return errInjected
	}
	return f.OS.Remove(name)
}

func (f *faultFS) SyncDir(dir string) error {
	if f.hit() {
		return errInjected
	}
	return nil
}

// afterCrash does to the journal what the simulated event did.
func (f *faultFS) afterCrash(journal string) error {
	if f.mode != powerLoss {
		return nil
	}
	if synced, ok := f.synced[journal]; ok {
		return os.Truncate(journal, synced)
	}
	return nil
}

// faultScenario is a session of the editor: every kind of record, two
// compactions, appends after each. It returns one step per call so that the
// test can stop at the first failure.
func faultScenario(b *Book) []func() error {
	buf := newBuf(src)
	var ids []ID
	var batch BatchID
	add := func(at int, body string) func() error {
		return func() error {
			v, err := b.Add("main.go", sel(buf, at, at+4), body, Human)
			if err == nil {
				ids = append(ids, v.ID)
			}
			return err
		}
	}
	delivery := func(s DeliveryState) func() error {
		return func() error { return b.SetDelivery(batch, DeliveryUpdate{State: s, Target: "s1", Detail: string(s)}) }
	}
	return []func() error{
		func() error { _, err := b.Attach("main.go", buf); return err },
		add(0, "one"), add(8, "two"), add(14, "three"),
		func() error { return b.FollowUp(ids[0], "more") },
		func() error { return b.SetExcluded(ids[2], true) },
		func() error { bt, err := b.Seal(SealOptions{Note: "n"}); batch = bt.ID; return err },
		delivery(Held), delivery(Sending), delivery(Delivered),
		func() error { return b.ReportOutcome(batch, ids[0], Replied, "because") },
		func() error { return b.Checkpoint("main.go", nil) },
		b.Compact,
		add(20, "four"),
		func() error { return b.Resolve(ids[0]) },
		delivery(Done),
		func() error { return b.Rename("main.go", "cmd/main.go") },
		func() error { return b.EditBody(ids[2], "three, edited") },
		b.Compact,
		func() error { return b.Delete(ids[1]) },
		func() error { return b.Reopen(ids[0]) },
		func() error { _, err := b.Add("cmd/main.go", sel(buf, 30, 34), "five", Human); return err },
	}
}

// TestJournalSurvivesAFaultAtEveryStep puts every kind of fault at every
// step of the scenario, one run each, and checks after each run:
//
//   - a call that returned an error did not change the Book;
//   - after a fault the process survives, the Book equals a replay of its
//     journal at the end;
//   - after a crash, a replay holds every acknowledged record and either all
//     or nothing of the call that was in progress, and skips no record;
//   - no temporary file is left once the journal has been opened again.
func TestJournalSurvivesAFaultAtEveryStep(t *testing.T) {
	// The reference run: the Book after each call, and the number of steps.
	var ref, refOpen []string
	total := 0
	{
		fs := &faultFS{synced: map[string]int64{}, sizes: map[string]int64{}}
		j := must(OpenFileJournal(filepath.Join(t.TempDir(), "c.jsonl"), FileOptions{FS: fs}))(t)
		b := must(OpenBook(j, testOptions()))(t)
		// reopened is what a restart makes of the journal at that point
		// (the same, except that a batch found in Sending becomes Uncertain).
		opened := fs.step // opening is not part of the scenario: its faults are TestOpenFailsWhenTheNewSidecarCannotBeMadeDurable's
		reopened := func() string { return dump(must(OpenBook(copyJournal(t, j), testOptions()))(t)) }
		ref, refOpen = append(ref, dump(b)), append(refOpen, reopened())
		for i, call := range faultScenario(b) {
			if err := call(); err != nil {
				t.Fatalf("reference run, call %d: %v", i, err)
			}
			ref, refOpen = append(ref, dump(b)), append(refOpen, reopened())
		}
		total = fs.step - opened
		ok(t, b.Close())
	}
	if total < 40 {
		t.Fatalf("the scenario has only %d steps; the seam is not being used", total)
	}
	runs := 0
	for _, mode := range []faultMode{errOnce, errForever, crash, powerLoss} {
		for at := 1; at <= total; at++ {
			runs++
			name := filepath.Join(t.TempDir(), "c.jsonl")
			fs := &faultFS{mode: mode, synced: map[string]int64{}, sizes: map[string]int64{}}
			j := must(OpenFileJournal(name, FileOptions{FS: fs}))(t)
			fs.failAt = fs.step + at
			b := must(OpenBook(j, testOptions()))(t)
			what := fmt.Sprintf("%s at step %d", mode, at)
			failed := -1
			calls := faultScenario(b)
			for i := 0; i < len(calls); i++ {
				before := dump(b)
				err := calls[i]()
				if err == nil {
					continue
				}
				if !errors.Is(err, syscall.ENOSPC) && !errors.Is(err, ErrBroken) {
					t.Fatalf("%s: call %d: unexpected error %v", what, i, err)
				}
				if dump(b) != before {
					t.Fatalf("%s: call %d returned %v and changed the Book", what, i, err)
				}
				failed = i
				if mode != errOnce {
					break
				}
				// The fault is over: the same call must now work, unless the
				// journal had to stop (then nothing more may be accepted).
				if err := calls[i](); err != nil {
					if !errors.Is(err, ErrBroken) {
						t.Fatalf("%s: call %d again: %v", what, i, err)
					}
					break
				}
			}
			live := dump(b)
			b.Close()
			ok(t, fs.afterCrash(name))

			j2 := must(OpenFileJournal(name, FileOptions{}))(t)
			b2 := must(OpenBook(j2, testOptions()))(t)
			got := dump(b2)
			if rep := b2.Report(); len(rep.Skipped) != 0 {
				t.Fatalf("%s: replay skipped records: %+v", what, rep.Skipped)
			}
			switch {
			case failed < 0 && got != refOpen[len(refOpen)-1]:
				t.Fatalf("%s: no call failed, yet replay differs from the Book", what)
			case failed >= 0 && mode == errOnce && got != live:
				// The failed call was repeated, so it is in both or the
				// journal stopped before; either way they must agree, except
				// that a stopped journal may hold the call it failed on.
				if !errors.Is(b.Resolve("c_nope"), ErrNotFound) || got != refOpen[failed+1] {
					t.Fatalf("%s: replay differs from the Book after the fault passed\nreplay:\n%s\nlive:\n%s", what, got, live)
				}
			case failed >= 0 && mode != errOnce && got != refOpen[failed] && got != refOpen[failed+1]:
				t.Fatalf("%s: call %d was in progress; replay is neither the Book before it nor after it\nreplay:\n%s\nbefore:\n%s",
					what, failed, got, ref[failed])
			}
			if failed >= 0 && mode != errOnce && live != ref[failed] {
				t.Fatalf("%s: acknowledged state differs from the reference", what)
			}
			// The reopened journal works.
			buf := newBuf("xyz")
			must(b2.Attach("new.go", buf))(t)
			must(b2.Add("new.go", sel(buf, 0, 1), "after", Human))(t)
			checkReplay(t, b2)
			ok(t, b2.Close())
			if left, _ := filepath.Glob(name + ".tmp-*"); len(left) != 0 {
				t.Fatalf("%s: temporary files left: %v", what, left)
			}
			if entries, _ := os.ReadDir(filepath.Dir(name)); len(entries) != 2 {
				var names []string
				for _, e := range entries {
					names = append(names, e.Name())
				}
				t.Fatalf("%s: directory holds %s", what, strings.Join(names, ", "))
			}
		}
	}
	t.Logf("%d runs over %d steps", runs, total)
}

// TestJournalStopsWhenItCannotUndo: an append fails and the file cannot be
// cut back. The journal must accept nothing more, because the file may hold
// the record whose append it reported as failed.
func TestJournalStopsWhenItCannotUndo(t *testing.T) {
	name := filepath.Join(t.TempDir(), "c.jsonl")
	fs := &faultFS{mode: errForever, synced: map[string]int64{}, sizes: map[string]int64{}}
	j := must(OpenFileJournal(name, FileOptions{FS: fs}))(t)
	b := must(OpenBook(j, testOptions()))(t)
	buf := newBuf(src)
	must(b.Attach("main.go", buf))(t)
	must(b.Add("main.go", sel(buf, 0, 4), "kept", Human))(t)
	fs.failAt = fs.step + 2 // the Write works, its Sync fails, and so does the Truncate
	if _, err := b.Add("main.go", sel(buf, 8, 12), "lost?", Human); !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("add: %v", err)
	}
	fs.failAt = 0 // the disk is fine again; the journal must not trust the file
	if _, err := b.Add("main.go", sel(buf, 14, 18), "after", Human); !errors.Is(err, ErrBroken) {
		t.Fatalf("add after an append that could not be undone: %v", err)
	}
	if err := b.Compact(); !errors.Is(err, ErrBroken) {
		t.Fatalf("compact: %v", err)
	}
	if n := len(b.List("")); n != 1 {
		t.Fatalf("%d comments in memory", n)
	}
	b.Close()
	b2 := must(OpenBook(must(OpenFileJournal(name, FileOptions{}))(t), testOptions()))(t)
	defer b2.Close()
	if n := len(b2.List("")); n != 1 && n != 2 {
		t.Fatalf("%d comments after reopening", n)
	}
	if rep := b2.Report(); len(rep.Skipped) != 0 {
		t.Fatalf("skipped: %+v", rep.Skipped)
	}
}

// A new sidecar whose directory entry cannot be made durable is not opened:
// every record acknowledged in it could vanish with the name.
func TestOpenFailsWhenTheNewSidecarCannotBeMadeDurable(t *testing.T) {
	for at := 1; at <= 3; at++ {
		fs := &faultFS{mode: errForever, failAt: at, synced: map[string]int64{}, sizes: map[string]int64{}}
		name := filepath.Join(t.TempDir(), "a", "b", "c.jsonl")
		j, err := OpenFileJournal(name, FileOptions{FS: fs})
		if !errors.Is(err, syscall.ENOSPC) {
			if j != nil {
				j.Close()
			}
			t.Fatalf("SyncDir failing at step %d: open returned %v", at, err)
		}
	}
	// An existing sidecar in existing directories needs no directory sync.
	name := filepath.Join(t.TempDir(), "c.jsonl")
	ok(t, os.WriteFile(name, nil, 0o600))
	fs := &faultFS{mode: errForever, failAt: 1, synced: map[string]int64{}, sizes: map[string]int64{}}
	j := must(OpenFileJournal(name, FileOptions{FS: fs}))(t)
	ok(t, j.Close())
}
