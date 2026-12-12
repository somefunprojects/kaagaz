package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// framesChecked runs frames until done or the deadline, checking each: the
// misses found, by frame.
func (r *tintRig) framesChecked(what string, done func() bool) (bad []string) {
	r.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for i := 0; ; i++ {
		r.frame()
		if len(bad) >= 10 {
			bad = append(bad[:9], bad[len(bad)-1])
		}
		miss, a, rm := r.c.check(r.w, "ADDED", "GONE")
		if len(miss) > 0 {
			bad = append(bad, fmt.Sprintf("%s: frame %d: %d of %d added rows unmarked (tint %v, bar %v) beside %d tinted removed rows; first %q", what, i, len(miss), a, miss[0].tint, miss[0].bar, rm, strings.TrimSpace(miss[0].text)))
		}
		if done() {
			return bad
		}
		if time.Now().After(deadline) {
			// the work is a few frames (5 for tint3's paste, 13-270 ms
			// alone and at load 66, 2026-12-08): 20 s is no deadline but a
			// stall, and the message says what never settled
			r.t.Fatalf("%s: never done after %d frames; %s", what, i, stuckState(r.w, r.c.rows))
		}
		time.Sleep(time.Millisecond)
	}
}

// toTop scrolls the review to its first item.
func (r *tintRig) toTop() {
	l := r.w.ReviewList()
	if items := r.w.ReviewComposite(); items != nil && items.Len() > 0 {
		l.ScrollToItem(items.Item(0).ID)
	}
	r.frame()
	r.frame()
}

// MUST BE TRUE (owner, 2026-12-02): an agent's write that lands in a file
// the review shows is merged into its buffer at once; the review reads the
// change set again after. Between the two, the lines the agent wrote over
// an added line are painted with the removed rows still tinted beside
// them and no added tint or bar of their own: they read as lines that
// were already there.
func TestZZAddedTintAgentWriteOverAddedLines(t *testing.T) {
	r := newTintRig(t, 3)
	r.toTop()
	if miss, a, rm := r.c.check(r.w, "ADDED", "GONE"); len(miss) > 0 || a == 0 || rm == 0 {
		t.Fatalf("premise: %d added rows, %d removed tinted, %d unmarked", a, rm, len(miss))
	}
	name := tintPath(0)
	// the agent rewrites the changed line and the lines on each side of it
	now := tintFile(0, true)
	agent := strings.Replace(now, "\tx4 := 4\n\tx5 := 6 // ADDED changed\n\tx6 := 6\n", "\tx4 := 40 // ADDED agent\n\tx5 := 50 // ADDED agent\n\tx6 := 60 // ADDED agent\n", 1)
	if agent == now {
		t.Fatal("premise: the agent's text is the same")
	}
	if err := os.WriteFile(filepath.Join(r.root, filepath.FromSlash(name)), []byte(agent), 0o644); err != nil {
		t.Fatal(err)
	}
	loads := r.w.rv.loads
	r.w.CheckDisk(name)
	bad := r.framesChecked("agent write", func() bool {
		tb := r.w.tabs[name]
		return tb != nil && tb.doc.Buf.Snapshot().Text().String() == agent && r.w.rv.loads > loads && !r.w.Busy()
	})
	for range 3 {
		bad = append(bad, r.framesChecked("after the reload", func() bool { return true })...)
	}
	if len(bad) > 0 {
		t.Fatalf("added lines painted with no added tint or bar beside tinted removed rows:\n%s", strings.Join(bad, "\n"))
	}
}

