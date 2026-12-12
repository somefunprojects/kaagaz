// Cross-family review round 2 of view.Document.SeenAs (commit a16e199f1).

package view

import (
	"bytes"
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

type xfamr2InDoubtStore struct {
	filestore.Local
	failNext   atomic.Bool
	writeOnErr atomic.Pointer[[]byte]
}

func (s *xfamr2InDoubtStore) Replace(ctx context.Context, path string, expect filestore.Expect, hash filestore.Hash, data []byte, opt filestore.Options) (filestore.Result, error) {
	if s.failNext.Swap(false) {
		if p := s.writeOnErr.Swap(nil); p != nil {
			_ = os.WriteFile(path, *p, 0o644)
		}
		return filestore.Result{}, filestore.ErrUnknownOutcome
	}
	return s.Local.Replace(ctx, path, expect, hash, data, opt)
}

func xfamr2ReplaceAll(t *testing.T, d *Document, text string) {
	t.Helper()
	snap := d.Buf.Snapshot()
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: 0, End: snap.Text().Len(), Text: text})
	if err != nil {
		t.Fatal(err)
	}
	res, err := d.Buf.Apply(buffer.Tx{Actor: Human, Base: snap.Rev(), Changes: cs})
	if err != nil || res.Stale {
		t.Fatalf("Apply failed: err=%v stale=%v", err, res.Stale)
	}
}

// BIG: bufferIsAskedLocked caches (askRev, askFor) without d.format and is never
// invalidated when d.format changes (e.g. a BOM-only merge with zero text edits
// that leaves s.Rev() unchanged). A later SaveDiskChanged for the old non-BOM
// hash hits the stale cache: bufferIsAskedLocked falsely returns true, so
// Modified() and DiskConflict() falsely return false, and SeenAs() returns
// (hash(no-BOM), Format{UTF8, BOM: true}, true) — a hash and format that
// contradict each other (encodeAs(snap, format) != hash).
func TestZZXfamR2SeenAsStaleAskCacheAfterFormatChange(t *testing.T) {
	oldSettle := settleRead
	settleRead = 0
	t.Cleanup(func() { settleRead = oldSettle })

	const v0 = "package p\n\nfunc Foo() int {\n\treturn Foo() + 1\n}\n"
	const v2 = "package p\n\n// v2\nfunc Foo() int {\n\treturn Foo() + 1\n}\n"
	v2BOM := "\xef\xbb\xbf" + v2

	dir := t.TempDir()
	path := filepath.Join(dir, "a.go")
	if err := os.WriteFile(path, []byte(v0), 0o644); err != nil {
		t.Fatal(err)
	}
	st := &xfamr2InDoubtStore{Local: filestore.Local{Poll: time.Hour}}
	d, err := OpenDocument(context.Background(), st, path, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)

	// 1. In-doubt save followed by external write of v2 (no BOM).
	xfamr2ReplaceAll(t, d, "// unsaved\n"+v0)
	st.failNext.Store(true)
	if !d.Save(false) {
		t.Fatal("setup: Save 1 did not start")
	}
	d.WaitSave()
	if err := os.WriteFile(path, []byte(v2), 0o644); err != nil {
		t.Fatal(err)
	}
	d.CheckDisk()
	if !d.DiskConflict() {
		t.Fatal("setup: expected DiskConflict after in-doubt save + external v2")
	}

	// 2. Edit buffer to v2 at revision R and query SeenAs so bufferIsAskedLocked
	//    caches (askRev=R, askFor=sha256(v2), askVal=true) while format.BOM==false.
	xfamr2ReplaceAll(t, d, v2)
	revR := d.Buf.Snapshot().Rev()
	if h, f, ok := d.SeenAs(); !ok || h != sha256.Sum256([]byte(v2)) || f.BOM {
		t.Fatalf("setup: unexpected SeenAs after matching v2: ok=%v bom=%v", ok, f.BOM)
	}

	// 3. Save v2 cleanly (clears in-doubt; Rev stays R).
	if !d.Save(false) {
		t.Fatal("setup: Save 2 did not start")
	}
	d.WaitSave()

	// 4. External writer adds a UTF-8 BOM without changing text; merge updates
	//    d.format.BOM to true with zero buffer edits, leaving Rev == R.
	if err := os.WriteFile(path, []byte(v2BOM), 0o644); err != nil {
		t.Fatal(err)
	}
	d.CheckDisk()
	if !d.MergeDisk(Agent) {
		t.Fatal("setup: MergeDisk for BOM-only change did not start")
	}
	d.WaitSave()
	if d.Buf.Snapshot().Rev() != revR {
		t.Fatalf("setup: BOM-only merge changed Rev from %d to %d", revR, d.Buf.Snapshot().Rev())
	}
	if _, f, ok := d.SeenAs(); !ok || !f.BOM {
		t.Fatalf("setup: expected format.BOM==true after BOM merge, got ok=%v fmt=%+v", ok, f)
	}

	// 5. In-doubt save of BOM+v2 (Rev stays R) while an external writer drops the
	//    BOM back to v2 on disk -> SaveDiskChanged with d.disk.Hash == sha256(v2).
	v2Bytes := []byte(v2)
	st.writeOnErr.Store(&v2Bytes)
	st.failNext.Store(true)
	if !d.Save(false) {
		t.Fatal("setup: Save 3 did not start")
	}
	d.WaitSave()
	d.CheckDisk()
	if d.Buf.Snapshot().Rev() != revR {
		t.Fatalf("setup: Rev moved unexpectedly from %d to %d", revR, d.Buf.Snapshot().Rev())
	}

	// Invariant: whenever !Modified() and SeenAs() returns (h, f, true), encoding
	// the buffer in format f must hash to h (here disk has no BOM, format has BOM).
	snap := d.Buf.Snapshot()
	h, f, ok := d.SeenAs()
	if !d.Modified() && ok {
		var enc bytes.Buffer
		if err := encodeAs(&enc, snap, f); err != nil {
			t.Fatal(err)
		}
		if got := sha256.Sum256(enc.Bytes()); got != h {
			t.Fatalf("SeenAs returned contradictory (hash, format) while !Modified() and !DiskConflict()=%v: SeenAs.format=%+v encodes buffer to %x, but SeenAs.hash=%x (disk no-BOM=%x)",
				!d.DiskConflict(), f, got, h, sha256.Sum256([]byte(v2)))
		}
	}
}

