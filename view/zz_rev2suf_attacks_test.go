package view

import (
	"bytes"
	"crypto/sha256"
	"os"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Round 2 attacks on "seen and format move together": after each path that
// records new bytes, SeenAs (hash, format) must be the file's, as Open reads
// it with the document's options.

func r2Disk(t *testing.T, d *Document, path, step string) {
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
		t.Fatalf("%s: premise: SeenAs hash is not the file's (hashed=%v)", step, ok)
	}
	if want := b.Snapshot().Format(); f != want {
		t.Fatalf("%s: SeenAs format %+v, the file's is %+v", step, f, want)
	}
	if _, _, _, sf, sure := d.StampSure(); sure && sf != f {
		t.Fatalf("%s: StampSure format %+v differs from SeenAs %+v", step, sf, f)
	}
}

func r2u16(s string) []byte {
	out := []byte{0xFF, 0xFE}
	for _, r := range s {
		out = append(out, byte(r), byte(r>>8))
	}
	return out
}

func r2look(t *testing.T, d *Document) {
	t.Helper()
	d.CheckDisk()
	d.WaitSave()
	if d.CanMergeDisk() {
		d.MergeDisk(Agent)
		d.WaitSave()
	}
	if st, why := d.Status(); st == SaveDiskChanged {
		t.Fatalf("premise: asked (%q) instead of merged", why)
	}
}

