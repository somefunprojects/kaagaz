package view

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Gap 2 (flight in progress): a look started before a flight is refused when
// lookSeq moves, sets lookOwed under d.mu, and is run by end() when the flight
// finishes rather than dropped silently.
func TestRuleSRefusedLookDuringFlightSetsLookOwedAndRunsAtEnd(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(top, "a.go")
	writeAside(t, p, "base\n")

	st := &srStore{Local: filestore.Local{Poll: time.Hour}}
	d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)

	// Block L1 after reading "base\n", before lookLanded.
	l1Hold, l1Held, l1Release := srHoldOnce()
	st.mu.Lock()
	st.onAfterRd = func(context.Context, string, []byte, filestore.Identity, error) { l1Hold() }
	st.mu.Unlock()

	l1Done := zzLook(d)
	select {
	case <-l1Held:
	case <-time.After(5 * time.Second):
		t.Fatal("L1 read never finished")
	}

	// Start a save and pause it inside Replace so d.inFlight != nil while L1 resumes.
	r39Type(t, d, "base", "mine ")
	repHeld := make(chan struct{})
	repRelease := make(chan struct{})
	var repOnce atomic.Bool
	st.mu.Lock()
	st.onReplace = func(ctx context.Context, name string, expect filestore.Expect, hash filestore.Hash, data []byte, opt filestore.Options) (filestore.Result, error, bool) {
		if repOnce.CompareAndSwap(false, true) {
			close(repHeld)
			<-repRelease
			res, err := st.Local.Replace(ctx, name, expect, hash, data, opt)
			// Another program writes to the file right after our save lands,
			// before end() runs the owed look.
			writeAside(t, p, "mine base\nfrom outside\n")
			return res, err, true
		}
		return filestore.Result{}, nil, false
	}
	st.mu.Unlock()

	d.Save(false)
	select {
	case <-repHeld:
	case <-time.After(5 * time.Second):
		t.Fatal("save never reached Replace")
	}

	// Release L1 while the save is still in flight: L1 must be refused by lookSeq
	// and set lookOwed = true.
	close(l1Release)
	<-l1Done

	d.mu.Lock()
	owedDuringFlight := d.lookOwed
	d.mu.Unlock()
	if !owedDuringFlight {
		t.Fatalf("refused look during flight did not set lookOwed")
	}

	// Release save: end() drains lookOwed and merges "from outside\n".
	close(repRelease)
	d.WaitSave()

	d.mu.Lock()
	owedAfter := d.lookOwed
	d.mu.Unlock()
	if owedAfter {
		t.Errorf("lookOwed still true after flight ended")
	}
	if got := r39Text(d); got != "mine base\nfrom outside\n" {
		sv, why := d.Status()
		t.Fatalf("owed look did not observe outside edit: buf=%q Status=(%v, %q)", got, sv, why)
	}
}

// Gap 2 (no flight, two looks racing): older look L1 finishes first and bumps
// lookSeq; newer look L2 (which read the new bytes) is refused by lookSeq and
// MUST re-run rather than dropping the new disk change silently.
func TestRuleSRefusedLookWithNoFlightRetriesInsteadOfDropping(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(top, "a.go")
	writeAside(t, p, "base\n")

	st := &srStore{Local: filestore.Local{Poll: time.Hour}}
	d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)

	l1Held := make(chan struct{})
	l1Release := make(chan struct{})
	l2Held := make(chan struct{})
	l2Release := make(chan struct{})
	var rdCount atomic.Int32
	st.mu.Lock()
	st.onAfterRd = func(context.Context, string, []byte, filestore.Identity, error) {
		switch rdCount.Add(1) {
		case 1:
			close(l1Held)
			<-l1Release
		case 2:
			close(l2Held)
			<-l2Release
		}
	}
	st.mu.Unlock()

	// L1 reads "base\n" and pauses before lookLanded.
	l1Done := zzLook(d)
	select {
	case <-l1Held:
	case <-time.After(5 * time.Second):
		t.Fatal("L1 never read")
	}

	// File changes on disk; L2 starts (with same entry lookSeq as L1), reads "agent\n",
	// and pauses before lookLanded.
	writeAside(t, p, "agent\n")
	l2Done := zzLook(d)
	select {
	case <-l2Held:
	case <-time.After(5 * time.Second):
		t.Fatal("L2 never read")
	}

	// L1 finishes FIRST, committing "base\n" and bumping lookSeq.
	close(l1Release)
	<-l1Done

	// L2 finishes SECOND: its lookSeq is now stale, so lookLanded refuses it.
	// Gap 2 requires L2 to retry rather than drop "agent\n" silently.
	close(l2Release)
	<-l2Done

	d.mu.Lock()
	owed := d.lookOwed
	d.mu.Unlock()
	if owed {
		t.Errorf("lookOwed left true with nothing in flight")
	}
	if !d.CanMergeDisk() {
		sv, why := d.Status()
		t.Fatalf("refused newer look dropped disk change silently: CanMergeDisk=false Status=(%v, %q)", sv, why)
	}
	d.MergeDisk(Agent)
	d.WaitSave()
	if got := r39Text(d); got != "agent\n" {
		t.Fatalf("after merge got %q, want %q", got, "agent\n")
	}
}

