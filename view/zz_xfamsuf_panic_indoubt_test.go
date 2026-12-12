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
	"github.com/somefunprojects/kaagaz/view/filestore"
)

type xfPanicStore struct {
	filestore.Local
	panicNext atomic.Bool
}

func (s *xfPanicStore) Replace(ctx context.Context, path string, expect filestore.Expect, hash filestore.Hash, data []byte, opt filestore.Options) (filestore.Result, error) {
	if s.panicNext.Swap(false) {
		_ = os.WriteFile(path, data, 0o644)
		panic("injected store panic after write")
	}
	return s.Local.Replace(ctx, path, expect, hash, data, opt)
}

// TestZZXfamSufPanicInStoreLeavesStaleFormatOnLand proves that when a save in a
// new line-ending format panics inside Store.Replace after writing the bytes
// (after enterStore set r.left=true, before write() reached r.format=format),
// flightPanicked settles the save as SaveUnknown with the stale pre-save
// r.format. When CheckDisk later confirms those bytes on disk (d.landed),
// Document.format is set to the stale format, so SeenAs pairs the new CRLF hash
// with the old LF format.
func TestZZXfamSufPanicInStoreLeavesStaleFormatOnLand(t *testing.T) {
	old := settleRead
	settleRead = 0
	t.Cleanup(func() { settleRead = old })

	path := filepath.Join(t.TempDir(), "a.go")
	if err := os.WriteFile(path, []byte(sfLF), 0o644); err != nil {
		t.Fatal(err)
	}
	st := &xfPanicStore{Local: filestore.Local{Poll: time.Hour}}
	d, err := OpenDocument(context.Background(), st, path, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)

	panicked := atomic.Bool{}
	d.SetOnPanic(func(string, any, []byte) { panicked.Store(true) })

	sfSet(t, d, sfCRLF)
	st.panicNext.Store(true)
	sfSave(t, d)

	if !panicked.Load() {
		t.Fatal("premise: expected Store.Replace panic to be reported")
	}
	if !d.InDoubt() {
		t.Fatal("premise: expected panicked save after enterStore to be InDoubt")
	}

	d.CheckDisk() // finds the CRLF bytes written before the panic: save landed

	if d.InDoubt() || d.Modified() {
		t.Fatalf("premise: expected landed save to clear InDoubt (%v) and Modified (%v)", d.InDoubt(), d.Modified())
	}
	diskData, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := buffer.Open(bytes.NewReader(diskData), buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	wantFmt := b.Snapshot().Format()
	h, gotFmt, ok := d.SeenAs()
	if !ok || h != sha256.Sum256(diskData) {
		t.Fatalf("premise: SeenAs hash does not match disk (ok=%v)", ok)
	}
	if gotFmt != wantFmt {
		t.Fatalf("SeenAs format is stale %+v after panicked in-doubt save landed; disk format is %+v", gotFmt, wantFmt)
	}
}
