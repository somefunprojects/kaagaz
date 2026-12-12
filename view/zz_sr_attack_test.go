package view

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// srStore wraps filestore.Local with hooks before/after Read and Replace
// so tests can deterministically interleave looks, saves, refusals,
// answers, and agent edits.
type srStore struct {
	filestore.Local
	mu         sync.Mutex
	onBeforeRd func(ctx context.Context, name string)
	onAfterRd  func(ctx context.Context, name string, data []byte, id filestore.Identity, err error)
	onReplace  func(ctx context.Context, name string, expect filestore.Expect, hash filestore.Hash, data []byte, opt filestore.Options) (filestore.Result, error, bool)
}

func (s *srStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	s.mu.Lock()
	bef, aft := s.onBeforeRd, s.onAfterRd
	s.mu.Unlock()
	if bef != nil {
		bef(ctx, name)
	}
	data, id, err := s.Local.Read(ctx, name)
	if aft != nil {
		aft(ctx, name, data, id, err)
	}
	return data, id, err
}

func (s *srStore) Replace(ctx context.Context, name string, expect filestore.Expect, hash filestore.Hash, data []byte, opt filestore.Options) (filestore.Result, error) {
	s.mu.Lock()
	fn := s.onReplace
	s.mu.Unlock()
	if fn != nil {
		if res, err, handled := fn(ctx, name, expect, hash, data, opt); handled {
			return res, err
		}
	}
	return s.Local.Replace(ctx, name, expect, hash, data, opt)
}

// srHoldOnce returns a hook that blocks only the first caller (never
// subsequent concurrent callers) until release is closed.
func srHoldOnce() (hook func(), held <-chan struct{}, release chan struct{}) {
	var fired atomic.Bool
	h := make(chan struct{})
	rel := make(chan struct{})
	return func() {
		if fired.CompareAndSwap(false, true) {
			close(h)
			<-rel
		}
	}, h, rel
}

func srAgentInsert(t *testing.T, d *Document, text string) {
	t.Helper()
	snap := d.Buf.Snapshot()
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: 0, End: 0, Text: text})
	if err != nil {
		t.Fatal(err)
	}
	turn := d.Buf.BeginTurn(Agent)
	defer d.Buf.EndTurn(turn)
	res, err := d.Buf.Apply(buffer.Tx{Actor: Agent, Base: snap.Rev(), Changes: cs, Turn: turn})
	if err != nil || len(res.Conflicts) > 0 {
		t.Fatalf("agent edit failed: err=%v conflicts=%d", err, len(res.Conflicts))
	}
}

// BIG 1 (save-succeeds variant): A look begins in rebind while dir
// temporarily points to wrongDir; its Read binds wrongDir and pauses before
// returning. dir is swapped back to origDir and a save succeeds cleanly.
// When the look returns, rebind overwrites d.at to wrongDir (clobbering the
// document's live identity after a successful save).
func TestZZSRRebindClobbersIdentityAfterSuccessfulSave(t *testing.T) {
	top := t.TempDir()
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

	origAt := d.HeldAt()

	// Temporarily swap dir -> dir_orig and place wrongDir at dir.
	if err := os.Rename(dir, filepath.Join(top, "dir_orig")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, "wrong\n")

	// Hold AFTER Local.Read inside rebind (after Binder already took wrongDir).
	hold, held, release := srHoldOnce()
	st.mu.Lock()
	st.onAfterRd = func(context.Context, string, []byte, filestore.Identity, error) { hold() }
	st.mu.Unlock()

	lookDone := zzLook(d)
	select {
	case <-held:
	case <-time.After(5 * time.Second):
		t.Fatal("rebind read never completed")
	}

	// Swap origDir back to dir, edit, and save cleanly.
	if err := os.Rename(dir, filepath.Join(top, "dir_wrong")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(top, "dir_orig"), dir); err != nil {
		t.Fatal(err)
	}
	r39Type(t, d, "base", "mine ")
	d.Save(false)
	d.WaitSave()
	if sv, why := d.Status(); sv != SaveSaved || d.Modified() {
		t.Fatalf("premise: save to restored origDir failed: (%v, %q) mod=%v", sv, why, d.Modified())
	}

	// Release stale look's rebind.
	close(release)
	<-lookDone

	if d.HeldAt() != origAt {
		t.Errorf("stale rebind clobbered d.at after a successful save")
	}
	// A subsequent edit and save to the unchanged origDir must succeed, not refuse.
	r39Type(t, d, "mine", "more ")
	d.Save(false)
	d.WaitSave()
	if sv, why := d.Status(); sv != SaveSaved {
		t.Errorf("save after stale rebind failed: (%v, %q)", sv, why)
	}
}