// Two looks racing where the older finishes last: older look L1 must not
// clobber newer look L2's finding, and must not leave lookOwed stranded.
func TestRuleSTwoLooksRacingOlderFinishesLastDoesNotClobber(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(top, "a.go")
	writeAside(t, p, "base\n")

	st := &srStore{Local: filestore.Local{Poll: time.Hour}}
	d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)

	hold, held, release := srHoldOnce()
	st.mu.Lock()
	st.onAfterRd = func(context.Context, string, []byte, filestore.Identity, error) { hold() }
	st.mu.Unlock()

	l1Done := zzLook(d)
	select {
	case <-held:
	case <-time.After(5 * time.Second):
		t.Fatal("L1 never read")
	}

	// Disk changes and L2 runs to completion.
	writeAside(t, p, "agent\n")
	d.CheckDisk()
	if !d.CanMergeDisk() {
		t.Fatal("premise: L2 should mark CanMergeDisk")
	}

	// Older L1 resumes with stale "base\n": must not clear pending merge.
	close(release)
	<-l1Done

	d.mu.Lock()
	owed := d.lookOwed
	d.mu.Unlock()
	if owed {
		t.Errorf("lookOwed left true with nothing in flight")
	}
	if !d.CanMergeDisk() || d.DiskConflict() {
		sv, why := d.Status()
		t.Fatalf("older look clobbered newer look: CanMergeDisk=%v DiskConflict=%v Status=(%v, %q)", d.CanMergeDisk(), d.DiskConflict(), sv, why)
	}
}

// Gap 2 + flight panic: a look refused during a flight that later panics must
// still run (flightPanicked drains lookOwed) and not leave lookOwed stranded.
func TestRuleSRefusedLookDuringPanickingFlightStillRuns(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(top, "a.go")
	writeAside(t, p, "base\n")

	st := &srStore{Local: filestore.Local{Poll: time.Hour}}
	d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	d.SetOnPanic(func(string, any, []byte) {})

	l1Hold, l1Held, l1Release := srHoldOnce()
	st.mu.Lock()
	st.onAfterRd = func(context.Context, string, []byte, filestore.Identity, error) { l1Hold() }
	st.mu.Unlock()

	l1Done := zzLook(d)
	select {
	case <-l1Held:
	case <-time.After(5 * time.Second):
		t.Fatal("L1 never read")
	}

	r39Type(t, d, "base", "mine ")
	repHeld := make(chan struct{})
	repRelease := make(chan struct{})
	var repOnce atomic.Bool
	st.mu.Lock()
	st.onReplace = func(context.Context, string, filestore.Expect, filestore.Hash, []byte, filestore.Options) (filestore.Result, error, bool) {
		if repOnce.CompareAndSwap(false, true) {
			close(repHeld)
			<-repRelease
			panic("rules: save panicked")
		}
		return filestore.Result{}, nil, false
	}
	st.mu.Unlock()

	d.Save(false)
	select {
	case <-repHeld:
	case <-time.After(5 * time.Second):
		t.Fatal("save never entered Replace")
	}

	// Refuse L1 during the panicking save so lookOwed becomes true.
	close(l1Release)
	<-l1Done

	// Change file on disk, then let the save panic.
	writeAside(t, p, "base\nexternal_after_panic\n")
	close(repRelease)
	d.WaitSave()

	// Wait briefly for flightPanicked's owed look goroutine to finish.
	// Because the save panicked inside Replace (r.left == true), the save is
	// in doubt, so the owed look observing the new disk content raises the
	// in-doubt DiskConflict question rather than merging over unknown state.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if d.DiskConflict() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !d.DiskConflict() {
		sv, why := d.Status()
		t.Fatalf("owed look did not run after flight panicked: buf=%q Status=(%v, %q)", r39Text(d), sv, why)
	}
	d.mu.Lock()
	owed := d.lookOwed
	d.mu.Unlock()
	if owed {
		t.Errorf("lookOwed left true after panicked flight")
	}
}

