package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

// The agent's order of the review (agentorder.go): kgz review places and
// kgz review order, and the call-order walk following it.

// orderBase and orderNow are the change: notes.txt has lines 5-6
// replaced, six lines inserted after line 20 (now 21-26) and base lines
// 30-32 removed (drawn above line 36 now); old.txt is removed.
func orderBase() map[string]string {
	var b strings.Builder
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	return map[string]string{"notes.txt": b.String(), "old.txt": "o1\no2\no3\n", "other.txt": "not changed\n"}
}

func orderNow(replaced bool) string {
	var b strings.Builder
	for i := 1; i <= 40; i++ {
		switch {
		case replaced && (i == 5 || i == 6):
			fmt.Fprintf(&b, "changed %d\n", i)
		case i >= 30 && i <= 32:
			continue
		default:
			fmt.Fprintf(&b, "line %d\n", i)
		}
		if i == 20 {
			for k := 1; k <= 6; k++ {
				fmt.Fprintf(&b, "inserted %d\n", k)
			}
		}
	}
	return b.String()
}

type orderRig struct {
	foldRig
	root string
	ctl  *Control
}

// newOrderRig opens the rig; opts change its loop's options (a test's own
// store, say) before it opens.
func newOrderRig(t *testing.T, opts ...func(*LoopOptions)) *orderRig {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, orderBase()); err != nil {
		t.Fatal(err)
	}
	r := &orderRig{root: root}
	o := LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "other.txt", Font: testFont(), ManualAgent: true, Strict: true}
	for _, f := range opts {
		f(&o)
	}
	l, err := OpenLoop(o)
	if err != nil {
		t.Fatal(err)
	}
	r.foldRig = foldRig{t: t, l: l, o: o, w: l.W, s: newSurface(t, l.W)}
	r.ctl = NewControl(l.W, wire.NewHub(nil))
	t.Cleanup(func() { r.l.Close() })
	r.s.settle()
	r.change(true)
	r.w.Run(r.s.h, CmdReviewPane)
	r.reload()
	return r
}

// change writes the agent's edit: notes.txt as orderNow, old.txt removed.
func (r *orderRig) change(replaced bool) {
	if err := os.WriteFile(filepath.Join(r.root, "notes.txt"), []byte(orderNow(replaced)), 0o644); err != nil {
		r.t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(r.root, "old.txt")); err != nil && !os.IsNotExist(err) {
		r.t.Fatal(err)
	}
}

// reload loads the review again and waits for it, every row painted.
func (r *orderRig) reload() {
	r.t.Helper()
	before := r.w.rv.order
	r.w.Run(r.s.h, CmdReviewReload)
	r.s.until("a review loaded", func() bool {
		return !r.w.Busy() && r.w.rv.order != nil && r.w.rv.order != before && len(r.w.ReviewItems()) >= 1 &&
			(r.w.rv.agent == nil || r.w.rv.agentWalk != nil && r.w.rv.agentWalk.co == r.w.rv.order)
	})
	r.w.setFocus(r.s.h, paneRight)
	full := r.s.size
	r.s.size.Y = 9000
	r.frames()
	r.s.size = full
	r.frames()
}

// show asks the control, frames drawn meanwhile.
func (r *orderRig) show(req wire.ShowRequest) (wire.ViewInfo, error) {
	r.t.Helper()
	type res struct {
		v   wire.ViewInfo
		err error
	}
	done := make(chan res, 1)
	go func() {
		v, err := r.ctl.Show(context.Background(), req)
		done <- res{v, err}
	}()
	var got res
	r.s.until("the control's answer", func() bool {
		select {
		case got = <-done:
			return true
		default:
			return false
		}
	})
	return got.v, got.err
}

// order sets the order written as text (wire.ParseOrder), paths relative
// to the workspace.
func (r *orderRig) order(text string) (string, error) {
	r.t.Helper()
	title, parts, ps := wire.ParseOrder(text)
	if len(ps) > 0 {
		r.t.Fatalf("parse: %v", ps)
	}
	for i := range parts {
		parts[i].Stop.Path = filepath.Join(r.root, parts[i].Stop.Path)
	}
	v, err := r.show(wire.ShowRequest{Kind: wire.ShowReviewOrder, Title: title, Tour: parts})
	return v.Text, err
}

func (r *orderRig) places() string {
	r.t.Helper()
	v, err := r.show(wire.ShowRequest{Kind: wire.ShowReviewPlaces})
	if err != nil {
		r.t.Fatal(err)
	}
	return v.Text
}