// MUST STAY TRUE (passes today; a neighbour of the fix): the reader retypes an added line in the review (selects
// it whole with its line break, types over it; unsaved). The line they
// typed is an added line: the removed row beside it stays tinted, and it
// must be tinted too.
func TestZZAddedTintOwnRetypeOfAddedLine(t *testing.T) {
	r := newTintRig(t, 3)
	r.toTop()
	h := r.h
	if err := r.w.CodeGoTo(h, "\tx5 := 6 // ADDED changed"); err != nil {
		t.Fatal(err)
	}
	r.frame()
	d := &Driver{W: r.w, H: h}
	d.Key(port.KeyDown, port.ModShift)
	r.frame()
	d.Type("\tx5 := 7 // ADDED typed\n")
	bad := r.framesChecked("own retype", func() bool { return true })
	bad = append(bad, r.framesChecked("own retype, next frame", func() bool { return true })...)
	tb := r.w.tabs[tintPath(0)]
	if tb == nil || !strings.Contains(tb.doc.Buf.Snapshot().Text().String(), "ADDED typed") {
		t.Fatal("premise: the typing did not land in the file's buffer")
	}
	if len(bad) > 0 {
		t.Fatalf("an added line the reader typed is painted with no added tint or bar beside tinted removed rows:\n%s", strings.Join(bad, "\n"))
	}
}

// MUST BE TRUE: the reader grows an excerpt (the excerpt-below key) over
// the next item's change: the lines it now shows that the review counts
// as added are tinted.
func TestZZAddedTintGrownOverNeighbour(t *testing.T) {
	old := "package g\n\nfunc F() int {\n\ta := 1 // GONE f\n\treturn a\n}\n\n// one\n// two\n// three\n// four\n// five\n\nfunc G() int {\n\tc := 3 // GONE g\n\treturn c\n}\n"
	neu := strings.Replace(strings.Replace(old, "a := 1 // GONE f", "a := 10 // ADDED f", 1), "c := 3 // GONE g", "c := 30 // ADDED g", 1)
	r := newTintRigFiles(t, map[string]string{"g/g.go": old}, map[string]string{"g/g.go": neu}, 2)
	r.toTop()
	if err := r.w.CodeGoTo(r.h, "a := 10 // ADDED f"); err != nil {
		t.Fatal(err)
	}
	r.frame()
	for range 3 {
		r.w.Run(r.h, CmdExcerptBelow)
		r.frame()
	}
	r.frame()
	miss, a, rm := r.c.check(r.w, "ADDED", "GONE")
	if a < 3 || rm == 0 {
		t.Fatalf("premise: %d added rows (the grown excerpt's own, the next item's, and the next item's excerpt), %d tinted removed rows painted", a, rm)
	}
	if len(miss) > 0 {
		t.Fatalf("%d of %d painted added rows have no added tint or bar beside %d tinted removed rows; first %q (tint %v, bar %v)", len(miss), a, rm, miss[0].text, miss[0].tint, miss[0].bar)
	}
}

// MUST STAY TRUE (the guard; passes today): the 1000-file review scrolled
// end to end at speed, 900 px a frame. In every frame, every painted added
// line of a live excerpt has its tint and its bar in that frame. A copy's
// lines (files past the live cap) are the document's words, neither side
// tinted, and are left out (tintCanvas.check).
func TestZZAddedTintSweep1000(t *testing.T) {
	r := newTintRig(t, 1000)
	r.toTop()
	bad, a, rm, frames := r.sweep(900, 20000)
	if a == 0 || rm == 0 || frames < 100 {
		t.Fatalf("premise: %d frames, %d added rows, %d tinted removed rows painted", frames, a, rm)
	}
	if len(bad) > 0 {
		t.Fatalf("%d frames (first 20 kept) painted added lines with no tint or bar:\n%s", len(bad), strings.Join(bad, "\n"))
	}
}

