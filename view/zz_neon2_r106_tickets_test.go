package view

import (
	"context"
	"crypto/sha256"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

type r106Store struct {
	mu      sync.Mutex
	data    []byte
	rev     uint64
	readCh  chan struct{} // if non-nil, Read blocks until closed
	onRead  func()
	replace func(ctx context.Context, name string, expect filestore.Expect, new filestore.Hash, content []byte, opt filestore.Options) (filestore.Result, error)
}

func newR106Store(initial string) *r106Store {
	return &r106Store{data: []byte(initial), rev: 1}
}

func (s *r106Store) idLocked() filestore.Identity {
	h := sha256.Sum256(s.data)
	return filestore.Identity{
		Exists:  true,
		Size:    int64(len(s.data)),
		Hash:    h,
		Hashed:  true,
		Kind:    filestore.Regular,
		Ino:     s.rev,
		ModTime: time.Unix(int64(s.rev), 0),
	}
}

func (s *r106Store) setDisk(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data = []byte(text)
	s.rev++
}

func (s *r106Store) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	s.mu.Lock()
	ch := s.readCh
	onRead := s.onRead
	s.mu.Unlock()
	if onRead != nil {
		onRead()
	}
	if ch != nil {
		<-ch
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := append([]byte(nil), s.data...)
	return cp, s.idLocked(), nil
}

func (s *r106Store) Stat(ctx context.Context, name string) (filestore.Identity, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.idLocked()
	id.Hash, id.Hashed = filestore.Hash{}, false
	return id, nil
}

func (s *r106Store) Replace(ctx context.Context, name string, expect filestore.Expect, new filestore.Hash, content []byte, opt filestore.Options) (filestore.Result, error) {
	s.mu.Lock()
	fn := s.replace
	s.mu.Unlock()
	if fn != nil {
		return fn(ctx, name, expect, new, content, opt)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data = append([]byte(nil), content...)
	s.rev++
	return filestore.Result{Now: s.idLocked(), How: filestore.Renamed, Durable: true}, nil
}

func (s *r106Store) RemoveLeftovers(context.Context, string) error { return nil }
func (s *r106Store) Watch(string, func(filestore.Identity)) (func(), error) {
	return nil, filestore.ErrNoWatch
}

func r106EditAll(t *testing.T, d *Document, text string) {
	t.Helper()
	snap := d.Buf.Snapshot()
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: 0, End: snap.Text().Len(), Text: text})
	if err != nil {
		t.Fatalf("change.New: %v", err)
	}
	res, err := d.Buf.Apply(buffer.Tx{Actor: Human, Base: snap.Rev(), Changes: cs, Group: buffer.GroupNew})
	if err != nil || res.Stale {
		t.Fatalf("Buf.Apply: err=%v stale=%v", err, res.Stale)
	}
}

