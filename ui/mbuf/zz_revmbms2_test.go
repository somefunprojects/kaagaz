package mbuf

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// Second cheap review of the multibuffer milestone (revmbms2): siblings of
// the caret invariant (view.Editor.keepShown, List.keepFocusShown).

type revRig struct {
	t    *testing.T
	d    *fakeDisk
	m    *MB
	l    *view.List
	sf   *textsurface.Surface
	now  time.Time
	said []string
}

func newRevRig(t *testing.T, texts map[string]string, es ...Entry) *revRig {
	r := &revRig{t: t, d: newDisk(texts)}
	r.m = New(r.d)
	t.Cleanup(r.m.Close)
	r.m.Set(es)
	r.l = view.NewList(r.m, font)
	t.Cleanup(r.l.Close)
	r.l.KeepCaret = true
	r.l.Say = func(n string) { r.said = append(r.said, n) }
	r.m.Say = r.l.Say
	r.sf = textsurface.New(r.l, textsurface.Options{Cols: 120, Rows: 60})
	r.now = time.Unix(1_000_000, 0)
	r.sf.Send(port.FocusEvent{Focused: true})
	r.frame()
	return r
}

func (r *revRig) frame() { r.now = r.now.Add(time.Second); r.sf.Frame(r.now) }

func (r *revRig) id(key string) view.ItemID {
	id, ok := r.m.ID(key)
	if !ok {
		r.t.Fatalf("no item %s", key)
	}
	return view.ItemID(id)
}

// caretAt puts the caret in excerpt key at (line, col), 0-based.
func (r *revRig) caretAt(key, path string, line, col int) {
	text := r.d.docs[path].Buf.Snapshot().Text()
	at := text.LineStart(line) + col
	id := r.id(key)
	r.l.FocusItem(r.sf, id)
	r.l.EditorOf(id).SelectRange(r.sf, at, at)
	r.frame()
}

// A composition is in progress (the input method marked "k" on line 6 of
// excerpt x) when the person folds the excerpt: line 6 is no longer shown.
// keepShown moves the caret to line 5 but leaves the marked range on the
// hidden line 6; the input method then commits "か" over its marked range.
// What the person composed must land on a line the excerpt shows, or be
// refused with a word in the strip, and the hidden line must not keep a
// stray "k" the person cannot see.
func TestZZRevMBMS2CompositionWhenLineHides(t *testing.T) {
	const ten = "l1\nl2\nl3\nl4\nl5\nl6\nl7\nl8\nl9\nl10\n"
	r := newRevRig(t, map[string]string{"a": ten, "b": ten}, code("x", "a", 5, 6), code("y", "b", 2, 2))
	r.caretAt("x", "a", 5, 2) // end of "l6"
	ti := r.l.TextInput()
	a, b := ti.Selection()
	ti.ReplaceText(a, b, "k")
	ti.SetMarkedRange(a, a+1)
	if s, e, ok := ti.MarkedRange(); !ok || e-s != 1 {
		t.Fatalf("no composition: %d %d %v", s, e, ok)
	}
	r.l.HoldCaret()
	r.m.FoldItem(r.id("x"))
	r.frame()
	r.said = nil
	s, e, _ := ti.MarkedRange()
	ti.ReplaceText(s, e, "か")
	ti.SetMarkedRange(-1, -1)
	r.frame()
	text := r.d.docs["a"].Buf.Snapshot().Text()
	all := text.String()
	lines := strings.Split(all, "\n")
	w := r.windowOf("x")
	shown := strings.Join(lines[w.First:w.Last+1], "\n")
	switch {
	case strings.Contains(shown, "か"):
	case !strings.Contains(all, "か") && len(r.said) > 0:
	default:
		t.Fatalf("composed text is not on a shown line (lines %d-%d shown, hide %v) nor refused aloud (said %q):\n%s", w.First+1, w.Last+1, w.Hide, r.said, all)
	}
	if strings.Contains(lines[5], "k") && (5 < w.First || 5 > w.Last) {
		t.Fatalf("the hidden line 6 keeps the half-composed %q, which the person cannot see:\n%s", lines[5], all)
	}
}

func (r *revRig) windowOf(key string) view.Window {
	id := r.id(key)
	s := r.m.Snapshot()
	for i := 0; i < s.Len(); i++ {
		if it := s.Item(i); it.ID == id {
			w, ok := it.Text.Window(it.Text.Doc.Buf.Snapshot())
			if !ok {
				r.t.Fatalf("%s: no window", key)
			}
			return w
		}
	}
	r.t.Fatalf("%s: no item", key)
	return view.Window{}
}