// MUST BE TRUE (the guard, with an agent): the same sweep, and at frame 20
// the agent rewrites the changed line of a file on the screen and the
// lines on each side of it. The view holds still until the merge is in
// its buffer and the review has read the change set again, then scrolls
// on: every painted added line, in every frame, has its tint and bar.
func TestZZAddedTintSweep1000AgentWrite(t *testing.T) {
	r := newTintRig(t, 1000)
	r.toTop()
	name, agent, loads := "", "", 0
	wrote := false
	bad, a, rm, frames := r.sweepWith(900, 20000, func(i int) bool {
		if i < 20 {
			return false
		}
		if !wrote {
			n, ok := r.visibleLive()
			if !ok {
				return false // a screen of copies: try the next
			}
			name, wrote = n, true
			now := r.w.tabs[name].doc.Buf.Snapshot().Text().String()
			agent = strings.Replace(now, "\tx4 := 4\n\tx5 := 6 // ADDED changed\n\tx6 := 6\n", "\tx4 := 40 // ADDED agent\n\tx5 := 50 // ADDED agent\n\tx6 := 60 // ADDED agent\n", 1)
			if err := os.WriteFile(filepath.Join(r.root, filepath.FromSlash(name)), []byte(agent), 0o644); err != nil {
				t.Fatal(err)
			}
			loads = r.w.rv.loads
			r.w.CheckDisk(name)
			return true
		}
		tb := r.w.tabs[name]
		if tb == nil || tb.doc.Buf.Snapshot().Text().String() != agent || r.w.rv.loads <= loads || r.w.Busy() {
			time.Sleep(time.Millisecond)
			return true
		}
		return false
	})
	if !wrote {
		t.Fatal("premise: no live file was on the screen")
	}
	if a == 0 || rm == 0 || frames < 100 {
		t.Fatalf("premise: %d frames, %d added rows, %d tinted removed rows painted", frames, a, rm)
	}
	if len(bad) > 0 {
		t.Fatalf("%d frames (first 20 kept) painted added lines with no tint or bar:\n%s", len(bad), strings.Join(bad, "\n"))
	}
}

// MUST BE TRUE (manager, 2026-12-02, a live case: api.pb.go, item func
// New50 shows New49's added line untinted as its context): a generated
// .pb.go whose funcs were each renamed, one item per func, every item's
// excerpt showing its neighbours' added lines. Scrolled end to end, every
// painted added line has its tint and bar in every frame.
func TestZZAddedTintGeneratedAdjacentFuncs(t *testing.T) {
	const n = 300
	var old, neu strings.Builder
	old.WriteString("package api\n\n")
	neu.WriteString("package api\n\n")
	for i := range n {
		fmt.Fprintf(&old, "func Old%d() int { // GONE %d\n\treturn %d\n}\n", i, i, i)
		fmt.Fprintf(&neu, "func New%d() int { // ADDED %d\n\treturn %d\n}\n", i, i, i)
	}
	r := newTintRigFiles(t, map[string]string{"api/api.pb.go": old.String()}, map[string]string{"api/api.pb.go": neu.String()}, 50)
	r.w.Run(r.h, CmdShowGenerated) // hidden at first (hidesections.go)
	deadline := time.Now().Add(20 * time.Second)
	for r.frame(); r.w.Busy() || r.w.codeBuilding(); r.frame() {
		if time.Now().After(deadline) {
			t.Fatal("premise: the generated section did not come")
		}
		time.Sleep(time.Millisecond)
	}
	r.toTop()
	bad, a, rm, frames := r.sweep(300, 20000)
	if a < n || rm == 0 || frames < 50 {
		t.Fatalf("premise: %d frames, %d added rows, %d tinted removed rows painted", frames, a, rm)
	}
	if len(bad) > 0 {
		t.Fatalf("%d frames (first 20 kept) painted added lines with no tint or bar:\n%s", len(bad), strings.Join(bad, "\n"))
	}
}

// human applies one replacement to the document as the reader's typing
// does, and returns its entry's revision.
func human(t *testing.T, doc *view.Document, at, end int, text string) buffer.Rev {
	t.Helper()
	s := doc.Buf.Snapshot()
	cs, err := change.New(s.Text().Len(), change.Replace{Start: at, End: end, Text: text})
	if err != nil {
		t.Fatal(err)
	}
	e, err := doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s.Rev(), Changes: cs})
	if err != nil {
		t.Fatal(err)
	}
	return e.Rev
}