// step presses a call-order key and returns the strip's note and the
// caret's line (1-based) in the code it is in, 0 when in none.
func (r *orderRig) step(id string) (string, int) {
	r.t.Helper()
	r.w.Run(r.s.h, id)
	r.frames()
	line := 0
	if id, ed := r.w.rv.code.list.Focused(); ed != nil {
		snap := r.w.rv.code.src.Current()
		if i, ok := snap.Index(id); ok && snap.Item(i).Text != nil && snap.Item(i).Text.Window != nil {
			t := ed.TextView().Text
			line = t.OffsetToPoint(ed.Selections().Main().Head).Line + 1
		}
	}
	return r.w.Message(), line
}

func (r *orderRig) wantSteps(id string, want ...string) {
	r.t.Helper()
	for _, w := range want {
		msg, line := r.step(id)
		if got := fmt.Sprintf("%s @%d", msg, line); got != w {
			r.t.Fatalf("%s: got %q, want %q", id, got, w)
		}
	}
}

const orderPlacesWant = "base:old.txt:1-3\t-\t+0 -3\n" +
	"base:notes.txt:5-6\t-\t+0 -2\n" +
	"notes.txt:5-6\t-\t+2 -0\n" +
	"notes.txt:21-26\t-\t+6 -0\n" +
	"base:notes.txt:30-32\t-\t+0 -3\n"

// kgz review places: one line per side of a hunk, citable as is: the
// removed lines as base:, then the new lines (a replacement is both).
func TestAgentOrderPlaces(t *testing.T) {
	r := newOrderRig(t)
	if got := r.places(); got != orderPlacesWant {
		t.Fatalf("places:\n%s\nwant:\n%s", got, orderPlacesWant)
	}
}

// The walk follows the stops in the order given, part of a hunk and a
// removed file among them, the caret on each stop's first line and the
// status naming its range and note; then the changed lines no stop covers
// ("not ordered", the part of the hunk left out among them); then it stops.
// Back walks the same places back. Setting the order answers what no stop
// covers; it ticks nothing.
func TestAgentOrderWalksStopsThenTheRest(t *testing.T) {
	r := newOrderRig(t)
	states := fmt.Sprint(r.w.ReviewItems())
	text := r.w.ReviewText()
	got, err := r.order("# flow\nThe tail of the insert first.\nnotes.txt:24-26\n\nbase:old.txt:1-3\n\nThe replaced lines.\nnotes.txt:5-6\n")
	if err != nil {
		t.Fatal(err)
	}
	want := "order set: 3 stops, 0 context\nnot covered (2):\n  notes.txt:21-23\n  base:notes.txt:30-32\n"
	if got != want {
		t.Fatalf("answer:\n%s\nwant:\n%s", got, want)
	}
	r.wantSteps(CmdCallNext,
		"1/3 notes.txt:24-26 The tail of the insert first. @24",
		"2/3 base:old.txt:1-3 @1",
		"3/3 notes.txt:5-6 The replaced lines. @5",
		"not ordered 1/2 notes.txt:21-23 @21",
		"not ordered 2/2 base:notes.txt:30-32 @36",
	)
	if msg, _ := r.step(CmdCallNext); msg != "No more stops in the agent order" {
		t.Fatalf("at the end: %q", msg)
	}
	r.wantSteps(CmdCallPrevious,
		"not ordered 1/2 notes.txt:21-23 @21",
		"3/3 notes.txt:5-6 The replaced lines. @5",
		"2/3 base:old.txt:1-3 @1",
		"1/3 notes.txt:24-26 The tail of the insert first. @24",
	)
	if s := fmt.Sprint(r.w.ReviewItems()); s != states {
		t.Fatalf("an order or its walk changed the items' states:\n%s\nwas\n%s", s, states)
	}
	if r.w.ReviewText() != text {
		t.Fatal("the review text changed with an order set")
	}
}

