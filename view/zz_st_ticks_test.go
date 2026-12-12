package view

import (
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/marker"
	"github.com/somefunprojects/kaagaz/view/composite"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// TestZZSTRewindowAfterGrowPastWindow attacks keepTicks when an excerpt grows
// (via Grow + List.Rewindow) so its window expands to cover more lines and a
// comment mark, then a key is typed clear of the old window.
func TestZZSTRewindowAfterGrowPastWindow(t *testing.T) {
	doc := NewDocument(lines(60, "line"), buffer.Options{})
	defer doc.Close()

	mk := func(n int) (Item, *composite.Excerpt) {
		it, x := excerptOf(t, ItemID(n), doc, offOfLine(doc, 30), offOfLine(doc, 31))
		it.Text.Moves = true
		it.Text.Decor = func(snap *buffer.Snapshot, from, to int) []decor.Span {
			fs, ok := x.Focuses(snap)
			if !ok {
				return nil
			}
			var out []decor.Span
			for _, f := range fs {
				out = append(out, decor.Span{From: f.Start, To: f.End, Tick: decor.TickChange})
			}
			return out
		}
		return it, x
	}

	itKept, xKept := mk(1)
	itAsked, xAsked := mk(1)
	// Comment at line 20 (0-based 19): outside initial window 27..33, inside grown window 12..33.
	cmOff := offOfLine(doc, 20)
	cm, err := doc.Buf.AddMarker(marker.Spec{Start: cmOff, End: cmOff + 4})
	if err != nil {
		t.Fatal(err)
	}

	kept := newListHarness(t, itKept)
	asked := newListHarness(t, itAsked)
	asked.l.lane.noKeep = true
	for _, h := range []*listHarness{kept, asked} {
		h.H = 40
		h.l.Marks = func(ItemID, *TextItem) func(*buffer.Snapshot, int, int) []decor.Mark {
			return func(snap *buffer.Snapshot, from, to int) []decor.Mark {
				if m, ok := snap.Marker(cm.ID); ok && m.Start <= to && m.End >= from {
					return []decor.Mark{{From: m.Start, To: m.End, Shape: decor.MarkRing, Color: h.l.Theme.NeedsYou, ID: "c"}}
				}
				return nil
			}
		}
	}

	frameBoth := func() {
		for range 30 {
			kept.frame()
			asked.frame()
			if !kept.l.LaneSettling() && !asked.l.LaneSettling() {
				break
			}
		}
	}
	frameBoth()

	// Grow both excerpts 15 lines above: window 27..33 -> 12..33 (now holds comment on line 20).
	snap := doc.Buf.Snapshot()
	if !xKept.Grow(snap, 15, 0) || !xAsked.Grow(snap, 15, 0) {
		t.Fatal("premise: Grow returned false")
	}
	kept.l.Rewindow()
	asked.l.Rewindow()
	frameBoth()

	// Type at line 0: clear of both old (27..33) and grown (12..33) windows.
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: 0, End: 0, Text: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	frameBoth()

	if !slices.Equal(kept.l.lane.ticks, asked.l.lane.ticks) {
		t.Fatalf("after Grow + Rewindow + clear edit, kept ticks differ from asked:\nkept  %v\nasked %v",
			kept.l.lane.ticks, asked.l.lane.ticks)
	}
}

// TestZZSTEdgesMultiCursorUndoReloadFold exercises window edges (including CRLF
// and empty lines), multi-cursor edits, paste+undo in one frame, concurrent
// agent edits, reload+edit in one frame, two no-edit frames, and folded items.
func TestZZSTEdgesMultiCursorUndoReloadFold(t *testing.T) {
	t.Run("window_edges_and_crlf", func(t *testing.T) {
		var s string
		for i := range 30 {
			if i == 10 {
				s += "\r\n" // empty CRLF line right above window
				continue
			}
			s += fmt.Sprintf("line-%02d\r\n", i)
		}
		doc := NewDocument(s, buffer.Options{})
		defer doc.Close()

		// Focus on line 14 -> window lines 11..17 (line 10 is empty CRLF before window).
		mk := func() Item {
			it, x := excerptOf(t, 1, doc, offOfLine(doc, 15), offOfLine(doc, 16))
			it.Text.Moves = true
			it.Text.Decor = func(snap *buffer.Snapshot, from, to int) []decor.Span {
				fs, ok := x.Focuses(snap)
				if !ok {
					return nil
				}
				return []decor.Span{{From: fs[0].Start, To: fs[0].End, Tick: decor.TickChange}}
			}
			return it
		}
		kept := newListHarness(t, mk())
		asked := newListHarness(t, mk())
		asked.l.lane.noKeep = true
		kept.H, asked.H = 40, 40

		check := func(label string) {
			t.Helper()
			for range 30 {
				kept.frame()
				asked.frame()
				if !kept.l.LaneSettling() && !asked.l.LaneSettling() {
					break
				}
			}
			if !slices.Equal(kept.l.lane.ticks, asked.l.lane.ticks) {
				t.Fatalf("%s: kept %v != asked %v", label, kept.l.lane.ticks, asked.l.lane.ticks)
			}
		}
		check("init")

		apply := func(label string, r change.Replace) {
			t.Helper()
			sn := doc.Buf.Snapshot()
			cs, err := change.New(sn.Text().Len(), r)
			if err != nil {
				t.Fatalf("%s: %v", label, err)
			}
			if _, err := doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: sn.Rev(), Changes: cs}); err != nil {
				t.Fatalf("%s: %v", label, err)
			}
			check(label)
		}

		// Two frames with no edits.
		check("no-edit frame 1")
		check("no-edit frame 2")

		// Probe top edge: one byte out (< from-1), exact edge (from-1), at from, one byte in (from+1).
		from := kept.l.lane.items[1].win.from
		apply("2 bytes before from (above line end)", change.Replace{Start: from - 3, End: from - 3, Text: "A"})
		from = kept.l.lane.items[1].win.from
		apply("at from-1 (line break before window)", change.Replace{Start: from - 1, End: from - 1, Text: "B"})
		from = kept.l.lane.items[1].win.from
		apply("at from (first byte of window)", change.Replace{Start: from, End: from, Text: "C"})
		from = kept.l.lane.items[1].win.from
		apply("1 byte into window", change.Replace{Start: from + 1, End: from + 1, Text: "D"})

		// Probe bottom edge: at to, at to+1, at to+2.
		to := kept.l.lane.items[1].win.to
		apply("at to (before line break of last line)", change.Replace{Start: to, End: to, Text: "E"})
		to = kept.l.lane.items[1].win.to
		apply("at to+1 (inside CRLF / next line start)", change.Replace{Start: to + 1, End: to + 1, Text: "F"})
		to = kept.l.lane.items[1].win.to
		apply("at to+2 (clear past CRLF / next line)", change.Replace{Start: to + 2, End: to + 2, Text: "G"})
	})

	t.Run("multi_cursor_paste_undo_reload_fold", func(t *testing.T) {
		r := newKeepRig(t, 12)
		// Multi-cursor edit spanning two windows: one replacement across item 3's window,
		// plus one edit clear between item 6 and 7, plus one inside item 9.
		s := r.doc.Buf.Snapshot()
		w3a := offOfLine(r.doc, 12*2+1)
		w3b := offOfLine(r.doc, 12*2+8)
		between := offOfLine(r.doc, 12*6+9)
		in9 := offOfLine(r.doc, 12*8+4)
		r.apply("multi-cursor spanning window 3 and editing 6..9",
			change.Replace{Start: w3a, End: w3b, Text: "REPLACED\n"},
			change.Replace{Start: between, End: between, Text: "GAP\n"},
			change.Replace{Start: in9, End: in9 + 2, Text: "IN"},
		)

		// Paste and undo within the same frame (net change is empty).
		p := offOfLine(r.doc, 12*4+8)
		paste := lines(200, "bigpaste")
		s1 := r.doc.Buf.Snapshot()
		cs1, err := change.New(s1.Text().Len(), change.Replace{Start: p, End: p, Text: paste})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: s1.Rev(), Changes: cs1}); err != nil {
			t.Fatal(err)
		}
		s2 := r.doc.Buf.Snapshot()
		cs2, err := change.New(s2.Text().Len(), change.Replace{Start: p, End: p + len(paste), Text: ""})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: s2.Rev(), Changes: cs2}); err != nil {
			t.Fatal(err)
		}
		r.check("paste and undo in same frame")

		// Edit in a frame that also reloads, and folded item edited while folded.
		r.folded[4] = true
		r.reload()
		r.apply("edit in reload frame with fold", change.Replace{Start: 0, End: 0, Text: "Z\n"})
		r.folded[4] = false
		r.reload()
		r.apply("unfold and edit in same frame", change.Replace{Start: 0, End: 0, Text: "U\n"})
		_ = s
	})

	t.Run("concurrent_agent_edits_race", func(t *testing.T) {
		r := newKeepRig(t, 16)
		stop := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				select {
				case <-stop:
					return
				default:
				}
				sn := r.doc.Buf.Snapshot()
				cs, err := change.New(sn.Text().Len(), change.Replace{Start: 0, End: 0, Text: "a"})
				if err == nil {
					_, _ = r.doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: sn.Rev(), Changes: cs})
				}
			}
		}()
		for range 40 {
			r.kept.frame()
			r.asked.frame()
		}
		close(stop)
		wg.Wait()
		r.check("settled after concurrent agent edits")
	})
}
