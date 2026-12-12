package view

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"os"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// TestZZXfamSufCleanAsFileLeavesStaleFormat proves that cleanAsFileLocked
// (reached via holdsLocked in lookLanded and merge) updates d.seen and marks
// the document clean without updating d.format when the bytes on disk match the
// buffer's text in a new line-ending format.
func TestZZXfamSufCleanAsFileLeavesStaleFormat(t *testing.T) {
	t.Run("SupersededInDoubtSaveFollowedByFailedSave", func(t *testing.T) {
		old := settleRead
		settleRead = 0
		t.Cleanup(func() { settleRead = old })

		d, st, path := sfOpen(t, []byte(sfLF))
		sfSet(t, d, sfCRLF)

		// Save 1 returns ErrUnknownOutcome without writing yet (write delayed).
		e1 := filestore.ErrUnknownOutcome
		st.fail.Store(&e1)
		st.write.Store(false)
		sfSave(t, d)
		if !d.InDoubt() {
			t.Fatal("premise: save 1 should be InDoubt")
		}

		// Save 2 retires save 1, fails with disk full, while save 1's CRLF bytes
		// reach the disk before save 2's post-save look runs.
		e2 := errors.New("disk full")
		st.fail.Store(&e2)
		st.write.Store(true)
		sfSave(t, d)

		if d.InDoubt() || d.Modified() || d.DiskConflict() {
			t.Fatalf("premise: expected clean tab via holdsLocked (inDoubt=%v mod=%v conflict=%v)", d.InDoubt(), d.Modified(), d.DiskConflict())
		}
		_, _, _, stampFmt, sure := d.StampSure()
		if !sure {
			t.Fatal("premise: expected StampSure sure=true")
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
		if gotFmt != wantFmt || stampFmt != wantFmt {
			t.Fatalf("SeenAs format %+v / StampSure format %+v stayed stale after cleanAsFileLocked; disk format is %+v", gotFmt, stampFmt, wantFmt)
		}
	})

	t.Run("ExternalWriteMatchesDirtyBufferNewEOL", func(t *testing.T) {
		d, _, path := sfOpen(t, []byte(sfLF))
		sfSet(t, d, sfMixed)

		if err := os.WriteFile(path, []byte(sfMixed), 0o644); err != nil {
			t.Fatal(err)
		}
		d.CheckDisk()

		if d.Modified() || d.DiskConflict() {
			t.Fatalf("premise: expected clean tab via holdsLocked (mod=%v conflict=%v)", d.Modified(), d.DiskConflict())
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
			t.Fatalf("SeenAs format %+v stayed stale after external write matched dirty buffer; disk format is %+v", gotFmt, wantFmt)
		}
	})
}