// BIG 2: startAskedLocked (view/document.go:678-691) is a 4th refusal path
// that refuses a queued cmd-S, appends "; not saved", and arms d.awayArmed,
// WITHOUT incrementing d.refusals. A look that began before that refusal
// then lands in lookLanded with d.refusals == ref and d.seen == seen,
// wipes SaveDiskChanged to SaveIdle, loses the question, AND leaves
// d.awayArmed armed so the next cmd-S writes to the wrong file with no
// question shown.
func TestZZSRQueuedSaveRefusalDoesNotBumpRefusals(t *testing.T) {
	top := t.TempDir()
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

	// Start look L1 before the refusal and hold it inside Store.Read.
	readHold, readHeld, readRelease := srHoldOnce()
	st.mu.Lock()
	st.onBeforeRd = func(context.Context, string) { readHold() }
	st.mu.Unlock()

	l1 := zzLook(d)
	select {
	case <-readHeld:
	case <-time.After(5 * time.Second):
		t.Fatal("L1 read never started")
	}

	// Start Save #1 and hold it inside Replace; it will fail with a plain
	// error (leaving d.seen and d.refusals unchanged), then run look(afterOther).
	var repFired atomic.Bool
	repHeld := make(chan struct{})
	repRelease := make(chan struct{})
	st.mu.Lock()
	st.onReplace = func(context.Context, string, filestore.Expect, filestore.Hash, []byte, filestore.Options) (filestore.Result, error, bool) {
		if repFired.CompareAndSwap(false, true) {
			close(repHeld)
			<-repRelease
			return filestore.Result{}, errors.New("transient store error"), true
		}
		return filestore.Result{}, nil, false
	}
	st.mu.Unlock()

	d.Save(false) // Save #1
	select {
	case <-repHeld:
	case <-time.After(5 * time.Second):
		t.Fatal("Save #1 never reached Replace")
	}

	// Move dir away while Save #1 is in flight, and queue Save #2 (cmd-S).
	if err := os.Rename(dir, filepath.Join(top, "dir2")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, "OTHER\n")

	t2, ok := d.SaveTicket(false) // Save #2 queued in d.asked
	if !ok {
		t.Fatal("premise: Save #2 was not queued")
	}

	// Release Save #1: fails transiently, its look(afterOther) raises awayLocked,
	// and end() -> startAskedLocked REFUSES Save #2 and arms d.awayArmed
	// without bumping d.refusals.
	close(repRelease)
	d.WaitSave()

	if out, _ := d.Outcome(t2); out != SaveRefused {
		t.Fatalf("premise: Save #2 outcome = %v, want SaveRefused", out)
	}
	if !zzAsking(d) {
		sv, why := d.Status()
		t.Fatalf("premise: expected SaveDiskChanged after Save #2 refusal, got (%v, %q)", sv, why)
	}

	// Now release L1, which began BEFORE Save #2 was refused.
	close(readRelease)
	<-l1

	if !zzAsking(d) {
		sv, why := d.Status()
		t.Errorf("look begun before queued-save refusal wiped its question: status=(%v, %q), DiskConflict=%v", sv, why, d.DiskConflict())
	}

	// Because d.awayArmed stayed armed while the question disappeared, cmd-S
	// now silently overwrites OTHER in dir/a.go with no question shown.
	d.Save(false)
	d.WaitSave()
	if got := readFile(t, p); got != "OTHER\n" && !zzAsking(d) {
		t.Errorf("cmd-S after lost question overwrote dir/a.go silently: got %q", got)
	}
}