// undo applies the inverse of the entry at rev, as an undo does.
func undo(t *testing.T, doc *view.Document, rev buffer.Rev) {
	t.Helper()
	s := doc.Buf.Snapshot()
	en, ok := s.Entry(rev)
	if !ok {
		t.Fatal("premise: no entry to undo")
	}
	if _, err := doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s.Rev(), Changes: en.Inverse}); err != nil {
		t.Fatal(err)
	}
}

// MUST BE TRUE (manager's ruling, 2026-12-02: a line is green exactly when
// it is an added line of the diff of the base and the buffer now): the
// 1000-file sweep, and at frame 20 the reader types on an unchanged line
// of a file on the screen and takes it back (undo). In every frame every
// painted added line has its tint and bar, and no unchanged line has
// either (sweepWith checks both).
func TestZZAddedTintSweep1000Undo(t *testing.T) {
	r := newTintRig(t, 1000)
	r.toTop()
	var doc *view.Document
	var typed buffer.Rev
	step := 0
	bad, a, rm, frames := r.sweepWith(900, 20000, func(i int) bool {
		if i < 20 || step > 5 {
			return false
		}
		switch step {
		case 0:
			n, ok := r.visibleLive()
			if !ok {
				return false
			}
			doc = r.w.tabs[n].doc
			text := doc.Buf.Snapshot().Text().String()
			at := strings.Index(text, "\tx4 := 4\n") + len("\tx4 := 4")
			typed = human(t, doc, at, at, "Q")
		case 1:
			undo(t, doc, typed)
			if !strings.Contains(doc.Buf.Snapshot().Text().String(), "\tx4 := 4\n") {
				t.Fatal("premise: the undo did not take the typing back")
			}
		}
		step++
		return true
	})
	if step == 0 {
		t.Fatal("premise: no live file was on the screen")
	}
	if a == 0 || rm == 0 || frames < 100 {
		t.Fatalf("premise: %d frames, %d added rows, %d tinted removed rows painted", frames, a, rm)
	}
	if len(bad) > 0 {
		t.Fatalf("%d frames (first 20 kept) painted added lines unmarked or unchanged lines marked:\n%s", len(bad), strings.Join(bad, "\n"))
	}
}

// MUST BE TRUE (independent review, 2026-12-02): in a file of CR LF lines the
// reader presses Enter at the end of an unchanged line. The line put in is
// the only new one: the unchanged lines around it are not painted as
// added, and the change's own added line still is.
func TestZZAddedTintCRLFEnter(t *testing.T) {
	old := "package c\r\n\r\nfunc F() int {\r\n\tx1 := 1\r\n\tx2 := 2 // GONE c\r\n\tx3 := 3\r\n\treturn x1\r\n}\r\n"
	neu := strings.Replace(old, "x2 := 2 // GONE c", "x2 := 20 // ADDED c", 1)
	r := newTintRigFiles(t, map[string]string{"c/c.go": old}, map[string]string{"c/c.go": neu}, 1)
	r.toTop()
	doc := r.w.tabs["c/c.go"]
	if doc == nil {
		t.Fatal("premise: c/c.go is not open for the review")
	}
	text := doc.doc.Buf.Snapshot().Text().String()
	at := strings.Index(text, "\tx1 := 1\r\n") + len("\tx1 := 1")
	human(t, doc.doc, at, at, "\r\n")
	var bad []string
	for i := range 3 {
		r.frame()
		miss, a, rm := r.c.check(r.w, "ADDED", "GONE")
		ov, n := r.c.over(r.w, unchangedRow)
		if a == 0 || rm == 0 || n < 2 {
			t.Fatalf("premise: frame %d: %d added rows, %d tinted removed rows, %d unchanged rows painted", i, a, rm, n)
		}
		if len(miss) > 0 {
			bad = append(bad, fmt.Sprintf("frame %d: added row %q unmarked", i, miss[0].text))
		}
		if len(ov) > 0 {
			bad = append(bad, fmt.Sprintf("frame %d: unchanged rows marked as added: %q", i, ov))
		}
	}
	if len(bad) > 0 {
		t.Fatal(strings.Join(bad, "\n"))
	}
}