func r2write(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestZZRev2SufAttacks(t *testing.T) {
	old := settleRead
	settleRead = 0
	t.Cleanup(func() { settleRead = old })

	t.Run("CleanTabOutsideEOLChangeMerged", func(t *testing.T) {
		d, _, path := sfOpen(t, []byte(sfLF))
		r2write(t, path, []byte(sfCRLF))
		r2look(t, d)
		r2Disk(t, d, path, "after merge")
		sfSet(t, d, sfCRLF+"// x\r\n")
		sfSave(t, d)
		r2Disk(t, d, path, "after save")
	})

	t.Run("CleanTabOutsideUTF16Change", func(t *testing.T) {
		d, _, path := sfOpen(t, []byte(sfLF))
		r2write(t, path, r2u16(sfCRLF))
		r2look(t, d)
		r2Disk(t, d, path, "after merge")
		sfSet(t, d, sfMixed)
		sfSave(t, d)
		r2Disk(t, d, path, "after save")
	})

	t.Run("DirtyTabOutsideEOLChangeMergedThenSaved", func(t *testing.T) {
		d, _, path := sfOpen(t, []byte(sfLF))
		sfSet(t, d, sfLF+"// mine\n")
		r2write(t, path, []byte("// top\r\n"+sfCRLF))
		r2look(t, d)
		r2Disk(t, d, path, "after merge")
		sfSave(t, d)
		r2Disk(t, d, path, "after save")
	})

	t.Run("UTF16CleanAsFile", func(t *testing.T) {
		d, _, path := sfOpen(t, r2u16(sfLF))
		sfSet(t, d, sfCRLF)
		r2write(t, path, r2u16(sfCRLF))
		d.CheckDisk()
		d.WaitSave()
		if d.Modified() {
			t.Fatal("premise: the file holds the buffer's text, still modified")
		}
		r2Disk(t, d, path, "after clean-as-file")
	})

	t.Run("InDoubtSaveThenReload", func(t *testing.T) {
		d, st, path := sfOpen(t, []byte(sfLF))
		sfSet(t, d, sfCRLF)
		e := filestore.ErrUnknownOutcome
		st.fail.Store(&e)
		st.write.Store(false)
		sfSave(t, d)
		r2write(t, path, []byte(sfMixed))
		d.CheckDisk()
		d.WaitSave()
		if !d.Reload() {
			t.Fatal("premise: reload refused")
		}
		d.WaitSave()
		r2Disk(t, d, path, "after reload")
		// the in-doubt save's bytes land now
		r2write(t, path, []byte(sfCRLF))
		d.CheckDisk() // a retired save's bytes: asked (a ghost)
		d.WaitSave()
		if !d.Reload() {
			t.Fatal("premise: reload of the ghost refused")
		}
		d.WaitSave()
		r2Disk(t, d, path, "after reloading the late landing")
	})

	t.Run("ReloadAfterOutsideFormatChange", func(t *testing.T) {
		d, _, path := sfOpen(t, []byte(sfLF))
		sfSet(t, d, sfLF+"// mine\n")
		r2write(t, path, r2u16("x\r\ny\n"))
		d.CheckDisk()
		d.WaitSave()
		if !d.Reload() {
			t.Fatal("premise: reload refused")
		}
		d.WaitSave()
		r2Disk(t, d, path, "after reload")
		sfSet(t, d, "x\r\ny\r\n")
		sfSave(t, d)
		r2Disk(t, d, path, "after save")
	})

	t.Run("BOMFileSaveKeepsBOM", func(t *testing.T) {
		d, _, path := sfOpen(t, append([]byte("\xEF\xBB\xBF"), sfLF...))
		sfSet(t, d, sfCRLF)
		sfSave(t, d)
		r2Disk(t, d, path, "after save")
		// undo to LF and save: format follows back
		sfSet(t, d, sfLF)
		sfSave(t, d)
		r2Disk(t, d, path, "after save back")
	})

	t.Run("LoneCRAcrossEdits", func(t *testing.T) {
		d, _, path := sfOpen(t, []byte(sfLF))
		sfSet(t, d, "a\rb\n")
		sfSave(t, d)
		r2Disk(t, d, path, "lone CR")
		sfSet(t, d, "a\r")
		sfSave(t, d)
		r2Disk(t, d, path, "trailing CR")
	})

	t.Run("SaveQueuedDuringMerge", func(t *testing.T) {
		d, _, path := sfOpen(t, []byte(sfLF))
		sfSet(t, d, sfLF+"// mine\n")
		r2write(t, path, append([]byte("\xEF\xBB\xBF// top\n"), sfLF...))
		d.CheckDisk()
		d.WaitSave()
		if !d.CanMergeDisk() {
			t.Fatal("premise: nothing to merge")
		}
		var asked bool
		mergeBeforeCommit = func(d *Document) {
			if !asked {
				asked = true
				d.Save(false) // queued behind the merge's flight
			}
		}
		t.Cleanup(func() { mergeBeforeCommit = nil })
		d.MergeDisk(Agent)
		d.WaitSave()
		d.WaitSave()
		if !asked {
			st, why := d.Status()
			t.Fatalf("premise: the merge never reached its commit (%v %q, text %q)", st, why, d.Buf.Snapshot().Text().String())
		}
		if d.Modified() {
			t.Fatal("premise: the queued save did not run")
		}
		r2Disk(t, d, path, "after the queued save")
	})

	t.Run("KeystrokeAfterHoldsDecided", func(t *testing.T) {
		d, _, path := sfOpen(t, []byte(sfLF))
		sfSet(t, d, sfCRLF)
		r2write(t, path, []byte(sfCRLF))
		var typed bool
		holdsDecided = func(d *Document) {
			if !typed {
				typed = true
				go func() { // typing takes no d.mu
					s := d.Buf.Snapshot()
					cs, _ := change.New(s.Text().Len(), change.Replace{Start: s.Text().Len(), End: s.Text().Len(), Text: "\n\n\n\n"})
					_, _ = d.Buf.Apply(buffer.Tx{Actor: Human, Base: s.Rev(), Changes: cs})
				}()
			}
		}
		t.Cleanup(func() { holdsDecided = nil })
		d.CheckDisk()
		d.WaitSave()
		if !typed {
			t.Fatal("premise: holds was never decided")
		}
		r2Disk(t, d, path, "after clean-as-file with a keystroke racing")
	})
}