// Gap 1: a look that panics bumps lookSeq (so no older look commits over
// anything it touched), writes no question or state change, leaves base
// untouched, and releases its folder holds on Close.
func TestRuleSLookPanicBumpsCounterAndLeavesNoHalfWrittenBase(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "a.go")
	writeAside(t, p, "base\n")

	beforeDirs := filestore.HeldDirs()
	st := &srStore{Local: filestore.Local{Poll: time.Hour}}
	d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	d.SetOnPanic(func(string, any, []byte) {})
	r39Type(t, d, "base", "mine ")

	// Remove and recreate dir so placeForLook enters reopenRemoved (moving d.at)
	// and then calls Store.Read for the look's body. Panic on that second read!
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, "OTHER\n")

	var rdCount atomic.Int32
	var seqBeforePanic atomic.Uint64
	st.mu.Lock()
	st.onAfterRd = func(context.Context, string, []byte, filestore.Identity, error) {
		if rdCount.Add(1) == 2 {
			d.mu.Lock()
			seqBeforePanic.Store(d.lookSeq)
			d.mu.Unlock()
			panic("rules: panic after reopenRemoved")
		}
	}
	st.mu.Unlock()

	func() {
		defer func() { _ = recover() }()
		d.CheckDisk()
	}()

	d.mu.Lock()
	seqAfter := d.lookSeq
	baseHeld := d.baseHeldLocked()
	d.mu.Unlock()
	if seqAfter <= seqBeforePanic.Load() {
		t.Fatalf("lookSeq did not bump on look panic: beforePanic=%d after=%d", seqBeforePanic.Load(), seqAfter)
	}
	if sv, why := d.Status(); sv != SaveIdle || why != "" || d.DiskConflict() {
		t.Fatalf("panicking look must not write state or raise a question, got (%v, %q) DiskConflict=%v", sv, why, d.DiskConflict())
	}
	if baseHeld {
		t.Fatalf("panicked look moved base to reopened folder")
	}

	// Rule W still holds: cmd-S must not overwrite OTHER\n.
	st.mu.Lock()
	st.onAfterRd = nil
	st.mu.Unlock()
	d.Save(false)
	d.WaitSave()
	if got := readFile(t, p); got != "OTHER\n" {
		t.Fatalf("save after panicked reopen overwrote %q", got)
	}

	d.Close()
	if n := filestore.HeldDirs(); n != beforeDirs {
		t.Fatalf("held dirs after Close = %d, want %d", n, beforeDirs)
	}
}