// Overlapping and repeated stops are walked as given; a stop on the files'
// side covers the removed rows drawn at its edge.
func TestAgentOrderOverlapsAndEdges(t *testing.T) {
	r := newOrderRig(t)
	got, err := r.order("notes.txt:21-26\nnotes.txt:22-23\nnotes.txt:21-26\nnotes.txt:5-6\nbase:old.txt:2\n")
	if err != nil {
		t.Fatal(err)
	}
	// notes.txt:5-6 covers base lines 5-6, the rows drawn above line 5;
	// base:notes.txt:30-32, drawn above line 36, no stop covers
	if want := "order set: 5 stops, 0 context\nnot covered (3):\n  base:old.txt:1\n  base:old.txt:3\n  base:notes.txt:30-32\n"; got != want {
		t.Fatalf("answer:\n%s\nwant:\n%s", got, want)
	}
	r.wantSteps(CmdCallNext,
		"1/5 notes.txt:21-26 @21",
		"2/5 notes.txt:22-23 @22",
		"3/5 notes.txt:21-26 @21",
	)
}

// Refused whole, saying which stop and why, the order set before kept: a
// base-side stop on no removed line (the base is not a file to show), a
// file that is not there, lines past a file's end.
func TestAgentOrderRefusal(t *testing.T) {
	r := newOrderRig(t)
	if _, err := r.order("notes.txt:5-6\n"); err != nil {
		t.Fatal(err)
	}
	before := r.w.rv.agent
	_, err := r.order("# x\nnotes.txt:21-22\n\nwhy here\nnotes.txt:1-2\n\nbase:notes.txt:10\nnosuch.txt:1\nnotes.txt:90-95\nbase:new.txt:1\n")
	if err == nil {
		t.Fatal("an order with bad stops was set")
	}
	for _, want := range []string{
		"the order was not set (4 problem(s)):",
		"line 7: stop 3 (base:notes.txt:10): no removed line there; base:notes.txt removes 5-6, 30-32",
		"line 8: stop 4 (nosuch.txt:1): ",
		"line 9: stop 5 (notes.txt:90-95): ",
		"line 10: stop 6 (base:new.txt:1): new.txt is not in the review",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal lacks %q:\n%s", want, err)
		}
	}
	if strings.Contains(err.Error(), "stop 2 ") {
		t.Errorf("a context stop was refused:\n%s", err)
	}
	if r.w.rv.agent != before {
		t.Fatal("a refused order replaced the one set")
	}
}

// A stop on no changed line is a context stop: counted in the answer,
// walked in its place by opening its file at its lines in the file pane,
// covering nothing; the next step goes back into the review. Each place
// the walk lands on is highlighted (the find match's tint, no selection)
// in the review's excerpt and in a file tab alike, until a key is pressed.
func TestAgentOrderContextStopsAndHighlight(t *testing.T) {
	r := newOrderRig(t)
	got, err := r.order("notes.txt:21-26\n\nWhere the inserted lines are read.\nother.txt:1\n\nnotes.txt:1-3\nnotes.txt:5-6\n")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got, "order set: 4 stops, 2 context\nnot covered (2):\n  base:old.txt:1-3\n  base:notes.txt:30-32\n") {
		t.Fatalf("answer:\n%s", got)
	}
	r.wantSteps(CmdCallNext, "1/4 notes.txt:21-26 @21")
	hl := func(t *tab) (int, int, bool) {
		snap := t.doc.Buf.Snapshot()
		for _, sp := range r.w.fileDecor(t)(snap, 0, snap.Text().Len()) {
			if sp.Bg == r.w.th.Tints.Find {
				txt := snap.Text()
				return txt.OffsetToPoint(sp.From).Line + 1, txt.OffsetToPoint(sp.To).Line, true
			}
		}
		return 0, 0, false
	}
	tab := r.w.tabs["notes.txt"]
	if tab == nil {
		t.Fatal("no tab of notes.txt")
	}
	if a, b, ok := hl(tab); !ok || a != 21 || b != 26 {
		t.Fatalf("highlight in the review: %d-%d %v", a, b, ok)
	}
	if _, ed := r.w.rv.code.list.Focused(); ed == nil || !ed.Selections().Main().Empty() {
		t.Fatal("the stop is selected: a key typed would replace it")
	}
	r.step(CmdCallNext)
	r.s.until("the context stop's file", func() bool { return r.w.cur != nil && r.w.cur.path == "other.txt" })
	r.frames()
	if msg := r.w.Message(); msg != "2/4 context other.txt:1 Where the inserted lines are read." {
		t.Fatalf("context stop: %q", msg)
	}
	if r.w.Focus() != "file" {
		t.Fatalf("keys in %q, not the file", r.w.Focus())
	}
	if a, b, ok := hl(r.w.cur); !ok || a != 1 || b != 1 {
		t.Fatalf("highlight in the file tab: %d-%d %v", a, b, ok)
	}
	if _, ok := r.w.hereSpan(tab, tab.doc.Buf.Snapshot(), 0, 1<<30); ok {
		t.Fatal("the last stop's highlight stayed")
	}
	// a context stop in a file the review also shows: the file pane
	r.w.Run(r.s.h, CmdCallNext)
	r.s.until("the second context stop", func() bool { return strings.HasPrefix(r.w.Message(), "3/4 context notes.txt:1-3") })
	if a, b, ok := hl(tab); !ok || a != 1 || b != 3 {
		t.Fatalf("highlight of notes.txt:1-3: %d-%d %v", a, b, ok)
	}
	// back into the review for a change
	r.wantSteps(CmdCallNext, "4/4 notes.txt:5-6 @5")
	if r.w.Focus() != "review" {
		t.Fatalf("keys in %q after a change stop", r.w.Focus())
	}
	r.w.Event(r.s.h, port.Stroke{Key: port.KeyDown})
	if _, _, ok := hl(tab); ok {
		t.Fatal("the highlight stayed after a key")
	}
}

