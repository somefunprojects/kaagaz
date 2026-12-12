package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/work"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

// orderRowPoint returns a window coordinate on the Order results tab's entry
// key (on its place cell when onCell, else on the blank rest of the row).
func orderRowPoint(t *testing.T, r *orderRig, key string, onCell bool) port.Point {
	t.Helper()
	p := r.w.orderPane()
	if p == nil {
		t.Fatal("Order tab is not open")
	}
	v := r.w.resultsTab(p)
	side := r.w.whereIs(v)
	if side == paneNone || r.w.sides[side].cur != v {
		t.Fatalf("Order tab is not shown (side=%v)", side)
	}
	id, ok := p.m.ID(key)
	if !ok {
		t.Fatalf("Order list has no entry %q", key)
	}
	if _, ok := p.list.ItemRect(id); !ok {
		p.list.ScrollToItem(id)
		r.frames()
	}
	rc, ok := p.list.ItemRect(id)
	if !ok {
		t.Fatalf("Order entry %q not painted:\n%s", key, strings.Join(p.list.Dump(), "\n"))
	}
	body := r.w.lay.body[side]
	if onCell {
		if act := orderRowAction(p, id); act != "" {
			if pt, ok := p.list.ActionPoint(id, act); ok {
				return port.Point{X: body.Min.X + pt.X, Y: body.Min.Y + pt.Y}
			}
		}
	}
	return port.Point{X: body.Min.X + rc.Max.X - 8, Y: body.Min.Y + (rc.Min.Y+rc.Max.Y)/2}
}

func orderClick(r *orderRig, pt port.Point) {
	r.w.Event(r.s.h, port.PointerEvent{Kind: port.PointerPress, Pos: pt, Button: port.ButtonPrimary, Clicks: 1})
	r.w.Event(r.s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: pt, Button: port.ButtonPrimary, Clicks: 1})
	r.frames()
}

func orderDump(t *testing.T, r *orderRig) string {
	t.Helper()
	p := r.w.orderPane()
	if p == nil {
		t.Fatal("Order tab is not open")
	}
	return strings.Join(p.list.Dump(), "\n")
}

func reviewCaretLine(r *orderRig) (view.ItemID, int) {
	id, ed := r.w.rv.code.list.Focused()
	if ed == nil {
		return 0, 0
	}
	snap := r.w.rv.code.src.Current()
	if i, ok := snap.Index(id); ok && snap.Item(i).Text != nil && snap.Item(i).Text.Window != nil {
		t := ed.TextView().Text
		return id, t.OffsetToPoint(ed.Selections().Main().Head).Line + 1
	}
	return id, 0
}

