package mbuf

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// revView is a multibuffer of excerpts of files f0..f(n-1) (lines 2..4 of
// each, 30 lines a file) in a List with ViewUndo, rows high.
type revView struct {
	t     *testing.T
	d     *fakeDisk
	m     *MB
	l     *view.List
	sf    *textsurface.Surface
	now   time.Time
	files []string
}

func newRevView(t *testing.T, n, rows int) *revView {
	t.Helper()
	texts := map[string]string{}
	var es []Entry
	var files []string
	for i := range n {
		f := fmt.Sprintf("f%d", i)
		var b strings.Builder
		for j := 1; j <= 30; j++ {
			fmt.Fprintf(&b, "%s line %d\n", f, j)
		}
		texts[f] = b.String()
		files = append(files, f)
		es = append(es, code("c"+f, f, 2, 4))
	}
	v := &revView{t: t, d: newDisk(texts), now: time.Unix(1_000_000, 0), files: files}
	v.m = New(v.d)
	t.Cleanup(v.m.Close)
	v.m.Set(es)
	v.l = view.NewList(v.m, font)
	t.Cleanup(v.l.Close)
	v.l.ViewUndo = true
	v.sf = textsurface.New(v.l, textsurface.Options{Cols: 120, Rows: rows})
	v.sf.Send(port.FocusEvent{Focused: true})
	v.m.Rebuild()
	v.frame()
	v.frame()
	return v
}

func (v *revView) frame() { v.now = v.now.Add(time.Second); v.sf.Frame(v.now) }

// item is the ID of the excerpt of file f.
func (v *revView) item(f string) view.ItemID {
	snap := v.m.Snapshot()
	for i := 0; i < snap.Len(); i++ {
		if it := snap.Item(i); it.Kind == view.TextWindow && it.Text != nil && it.Text.Path == f {
			return it.ID
		}
	}
	v.t.Fatalf("no excerpt of %s", f)
	return 0
}

// typeAt types s at the start of line (0-based) of f, in f's excerpt.
func (v *revView) typeAt(f string, line int, s string) {
	v.t.Helper()
	id := v.item(f)
	v.l.FocusItem(v.sf, id)
	v.frame()
	doc := v.d.docs[f]
	at := doc.Buf.Snapshot().Text().LineStart(line)
	v.l.EditorOf(id).SelectRange(v.sf, at, at)
	v.sf.Type(s)
	v.frame()
}

func (v *revView) text(f string) string { return v.d.docs[f].Buf.Snapshot().Text().String() }

func key(redo bool) port.Stroke {
	s := port.Stroke{Key: port.KeyRune, Rune: 'Z', Mods: port.ModCmd}
	if redo {
		s.Mods |= port.ModShift
	}
	return s
}

// Reviewer (rev-undo). R51(1) "multibuffer should feel 1 file-ish": in one
// file, a new edit clears redo. In the multibuffer, the person types in
// f0, undoes it, then types in f1; Cmd-Shift-Z still puts f0's text back
// (redo stacks are per file and pickGroup takes the newest redo top of any
// file), redoing over the newer edit as if it were not there.
func TestZZRevUndoRedoAfterNewEditInOtherFile(t *testing.T) {
	v := newRevView(t, 2, 60)
	v.typeAt("f0", 2, "AAA ")
	v.sf.Send(key(false))
	v.frame()
	v.sf.Send(key(false)) // R60b(1): in a List the first press goes there
	v.frame()
	if strings.Contains(v.text("f0"), "AAA") {
		t.Fatalf("setup: the undo (in sight) did not take AAA out:\n%s", v.sf.Dump())
	}
	v.typeAt("f1", 2, "BBB ")
	v.sf.Send(key(true))
	v.frame()
	if v.l.UndoPending() { // a second press, if it took one
		v.sf.Send(key(true))
		v.frame()
	}
	if strings.Contains(v.text("f0"), "AAA") {
		t.Fatalf("a redo after a newer edit (in f1) put back f0's undone AAA; in one file the new edit would have cleared redo")
	}
}