// A reload under an order: stops still on changed lines stay, the rest
// drop out (their lines, if any, are walked as not ordered), said once.
// An empty order clears it: the walk is the call order again.
func TestAgentOrderReloadDropsAndClear(t *testing.T) {
	r := newOrderRig(t)
	if _, err := r.order("notes.txt:5-6\nnotes.txt:21-26\nbase:old.txt:1-3\n"); err != nil {
		t.Fatal(err)
	}
	r.change(false) // lines 5-6 as they were in the base
	r.reload()
	if msg := r.w.Message(); msg != "Agent order: 1 of 3 stops no longer on changed lines (now not ordered)" {
		t.Fatalf("after the reload: %q", msg)
	}
	r.wantSteps(CmdCallNext,
		"1/2 notes.txt:21-26 @21",
		"2/2 base:old.txt:1-3 @1",
		"not ordered 1/1 base:notes.txt:30-32 @36",
	)
	got, err := r.order("\n")
	if err != nil || got != "order cleared\n" {
		t.Fatalf("clear: %q %v", got, err)
	}
	if msg, _ := r.step(CmdCallPrevious); !strings.HasPrefix(msg, "call order ") {
		t.Fatalf("after clearing: %q", msg)
	}
}

// A stop the pane does not show (no items shown) is skipped, and the
// status says how many were and why, once.
func TestAgentOrderSkipsHidden(t *testing.T) {
	r := newOrderRig(t)
	if _, err := r.order("notes.txt:5-6\nnotes.txt:21-26\nbase:old.txt:1-3\n"); err != nil {
		t.Fatal(err)
	}
	// the second stop has no items the pane shows (not a hidden section)
	wk := *r.w.rv.agentWalk
	wk.places = append([]orderPlace(nil), wk.places...)
	wk.places[1].items = nil
	r.w.rv.agentWalk = &wk
	r.wantSteps(CmdCallNext,
		"1/3 notes.txt:5-6 @5",
		"3/3 base:old.txt:1-3 · 1 skipped (not shown) @1",
	)
}

// The places kgz review order says no stop covers have the shape kgz review
// places prints (a replacement as its removed and its new lines), and pasted
// back as stops they leave nothing but what has no lines.
func TestAgentOrderUncoveredPastesBack(t *testing.T) {
	r := newOrderRig(t)
	places := r.places()
	got, err := r.order("notes.txt:21-26\n")
	if err != nil {
		t.Fatal(err)
	}
	var stops []string
	for _, l := range strings.Split(got, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "order set") || strings.HasPrefix(l, "not covered") || strings.Contains(l, " (") {
			continue
		}
		if !strings.Contains(places, l+"\t") {
			t.Errorf("uncovered %q is not a place kgz review places prints:\n%s", l, places)
		}
		stops = append(stops, l)
	}
	want := []string{"base:old.txt:1-3", "base:notes.txt:5-6", "notes.txt:5-6", "base:notes.txt:30-32"}
	if strings.Join(stops, ",") != strings.Join(want, ",") {
		t.Fatalf("uncovered: %q, want %q", stops, want)
	}
	got, err = r.order("notes.txt:21-26\n" + strings.Join(stops, "\n") + "\n")
	if err != nil {
		t.Fatal(err)
	}
	if want := "order set: 5 stops, 0 context\nevery changed line is covered\n"; got != want {
		t.Fatalf("pasted back:\n%s\nwant:\n%s", got, want)
	}
}

