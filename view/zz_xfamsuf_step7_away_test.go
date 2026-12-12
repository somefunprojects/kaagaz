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

type xfStep7Store struct {
	filestore.Local
	moveFrom string
	moveTo   string
	armMove  atomic.Bool
}

func (s *xfStep7Store) Replace(ctx context.Context, path string, expect filestore.Expect, hash filestore.Hash, data []byte, opt filestore.Options) (filestore.Result, error) {
	res, err := s.Local.Replace(ctx, path, expect, hash, data, opt)
	if err == nil && s.armMove.Swap(false) {
		_ = os.Rename(s.moveFrom, s.moveTo)
	}
	return res, err
}

// TestZZXfamSufStep7AwaySaveLeavesStaleFormat proves that when a save writes
// new-EOL bytes into the held folder and the folder is moved before R109 step 7
// checks at.Where(d.Path), write() updates d.seen to the written bytes' hash
// without updating d.format. SeenAs immediately pairs the new hash with the
// stale LF format, and even after the folder is moved back and CheckDisk runs,
// lookLanded takes the id.SameContent(d.seen) branch so d.format stays stale
// permanently while StampSure reports sure=true.
func TestZZXfamSufStep7AwaySaveLeavesStaleFormat(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	subMoved := filepath.Join(root, "sub.moved")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(sub, "a.go")
	if err := os.WriteFile(path, []byte(sfLF), 0o644); err != nil {
		t.Fatal(err)
	}
	st := &xfStep7Store{
		Local:    filestore.Local{Poll: time.Hour},
		moveFrom: sub,
		moveTo:   subMoved,
	}
	d, err := OpenDocument(context.Background(), st, path, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)

	sfSet(t, d, sfCRLF)
	st.armMove.Store(true)
	sfSave(t, d)

	if !d.DiskConflict() {
		t.Fatal("premise: expected R109 step 7 away DiskConflict after folder moved mid-save")
	}
	movedData, err := os.ReadFile(filepath.Join(subMoved, "a.go"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := buffer.Open(bytes.NewReader(movedData), buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	wantFmt := b.Snapshot().Format()
	if wantFmt.EOL != buffer.CRLF {
		t.Fatalf("premise: written file format is %+v, want CRLF", wantFmt)
	}

	h, gotFmt, ok := d.SeenAs()
	if !ok || h != sha256.Sum256(movedData) {
		t.Fatalf("premise: step 7 did not record written hash in d.seen (ok=%v)", ok)
	}
	if gotFmt != wantFmt {
		t.Errorf("after step 7: SeenAs paired written CRLF hash with stale format %+v (want %+v)", gotFmt, wantFmt)
	}

	// Move the folder back so the path names the held folder again.
	if err := os.Rename(subMoved, sub); err != nil {
		t.Fatal(err)
	}
	d.CheckDisk()
	_, _, _, stampFmt, sure := d.StampSure()
	if !sure {
		t.Fatal("premise: expected StampSure sure=true after folder returned and CheckDisk ran")
	}
	if _, gotFmt2, _ := d.SeenAs(); gotFmt2 != wantFmt || stampFmt != wantFmt {
		t.Fatalf("after folder returned: SeenAs format %+v / StampSure format %+v stayed stale; disk format is %+v", gotFmt2, stampFmt, wantFmt)
	}
}