// Close while a look is in flight (blocked in Read, blocked in rebind, or
// panicking after Close): writes nothing, leaves lookOwed false, leaks no dirs.
func TestRuleSCloseWhileLookInFlight(t *testing.T) {
	t.Run("blocked in read", func(t *testing.T) {
		top, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(top, "a.go")
		writeAside(t, p, "base\n")
		beforeDirs := filestore.HeldDirs()

		st := &srStore{Local: filestore.Local{Poll: time.Hour}}
		d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}

		hold, held, release := srHoldOnce()
		st.mu.Lock()
		st.onAfterRd = func(context.Context, string, []byte, filestore.Identity, error) { hold() }
		st.mu.Unlock()

		lookDone := zzLook(d)
		<-held

		d.Close()
		close(release)
		<-lookDone

		d.mu.Lock()
		owed := d.lookOwed
		d.mu.Unlock()
		if owed {
			t.Fatalf("lookOwed set on closed document")
		}
		if n := filestore.HeldDirs(); n != beforeDirs {
			t.Fatalf("held dirs = %d, want %d", n, beforeDirs)
		}
	})

	t.Run("panics after close", func(t *testing.T) {
		top, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(top, "a.go")
		writeAside(t, p, "base\n")
		beforeDirs := filestore.HeldDirs()

		st := &srStore{Local: filestore.Local{Poll: time.Hour}}
		d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		d.SetOnPanic(func(string, any, []byte) {})

		held := make(chan struct{})
		release := make(chan struct{})
		var once atomic.Bool
		st.mu.Lock()
		st.onBeforeRd = func(context.Context, string) {
			if once.CompareAndSwap(false, true) {
				close(held)
				<-release
				panic("rules: panic after close")
			}
		}
		st.mu.Unlock()

		done := make(chan struct{})
		go func() {
			defer close(done)
			defer func() { _ = recover() }()
			d.CheckDisk()
		}()
		<-held

		d.Close()
		close(release)
		<-done

		if d.DiskConflict() {
			sv, why := d.Status()
			t.Fatalf("panicking look after Close wrote DiskConflict: (%v, %q)", sv, why)
		}
		if n := filestore.HeldDirs(); n != beforeDirs {
			t.Fatalf("held dirs = %d, want %d", n, beforeDirs)
		}
	})
}

// Answer armed then a second checkout while a stale look is blocked inside
// reopenRemoved: the stale look must not steal d.at or clear the armed away
// question, and the armed answer must not overwrite the second checkout's file.
func TestRuleSAnswerArmedThenSecondCheckoutWithStaleReopenLook(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "a.go")
	writeAside(t, p, "base\n")
	beforeDirs := filestore.HeldDirs()

	st := &srStore{Local: filestore.Local{Poll: time.Hour}}
	d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	origAt := d.HeldAt()
	r39Type(t, d, "base", "mine ")

	// Checkout 1 removes dir and recreates it with "branch1\n".
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, "branch1\n")

	// Hold L1 inside reopenRemoved's Store.Read (after Local bound branch1's dir).
	hold, held, release := srHoldOnce()
	st.mu.Lock()
	st.onAfterRd = func(context.Context, string, []byte, filestore.Identity, error) { hold() }
	st.mu.Unlock()

	l1Done := zzLook(d)
	select {
	case <-held:
	case <-time.After(5 * time.Second):
		t.Fatal("L1 never entered reopenRemoved")
	}

	// Remove dir again (checkout 2 leaves nothing at first), cmd-S refuses and arms.
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	d.Save(false)
	d.WaitSave()
	if !d.DiskConflict() {
		sv, why := d.Status()
		t.Fatalf("premise: cmd-S did not arm away question: (%v, %q)", sv, why)
	}

	// Second checkout places a new file at dir/a.go.
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, "branch2\n")

	// Release stale L1: setAtSeq refuses it (lookSeq moved) and releases branch1's dir;
	// L1's retry sees awayAnswerLocked() == true and does not reopen.
	close(release)
	<-l1Done

	if d.HeldAt() != origAt {
		t.Fatalf("stale reopenRemoved clobbered d.at under armed away question")
	}
	if !d.DiskConflict() {
		sv, why := d.Status()
		t.Fatalf("stale reopenRemoved cleared armed away question: (%v, %q)", sv, why)
	}

	// Armed cmd-S must refuse rather than overwrite branch2's file.
	d.Save(false)
	d.WaitSave()
	if got := readFile(t, p); got != "branch2\n" {
		t.Fatalf("armed answer overwrote second checkout's file: %q", got)
	}

	d.Close()
	if n := filestore.HeldDirs(); n != beforeDirs {
		t.Fatalf("held dirs after Close = %d, want %d", n, beforeDirs)
	}
}