// Unsaved edits move the review's lines in the buffer: an order's stops are
// the review's lines (as places prints them), and the walk lands on them
// where they are now, the highlight with them: 10 lines put in at the top
// and 3 more above review line 22 move line 5 to 15, line 35 to 48 and a
// context stop on line 25 (nearer the second hunk) to 38.
func TestAgentOrderUnsavedEditsMoveTheStops(t *testing.T) {
	var b strings.Builder
	b.WriteString("package p\n\nfunc F() int {\n")
	for i := 4; i <= 40; i++ {
		fmt.Fprintf(&b, "\tv%d := %d\n", i, i)
	}
	b.WriteString("\treturn v4 + v35\n}\n")
	r := newCustomOrderRig(t, map[string]string{"flow.go": b.String(), "keep.go": "package p\n"}, "keep.go", func(root string) {
		now := strings.Replace(b.String(), "\tv5 := 5\n", "\tv5 := 555\n", 1)
		now = strings.Replace(now, "\tv35 := 35\n", "\tv35 := 355\n", 1)
		if err := os.WriteFile(filepath.Join(root, "flow.go"), []byte(now), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	r.s.until("flow.go loaded", func() bool { return r.w.tabs["flow.go"] != nil })
	tab := r.w.tabs["flow.go"]
	agentInsert(t, tab.doc.Buf, 0, strings.Repeat("// unsaved\n", 10))
	agentInsert(t, tab.doc.Buf, tab.doc.Buf.Snapshot().Text().LineStart(10+21), "// a\n// b\n// c\n")
	r.frames()
	got, err := r.order("flow.go:35\nflow.go:5\nflow.go:25\n")
	if err != nil {
		t.Fatal(err)
	}
	if got != "order set: 3 stops, 1 context\nevery changed line is covered\n" {
		t.Fatalf("answer:\n%s", got)
	}
	hl := func() (int, int, bool) {
		snap := tab.doc.Buf.Snapshot()
		for _, sp := range r.w.fileDecor(tab)(snap, 0, snap.Text().Len()) {
			if sp.Bg == r.w.th.Tints.Find {
				txt := snap.Text()
				return txt.OffsetToPoint(sp.From).Line + 1, txt.OffsetToPoint(sp.To).Line, true
			}
		}
		return 0, 0, false
	}
	r.wantSteps(CmdCallNext, "1/3 flow.go:35 @48")
	if a, z, ok := hl(); !ok || a != 48 || z != 48 {
		t.Fatalf("highlight of flow.go:35: %d-%d %v", a, z, ok)
	}
	r.wantSteps(CmdCallNext, "2/3 flow.go:5 @15")
	if a, z, ok := hl(); !ok || a != 15 || z != 15 {
		t.Fatalf("highlight of flow.go:5: %d-%d %v", a, z, ok)
	}
	r.w.Run(r.s.h, CmdCallNext)
	r.s.until("the context stop", func() bool { return strings.HasPrefix(r.w.Message(), "3/3 context flow.go:25") && r.w.cur == tab })
	r.frames()
	if l := tab.ed.TextView().Text.OffsetToPoint(tab.ed.Selections().Main().Head).Line + 1; l != 38 {
		t.Fatalf("context stop flow.go:25 at buffer line %d, want 38", l)
	}
	if a, z, ok := hl(); !ok || a != 38 || z != 38 {
		t.Fatalf("highlight of flow.go:25: %d-%d %v", a, z, ok)
	}
}

// kgz review places names a grouped const as the item's head does
// (gounits.Place): its first name and how many, not every name.
func TestAgentOrderPlacesShortNames(t *testing.T) {
	var b strings.Builder
	b.WriteString("package p\n\nconst (\n")
	for i := range 30 {
		fmt.Fprintf(&b, "\tCmdName%02d = %d\n", i, i)
	}
	b.WriteString(")\n")
	r := newCustomOrderRig(t, map[string]string{"keys.go": b.String(), "keep.txt": "ok\n"}, "keep.txt", func(root string) {
		now := strings.Replace(b.String(), "CmdName15 = 15", "CmdName15 = 150", 1)
		if err := os.WriteFile(filepath.Join(root, "keys.go"), []byte(now), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	got := r.places()
	want := "base:keys.go:19\tconst CmdName00 … 30 names\t+0 -1\n" +
		"keys.go:19\tconst CmdName00 … 30 names\t+1 -0\n"
	if got != want {
		t.Fatalf("places:\n%q\nwant:\n%q", got, want)
	}
}

// The answer to kgz review order says how many places no stop covers and
// the first 20; asked for all (--all), every one.
func TestAgentOrderUncoveredFirstTwenty(t *testing.T) {
	var base, now strings.Builder
	for i := 1; i <= 60; i++ {
		fmt.Fprintf(&base, "line %d\n", i)
		if i%2 == 1 {
			fmt.Fprintf(&now, "line %d changed\n", i)
		} else {
			fmt.Fprintf(&now, "line %d\n", i)
		}
	}
	r := newCustomOrderRig(t, map[string]string{"many.txt": base.String(), "keep.txt": "ok\n"}, "keep.txt", func(root string) {
		if err := os.WriteFile(filepath.Join(root, "many.txt"), []byte(now.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	// 30 replaced lines: 60 places, a stop on the first replacement covers 2
	var first, rest string
	for i := 3; i <= 21; i += 2 {
		first += fmt.Sprintf("  base:many.txt:%d\n  many.txt:%d\n", i, i)
	}
	for i := 23; i <= 59; i += 2 {
		rest += fmt.Sprintf("  base:many.txt:%d\n  many.txt:%d\n", i, i)
	}
	got, err := r.order("many.txt:1\n")
	if err != nil {
		t.Fatal(err)
	}
	if w := "order set: 1 stops, 0 context\nnot covered (58; first 20 here, --all lists every one):\n" + first; got != w {
		t.Fatalf("answer:\n%s\nwant:\n%s", got, w)
	}
	// the whole answer pasted back under the stop: its places are stops, the
	// two lines above the first its note
	if got, err := r.order("many.txt:1\n\n" + got); err != nil || !strings.HasPrefix(got, "order set: 21 stops, 0 context\nnot covered (38; first 20 here, --all lists every one):\n  base:many.txt:23\n") {
		t.Fatalf("pasted back: %v\n%s", err, got)
	}
	all := func(text string) string {
		t.Helper()
		title, parts, _ := wire.ParseOrder(text)
		for i := range parts {
			parts[i].Stop.Path = filepath.Join(r.root, parts[i].Stop.Path)
		}
		v, err := r.show(wire.ShowRequest{Kind: wire.ShowReviewOrder, Title: title, Tour: parts, All: true})
		if err != nil {
			t.Fatal(err)
		}
		return v.Text
	}
	if got, w := all("many.txt:1\n"), "order set: 1 stops, 0 context\nnot covered (58):\n"+first+rest; got != w {
		t.Fatalf("--all:\n%s\nwant:\n%s", got, w)
	}
	// --all with no stops: the order cleared, every place
	if got, w := all(""), "order cleared\nnot covered (60):\n  base:many.txt:1\n  many.txt:1\n"+first+rest; got != w {
		t.Fatalf("--all, empty:\n%s\nwant:\n%s", got, w)
	}
	if r.w.rv.agent != nil {
		t.Fatal("--all with no stops left an order set")
	}
}

// The whole answer pastes back, a rename (a change with no lines) its last
// row: its places become stops, the rest is read as nothing.
func TestAgentOrderAnswerPastesBackWithARenameLast(t *testing.T) {
	base := map[string]string{
		"pure_old.txt": "same1\nsame2\nsame3\nsame4\n",
		"edit_old.txt": "a\nb\nc\nd\ne\nf\n",
		"keep.txt":     "ok\n",
	}
	r := newCustomOrderRig(t, base, "keep.txt", func(root string) {
		if err := os.Rename(filepath.Join(root, "pure_old.txt"), filepath.Join(root, "pure_new.txt")); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(root, "edit_old.txt")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "edit_new.txt"), []byte("a\nb\nc2\nd2\ne\nf\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	got, err := r.order("edit_new.txt:4\n")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(got, "  pure_new.txt (rename)\n") {
		t.Fatalf("the rename is not the last row:\n%s", got)
	}
	again, err := r.order("edit_new.txt:4\n\n" + got)
	if err != nil {
		t.Fatalf("the answer did not paste back: %v\n%s", err, got)
	}
	if want := "order set: 3 stops, 0 context\nnot covered (2):\n  edit_new.txt (rename)\n  pure_new.txt (rename)\n"; again != want {
		t.Fatalf("pasted back:\n%s\nwant:\n%s", again, want)
	}
}