// MUST BE TRUE (manager's ruling (4), 2026-12-03: the guard sweep covers a
// merge): the 1000-file sweep, and at frame 20 the reader types an added
// line into a file on the screen (unsaved), then an agent writes that file
// on disk: it rewrites the changed line and the lines on each side of it
// and takes back the two lines put in (the base's lines again). The write
// is merged into the buffer under the reader's typing. The view holds still
// until the merge is in and the review has read the change set again, then
// scrolls on: in every frame every painted added line has its tint and bar
// and no unchanged line has either.
func TestZZAddedTintSweep1000Merge(t *testing.T) {
	r := newTintRig(t, 1000)
	r.toTop()
	var doc *view.Document
	name, want, loads := "", "", 0
	step := 0
	deadline := time.Now().Add(60 * time.Second)
	typed := func(s string) string {
		return strings.Replace(s, "\tx25 := 25\n", "\tx25 := 25\n\tq25 := 1 // ADDED typed\n", 1)
	}
	bad, a, rm, frames := r.sweepWith(900, 20000, func(i int) bool {
		if i < 20 || step > 2 {
			return false
		}
		switch step {
		case 0:
			n, ok := r.visibleLive()
			if !ok {
				return false
			}
			name, doc = n, r.w.tabs[n].doc
			text := doc.Buf.Snapshot().Text().String()
			at := strings.Index(text, "\tx25 := 25\n") + len("\tx25 := 25\n")
			human(t, doc, at, at, "\tq25 := 1 // ADDED typed\n")
			step++
			return true
		case 1:
			disk, err := os.ReadFile(filepath.Join(r.root, filepath.FromSlash(name)))
			if err != nil {
				t.Fatal(err)
			}
			agent := strings.Replace(string(disk), "\tx4 := 4\n\tx5 := 6 // ADDED changed\n\tx6 := 6\n", "\tx4 := 40 // ADDED agent\n\tx5 := 50 // ADDED agent\n\tx6 := 60 // ADDED agent\n", 1)
			agent = strings.Replace(agent, "\ty18 := 1 // ADDED put in\n\ty18b := 2 // ADDED put in\n", "", 1)
			if agent == string(disk) {
				t.Fatal("premise: the agent's write changes nothing")
			}
			want = typed(agent)
			if err := os.WriteFile(filepath.Join(r.root, filepath.FromSlash(name)), []byte(agent), 0o644); err != nil {
				t.Fatal(err)
			}
			loads = r.w.rv.loads
			r.w.CheckDisk(name)
			step++
			return true
		}
		if doc.Buf.Snapshot().Text().String() != want || r.w.rv.loads <= loads || r.w.Busy() {
			if time.Now().After(deadline) {
				t.Fatalf("premise: the merge did not come (buffer merged %v, loads %d -> %d, busy %v)",
					doc.Buf.Snapshot().Text().String() == want, loads, r.w.rv.loads, r.w.Busy())
			}
			time.Sleep(time.Millisecond)
			return true
		}
		step++
		return false
	})
	if step == 0 {
		t.Fatal("premise: no live file was on the screen")
	}
	if a == 0 || rm == 0 || frames < 100 {
		t.Fatalf("premise: %d frames, %d added rows, %d tinted removed rows painted", frames, a, rm)
	}
	if len(bad) > 0 {
		t.Fatalf("%d frames (first 20 kept) painted added lines unmarked or unchanged lines marked:\n%s", len(bad), strings.Join(bad, "\n"))
	}
}