// Host-store answer path (Expect.Absent, no ExclusiveCreator) with a stale look
// racing the first refusal: stale look must not wipe the armed away question,
// and the second cmd-S creates the file via Expect.Absent.
func TestRuleSHostStoreAbsentAnswerWithStaleLook(t *testing.T) {
	var mu sync.Mutex
	var onAfterRd func()
	base := &rwMemStore{files: map[string][]byte{}}
	st := &hostHookStore{
		rwMemStore: base,
		afterRd: func() {
			mu.Lock()
			fn := onAfterRd
			mu.Unlock()
			if fn != nil {
				fn()
			}
		},
	}

	d, err := OpenDocument(context.Background(), st, "new.go", buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	r39Type(t, d, "", "mine\n")

	hold, held, release := srHoldOnce()
	mu.Lock()
	onAfterRd = hold
	mu.Unlock()

	l1Done := zzLook(d)
	select {
	case <-held:
	case <-time.After(5 * time.Second):
		t.Fatal("L1 never read")
	}

	// First cmd-S refuses (no base, no ExclusiveCreator) and arms away question.
	d.Save(false)
	d.WaitSave()
	if !d.DiskConflict() {
		sv, why := d.Status()
		t.Fatalf("premise: host store cmd-S #1 did not ask: (%v, %q)", sv, why)
	}

	// Release stale L1: refused by lookSeq, retries, keeps armed away question.
	close(release)
	<-l1Done

	if !d.DiskConflict() {
		sv, why := d.Status()
		t.Fatalf("stale look wiped host-store away question: (%v, %q)", sv, why)
	}

	// Second cmd-S answers and creates via Expect.Absent.
	d.Save(false)
	d.WaitSave()
	if sv, why := d.Status(); sv != SaveSaved {
		t.Fatalf("host-store answer did not save: (%v, %q)", sv, why)
	}
	data, id, err := base.Read(context.Background(), "new.go")
	if err != nil || !id.Exists || string(data) != "mine\n" {
		t.Fatalf("host store content = (%q, exists=%v, err=%v), want %q", string(data), id.Exists, err, "mine\n")
	}
}

type hostHookStore struct {
	*rwMemStore
	afterRd func()
}

func (s *hostHookStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	data, id, err := s.rwMemStore.Read(ctx, name)
	if s.afterRd != nil {
		s.afterRd()
	}
	return data, id, err
}

// Exclusive create with makeFolders racing a stale look: look started when no
// folder existed must not overwrite d.at or wipe SaveSaved after the create.
func TestRuleSExclusiveCreateMakeFoldersWithStaleLook(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(top, "missing", "sub", "new.go")
	beforeDirs := filestore.HeldDirs()

	st := &srStore{Local: filestore.Local{Poll: time.Hour}}
	d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	r39Type(t, d, "", "created\n")

	hold, held, release := srHoldOnce()
	st.mu.Lock()
	st.onAfterRd = func(context.Context, string, []byte, filestore.Identity, error) { hold() }
	st.mu.Unlock()

	l1Done := zzLook(d)
	select {
	case <-held:
	case <-time.After(5 * time.Second):
		t.Fatal("L1 never read")
	}

	// Exclusive create makes missing/sub and creates new.go.
	d.Save(false)
	d.WaitSave()
	if sv, why := d.Status(); sv != SaveSaved || readFile(t, p) != "created\n" {
		t.Fatalf("premise: exclusive create failed: (%v, %q) disk=%q", sv, why, readFile(t, p))
	}
	createdAt := d.HeldAt()
	if !createdAt.Valid() {
		t.Fatal("premise: adoptAt did not hold created folder")
	}

	close(release)
	<-l1Done

	if d.HeldAt() != createdAt {
		t.Fatalf("stale look clobbered created folder identity")
	}
	if sv, why := d.Status(); sv != SaveSaved {
		t.Fatalf("stale look clobbered SaveSaved: (%v, %q)", sv, why)
	}

	d.Close()
	if n := filestore.HeldDirs(); n != beforeDirs {
		t.Fatalf("held dirs after Close = %d, want %d", n, beforeDirs)
	}
}

// Folder renamed during save (step 7) + stale look refused during save sets
// lookOwed: the owed look running in end() restates the plain away question,
// clearing step 7's arm (erring on the safe side), so the next cmd-S asks and
// writes nothing, and the following cmd-S (answering the shown prompt) creates p.
func TestRuleSFolderRenamedDuringSaveOwedLookPreservesStep7Arm(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "a.go")
	writeAside(t, p, "base\n")

	st := &srStore{Local: filestore.Local{Poll: time.Hour}}
	d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	r39Type(t, d, "base", "mine ")

	l1Hold, l1Held, l1Release := srHoldOnce()
	st.mu.Lock()
	st.onAfterRd = func(context.Context, string, []byte, filestore.Identity, error) { l1Hold() }
	st.mu.Unlock()

	l1Done := zzLook(d)
	<-l1Held

	repHeld := make(chan struct{})
	repRelease := make(chan struct{})
	var repOnce atomic.Bool
	st.mu.Lock()
	st.onReplace = func(ctx context.Context, name string, expect filestore.Expect, hash filestore.Hash, data []byte, opt filestore.Options) (filestore.Result, error, bool) {
		if repOnce.CompareAndSwap(false, true) {
			close(repHeld)
			<-repRelease
			// Rename dir away before Replace finishes, leaving nothing at p.
			if err := os.Rename(dir, filepath.Join(top, "dirOld")); err != nil {
				t.Error(err)
			}
			res, err := st.Local.Replace(ctx, name, expect, hash, data, opt)
			return res, err, true
		}
		return filestore.Result{}, nil, false
	}
	st.mu.Unlock()

	d.Save(false)
	<-repHeld

	// Release L1 during save -> refused by lookSeq -> sets lookOwed.
	close(l1Release)
	<-l1Done

	// Release save: lands in dirOld, step 7 arms away question, end() runs owed look
	// which restates the plain away question and clears step 7's arm.
	close(repRelease)
	d.WaitSave()

	if !d.DiskConflict() {
		sv, why := d.Status()
		t.Fatalf("expected away question after owed look, got (%v, %q)", sv, why)
	}
	// Next cmd-S must ask again (arm was cleared by the owed look) and write nothing.
	d.Save(false)
	d.WaitSave()
	if _, err := os.Stat(p); err == nil {
		t.Fatalf("cmd-S after cleared step-7 arm wrote %s without re-asking", p)
	}
	if !d.DiskConflict() {
		sv, why := d.Status()
		t.Fatalf("expected DiskConflict after re-ask, got (%v, %q)", sv, why)
	}
	// Answering the shown prompt now creates p (nothing is there).
	d.Save(false)
	d.WaitSave()
	if got := readFile(t, p); got != "mine base\n" {
		sv, why := d.Status()
		t.Fatalf("answer cmd-S did not create %s: disk=%q Status=(%v, %q)", p, got, sv, why)
	}
}

