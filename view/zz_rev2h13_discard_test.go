package view

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

type rev2h13HookStore struct {
	base      filestore.Store
	mu        sync.Mutex
	onRead    func(ctx context.Context, name string) ([]byte, filestore.Identity, error)
	onReplace func(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, o filestore.Options) (filestore.Result, error)
}

func (s *rev2h13HookStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	s.mu.Lock()
	fn := s.onRead
	s.mu.Unlock()
	if fn != nil {
		return fn(ctx, name)
	}
	return s.base.Read(ctx, name)
}

func (s *rev2h13HookStore) Stat(ctx context.Context, name string) (filestore.Identity, error) {
	return s.base.Stat(ctx, name)
}

func (s *rev2h13HookStore) Replace(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, o filestore.Options) (filestore.Result, error) {
	s.mu.Lock()
	fn := s.onReplace
	s.mu.Unlock()
	if fn != nil {
		return fn(ctx, name, expect, h, content, o)
	}
	return s.base.Replace(ctx, name, expect, h, content, o)
}

func (s *rev2h13HookStore) Watch(name string, fn func(filestore.Identity)) (func(), error) {
	return s.base.Watch(name, fn)
}

func (s *rev2h13HookStore) RemoveLeftovers(ctx context.Context, name string) error {
	return s.base.RemoveLeftovers(ctx, name)
}

func rev2h13Edit(t *testing.T, d *Document, text string) {
	t.Helper()
	snap := d.Buf.Snapshot()
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: snap.Text().Len(), End: snap.Text().Len(), Text: text})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Buf.Apply(buffer.Tx{Actor: Human, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
}

// BIG: Undiscard() during an in-flight FlightDiscard (e.g. the user reopens the
// file while FlightDiscard is reading from disk) must cancel the discard and
// keep the user's unsaved text. Currently reloadFn only checks typedSince and
// ignores d.discard == nil, overwriting the buffer with the old disk text.
func TestZZRev2H13UndiscardDuringInFlightDiscardPreservesUnsavedText(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/a.go"
	local := filestore.Local{Poll: time.Hour}
	if err := os.WriteFile(path, []byte("package a\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	readEntered := make(chan struct{}, 1)
	releaseRead := make(chan struct{})
	var relOnce sync.Once
	defer relOnce.Do(func() { close(releaseRead) })

	var blockMu sync.Mutex
	blocking := false

	st := &rev2h13HookStore{
		base: local,
		onRead: func(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
			blockMu.Lock()
			b := blocking
			blockMu.Unlock()
			if b {
				select {
				case readEntered <- struct{}{}:
				default:
				}
				<-releaseRead
			}
			return local.Read(ctx, name)
		},
	}

	doc, err := OpenDocument(context.Background(), st, path, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	rev2h13Edit(t, doc, "// my unsaved work\n")
	if cs := doc.CloseState(); cs.Kept != KeptUnsaved {
		t.Fatalf("premise: expected KeptUnsaved, got %+v", cs)
	}

	blockMu.Lock()
	blocking = true
	blockMu.Unlock()

	doc.Discard()

	select {
	case <-readEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: FlightDiscard never entered Store.Read")
	}

	// User reopens the file (Undiscard) without typing yet while FlightDiscard is reading.
	doc.Undiscard()

	blockMu.Lock()
	blocking = false
	blockMu.Unlock()
	relOnce.Do(func() { close(releaseRead) })

	doc.WaitSave()

	got := doc.Buf.Snapshot().Text().String()
	if !strings.Contains(got, "// my unsaved work\n") {
		t.Fatalf("Undiscard() during in-flight FlightDiscard lost user's unsaved text: buffer=%q, CloseState=%+v", got, doc.CloseState())
	}
	if cs := doc.CloseState(); cs.Kept != KeptUnsaved {
		t.Fatalf("after Undiscard() preserved unsaved text, CloseState=%+v, want KeptUnsaved", cs)
	}
}

// BIG: Typing a new edit during an in-flight FlightDiscard and then pressing
// cmd-S (Save(false)) silently drops the save because discardingLocked returns
// true unconditionally whenever d.flight == FlightDiscard, ignoring typedSince.
func TestZZRev2H13TypingAndSaveDuringInFlightDiscardDoesNotDropSave(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/a.go"
	local := filestore.Local{Poll: time.Hour}
	if err := os.WriteFile(path, []byte("package a\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	readEntered := make(chan struct{}, 1)
	releaseRead := make(chan struct{})
	var relOnce sync.Once
	defer relOnce.Do(func() { close(releaseRead) })

	var blockMu sync.Mutex
	blocking := false

	st := &rev2h13HookStore{
		base: local,
		onRead: func(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
			blockMu.Lock()
			b := blocking
			blockMu.Unlock()
			if b {
				select {
				case readEntered <- struct{}{}:
				default:
				}
				<-releaseRead
			}
			return local.Read(ctx, name)
		},
	}

	doc, err := OpenDocument(context.Background(), st, path, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	rev2h13Edit(t, doc, "// first\n")

	blockMu.Lock()
	blocking = true
	blockMu.Unlock()

	doc.Discard()

	select {
	case <-readEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: FlightDiscard never entered Store.Read")
	}

	// User types a new edit (cancelling the discard) and immediately presses cmd-S.
	rev2h13Edit(t, doc, "// keep and save\n")
	saved := doc.Save(false)

	blockMu.Lock()
	blocking = false
	blockMu.Unlock()
	relOnce.Do(func() { close(releaseRead) })

	doc.WaitSave()

	data, _, err := local.Read(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if !saved || !strings.Contains(string(data), "// keep and save\n") {
		t.Fatalf("cmd-S after typing during FlightDiscard was silently dropped: Save()=%v, disk=%q, CloseState=%+v", saved, string(data), doc.CloseState())
	}
}
