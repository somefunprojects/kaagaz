package ui

// The line is settled at the answer and used at the landing.

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// revmapAsk opens b.go, types at its end, and presses cmd-B on a.go's
// Helper. b.go's line 3 is the definition, on disk and in the buffer.
func revmapAsk(t *testing.T) (*defRig, *tab, *defAsked) {
	r := newDefRig(t)
	show := func(name string) {
		if err := r.w.Open(r.h, name, nil); err != nil {
			t.Fatal(err)
		}
		r.until(name, func() bool { r.frame(); return r.w.cur.path == name })
	}
	show("b.go")
	b := r.w.cur
	b.ed.ReplaceText(b.ed.Len(), b.ed.Len(), "// typed\n")
	r.frame()
	show("a.go")
	at := strings.Index(r.w.cur.doc.Buf.Snapshot().Text().String(), "Helper") + 1
	r.w.cur.ed.SelectRange(r.h, at, at)
	r.frame()
	k, ok := ParseKey("F12")
	if !ok {
		t.Fatal("no F12")
	}
	r.w.Event(r.h, k)
	var a *defAsked
	r.until("lookup", func() bool {
		r.frame()
		select {
		case a = <-r.asked:
		default:
		}
		return a != nil
	})
	return r, b, a
}

// revmapMerge is an agent's line above the definition, merged into b.
func revmapMerge(r *defRig, b *tab) {
	r.g.Store.(*memStore).set(b.doc.Path, "package a\n// agent\n\nfunc Helper() {}\n")
	b.doc.CheckDisk()
	r.until("merge", func() bool {
		r.frame()
		return strings.Contains(b.doc.Buf.Snapshot().Text().String(), "agent") && !b.doc.Busy()
	})
}

func revmapWant(r *defRig) {
	r.t.Helper()
	if !strings.Contains(r.w.Message(), "not shown") && r.selected() != "Helper" {
		m := r.w.cur.ed.Selections().Main()
		text := r.w.cur.doc.Buf.Snapshot().Text()
		r.t.Fatalf("a wrong line shown as the definition: %q selected on line %d of %s, said %q",
			r.selected(), text.OffsetToPoint(m.From()).Line+1, r.w.cur.path, r.w.Message())
	}
}

func revmapAnswer(layer string) wire.LookupResult {
	return wire.LookupResult{Layer: layer, Groups: []wire.HitGroup{{Hits: []wire.LookupHit{{Path: "b.go", Line: 3, Col: 6, Text: "func Helper() {}"}}}}}
}

// BIG. The answer is mapped while a newer host request is pending, then
// the buffer changes; the newer one shows nothing. R96: nothing waits for
// a turn any more (the answer lands when its target is there), so the
// mapped number is used at once and the merge after it moves the selection
// with the text: never a blank line.
func TestZZRevmapMappedThenWaitsItsTurn(t *testing.T) {
	r, b, a := revmapAsk(t)
	o := r.w.Place() // a host's open, pending
	a.answer <- revmapAnswer(wire.LayerIndex)
	r.until("the answer landed", func() bool {
		r.frame()
		r.w.mu.Lock()
		defer r.w.mu.Unlock()
		return r.w.checks == 0
	})
	revmapMerge(r, b)
	o.End() // it showed nothing
	r.settle()
	revmapWant(r)
}

// BIG, older than ffeced7. A gopls line is the buffer's at the question,
// not at the landing: a merge between them moves the definition.
func TestZZRevmapGoplsLineMovedByMerge(t *testing.T) {
	r, b, a := revmapAsk(t)
	revmapMerge(r, b)
	a.answer <- revmapAnswer(wire.LayerGopls)
	r.settle()
	revmapWant(r)
}