// Link at the name with a stale look: a symlink appearing at a new tab's name
// while a look races must never become base or be written through.
func TestRuleSLinkAtNameWithStaleLook(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "dir")
	other := filepath.Join(top, "other")
	for _, x := range []string{dir, other} {
		if err := os.Mkdir(x, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	p := filepath.Join(dir, "new.go")
	target := filepath.Join(other, "secret.go")
	writeAside(t, target, "SECRET\n")

	st := &srStore{Local: filestore.Local{Poll: time.Hour}}
	d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)

	hold, held, release := srHoldOnce()
	st.mu.Lock()
	st.onAfterRd = func(context.Context, string, []byte, filestore.Identity, error) { hold() }
	st.mu.Unlock()

	l1Done := zzLook(d)
	<-held

	// Put a symlink at p -> target and type into the tab.
	if err := os.Symlink(target, p); err != nil {
		t.Fatal(err)
	}
	r39Type(t, d, "", "mine\n")

	// First cmd-S must refuse (link at the name).
	d.Save(false)
	d.WaitSave()
	if got := readFile(t, target); got != "SECRET\n" {
		t.Fatalf("cmd-S #1 wrote through symlink: %q", got)
	}

	// Release stale look from before the symlink and save.
	close(release)
	<-l1Done

	// Armed cmd-S #2 must also refuse (never follow link at name).
	d.Save(false)
	d.WaitSave()
	if got := readFile(t, target); got != "SECRET\n" {
		t.Fatalf("cmd-S #2 wrote through symlink after stale look: %q", got)
	}
}