// BIG: During Reload's bringing(text) window (between Buf.Apply committing v2
// and d.mu.Lock updating d.seen to v2), Modified() returns false via
// d.ext.isLanding, DiskConflict() returns false, yet SeenAs() still returns
// d.seen.Hash (hash of old v0). Callers like rename and definition that trust
// SeenAs() when !Modified() then match v0's hash against a buffer holding v2.
func TestZZXfamR2SeenAsDuringReloadBringingReturnsOldHash(t *testing.T) {
	const v0 = "package p\n\nfunc Foo() int {\n\treturn Foo() + 1\n}\n"
	const v2 = "package p\n\n// reloaded longer text\nfunc Foo() int {\n\treturn Foo() + 1\n}\n"

	dir := t.TempDir()
	path := filepath.Join(dir, "a.go")
	if err := os.WriteFile(path, []byte(v0), 0o644); err != nil {
		t.Fatal(err)
	}
	st := filestore.Local{Poll: time.Hour}
	d, err := OpenDocument(context.Background(), st, path, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)

	hashV0 := sha256.Sum256([]byte(v0))
	hashV2 := sha256.Sum256([]byte(v2))
	if err := os.WriteFile(path, []byte(v2), 0o644); err != nil {
		t.Fatal(err)
	}

	var observed atomic.Bool
	var mismatch atomic.Bool
	cancel := d.Buf.Subscribe(func(ev buffer.Event) {
		if ev.After.Text().String() != v2 {
			return
		}
		observed.Store(true)
		mod := d.Modified()
		h, _, ok := d.SeenAs()
		if !mod && ok && h == hashV0 {
			mismatch.Store(true)
		}
	})
	defer cancel()

	if !d.Reload() {
		t.Fatal("setup: Reload did not start")
	}
	d.WaitSave()

	if !observed.Load() {
		t.Fatal("setup: subscriber did not observe Reload's commit")
	}
	if mismatch.Load() {
		t.Fatalf("during Reload's bringing() window: buffer already held v2 (%x) and Modified()==false, yet SeenAs() returned old v0 hash (%x)",
			hashV2, hashV0)
	}
}