// Promise: the Order list lives in the existing results list with one group
// named "Order", shows each stop's first note line and file:line, marks the
// current stop, shows leftovers as one last entry with a count, opens from
// the Review header "Order" button or CmdReviewOrder, and clicking a stop
// jumps with the exact same caret, scroll and highlight as CmdCallNext.
func TestOrderListPromiseAndClickMatchesCallStep(t *testing.T) {
	r := newOrderRig(t)
	if _, err := r.show(wire.ShowRequest{
		Kind:  wire.ShowReviewOrder,
		Title: "flow",
		Tour: []wire.TourPart{
			{Text: "First line of note.\nSecond line ignored.", Stop: &wire.Ref{Path: "notes.txt", Lines: &wire.LineRange{From: 24, To: 26}}},
			{Side: wire.SideBase, Stop: &wire.Ref{Path: "old.txt", Lines: &wire.LineRange{From: 1, To: 3}}},
			{Text: "The replaced lines.", Stop: &wire.Ref{Path: "notes.txt", Lines: &wire.LineRange{From: 5, To: 6}}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	r.frames()
	// Review header offers the "Order" button while the Order list is not shown
	// (even in the default 1100px split window while the order toast is up).
	rvSide := r.w.whereIs(r.w.reviewTab())
	btn := r.w.lay.orderBtn[rvSide]
	if btn.Dx() <= 0 || btn.Dy() <= 0 {
		cov, _ := r.w.Coverage()
		t.Fatalf("review header missing Order button: %+v (head=%+v btnText=%q msg=%q cov=%q base=%q)",
			btn, r.w.lay.head[rvSide], r.w.orderButton(), r.w.Message(), cov, r.w.baseLabel())
	}
	// Clicking the Review header's "Order" button opens the Order results tab beside the review.
	orderClick(r, port.Point{X: (btn.Min.X + btn.Max.X) / 2, Y: (btn.Min.Y + btn.Max.Y) / 2})
	p := r.w.orderPane()
	if p == nil {
		t.Fatal("clicking Order button did not open the Order results tab")
	}
	if !r.w.orderShown() || !r.w.reviewShown() {
		t.Fatalf("expected Order and Review side by side: orderShown=%v reviewShown=%v", r.w.orderShown(), r.w.reviewShown())
	}
	dump := orderDump(t, r)
	for _, want := range []string{
		"lane: Order · flow · 3 stops",
		"item: 1 notes.txt:24-26 First line of note.",
		"item: 2 base:old.txt:1-3",
		"item: 3 notes.txt:5-6 The replaced lines.",
		"item: Leftovers 2 changes", // old.txt is deleted: one item since R117 B copies (was 3)
	} {
		if !strings.Contains(dump, want) {
			t.Fatalf("order list missing %q:\n%s", want, dump)
		}
	}
	if strings.Contains(dump, "Second line ignored.") {
		t.Fatalf("second line of note leaked into stop row:\n%s", dump)
	}

	// Capture CmdCallNext's exact landing on stop 1 (notes.txt:24-26) as baseline.
	r.w.setFocus(r.s.h, rvSide)
	r.frames()
	keyMsg, keyLine := r.step(CmdCallNext)
	keyItem, _ := reviewCaretLine(r)
	keyRect, keyOK := r.w.rv.code.list.ItemRect(keyItem)
	keyOrigin, _ := r.w.rv.code.list.TextOrigin(keyItem)
	if keyLine != 24 || r.w.rv.here == nil || !keyOK {
		t.Fatalf("baseline CmdCallNext: line=%d here=%v rectOK=%v msg=%q", keyLine, r.w.rv.here, keyOK, keyMsg)
	}
	// Current stop 1 is now marked in the visible Order list.
	if d := orderDump(t, r); !strings.Contains(d, "item: ▸ 1 notes.txt:24-26 First line of note.") {
		t.Fatalf("stop 1 not marked current after CmdCallNext:\n%s", d)
	}

	// Click stop 3 (notes.txt:5-6), then click stop 1 (notes.txt:24-26) and
	// verify exact parity with CmdCallNext: same item, caret line, scroll, highlight, message.
	orderClick(r, orderRowPoint(t, r, orderStopKey(2), true))
	if _, ln := reviewCaretLine(r); ln != 5 {
		t.Fatalf("click stop 3: caret line %d, want 5 (msg=%q)", ln, r.w.Message())
	}
	if d := orderDump(t, r); !strings.Contains(d, "item: ▸ 3 notes.txt:5-6") || strings.Contains(d, "item: ▸ 1 ") {
		t.Fatalf("current mark did not move to stop 3:\n%s", d)
	}
	// Click stop 1 on the blank area of the row (OnHeadPress path).
	orderClick(r, orderRowPoint(t, r, orderStopKey(0), false))
	clickItem, clickLine := reviewCaretLine(r)
	clickRect, clickOK := r.w.rv.code.list.ItemRect(clickItem)
	clickOrigin, _ := r.w.rv.code.list.TextOrigin(clickItem)
	if clickItem != keyItem || clickLine != keyLine || r.w.Message() != keyMsg || r.w.rv.here == nil {
		t.Fatalf("click stop 1 != CmdCallNext: item %v vs %v, line %d vs %d, msg %q vs %q, here=%v",
			clickItem, keyItem, clickLine, keyLine, r.w.Message(), keyMsg, r.w.rv.here)
	}
	if !clickOK || clickRect != keyRect || clickOrigin != keyOrigin {
		t.Fatalf("click scroll != CmdCallNext: rect %+v vs %+v, origin %v vs %v", clickRect, keyRect, clickOrigin, keyOrigin)
	}

	// Clicking Leftovers jumps to the first leftover and marks the Leftovers entry current.
	orderClick(r, orderRowPoint(t, r, orderLeftoverKey, true))
	if !strings.HasPrefix(r.w.Message(), "not ordered 1/2 ") {
		t.Fatalf("click Leftovers: msg=%q", r.w.Message())
	}
	if d := orderDump(t, r); !strings.Contains(d, "item: ▸ Leftovers 2 changes") || strings.Contains(d, "item: ▸ 1 ") {
		t.Fatalf("Leftovers not marked current:\n%s", d)
	}
}

// Attack 1: an order whose stop no longer binds because the file changed shows
// as dropped (dim, non-clickable) once the reload lands, while remaining stops
// stay clickable and the group summary updates.
func TestOrderListDroppedStopAfterFileChange(t *testing.T) {
	r := newOrderRig(t)
	if _, err := r.order("The replaced lines.\nnotes.txt:5-6\n\nThe insert.\nnotes.txt:21-26\n"); err != nil {
		t.Fatal(err)
	}
	r.w.Run(r.s.h, CmdReviewOrder)
	r.frames()
	orderClick(r, orderRowPoint(t, r, orderStopKey(0), true))
	if _, ln := reviewCaretLine(r); ln != 5 {
		t.Fatalf("premise: stop 1 landed on line %d, want 5", ln)
	}

	// Revert lines 5-6 on disk so stop 1 no longer binds, then reload.
	r.change(false)
	r.reload()
	r.frames()

	dump := orderDump(t, r)
	if !strings.Contains(dump, "lane: Order · 2 stops, 1 dropped") {
		t.Fatalf("group summary missing dropped count:\n%s", dump)
	}
	if !strings.Contains(dump, "item: 1 notes.txt:5-6 dropped The replaced lines.") {
		t.Fatalf("dropped stop not shown as dropped:\n%s", dump)
	}
	if strings.Contains(dump, "item: ▸ 1 ") {
		t.Fatalf("dropped stop stayed marked current:\n%s", dump)
	}
	// Clicking the dropped stop does not jump and reports dropped.
	orderClick(r, orderRowPoint(t, r, orderStopKey(0), false))
	if !strings.Contains(strings.ToLower(r.w.Message()), "dropped") {
		t.Fatalf("clicking dropped stop said %q, want dropped", r.w.Message())
	}
	// Clicking the remaining bound stop (stop 2) still jumps.
	orderClick(r, orderRowPoint(t, r, orderStopKey(1), true))
	if _, ln := reviewCaretLine(r); ln != 21 {
		t.Fatalf("remaining bound stop 2 landed on line %d, want 21 (msg=%q)", ln, r.w.Message())
	}
}

// Attack 2: a stop on removed lines (both removed rows inside a modified file
// and a deleted file) shows with its base: place and jumps identically to
// CmdCallNext.
func TestOrderListStopOnRemovedLines(t *testing.T) {
	r := newOrderRig(t)
	if _, err := r.order("Removed block in notes.\nbase:notes.txt:30-32\n\nDeleted file.\nbase:old.txt:1-3\n"); err != nil {
		t.Fatal(err)
	}
	r.w.Run(r.s.h, CmdReviewOrder)
	r.frames()
	dump := orderDump(t, r)
	if !strings.Contains(dump, "item: 1 base:notes.txt:30-32 Removed block in notes.") ||
		!strings.Contains(dump, "item: 2 base:old.txt:1-3 Deleted file.") {
		t.Fatalf("removed-line stops missing:\n%s", dump)
	}
	// Stop 1: base:notes.txt:30-32 is drawn above line 36 in notes.txt.
	orderClick(r, orderRowPoint(t, r, orderStopKey(0), true))
	if _, ln := reviewCaretLine(r); ln != 36 {
		t.Fatalf("base:notes.txt:30-32 landed on line %d, want 36 (msg=%q)", ln, r.w.Message())
	}
	if r.w.Message() != "1/2 base:notes.txt:30-32 Removed block in notes." {
		t.Fatalf("unexpected msg %q", r.w.Message())
	}
	// Stop 2: base:old.txt:1-3 is a deleted file (lands via landItem, keeps status msg).
	orderClick(r, orderRowPoint(t, r, orderStopKey(1), true))
	if r.w.Message() != "2/2 base:old.txt:1-3 Deleted file." {
		t.Fatalf("base:old.txt:1-3 msg = %q", r.w.Message())
	}
}

// Attack 3: clicking a stop inside a folded file or a hidden section unfolds
// / reveals it and lands the caret on the stop's line with highlight.
func TestOrderListClickUnfoldsFoldedFileAndHiddenSection(t *testing.T) {
	t.Run("folded_file", func(t *testing.T) {
		r := newOrderRig(t)
		if _, err := r.order("Inside folded.\nnotes.txt:21-26\n"); err != nil {
			t.Fatal(err)
		}
		ffFold(t, r.w, r.s, "notes.txt", true)
		if !r.w.fileFoldedNow("notes.txt") {
			t.Fatal("premise: notes.txt not folded")
		}
		r.w.Run(r.s.h, CmdReviewOrder)
		r.frames()
		orderClick(r, orderRowPoint(t, r, orderStopKey(0), true))
		r.s.until("unfolded and landed", func() bool {
			return !r.w.codeBuilding() && !r.w.fileFoldedNow("notes.txt") && r.w.rv.code.landAfter == nil
		})
		r.frames()
		if _, ln := reviewCaretLine(r); ln != 21 || r.w.rv.here == nil {
			t.Fatalf("click into folded file: line=%d here=%v msg=%q", ln, r.w.rv.here, r.w.Message())
		}
	})

	t.Run("hidden_section", func(t *testing.T) {
		r := newCustomOrderRig(t,
			map[string]string{
				"main.go":      "package p\n\nfunc Main() int { return 1 }\n",
				"main_test.go": "package p\n\nimport \"testing\"\n\nfunc TestMain(t *testing.T) {}\n",
			},
			"main.go",
			func(root string) {
				if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package p\n\nfunc Main() int { return 2 }\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, "main_test.go"), []byte("package p\n\nimport \"testing\"\n\nfunc TestMain(t *testing.T) {\n\t_ = Main()\n}\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		)
		// Hide the Tests section.
		r.w.Run(r.s.h, CmdHideTests)
		r.s.until("tests hidden", func() bool { return !r.w.codeBuilding() && r.w.rv.hide.Has(reviewdoc.SectionTests) })
		r.frames()

		if _, err := r.order("Test change.\nmain_test.go:6\n"); err != nil {
			t.Fatal(err)
		}
		r.w.Run(r.s.h, CmdReviewOrder)
		r.frames()

		// An unrelated stalled read must not hold landing in main_test.go.
		r.w.rv.code.bufs.waiting["unrelated.txt"] = true
		defer delete(r.w.rv.code.bufs.waiting, "unrelated.txt")

		orderClick(r, orderRowPoint(t, r, orderStopKey(0), true))
		r.s.until("section shown and landed", func() bool {
			return !r.w.codeBuilding() && !r.w.rv.hide.Has(reviewdoc.SectionTests) && r.w.rv.code.landAfter == nil
		})
		r.frames()
		if r.w.rv.hide.Has(reviewdoc.SectionTests) {
			t.Fatal("clicking stop in hidden Tests section did not reveal Tests")
		}
		if id, ln := reviewCaretLine(r); ln != 6 || r.w.rv.here == nil {
			t.Fatalf("click into hidden section: id=%v line=%d here=%v kside=%v msg=%q\ndump:\n%s",
				id, ln, r.w.rv.here, r.w.kside, r.w.Message(), strings.Join(r.w.rv.code.list.Dump(), "\n"))
		}

		// If a deferred landing's stop becomes hidden before the build finishes,
		// landPlaceDeferred reports it instead of staying silent.
		r.w.Run(r.s.h, CmdHideTests)
		r.s.until("tests hidden again", func() bool { return !r.w.codeBuilding() && r.w.rv.hide.Has(reviewdoc.SectionTests) })
		r.w.landPlaceDeferred(r.s.h, &r.w.rv.agentWalk.places[0], "")
		if r.w.Message() != "Stop hidden or gone" {
			t.Fatalf("deferred landing onto hidden stop said %q, want %q", r.w.Message(), "Stop hidden or gone")
		}
	})
}

// Attack 4: two stops on the exact same lines both appear, have distinct
// current marks, and CmdCallNext steps from the first to the second.
func TestOrderListTwoStopsOnSameLines(t *testing.T) {
	r := newOrderRig(t)
	if _, err := r.order("First angle.\nnotes.txt:21-26\n\nSecond angle.\nnotes.txt:21-26\n"); err != nil {
		t.Fatal(err)
	}
	r.w.Run(r.s.h, CmdReviewOrder)
	r.frames()
	dump := orderDump(t, r)
	if !strings.Contains(dump, "item: 1 notes.txt:21-26 First angle.") ||
		!strings.Contains(dump, "item: 2 notes.txt:21-26 Second angle.") {
		t.Fatalf("both same-line stops not shown:\n%s", dump)
	}
	// Click stop 1: only stop 1 is marked.
	orderClick(r, orderRowPoint(t, r, orderStopKey(0), true))
	dump = orderDump(t, r)
	if !strings.Contains(dump, "item: ▸ 1 notes.txt:21-26 First angle.") ||
		strings.Contains(dump, "item: ▸ 2 ") {
		t.Fatalf("after clicking stop 1:\n%s", dump)
	}
	// CmdCallNext advances to stop 2: only stop 2 is marked.
	r.step(CmdCallNext)
	dump = orderDump(t, r)
	if strings.Contains(dump, "item: ▸ 1 ") ||
		!strings.Contains(dump, "item: ▸ 2 notes.txt:21-26 Second angle.") {
		t.Fatalf("after CmdCallNext from stop 1:\n%s", dump)
	}
	// Click stop 1 again, then stop 2 directly.
	orderClick(r, orderRowPoint(t, r, orderStopKey(1), true))
	if r.w.rv.agentAt != "s1" || r.w.Message() != "2/2 notes.txt:21-26 Second angle." {
		t.Fatalf("click stop 2: agentAt=%q msg=%q", r.w.rv.agentAt, r.w.Message())
	}
}

// Attack 5: an order set (or cleared) while the Order list is already open
// updates the open list immediately.
func TestOrderListUpdatesWhenNewOrderSetWhileOpen(t *testing.T) {
	r := newOrderRig(t)
	if _, err := r.order("# First\nOld note.\nnotes.txt:5-6\n"); err != nil {
		t.Fatal(err)
	}
	r.w.Run(r.s.h, CmdReviewOrder)
	r.frames()
	if d := orderDump(t, r); !strings.Contains(d, "Old note.") {
		t.Fatalf("initial order missing:\n%s", d)
	}
	// Replace order while the list is open.
	if _, err := r.order("# Second\nNew note A.\nnotes.txt:21-26\n\nNew note B.\nbase:old.txt:1-3\n"); err != nil {
		t.Fatal(err)
	}
	r.frames()
	dump := orderDump(t, r)
	if strings.Contains(dump, "Old note.") ||
		!strings.Contains(dump, "lane: Order · Second · 2 stops") ||
		!strings.Contains(dump, "item: 1 notes.txt:21-26 New note A.") ||
		!strings.Contains(dump, "item: 2 base:old.txt:1-3 New note B.") {
		t.Fatalf("open Order list did not update on new order:\n%s", dump)
	}
	// Clear order while the list is open.
	if _, err := r.order("\n"); err != nil {
		t.Fatal(err)
	}
	r.frames()
	dump = orderDump(t, r)
	if strings.Contains(dump, "New note A.") || !strings.Contains(dump, "No review order") {
		t.Fatalf("open Order list did not clear:\n%s", dump)
	}
}

// Attack 6: 500 stops. Nothing per frame (steady paint, nor a step updating
// the current stop mark) may grow with the number of stops.
func TestOrderList500StopsPerFrameCostFlat(t *testing.T) {
	type stats struct {
		openDur                   time.Duration
		openItems, openRows       int64
		steadyItems, steadyRows   int64
		steadyAllocs, steadyBytes uint64
		steadyDur                 time.Duration
		stepItems, stepRows       int64
		stepAllocs, stepBytes     uint64
		stepDur                   time.Duration
	}
	measure := func(nStops int) stats {
		var base, now strings.Builder
		for i := 1; i <= 1020; i++ {
			fmt.Fprintf(&base, "line %d\n", i)
			if i%2 == 1 {
				fmt.Fprintf(&now, "changed %d\n", i)
			} else {
				fmt.Fprintf(&now, "line %d\n", i)
			}
		}
		r := newCustomOrderRig(t, map[string]string{"big.txt": base.String(), "keep.txt": "ok\n"}, "keep.txt", func(root string) {
			if err := os.WriteFile(filepath.Join(root, "big.txt"), []byte(now.String()), 0o644); err != nil {
				t.Fatal(err)
			}
		})
		var ord strings.Builder
		ord.WriteString("# Large\n")
		for i := range nStops {
			ln := 2*i + 1
			fmt.Fprintf(&ord, "Stop %d note\nbig.txt:%d\n\n", i+1, ln)
		}
		if _, err := r.order(ord.String()); err != nil {
			t.Fatal(err)
		}
		var st stats
		work.Start()
		t0 := time.Now()
		r.w.Run(r.s.h, CmdReviewOrder)
		r.s.frame()
		st.openDur = time.Since(t0)
		co := work.Stop()
		st.openItems, st.openRows = co[work.Items], co[work.Rows]
		r.frames()
		// Settle heights & lane scan completely before measuring steady frames.
		for range 10 {
			r.s.frame()
		}
		// Focus Review so Order stays visible on the left while we measure steady & step frames.
		rvSide := r.w.whereIs(r.w.reviewTab())
		r.w.setFocus(r.s.h, rvSide)
		r.s.frame()
		r.s.frame()

		const steadyN = 20
		work.Start()
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		t0 = time.Now()
		for range steadyN {
			r.s.frame()
		}
		st.steadyDur = time.Since(t0) / steadyN
		runtime.ReadMemStats(&m1)
		c := work.Stop()
		st.steadyItems = c[work.Items]
		st.steadyRows = c[work.Rows]
		st.steadyAllocs = (m1.Mallocs - m0.Mallocs) / steadyN
		st.steadyBytes = (m1.TotalAlloc - m0.TotalAlloc) / steadyN

		// Warm up one step so any lazy review highlight/editor state is live.
		r.w.Run(r.s.h, CmdCallNext)
		r.s.frame()
		r.s.frame()

		// Measure 10 consecutive CmdCallNext + Frame transitions with the Order list visible.
		const stepN = 10
		work.Start()
		runtime.ReadMemStats(&m0)
		t0 = time.Now()
		for range stepN {
			r.w.Run(r.s.h, CmdCallNext)
			r.s.frame()
		}
		st.stepDur = time.Since(t0) / stepN
		runtime.ReadMemStats(&m1)
		c = work.Stop()
		st.stepItems = c[work.Items]
		st.stepRows = c[work.Rows]
		st.stepAllocs = (m1.Mallocs - m0.Mallocs) / stepN
		st.stepBytes = (m1.TotalAlloc - m0.TotalAlloc) / stepN
		return st
	}

	lo := measure(50)
	hi := measure(500)
	t.Logf("open: 50 stops -> %v (items=%d rows=%d); 500 stops -> %v (items=%d rows=%d)",
		lo.openDur, lo.openItems, lo.openRows, hi.openDur, hi.openItems, hi.openRows)
	t.Logf("steady frame: 50 stops -> %v (items=%d rows=%d allocs=%d bytes=%d); 500 stops -> %v (items=%d rows=%d allocs=%d bytes=%d)",
		lo.steadyDur, lo.steadyItems, lo.steadyRows, lo.steadyAllocs, lo.steadyBytes,
		hi.steadyDur, hi.steadyItems, hi.steadyRows, hi.steadyAllocs, hi.steadyBytes)
	t.Logf("step + frame: 50 stops -> %v (items=%d rows=%d allocs=%d bytes=%d); 500 stops -> %v (items=%d rows=%d allocs=%d bytes=%d)",
		lo.stepDur, lo.stepItems, lo.stepRows, lo.stepAllocs, lo.stepBytes,
		hi.stepDur, hi.stepItems, hi.stepRows, hi.stepAllocs, hi.stepBytes)

	// Painted rows on open, steady and step frames stay flat in the number of stops.
	if hi.openRows > lo.openRows+4 {
		t.Fatalf("open painted rows grew with stops: 50 -> %d, 500 -> %d", lo.openRows, hi.openRows)
	}
	// Steady frame must stay flat in items (O(visible + log N)), rows, and allocations.
	if hi.steadyItems > lo.steadyItems+32 || hi.steadyRows > lo.steadyRows+4 {
		t.Fatalf("steady frame work grew with stops: 50 -> items=%d rows=%d, 500 -> items=%d rows=%d",
			lo.steadyItems, lo.steadyRows, hi.steadyItems, hi.steadyRows)
	}
	if hi.steadyAllocs > lo.steadyAllocs+20 {
		t.Fatalf("steady frame allocs grew with stops: 50 -> %d (%d B), 500 -> %d (%d B)",
			lo.steadyAllocs, lo.steadyBytes, hi.steadyAllocs, hi.steadyBytes)
	}
	// Step + frame painted rows stay flat, and unchunked SetHead + List.take stays linear (never quadratic).
	if hi.stepRows > lo.stepRows+4 || hi.stepItems > 4000 {
		t.Fatalf("step + frame work excessive at 500 stops: 50 -> items=%d rows=%d, 500 -> items=%d rows=%d",
			lo.stepItems, lo.stepRows, hi.stepItems, hi.stepRows)
	}
}
