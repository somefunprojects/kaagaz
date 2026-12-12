package view

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
)

// Review rv/awayone-r1 (BIG, regression vs b7d4a60bb): SaveFailure() now
// returns d.writesBackLocked(s) whenever !d.oursLocked(s), even when NO disk
// question stands (writesBackLocked == ""). That wipes out SaveFailure() and
// SaveOwed() for failed saves on clean tabs that still have CloseState().Kept
// == KeptUnsaved and Unwritten() == true:
//   - a scratch document (Path == "") after cmd-S (Status is SaveFailed "no file name");
//   - a new missing file whose creating cmd-S fails with an I/O error;
//   - a dirty tab whose I/O save failed and was undone back to clean.
func TestZZAwayone1CleanNonQuestionSaveFailureCleared(t *testing.T) {
	t.Run("scratch_doc_no_file_name", func(t *testing.T) {
		d := NewDocument("hello\n", buffer.Options{})
		t.Cleanup(d.Close)

		d.Save(false)
		d.WaitSave()
		st, why := d.Status()
		if st != SaveFailed || why == "" {
			t.Fatalf("premise: Status() = (%v, %q), want SaveFailed", st, why)
		}
		if d.SaveFailure() == "" || !d.SaveOwed() {
			t.Errorf("scratch doc after failed cmd-S: SaveFailure()=%q SaveOwed()=%v (CloseState=%+v Unwritten=%v), want non-empty/true",
				d.SaveFailure(), d.SaveOwed(), d.CloseState(), d.Unwritten())
		}
	})

	t.Run("new_missing_file_io_error", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "new.txt")
		st := &revsaveGoneStore{}
		d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)

		st.gone = true
		if !d.Save(false) {
			t.Fatal("premise: save did not start")
		}
		d.WaitSave()
		st.gone = false

		if cs := d.CloseState(); !cs.Unsaved() {
			t.Fatalf("premise: expected CloseState.Unsaved() true, got %+v", cs)
		}
		if d.SaveFailure() == "" || !d.SaveOwed() {
			t.Errorf("new file after failed create: SaveFailure()=%q SaveOwed()=%v (CloseState=%+v Unwritten=%v), want non-empty/true",
				d.SaveFailure(), d.SaveOwed(), d.CloseState(), d.Unwritten())
		}
	})

	t.Run("dirty_io_error_undone_to_clean", func(t *testing.T) {
		d, ed, st := revsaveOpen(t)
		ed.TextInput().ReplaceText(0, 0, "x")
		st.gone = true
		if !d.Save(false) {
			t.Fatal("premise: save did not start")
		}
		d.WaitSave()
		if d.SaveFailure() == "" {
			t.Fatal("premise: save did not fail")
		}
		st.gone = false

		if _, err := ed.Exec(&nopHost{}, "edit.undo", Args{}); err != nil {
			t.Fatal(err)
		}
		if cs := d.CloseState(); !cs.Unsaved() {
			t.Fatalf("premise: CloseState = %+v, want KeptUnsaved", cs)
		}
		if d.SaveFailure() == "" || !d.SaveOwed() {
			t.Errorf("failed I/O save undone to clean: SaveFailure()=%q SaveOwed()=%v disagrees with CloseState=%+v Unwritten=%v",
				d.SaveFailure(), d.SaveOwed(), d.CloseState(), d.Unwritten())
		}
	})
}