// Gap 2 (retry cap): when 8 consecutive attempts of look() are refused because
// lookSeq keeps moving, look() stops retrying to avoid livelock AND leaves
// lookOwed set (never dropped silently) so the next look or flight end drains it.
func TestRuleSRetryCapLeavesLookOwedSetAndDrainsNext(t *testing.T) {
	t.Run("drained by next look", func(t *testing.T) {
		top, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(top, "a.go")
		writeAside(t, p, "base\n")

		st := &srStore{Local: filestore.Local{Poll: time.Hour}}
		d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)

		writeAside(t, p, "after_cap\n")
		var reads atomic.Int32
		st.mu.Lock()
		st.onAfterRd = func(context.Context, string, []byte, filestore.Identity, error) {
			if reads.Add(1) <= 8 {
				d.mu.Lock()
				d.lookSeq++
				d.mu.Unlock()
			}
		}
		st.mu.Unlock()

		d.CheckDisk()
		if got := reads.Load(); got != 8 {
			t.Fatalf("reads at cap = %d, want 8", got)
		}
		d.mu.Lock()
		owedAtCap := d.lookOwed
		d.mu.Unlock()
		if !owedAtCap {
			t.Fatalf("lookOwed was cleared at retry cap (dropped silently)")
		}

		// Next look drains lookOwed and observes "after_cap\n".
		d.CheckDisk()
		d.mu.Lock()
		owedAfter := d.lookOwed
		d.mu.Unlock()
		if owedAfter {
			t.Fatalf("next look did not clear lookOwed")
		}
		if !d.CanMergeDisk() {
			sv, why := d.Status()
			t.Fatalf("next look did not observe disk change: Status=(%v, %q)", sv, why)
		}
	})

	t.Run("drained by next flight end", func(t *testing.T) {
		top, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(top, "a.go")
		writeAside(t, p, "base\n")

		st := &srStore{Local: filestore.Local{Poll: time.Hour}}
		d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)

		var reads atomic.Int32
		st.mu.Lock()
		st.onAfterRd = func(context.Context, string, []byte, filestore.Identity, error) {
			if reads.Add(1) <= 8 {
				d.mu.Lock()
				d.lookSeq++
				d.mu.Unlock()
			}
		}
		st.mu.Unlock()

		d.CheckDisk()
		if got := reads.Load(); got != 8 {
			t.Fatalf("reads at cap = %d, want 8", got)
		}
		d.mu.Lock()
		owedAtCap := d.lookOwed
		d.mu.Unlock()
		if !owedAtCap {
			t.Fatalf("lookOwed was cleared at retry cap (dropped silently)")
		}

		// A flight starts and writes the file, and an outside edit lands right after
		// Replace; end() drains lookOwed from the cap and merges the outside edit.
		r39Type(t, d, "base", "mine ")
		var repOnce atomic.Bool
		st.mu.Lock()
		st.onReplace = func(ctx context.Context, name string, expect filestore.Expect, hash filestore.Hash, data []byte, opt filestore.Options) (filestore.Result, error, bool) {
			if repOnce.CompareAndSwap(false, true) {
				res, err := st.Local.Replace(ctx, name, expect, hash, data, opt)
				writeAside(t, p, "mine base\nfrom_cap_flight_end\n")
				return res, err, true
			}
			return filestore.Result{}, nil, false
		}
		st.mu.Unlock()

		d.Save(false)
		d.WaitSave()

		d.mu.Lock()
		owedAfter := d.lookOwed
		d.mu.Unlock()
		if owedAfter {
			t.Fatalf("flight end did not drain lookOwed left from retry cap")
		}
		if got := r39Text(d); got != "mine base\nfrom_cap_flight_end\n" {
			sv, why := d.Status()
			t.Fatalf("flight end did not observe disk edit via lookOwed: buf=%q Status=(%v, %q)", got, sv, why)
		}
	})
}
