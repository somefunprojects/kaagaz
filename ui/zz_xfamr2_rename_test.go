// Cross-family review round 2 of ui/rename.go and view/external.go (commit a16e199f1).

package ui

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

type xfamr2RenameStore struct {
	filestore.Local
	failNext   atomic.Bool
	writeOnErr atomic.Pointer[[]byte]
}

func (s *xfamr2RenameStore) Replace(ctx context.Context, path string, expect filestore.Expect, hash filestore.Hash, data []byte, opt filestore.Options) (filestore.Result, error) {
	if s.failNext.Swap(false) {
		if p := s.writeOnErr.Swap(nil); p != nil {
			_ = os.WriteFile(path, *p, 0o644)
		}
		return filestore.Result{}, filestore.ErrUnknownOutcome
	}
	return s.Local.Replace(ctx, path, expect, hash, data, opt)
}

// BIG: bufferIsAskedLocked caches (askRev, askFor) without d.format. After a
// BOM-only external merge updates d.format.BOM to true at the same buffer Rev,
// a subsequent SaveDiskChanged for the non-BOM hash hits the stale cache:
// SeenAs() returns (hash(no-BOM), Format{UTF8, BOM: true}, true) while
// Modified()==false and DiskConflict()==false. validateRenameResult then
// accepts a valid FromOpen:false rename for the non-BOM disk file and subtracts
// bomShift=3 from every byte offset, silently corrupting unrelated code.
func TestZZXfamR2RenameStaleAskedFormatBOMCorruptsBuffer(t *testing.T) {
	const v0 = "package p\n\nfunc Foo() int {\n\treturn Foo() + 1\n}\n"
	const v2 = "package p\n\n// v2\nfunc Foo() int {\n\treturn Foo() + 1\n}\n"
	v2BOM := "\xef\xbb\xbf" + v2

	store := &xfamr2RenameStore{Local: filestore.Local{Poll: time.Hour}}
	w, dir, s := newXfamRenameWorkspaceWithStore(t, map[string]string{"a.go": v0}, "a.go", store)
	path := filepath.Join(dir, "a.go")

	// 1. In-doubt save + external write of v2 (no BOM) -> SaveDiskChanged(v2).
	w.cur.ed.Replace(s.h, w.cur.doc.Buf.Snapshot().Rev(), []change.Replace{{Start: 0, End: 0, Text: "// unsaved\n"}}, view.ReplaceOpts{})
	s.frame()
	store.failNext.Store(true)
	if !w.cur.doc.Save(false) {
		t.Fatal("setup: Save 1 did not start")
	}
	w.cur.doc.WaitSave()
	s.frame()
	if err := os.WriteFile(path, []byte(v2), 0o644); err != nil {
		t.Fatal(err)
	}
	w.cur.doc.CheckDisk()
	s.until("conflict 1", func() bool {
		s.frame()
		return w.cur.doc.DiskConflict() && !w.cur.doc.Busy()
	})

	// 2. Edit buffer to v2 verbatim -> bufferIsAskedLocked caches (revR, hash(v2))=true
	//    under format.BOM==false.
	curLen := w.cur.doc.Buf.Snapshot().Text().Len()
	w.cur.ed.Replace(s.h, w.cur.doc.Buf.Snapshot().Rev(), []change.Replace{{Start: 0, End: curLen, Text: v2}}, view.ReplaceOpts{})
	s.settle()
	revR := w.cur.doc.Buf.Snapshot().Rev()
	if w.cur.doc.Modified() || w.cur.doc.DiskConflict() {
		t.Fatalf("setup: expected clean buffer matching v2 (mod=%v conflict=%v)", w.cur.doc.Modified(), w.cur.doc.DiskConflict())
	}

	// 3. Save cleanly (Rev stays R), then merge a BOM-only write (zero text edits,
	//    so Rev stays R while d.format.BOM becomes true).
	if !w.cur.doc.Save(false) {
		t.Fatal("setup: Save 2 did not start")
	}
	w.cur.doc.WaitSave()
	s.settle()
	if err := os.WriteFile(path, []byte(v2BOM), 0o644); err != nil {
		t.Fatal(err)
	}
	w.cur.doc.CheckDisk()
	if !w.cur.doc.MergeDisk(view.Agent) {
		t.Fatal("setup: MergeDisk for BOM-only change did not start")
	}
	w.cur.doc.WaitSave()
	s.settle()
	if _, f, ok := w.cur.doc.SeenAs(); !ok || !f.BOM {
		t.Fatalf("setup: after BOM merge expected BOM=true, got ok=%v fmt=%+v", ok, f)
	}
	if w.cur.doc.Buf.Snapshot().Rev() != revR {
		t.Fatalf("setup: BOM merge changed Rev from %d to %d", revR, w.cur.doc.Buf.Snapshot().Rev())
	}

	// 4. In-doubt save of BOM+v2 (Rev stays R) while an external write reverts
	//    disk to v2 without BOM -> SaveDiskChanged(v2), hitting stale ask cache.
	v2Bytes := []byte(v2)
	store.writeOnErr.Store(&v2Bytes)
	store.failNext.Store(true)
	if !w.cur.doc.Save(false) {
		t.Fatal("setup: Save 3 did not start")
	}
	w.cur.doc.WaitSave()
	w.cur.doc.CheckDisk()
	s.until("checkdisk settled", func() bool {
		s.frame()
		return !w.cur.doc.Busy()
	})
	if w.cur.doc.Buf.Snapshot().Rev() != revR {
		t.Fatalf("setup: Rev changed unexpectedly from %d to %d", revR, w.cur.doc.Buf.Snapshot().Rev())
	}

	// Provider reads the actual non-BOM disk file v2 and returns exact byte offsets for v2.
	a1 := strings.Index(v2, "Foo() int")
	a2 := strings.Index(v2, "Foo() + 1")
	hashV2 := sha256.Sum256([]byte(v2))
	w.SetRename(func(_ context.Context, r RenameRequest) (RenameResult, error) {
		return RenameResult{Files: []RenameFileEdit{{
			Path:     "a.go",
			FromOpen: false,
			DiskHash: hashV2,
			Edits: []RenameTextEdit{
				{Start: a1, End: a1 + 3, NewText: r.NewName},
				{Start: a2, End: a2 + 3, NewText: r.NewName},
			},
		}}}, nil
	})

	caretOn(t, w, s, "Foo() int")
	w.Run(s.h, CmdRename)
	s.frame()
	if w.inp == nil || w.inp.kind != inputRename {
		t.Fatalf("setup: inputRename did not open (msg=%q)", w.Message())
	}
	s.typ("Bar")
	s.press(port.KeyEnter, 0)
	rev2Settle(s, w)

	got := w.cur.ed.Text()
	wantClean := strings.ReplaceAll(v2, "Foo", "Bar")
	if got != v2 && got != wantClean {
		t.Fatalf("rename shifted offsets by stale BOM format and corrupted unrelated code:\ngot:\n%s\nwant either unchanged v2 or clean rename:\n%s\nmessage: %q",
			got, wantClean, w.Message())
	}
}