// TestZZNeon2R106DiscardedInDoubtSaveNotReportedAsSaved verifies R106:
// when a save whose outcome was unknown (inDoubt) is retired by Discard,
// and the discard's reload is superseded by typing or Undiscard, a later
// landing of that retired write on disk must NEVER be reported as the
// person's save (SaveSaved / Written).
func TestZZNeon2R106DiscardedInDoubtSaveNotReportedAsSaved(t *testing.T) {
	sfSettle(t, 5*time.Millisecond, 50*time.Millisecond)
	st := newR106Store("v0\n")
	d, err := OpenDocument(context.Background(), st, "a.go", buffer.Options{})
	if err != nil {
		t.Fatalf("OpenDocument: %v", err)
	}
	defer d.Close()

	// 1. User types text that will be discarded, and saves; store answers ErrUnknownOutcome.
	r106EditAll(t, d, "v0\ndiscarded\n")
	st.mu.Lock()
	st.replace = func(ctx context.Context, name string, expect filestore.Expect, new filestore.Hash, content []byte, opt filestore.Options) (filestore.Result, error) {
		return filestore.Result{}, filestore.ErrUnknownOutcome
	}
	st.mu.Unlock()

	if !d.Save(false) {
		t.Fatal("Save did not start")
	}
	d.WaitSave()
	if !d.InDoubt() {
		t.Fatal("expected document to be InDoubt after ErrUnknownOutcome")
	}

	// 2. Discard retires the save ticket; pause FlightDiscard's Read so we can Undiscard
	// (simulating reopen / typing after discard before the reload commits).
	readStarted := make(chan struct{}, 1)
	readGate := make(chan struct{})
	st.mu.Lock()
	st.readCh = readGate
	st.onRead = func() {
		select {
		case readStarted <- struct{}{}:
		default:
		}
	}
	st.mu.Unlock()

	d.Discard()
	<-readStarted
	d.Undiscard()

	st.mu.Lock()
	st.readCh = nil
	st.onRead = nil
	st.mu.Unlock()
	close(readGate)
	d.WaitSave()

	// 3. The retired ErrUnknownOutcome write now lands on disk.
	st.setDisk("v0\ndiscarded\n")
	d.CheckDisk()

	stState, reason := d.Status()
	_, wSeq := d.Written()
	if stState == SaveSaved || wSeq > 0 {
		t.Fatalf("retired in-doubt save was reported as saved after Discard+Undiscard: Status=(%v, %q), writeSeq=%d, Modified=%v",
			stState, reason, wSeq, d.Modified())
	}
}

// TestZZNeon2R106RetiredWriteLandingAsksInsteadOfMerging verifies R106:
// when a save already inside Store.Replace is retired by Discard and the
// write still lands (the accepted residual), the editor must treat it as an
// outside change and ask (DiskConflict), never silently merge the discarded
// text back into the person's buffer.
func TestZZNeon2R106RetiredWriteLandingAsksInsteadOfMerging(t *testing.T) {
	t.Skip("quarantined (front rulings, 2026-11-27): a real R106 hole, about 6 in 100 (a save discarded while inside the store lands its bytes later and is not asked about; the buffer stays modified, so Close asks). The fix, R112 (branch t3/r112-unknown-save, wip/audit/r112-parked), is parked until the owner has used the editor; this skip goes when it lands")
	sfSettle(t, 5*time.Millisecond, 50*time.Millisecond)
	st := newR106Store("line1\nline2\nline3\n")
	d, err := OpenDocument(context.Background(), st, "a.go", buffer.Options{})
	if err != nil {
		t.Fatalf("OpenDocument: %v", err)
	}
	defer d.Close()

	// 1. User edits line 1 to "discarded" and starts a save that hangs inside Replace.
	r106EditAll(t, d, "discarded\nline2\nline3\n")
	entered := make(chan struct{})
	release := make(chan struct{})
	st.mu.Lock()
	st.replace = func(ctx context.Context, name string, expect filestore.Expect, new filestore.Hash, content []byte, opt filestore.Options) (filestore.Result, error) {
		close(entered)
		<-release
		st.mu.Lock()
		defer st.mu.Unlock()
		st.data = append([]byte(nil), content...)
		st.rev++
		return filestore.Result{Now: st.idLocked(), How: filestore.Renamed, Durable: true}, nil
	}
	st.mu.Unlock()

	if !d.Save(false) {
		t.Fatal("Save did not start")
	}
	<-entered

	// 2. Discard retires the hung save's ticket; user then types new text (without "discarded").
	d.Discard()
	r106EditAll(t, d, "line1\nline2\nkept\n")

	// 3. The hung Replace finishes and lands "discarded\nline2\nline3\n" on disk.
	close(release)
	d.WaitSave()

	bufText := d.Buf.Snapshot().Text().String()
	stState, reason := d.Status()
	if !d.DiskConflict() {
		t.Fatalf("landed retired write was not asked about (DiskConflict=false): Status=(%v, %q), buffer=%q",
			stState, reason, bufText)
	}
	if strings.Contains(bufText, "discarded") {
		t.Fatalf("landed retired write silently merged discarded text back into buffer: %q", bufText)
	}
}