// MUST BE TRUE (the promise, a build under way): a file's added lines that
// cannot be diffed again in a frame (an edit over more than tintSyncMax
// bytes: a paste over most of a file) are not painted as settled. While
// the code view builds in slices (a reload's build), the reader pastes
// over a big file the review shows, from just below an item's changed
// line: the item's context shows lines of the paste. In every frame from the paste on,
// every painted added line of the review has its tint and bar, or its
// item says "loading…" and paints no code.
func TestZZAddedTintBigPasteDuringBuild(t *testing.T) {
	var old, neu strings.Builder
	old.WriteString("package big\n\nfunc Big() {\n")
	neu.WriteString("package big\n\nfunc Big() {\n")
	for i := range 7000 {
		if i == 50 {
			fmt.Fprintf(&old, "\tv%05d := %d // GONE big\n", i, i)
			fmt.Fprintf(&neu, "\tv%05d := %d // ADDED big\n", i, i+1)
			continue
		}
		fmt.Fprintf(&old, "\tv%05d := %d\n", i, i)
		fmt.Fprintf(&neu, "\tv%05d := %d\n", i, i)
	}
	old.WriteString("}\n")
	neu.WriteString("}\n")
	base := map[string]string{"big/big.go": old.String(), tintPath(1): tintFile(1, false), tintPath(2): tintFile(2, false)}
	now := map[string]string{"big/big.go": neu.String(), tintPath(1): tintFile(1, true), tintPath(2): tintFile(2, true)}
	r := newTintRigFiles(t, base, now, 3)
	r.toTop()
	tb := r.w.tabs["big/big.go"]
	if tb == nil {
		t.Fatal("premise: big/big.go is not open for the review")
	}
	comp := r.w.ReviewComposite()
	for i := range comp.Len() {
		if it := comp.Item(i); it.Text != nil && it.Text.Doc == tb.doc {
			r.w.ReviewList().ScrollToItem(it.ID)
			break
		}
	}
	r.frame()
	r.frame()
	if miss, a, _ := r.c.check(r.w, "ADDED big", "GONE big"); a == 0 || len(miss) > 0 {
		var rows []string
		for _, w := range r.c.rows {
			rows = append(rows, w.text)
		}
		t.Fatalf("premise: the big file's added line painted %d times, %d unmarked; rows:\n%s", a, len(miss), strings.Join(rows, "\n"))
	}

	defer func(n int) { codeStep = n }(codeStep)
	codeStep = 64 // a build of many slices
	cv := &r.w.rv.code
	cv.doc = nil
	r.w.refreshCode()
	if !r.w.codeBuilding() {
		t.Fatal("premise: no build under way")
	}

	text := tb.doc.Buf.Snapshot().Text().String()
	// every line from two below the item's changed line to the end
	// changed (a buffer trims what a replacement leaves as it was): one
	// edit too big to diff in a frame, the item's own line outside it and
	// its context below inside it, an added line there
	at := strings.Index(text, "\tv00052 := 52\n")
	pasted := text[:at] + "\tw00052 := 1 // ADDED pasted\n" + strings.ReplaceAll(text[at:], "\tv", "\tu")
	human(t, tb.doc, 0, len(text), pasted)
	building := 0
	bad := r.framesChecked("paste during a build", func() bool {
		if r.w.codeBuilding() {
			building++
		}
		return !r.w.codeBuilding() && !r.w.Busy() && slices.ContainsFunc(r.c.rows, func(w tintRow) bool { return strings.Contains(w.text, "ADDED pasted") })
	})
	if building == 0 {
		t.Fatal("premise: the build ended in the paste's frame")
	}
	if len(bad) > 0 {
		t.Fatal(strings.Join(bad, "\n"))
	}
	r.frame()
	if miss, a, _ := r.c.check(r.w, "ADDED", "GONE"); a < 2 || len(miss) > 0 {
		t.Fatalf("once settled: %d added rows painted, %d unmarked", a, len(miss))
	}
}