// BIG: During Reload's bringing(v2) window (between Buf.Apply committing v2 and
// d.mu.Lock updating d.seen to v2), Modified() returns false and DiskConflict()
// returns false, yet SeenAs() still returns old d.seen (hash(v0)). validateRenameResult
// accepts a FromOpen:false answer for v0 and applies v0's byte offsets directly
// to the v2 buffer, silently corrupting unrelated text.
func TestZZXfamR2RenameDuringReloadBringingCorruptsBuffer(t *testing.T) {
	const v0 = "package p\n\nfunc Foo() int {\n\treturn Foo() + 1\n}\n"
	const v2 = "package p\n\n// reloaded longer comment here\nfunc Foo() int {\n\treturn Foo() + 1\n}\n"

	w, dir, s := newRenameWorkspace(t, map[string]string{"a.go": v0}, "a.go", nil)
	path := filepath.Join(dir, "a.go")
	if err := os.WriteFile(path, []byte(v2), 0o644); err != nil {
		t.Fatal(err)
	}

	// Pause Reload deterministically inside d.bringing(v2) right after Buf.Apply
	// (buffer holds v2, d.ext.isLanding makes Modified()==false, d.seen is still v0).
	inWindow := make(chan struct{})
	releaseWindow := make(chan struct{})
	var once sync.Once
	var relOnce sync.Once
	release := func() { relOnce.Do(func() { close(releaseWindow) }) }
	t.Cleanup(release)

	cancel := w.cur.doc.Buf.Subscribe(func(ev buffer.Event) {
		if ev.After.Text().String() != v2 {
			return
		}
		once.Do(func() {
			close(inWindow)
			<-releaseWindow
		})
	})
	defer cancel()

	if !w.cur.doc.Reload() {
		t.Fatal("setup: Reload did not start")
	}
	select {
	case <-inWindow:
	case <-time.After(5 * time.Second):
		t.Fatal("setup: Reload never reached bringing() window")
	}

	if got := w.cur.doc.Buf.Snapshot().Text().String(); got != v2 {
		t.Fatalf("setup: expected buffer to hold v2 in bringing window, got:\n%s", got)
	}
	if w.cur.doc.Modified() || w.cur.doc.DiskConflict() {
		t.Fatalf("setup: expected clean buffer in bringing window (mod=%v conflict=%v)", w.cur.doc.Modified(), w.cur.doc.DiskConflict())
	}

	// Provider returns edits computed on old v0 (DiskHash == sha256(v0)).
	a1 := strings.Index(v0, "Foo() int")
	a2 := strings.Index(v0, "Foo() + 1")
	hashV0 := sha256.Sum256([]byte(v0))
	doneRename := make(chan struct{}, 1)
	w.SetRename(func(_ context.Context, r RenameRequest) (RenameResult, error) {
		defer func() {
			select {
			case doneRename <- struct{}{}:
			default:
			}
		}()
		return RenameResult{Files: []RenameFileEdit{{
			Path:     "a.go",
			FromOpen: false,
			DiskHash: hashV0,
			Edits: []RenameTextEdit{
				{Start: a1, End: a1 + 3, NewText: r.NewName},
				{Start: a2, End: a2 + 3, NewText: r.NewName},
			},
		}}}, nil
	})

	reloadRev := w.cur.doc.Buf.Snapshot().Rev()
	// Buffer.Subscribe serializes event delivery (a subsequent Apply commits to
	// the buffer head immediately, then waits for this subscriber to return).
	// Release the subscriber as soon as rename commits an edit past reloadRev,
	// or when the test finishes after a refusal.
	go func() {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if w.cur.doc.Buf.Snapshot().Rev() != reloadRev {
				release()
				return
			}
			select {
			case <-releaseWindow:
				return
			case <-time.After(time.Millisecond):
			}
		}
		release()
	}()

	s.frame() // sync view to v2 while Reload is paused in bringing()
	caretOn(t, w, s, "Foo() int")
	w.Run(s.h, CmdRename)
	s.frame()
	if w.inp == nil || w.inp.kind != inputRename {
		t.Fatalf("setup: inputRename did not open (msg=%q)", w.Message())
	}
	s.typ("Bar")
	s.press(port.KeyEnter, 0)
	select {
	case <-doneRename:
	case <-time.After(5 * time.Second):
		t.Fatal("setup: rename provider was not called")
	}
	s.until("rename landed", func() bool {
		s.frame()
		return w.inp == nil || (w.inp.rename != nil && !w.inp.rename.running)
	})

	got := w.cur.ed.Text()
	release()
	w.cur.doc.WaitSave()

	wantClean := strings.ReplaceAll(v2, "Foo", "Bar")
	if got != v2 && got != wantClean {
		t.Fatalf("rename applied v0 offsets to v2 buffer during Reload bringing() window (corrupted unrelated text):\ngot:\n%s\nwant either unchanged v2 or clean rename:\n%s\nmessage: %q",
			got, wantClean, w.Message())
	}
}