// BIG 3a: A question raised by another look (file deleted on disk) is wiped
// to SaveIdle by an older look that read the pre-deletion bytes before the
// delete and landed after the newer look. Status says SaveIdle while the
// file is deleted on disk (and on a clean tab, CloseState().Asks() is false).
func TestZZSRStaleLookWipesDeletedQuestionToIdle(t *testing.T) {
	top := t.TempDir()
	p := filepath.Join(top, "a.go")
	writeAside(t, p, "base\n")

	st := &srStore{Local: filestore.Local{Poll: time.Hour}}
	d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)

	// Hold L1 AFTER it reads "base\n" from disk, before lookLanded.
	hold, held, release := srHoldOnce()
	st.mu.Lock()
	st.onAfterRd = func(context.Context, string, []byte, filestore.Identity, error) { hold() }
	st.mu.Unlock()

	l1 := zzLook(d)
	select {
	case <-held:
	case <-time.After(5 * time.Second):
		t.Fatal("L1 read never finished")
	}

	// Delete the file and let L2 raise the "deleted" question.
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	d.CheckDisk()
	if !zzAsking(d) {
		sv, why := d.Status()
		t.Fatalf("premise: L2 did not raise deleted question: (%v, %q)", sv, why)
	}

	// Release L1 with its stale "base\n" read.
	close(release)
	<-l1

	sv, why := d.Status()
	if sv == SaveIdle || !d.DiskConflict() {
		t.Fatalf("stale look wiped deleted question to (%v, %q) while file is absent on disk (CloseState.Asks=%v)", sv, why, d.CloseState().Asks())
	}
}

// BIG 3b: R106 ghost question wiped by a stale look, causing the discarded
// save's bytes to be SILENTLY MERGED into the buffer on the next look
// (because ghostAsked already consumed the one-shot ghost record).
func TestZZSRStaleLookWipesGhostQuestionAndSilentlyMergesDiscardedText(t *testing.T) {
	top := t.TempDir()
	p := filepath.Join(top, "a.go")
	writeAside(t, p, "base\n")

	st := &srStore{Local: filestore.Local{Poll: time.Hour}}
	d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)

	// Type discarded text and start a save that blocks inside Store.Replace.
	r39Type(t, d, "base", "DISCARDED ")
	var repFired atomic.Bool
	repHeld := make(chan struct{})
	repRelease := make(chan struct{})
	st.mu.Lock()
	st.onReplace = func(ctx context.Context, name string, expect filestore.Expect, hash filestore.Hash, data []byte, opt filestore.Options) (filestore.Result, error, bool) {
		if repFired.CompareAndSwap(false, true) {
			close(repHeld)
			<-repRelease
			res, err := st.Local.Replace(ctx, name, expect, hash, data, opt)
			return res, err, true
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

	// Discard retires the save (adding it to the ghost book) and reloads "base\n".
	d.Discard()
	d.WaitSave()
	if got := d.Buf.Snapshot().Text().String(); got != "base\n" {
		t.Fatalf("premise: Discard did not reload base: %q", got)
	}

	// Start L1 and hold it AFTER reading "base\n".
	readHold, readHeld, readRelease := srHoldOnce()
	st.mu.Lock()
	st.onAfterRd = func(context.Context, string, []byte, filestore.Identity, error) { readHold() }
	st.mu.Unlock()

	l1 := zzLook(d)
	select {
	case <-readHeld:
	case <-time.After(5 * time.Second):
		t.Fatal("L1 never read base")
	}

	// Let the retired save's Replace land "DISCARDED base\n" on disk and return.
	close(repRelease)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if readFile(t, p) == "DISCARDED base\n" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(30 * time.Millisecond) // allow detached write goroutine to run ghostReturned

	// L2 + MergeDisk sees the ghost, asks ghostWhy, and consumes the ghost record.
	d.CheckDisk()
	d.MergeDisk(Agent)
	d.WaitSave()
	if !zzAsking(d) {
		sv, why := d.Status()
		t.Fatalf("premise: ghost was not asked about: (%v, %q) buf=%q", sv, why, d.Buf.Snapshot().Text().String())
	}

	// Release L1 (which read "base\n" before the ghost landed): wipes ghost question.
	close(readRelease)
	<-l1

	// Next look + merge must NOT silently merge the discarded save's bytes.
	d.CheckDisk()
	d.MergeDisk(Agent)
	d.WaitSave()
	if got := d.Buf.Snapshot().Text().String(); got != "base\n" {
		t.Fatalf("R106 violated: stale look wiped ghost question and next merge silently brought discarded text %q into buffer", got)
	}
}
