package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

func roundKeptLines(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	return b.String()
}

func roundKeptWaitAsked(t *testing.T, w *Workspace, before uint64) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		if w.askedOrder() > before {
			return
		}
	}
	t.Fatal("ctl.Show never placed its open request")
}

// BIG (Second Question): A late Show of the file already in front with lines
// drops the unsaved-edits warning (unsavedLines) from ViewInfo.Note because
// Control.Show breaks in `if o.Kept()` before calling unsavedLines.
// A host or agent asking for lines in a file with unsaved edits (including
// lines that no longer exist in the shortened buffer) is told only
// "not moved to line N: screen in use" and loses the warning that the file
// has unsaved edits and its disk line numbers are stale.
func TestZZRevRoundKeptUnsavedLinesWarningLost(t *testing.T) {
	t.Run("modified_in_range", func(t *testing.T) {
		w, _, s := gatedWorkspace(t, map[string]string{
			"a.go": roundKeptLines(40),
			"b.go": roundKeptLines(10),
		})
		s.settle()
		ctl := NewControl(w, wire.NewHub(nil))

		// Make an unsaved edit in a.go (the file in front).
		s.typeText("// unsaved edit\n")
		s.frame()
		if !w.tabs["a.go"].doc.Modified() {
			t.Fatal("precondition: a.go should have unsaved edits")
		}

		orderBefore := w.askedOrder()
		usedBefore := w.used.Load()
		infos, errs := showAsync(ctl, "a.go", &wire.LineRange{From: 30, To: 35})
		roundKeptWaitAsked(t, w, orderBefore)

		// Person uses the screen while the Show is pending so it lands late (Kept).
		w.Event(s.h, port.Stroke{Key: port.KeyRight})
		if w.used.Load() == usedBefore {
			t.Fatal("precondition: KeyRight did not mark screen in use")
		}

		if err := s.pumpUntil(errs); err != nil {
			t.Fatal(err)
		}
		info := <-infos
		s.settle()

		if !strings.Contains(info.Note, "has unsaved edits") {
			t.Fatalf("promise broken (unsaved-edits warning lost on late in-front Show): ViewInfo.Note=%q, want warning naming \"has unsaved edits\" (info=%+v)", info.Note, info)
		}
	})

	t.Run("modified_buffer_shorter_than_asked_line", func(t *testing.T) {
		w, _, s := gatedWorkspace(t, map[string]string{
			"a.go": roundKeptLines(40),
			"b.go": roundKeptLines(10),
		})
		s.settle()
		ctl := NewControl(w, wire.NewHub(nil))

		// Shorten the unsaved buffer from 40 lines to 10 lines while disk still has 40.
		tTab := w.tabs["a.go"]
		snap := tTab.doc.Buf.Snapshot()
		total := snap.Text().Len()
		cs, err := change.New(total, change.Replace{Start: 0, End: total, Text: strings.TrimSuffix(roundKeptLines(10), "\n")})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tTab.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: snap.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
		s.frame()
		if !tTab.doc.Modified() || tTab.doc.Buf.Snapshot().Text().LineCount() != 10 {
			t.Fatalf("precondition: modified=%v lines=%d, want true and 10", tTab.doc.Modified(), tTab.doc.Buf.Snapshot().Text().LineCount())
		}

		orderBefore := w.askedOrder()
		usedBefore := w.used.Load()
		// bufferLines lets line 30 through because a.go is Modified.
		infos, errs := showAsync(ctl, "a.go", &wire.LineRange{From: 30, To: 30})
		roundKeptWaitAsked(t, w, orderBefore)

		w.Event(s.h, port.Stroke{Key: port.KeyRight})
		if w.used.Load() == usedBefore {
			t.Fatal("precondition: KeyRight did not mark screen in use")
		}

		if err := s.pumpUntil(errs); err != nil {
			t.Fatal(err)
		}
		info := <-infos
		s.settle()

		if !strings.Contains(info.Note, "has unsaved edits") || !strings.Contains(info.Note, "has 10 lines") {
			t.Fatalf("promise broken (unsaved-edits & shorter-buffer warning lost on late in-front Show): ViewInfo.Note=%q, want \"has unsaved edits\" and \"has 10 lines\" (info=%+v)", info.Note, info)
		}
	})
}
