package view

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// A save that lands sets the document's format to the written bytes' (their
// line endings scanned), so SeenAs pairs the disk's hash with the disk's format.

type sfStore struct {
	filestore.Local
	fail  atomic.Pointer[error] // the next Replace answers this
	write atomic.Bool           // and writes its bytes first
}

func (s *sfStore) Replace(ctx context.Context, path string, expect filestore.Expect, hash filestore.Hash, data []byte, opt filestore.Options) (filestore.Result, error) {
	if p := s.fail.Swap(nil); p != nil {
		if s.write.Load() {
			_ = os.WriteFile(path, data, 0o644)
		}
		return filestore.Result{}, *p
	}
	return s.Local.Replace(ctx, path, expect, hash, data, opt)
}

func sfOpen(t *testing.T, data []byte) (*Document, *sfStore, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "a.go")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	st := &sfStore{Local: filestore.Local{Poll: time.Hour}}
	d, err := OpenDocument(context.Background(), st, path, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d, st, path
}

func sfSet(t *testing.T, d *Document, text string) {
	t.Helper()
	s := d.Buf.Snapshot()
	cs, err := change.New(s.Text().Len(), change.Replace{Start: 0, End: s.Text().Len(), Text: text})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Buf.Apply(buffer.Tx{Actor: Human, Base: s.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
}

func sfSave(t *testing.T, d *Document) {
	t.Helper()
	if !d.Save(false) {
		t.Fatal("premise: save did not start")
	}
	d.WaitSave()
}

// sfDisk checks SeenAs against the file: its hash and its format as Open reads it.
func sfDisk(t *testing.T, d *Document, path string) buffer.Format {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := buffer.Open(bytes.NewReader(data), buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	h, f, ok := d.SeenAs()
	if !ok || h != sha256.Sum256(data) {
		t.Fatalf("SeenAs hash is not the file's (hashed=%v)", ok)
	}
	if want := b.Snapshot().Format(); f != want {
		t.Fatalf("SeenAs format %+v, the file's is %+v", f, want)
	}
	return f
}

const (
	sfLF    = "package p\n\nfunc A() {}\n"
	sfCRLF  = "package p\r\n\r\nfunc A() {}\r\n"
	sfMixed = "package p\n\nfunc A() {}\r\n"
)

func TestSaveFormatNewLineEndings(t *testing.T) {
	d, _, path := sfOpen(t, []byte(sfLF))
	sfSet(t, d, sfMixed)
	sfSave(t, d)
	if f := sfDisk(t, d, path); !f.MixedEOL {
		t.Fatalf("premise: mixed file read as %+v", f)
	}
	sfSet(t, d, sfCRLF)
	sfSave(t, d)
	if f := sfDisk(t, d, path); f.EOL != buffer.CRLF || f.MixedEOL {
		t.Fatalf("CRLF file read as %+v", f)
	}
	// undo moves the text, not the file: the format stays the file's
	if _, err := d.Hist.Undo(Human); err != nil || !d.Modified() {
		t.Fatal("premise: undo after save left the text the file's")
	}
	sfDisk(t, d, path)
}

func TestSaveFormatUTF16KeepsEncodingAndBOM(t *testing.T) {
	enc := func(s string) []byte {
		out := []byte{0xFF, 0xFE}
		for _, r := range s {
			out = append(out, byte(r), 0)
		}
		return out
	}
	d, _, path := sfOpen(t, enc(sfLF))
	sfSet(t, d, sfCRLF)
	sfSave(t, d)
	if f := sfDisk(t, d, path); f.Encoding != buffer.UTF16LE || !f.BOM || f.EOL != buffer.CRLF {
		t.Fatalf("UTF-16 CRLF file read as %+v", f)
	}
}

func TestSaveFormatFailedSaveKeepsFormat(t *testing.T) {
	d, st, path := sfOpen(t, []byte(sfLF))
	sfSet(t, d, sfCRLF)
	e := errors.New("disk full")
	st.fail.Store(&e)
	sfSave(t, d)
	if !d.Modified() {
		t.Fatal("premise: the refused save left the text saved")
	}
	if f := sfDisk(t, d, path); f.EOL != buffer.LF {
		t.Fatalf("LF file read as %+v", f)
	}
}

func TestSaveFormatInDoubtSaveLandsLater(t *testing.T) {
	old := settleRead
	settleRead = 0
	t.Cleanup(func() { settleRead = old })
	d, st, path := sfOpen(t, []byte(sfLF))
	sfSet(t, d, sfCRLF)
	e := filestore.ErrUnknownOutcome
	st.fail.Store(&e)
	st.write.Store(true)
	sfSave(t, d)
	d.CheckDisk() // reads the save's bytes: it landed
	if d.Modified() {
		t.Fatal("premise: the landed save left the text unsaved")
	}
	if f := sfDisk(t, d, path); f.EOL != buffer.CRLF {
		t.Fatalf("CRLF file read as %+v", f)
	}
}

func TestSaveFormatReadOnlyWritesBytesBack(t *testing.T) {
	raw := []byte("package p\r\n\xff\n")
	d, _, path := sfOpen(t, raw)
	if !d.Buf.Snapshot().ReadOnly() {
		t.Fatal("premise: invalid UTF-8 did not open read-only")
	}
	_, before, _ := d.SeenAs()
	if d.Save(true) {
		d.WaitSave()
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, raw) {
		t.Fatal("read-only save changed the file's bytes")
	}
	if _, f, _ := d.SeenAs(); f != before {
		t.Fatalf("read-only save moved the format %+v -> %+v", before, f)
	}
}
