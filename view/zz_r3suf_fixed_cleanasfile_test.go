package view

import (
	"bytes"
	"crypto/sha256"
	"os"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
)

// TestZZR3SufFixedCleanAsFileStaleFormat proves that formatOf(snap, f) returns
// f (d.format) whenever snap.ReadOnly() is true, assuming every read-only
// snapshot writes bytes in d.format. That fails for a Fixed (SetFixed / roFixed)
// snapshot: Buffer.Fix freezes snap.raw via cur.Encode() (using cur.format and
// cur.text's line endings, not d.format). When lookLanded later finds snap.raw
// on disk, holdsLocked matches via encodeAs -> snap.Encode, and
// cleanAsFileLocked calls seeLocked(id, formatOf(snap, d.format)), pairing the
// disk bytes' hash with the stale d.format.
func TestZZR3SufFixedCleanAsFileStaleFormat(t *testing.T) {
	t.Run("EditedEOLThenFixed", func(t *testing.T) {
		d, _, path := sfOpen(t, []byte(sfLF))
		sfSet(t, d, sfCRLF)
		d.SetFixed("outside")

		if err := os.WriteFile(path, []byte(sfCRLF), 0o644); err != nil {
			t.Fatal(err)
		}
		d.CheckDisk()

		if d.Modified() || d.DiskConflict() {
			t.Fatalf("premise: expected clean tab via holdsLocked (mod=%v conflict=%v)", d.Modified(), d.DiskConflict())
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
			t.Fatalf("SeenAs format %+v / StampSure format %+v stayed stale after cleanAsFileLocked on Fixed doc; disk format is %+v", gotFmt, stampFmt, wantFmt)
		}
	})

	t.Run("BOMMergedThenFixed", func(t *testing.T) {
		old := settleRead
		settleRead = 0
		t.Cleanup(func() { settleRead = old })

		d, _, path := sfOpen(t, []byte(sfLF))
		bomData := append([]byte{0xEF, 0xBB, 0xBF}, []byte(sfLF)...)
		if err := os.WriteFile(path, bomData, 0o644); err != nil {
			t.Fatal(err)
		}
		d.CheckDisk()
		if !d.MergeDisk(Agent) {
			t.Fatal("premise: MergeDisk did not start")
		}
		d.WaitSave()
		if f := sfDisk(t, d, path); !f.BOM {
			t.Fatalf("premise: expected BOM=true after merge, got %+v", f)
		}

		// Fix freezes cur.Encode() (no BOM, because cur.format kept BOM=false).
		d.SetFixed("outside")

		// Disk reverts to no-BOM sfLF; lookLanded matches snap.raw via holdsLocked.
		if err := os.WriteFile(path, []byte(sfLF), 0o644); err != nil {
			t.Fatal(err)
		}
		d.CheckDisk()

		if d.Modified() || d.DiskConflict() {
			t.Fatalf("premise: expected clean tab via holdsLocked (mod=%v conflict=%v)", d.Modified(), d.DiskConflict())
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
			t.Fatalf("SeenAs format %+v / StampSure format %+v stayed stale after cleanAsFileLocked on Fixed doc; disk format is %+v", gotFmt, stampFmt, wantFmt)
		}
	})
}
