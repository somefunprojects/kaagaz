package view

import (
	"testing"
)

// rev11e (fix11a): NotesAlts cuts the first warning at ": " and at " (".
// A save that wrote over a change on disk that was not brought in (an
// agent's lines, lost from the file) warns "saved (over a change on disk
// that was not brought in yet)"; its cut form is the bare "saved", the
// very word a plain save shows. A header too narrow for the whole note
// then says "saved" beside a needs-you dot: the part that warns, that the
// file's other change was written over, is the part cut. Cause:
// view/editor.go NotesAlts, the " (" cut.
func TestZZRev11eNotesAltsKeepWhatWarns(t *testing.T) {
	for _, note := range []string{"over a change on disk that was not brought in yet", "in place, not crash-safe", "not confirmed on the device"} {
		x := newHarness(t, "a\n")
		d := x.doc
		d.mu.Lock()
		d.state, d.note = SaveSaved, note
		d.mu.Unlock()
		if _, warn := x.ed.notes(); !warn {
			t.Fatalf("note %q: the strip does not warn", note)
		}
		alts := x.ed.NotesAlts()
		if len(alts) == 0 {
			t.Fatalf("note %q: no alts", note)
		}
		for _, a := range alts {
			if a == "saved" {
				t.Errorf("note %q: a shorter form is the bare %q (alts %q): what warns is cut, a plain save reads the same", note, a, alts)
			}
		}
	}
}