// SMALL: When a document merged an external change v1 beside unsaved edits
// (leaving d.ext.haveBase=true with base=v1), then entered SaveDiskChanged for
// v2 and the buffer was edited to match v2, Modified() is false and SeenHash()
// returns hash(v2), yet DiskText() checks d.fileText() first and still returns
// file=v1 with same=false.
func TestZZXfamR2SeenAsAndDiskTextDisagreeWhenBufferMatchesAskedDisk(t *testing.T) {
	oldSettle := settleRead
	settleRead = 0
	t.Cleanup(func() { settleRead = oldSettle })

	const v0 = "line 1\nline 2\nline 3\nline 4\nline 5\n"
	const v1 = "line 1\nline 2\nline 3\nline 4\nline 5 agent\n"
	const v2 = "line 1\nline 2\nline 3\nline 4\nline 5 v2\n"

	dir := t.TempDir()
	path := filepath.Join(dir, "a.go")
	if err := os.WriteFile(path, []byte(v0), 0o644); err != nil {
		t.Fatal(err)
	}
	st := &xfamr2InDoubtStore{Local: filestore.Local{Poll: time.Hour}}
	d, err := OpenDocument(context.Background(), st, path, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)

	// 1. User makes an unsaved edit on line 1; external writer edits line 5 ->
	//    merge keeps d.ext.haveBase=true with base=v1.
	xfamr2ReplaceAll(t, d, "line 1 user\nline 2\nline 3\nline 4\nline 5\n")
	if err := os.WriteFile(path, []byte(v1), 0o644); err != nil {
		t.Fatal(err)
	}
	d.CheckDisk()
	if !d.MergeDisk(Agent) {
		t.Fatal("setup: MergeDisk for v1 did not start")
	}
	d.WaitSave()
	if !d.Modified() {
		t.Fatal("setup: expected Modified()==true after merge beside unsaved edit")
	}

	// 2. In-doubt save, then external write of v2 -> SaveDiskChanged with d.disk=v2
	//    while d.ext.haveBase still holds v1.
	st.failNext.Store(true)
	if !d.Save(false) {
		t.Fatal("setup: Save did not start")
	}
	d.WaitSave()
	if err := os.WriteFile(path, []byte(v2), 0o644); err != nil {
		t.Fatal(err)
	}
	d.CheckDisk()
	if !d.DiskConflict() {
		t.Fatal("setup: expected DiskConflict for v2")
	}

	// 3. Edit buffer to match v2 verbatim.
	xfamr2ReplaceAll(t, d, v2)
	if d.Modified() {
		t.Fatal("setup: expected Modified()==false when buffer matches asked disk v2")
	}
	h, ok := d.SeenHash()
	if !ok || h != sha256.Sum256([]byte(v2)) {
		t.Fatalf("setup: expected SeenHash()==hash(v2), got ok=%v", ok)
	}

	file, _, same, err := d.DiskText()
	if err != nil {
		t.Fatal(err)
	}
	if !same || file != v2 {
		t.Fatalf("Modified()==false and SeenHash()==hash(v2), yet DiskText() returned same=%v file=%q (want v2=%q)", same, file, v2)
	}
}