// SMALL: renameLanded checks only t.doc != q.doc || Rev() != q.rev for the asked
// file (rn.path). When a clean asked file gains a BOM on disk and merges mid-flight
// (zero text edits, so Rev() is unchanged while SeenAs() changes and line-1 disk
// columns shift by 3 bytes), and res.Files edits b.go with empty edits for a.go,
// rename does not refuse and applies edits to b.go.
func TestZZXfamR2RenameAskedFileBOMMergeMidFlightNotInResult(t *testing.T) {
	w, dir, s := newRenameWorkspace(t, map[string]string{
		"a.go": renameRevLine1,
		"b.go": renameSampleB,
	}, "a.go", nil)
	if err := w.Open(s.h, filepath.Join(dir, "b.go"), nil); err != nil {
		t.Fatal(err)
	}
	s.until("b open", func() bool { s.frame(); return w.tabs["b.go"] != nil && !w.Busy() })
	if err := w.Open(s.h, filepath.Join(dir, "a.go"), nil); err != nil {
		t.Fatal(err)
	}
	s.until("a current", func() bool { s.frame(); return w.cur != nil && w.cur.path == "a.go" })

	aPath := filepath.Join(dir, "a.go")
	b1 := strings.Index(renameSampleB, "Foo()")
	hashB := sha256.Sum256([]byte(renameSampleB))
	started, release := make(chan struct{}), make(chan struct{})
	w.SetRename(func(_ context.Context, r RenameRequest) (RenameResult, error) {
		close(started)
		<-release
		return RenameResult{Files: []RenameFileEdit{
			{Path: "a.go", Edits: nil},
			{Path: "b.go", FromOpen: false, DiskHash: hashB, Edits: []RenameTextEdit{{Start: b1, End: b1 + 3, NewText: r.NewName}}},
		}}, nil
	})

	caretOn(t, w, s, "Foo = 1")
	press(t, w, s.h, "F2")
	s.typ("Baz")
	s.press(port.KeyEnter, 0)
	<-started

	// Asked file a.go gains a BOM on disk and merges with zero text edits:
	// Rev() stays equal to q.rev, while SeenAs() (disk bytes & BOM) changes.
	revBefore := w.tabs["a.go"].doc.Buf.Snapshot().Rev()
	if !renameRevMerge(t, w.tabs["a.go"].doc, aPath, []byte("\xef\xbb\xbf"+renameRevLine1)) {
		t.Fatal("setup: BOM-only merge did not complete")
	}
	if w.tabs["a.go"].doc.Buf.Snapshot().Rev() != revBefore {
		t.Fatalf("setup: BOM merge unexpectedly changed Rev")
	}
	close(release)
	rev2Settle(s, w)

	if got := w.tabs["b.go"].ed.Text(); got != renameSampleB {
		t.Fatalf("asked file a.go changed on disk (gained BOM) mid-flight, yet rename applied edits to b.go:\n%s\nmessage: %q",
			got, w.Message())
	}
}
