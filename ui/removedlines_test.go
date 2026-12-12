package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/decor"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// remWinPoint returns the window coordinates of the painted change hit for key
// in side p's current file tab.
func remWinPoint(w *Workspace, p paneID, key uint64) (port.Point, bool) {
	v := w.sides[p].cur
	if v == nil || v.ed == nil {
		return port.Point{}, false
	}
	pt, ok := v.ed.ChangeHitPoint(key)
	if !ok {
		return port.Point{}, false
	}
	body := w.lay.body[p]
	return port.Point{X: body.Min.X + pt.X, Y: body.Min.Y + pt.Y}, true
}

// remHunkKey finds the remKey of the first hunk in t.chg whose base line range
// matches [baseStart, baseEnd).
func remHunkKey(t *testing.T, w *Workspace, tab *tab, baseStart, baseEnd int) uint64 {
	t.Helper()
	snap := tab.doc.Buf.Snapshot()
	fs := w.changes(tab, snap)
	if len(fs) != len(tab.chg.baseLines) {
		t.Fatalf("spans (%d) != baseLines (%d)", len(fs), len(tab.chg.baseLines))
	}
	for _, bl := range tab.chg.baseLines {
		if bl[0] == baseStart && bl[1] == baseEnd {
			return remKey(baseRange{start: bl[0], end: bl[1]})
		}
	}
	t.Fatalf("no hunk with baseLines [%d, %d) in %v", baseStart, baseEnd, tab.chg.baseLines)
	return 0
}

// paintedBlockText reports whether ed painted any non-note row block line
// containing sub in the last frame.
func paintedBlockText(ed *view.Editor, sub string) bool {
	_, ok := ed.BlockRowPoint(func(_ uint64, _ int, text string) bool {
		return strings.Contains(text, sub)
	})
	return ok
}

// TestRemovedTriangleCoreAndHover covers the core promise: red triangle for
// removed lines, nothing shown until clicked, hover label ("Show Removed Lines · N"
// / "Hide Removed Lines"), click again hides, Esc beside block hides (and far
// away does not), and closing the tab drops open blocks.
func TestRemovedTriangleCoreAndHover(t *testing.T) {
	ls := chgLines(20, "\n")
	now := append([]string{}, ls...)
	// Remove base lines 8..11 (4 lines)
	now = append(now[:8], now[12:]...)
	// Pure addition at line 2
	now = append(now[:2], append([]string{"pure add\n"}, now[2:]...)...)

	l, s := chgLoop(t, map[string]string{"a.go": strings.Join(ls, "")}, map[string]string{"a.go": strings.Join(now, "")}, "a.go")
	w := l.W
	s.frame()

	ed := w.cur.ed
	key := remHunkKey(t, w, w.cur, 8, 12)

	// Nothing is shown until clicked.
	if paintedBlockText(ed, "line 8") {
		t.Fatal("removed lines painted before click")
	}

	pt, ok := remWinPoint(w, paneLeft, key)
	if !ok {
		t.Fatal("removed triangle hit point not found")
	}

	// Hover label when closed: "Show Removed Lines · 4", cursor is pointer.
	move(s, pt)
	if got := w.removedHoverLabel(); got != "Show Removed Lines · 4" {
		t.Fatalf("closed hover label = %q, want %q", got, "Show Removed Lines · 4")
	}
	if s.h.cursor != port.CursorPointer {
		t.Fatalf("cursor over triangle = %v, want CursorPointer", s.h.cursor)
	}

	// Click opens the 4 removed lines in place.
	click(s, pt)
	s.frame()
	for i := 8; i < 12; i++ {
		want := fmt.Sprintf("line %d", i)
		if !paintedBlockText(ed, want) {
			t.Fatalf("after click, removed row %q not painted", want)
		}
	}

	// Hovering the same point now says "Hide Removed Lines".
	move(s, pt)
	if got := w.removedHoverLabel(); got != "Hide Removed Lines" {
		t.Fatalf("open hover label = %q, want %q", got, "Hide Removed Lines")
	}
	if s.h.cursor != port.CursorPointer {
		t.Fatalf("cursor over open triangle = %v, want CursorPointer", s.h.cursor)
	}

	// Clicking the exact same point again hides them.
	click(s, pt)
	s.frame()
	if paintedBlockText(ed, "line 8") {
		t.Fatal("after second click, removed rows still painted")
	}

	// Open again; Esc when caret is far away does NOT close.
	click(s, pt)
	s.frame()
	if !paintedBlockText(ed, "line 8") {
		t.Fatal("reopen failed")
	}
	snap := w.cur.doc.Buf.Snapshot()
	ed.SelectRange(paneHost{s.h}, snap.Text().LineStart(0), snap.Text().LineStart(0))
	s.frame()
	s.driver().Press("esc")
	s.frame()
	if !paintedBlockText(ed, "line 8") {
		t.Fatal("Esc far from block closed it")
	}

	// Caret on line directly below the block -> Esc hides it.
	// Note: pure add shifted line 8 -> buffer line 9 (line 12 of base).
	lineBelow := snap.Text().LineStart(9)
	ed.SelectRange(paneHost{s.h}, lineBelow, lineBelow)
	s.frame()
	s.driver().Press("esc")
	s.frame()
	if paintedBlockText(ed, "line 8") {
		t.Fatal("Esc on line below block did not hide it")
	}

	// Open again; caret on line directly above the block -> Esc hides it.
	click(s, pt)
	s.frame()
	if !paintedBlockText(ed, "line 8") {
		t.Fatal("reopen for Esc-above failed")
	}
	lineAbove := snap.Text().LineStart(8)
	ed.SelectRange(paneHost{s.h}, lineAbove, lineAbove)
	s.frame()
	s.driver().Press("esc")
	s.frame()
	if paintedBlockText(ed, "line 8") {
		t.Fatal("Esc on line above block did not hide it")
	}

	// Open again, close tab, reopen tab -> block must be closed.
	click(s, pt)
	s.frame()
	if !paintedBlockText(ed, "line 8") {
		t.Fatal("reopen for close-tab failed")
	}
	// Open a second file so closing a.go keeps a tab open.
	if err := os.WriteFile(filepath.Join(w.cfg.Root, "b.go"), []byte("package b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := w.Open(s.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if err := w.Open(s.h, "a.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	v := w.sides[paneLeft].cur
	w.closeView(s.h, paneLeft, v)
	s.settle()
	if err := w.Open(s.h, "a.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if paintedBlockText(w.cur.ed, "line 8") {
		t.Fatal("open block survived closing and reopening the tab")
	}
}

// Attack 1: Folding (R116, view/fold.go): removed place inside a fold, at a
// fold's edge (above head and after end), and folding/unfolding while shown.
func TestRemovedTriangleFolding(t *testing.T) {
	base := strings.Join([]string{
		"package demo",   // 0
		"",               // 1
		"// top gone",    // 2 (removed: above func Alpha head)
		"func Alpha() {", // 3
		"\ta := 1",       // 4
		"\t// mid gone",  // 5 (removed: inside func Alpha)
		"\tb := 2",       // 6
		"\t_ = a + b",    // 7
		"}",              // 8
		"// bot gone",    // 9 (removed: after func Alpha end)
		"func Beta() {",  // 10
		"\t_ = 1",        // 11
		"}",              // 12
		"",
	}, "\n")
	now := strings.Join([]string{
		"package demo",   // 0
		"",               // 1
		"func Alpha() {", // 2 (top gone is above line 2)
		"\ta := 1",       // 3
		"\tb := 2",       // 4 (mid gone is above line 4, inside Alpha)
		"\t_ = a + b",    // 5
		"}",              // 6
		"func Beta() {",  // 7 (bot gone is above line 7, after Alpha's end)
		"\t_ = 1",        // 8
		"}",              // 9
		"",
	}, "\n")

	l, s := chgLoop(t, map[string]string{"demo.go": base}, map[string]string{"demo.go": now}, "demo.go")
	w := l.W
	s.frame()
	ed := w.cur.ed

	kTop := remHunkKey(t, w, w.cur, 2, 3)
	kMid := remHunkKey(t, w, w.cur, 5, 6)
	kBot := remHunkKey(t, w, w.cur, 9, 10)

	// Open all 3 blocks.
	for _, k := range []uint64{kTop, kMid, kBot} {
		pt, ok := remWinPoint(w, paneLeft, k)
		if !ok {
			t.Fatalf("missing hit point for key %x", k)
		}
		click(s, pt)
		s.frame()
	}
	if !paintedBlockText(ed, "// top gone") || !paintedBlockText(ed, "// mid gone") || !paintedBlockText(ed, "// bot gone") {
		t.Fatal("premise: all 3 blocks should be painted open")
	}

	// Put caret on func Alpha head (line 2) and fold it.
	snap := w.cur.doc.Buf.Snapshot()
	ed.SelectRange(paneHost{s.h}, snap.Text().LineStart(2), snap.Text().LineStart(2))
	s.frame()
	if !ed.Fold() {
		t.Fatal("ed.Fold() returned false on func Alpha")
	}
	s.frame()

	// Block inside Alpha hides; edge blocks above head and after end stay visible!
	if paintedBlockText(ed, "// mid gone") {
		t.Fatal("removed block inside folded func stayed visible")
	}
	if !paintedBlockText(ed, "// top gone") {
		t.Fatal("removed block above fold head disappeared on fold")
	}
	if !paintedBlockText(ed, "// bot gone") {
		t.Fatal("removed block after fold end disappeared on fold")
	}

	// Unfold Alpha -> inside block reappears!
	if !ed.Unfold() {
		t.Fatal("ed.Unfold() returned false")
	}
	s.frame()
	if !paintedBlockText(ed, "// mid gone") {
		t.Fatal("removed block inside func did not reappear on unfold")
	}

	// Close mid block, fold Alpha -> mid triangle must NOT be hittable while folded.
	ptMid, ok := remWinPoint(w, paneLeft, kMid)
	if !ok {
		t.Fatal("missing mid hit point")
	}
	click(s, ptMid)
	s.frame()
	if paintedBlockText(ed, "// mid gone") {
		t.Fatal("mid block did not close")
	}
	ed.SelectRange(paneHost{s.h}, snap.Text().LineStart(2), snap.Text().LineStart(2))
	s.frame()
	if !ed.Fold() {
		t.Fatal("second fold failed")
	}
	s.frame()
	if _, ok := ed.ChangeHitPoint(kMid); ok {
		t.Fatal("triangle inside fold should not have a hit point while folded")
	}
	if !ed.Unfold() {
		t.Fatal("second unfold failed")
	}
	s.frame()
	if _, ok := ed.ChangeHitPoint(kMid); !ok {
		t.Fatal("triangle inside fold did not return after unfold")
	}
}

// Attack 2: Blame's Tail span on the line where the block sits: no overlap,
// and blame's line mapping stays accurate.
func TestRemovedTriangleBlameTail(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	gitBlameExec(t, dir, nil, "init", "-q", "-b", "main")
	gitBlameExec(t, dir, nil, "config", "user.name", "Alice Dev")
	gitBlameExec(t, dir, nil, "config", "user.email", "alice@example.com")

	base := "package p\n\nfunc A() int {\n\t// gone1\n\t// gone2\n\t// gone3\n\treturn 42\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "p.go"), []byte(base), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	commitDate := now.Add(-2 * 24 * time.Hour).Format(time.RFC3339)
	gitBlameExec(t, dir, nil, "add", "p.go")
	gitBlameExec(t, dir, []string{
		"GIT_AUTHOR_NAME=Alice Dev",
		"GIT_AUTHOR_DATE=" + commitDate,
		"GIT_COMMITTER_DATE=" + commitDate,
	}, "commit", "-q", "-m", "add func A")

	// Delete the 3 comment lines on disk.
	disk := "package p\n\nfunc A() int {\n\treturn 42\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "p.go"), []byte(disk), 0o644); err != nil {
		t.Fatal(err)
	}

	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	agent := fake.New(agentport.SessionInfo{ID: "s1", Title: "t1", Active: true, State: agentport.StateIdle})
	w, err := New(Config{
		Root: dir, Base: "HEAD", Store: filestore.Local{Poll: time.Hour},
		Font: testFont(), Book: book, Marks: reviewdoc.NewMemStore(), Port: agent,
		Layout: LayoutFile, SolidCaret: true,
	}, "p.go")
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	s := newSurface(t, w)
	s.settle()

	ed := w.cur.ed
	key := remHunkKey(t, w, w.cur, 3, 6)
	pt, ok := remWinPoint(w, paneLeft, key)
	if !ok {
		t.Fatal("triangle hit point not found")
	}
	click(s, pt)
	s.frame()
	if !paintedBlockText(ed, "// gone1") {
		t.Fatal("removed block not painted")
	}

	// Put caret on line 3 (`\treturn 42`), directly under the open removed block.
	snap := w.cur.doc.Buf.Snapshot()
	pos := snap.Text().LineStart(3) + 1
	ed.SelectRange(paneHost{s.h}, pos, pos)
	w.Frame(s.h, port.FrameInfo{Now: now, Size: s.size, Scale: 2}, s.c, testShaper{W: 8})
	rested := now.Add(blameRest + 100*time.Millisecond)
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		w.Frame(s.h, port.FrameInfo{Now: rested, Size: s.size, Scale: 2}, s.c, testShaper{W: 8})
		if !w.Busy() && w.blame.text != "" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !strings.Contains(w.blame.text, "Alice Dev") || !strings.Contains(w.blame.text, "add func A") {
		t.Fatalf("blame on line below open block = %q, want Alice Dev / add func A", w.blame.text)
	}

	// Verify line 3's painted Y is strictly below the removed block's rows (no overlap).
	_, lines := ed.PaintedRows()
	var line3Y float32 = -1
	for _, pl := range lines {
		if pl.Line == 3 {
			line3Y = pl.Y
		}
	}
	if line3Y < 0 {
		t.Fatal("line 3 not painted")
	}
	for _, gone := range []string{"// gone1", "// gone2", "// gone3"} {
		bp, ok := ed.BlockRowPoint(func(_ uint64, _ int, text string) bool { return strings.Contains(text, gone) })
		if !ok {
			t.Fatalf("removed row %q not painted", gone)
		}
		if bp.Y >= line3Y {
			t.Fatalf("removed row %q at Y=%v overlaps or sits below line 3 Y=%v", gone, bp.Y, line3Y)
		}
	}
}

// Attack 3: Tall block (1,000 removed lines) cuts at 10 rows + "⋯ 990 more
// removed lines"; clicking the note expands all 1,000 lines.
func TestRemovedTriangleTallShowMore(t *testing.T) {
	var base strings.Builder
	base.WriteString("package big\n\n")
	for i := range 1000 {
		fmt.Fprintf(&base, "var removed%d = %d\n", i, i)
	}
	base.WriteString("var keep = 1\n")
	now := "package big\n\nvar keep = 1\n"

	l, s := chgLoop(t, map[string]string{"big.go": base.String()}, map[string]string{"big.go": now}, "big.go")
	w := l.W
	s.frame()
	ed := w.cur.ed
	key := remHunkKey(t, w, w.cur, 2, 1002)

	pt, ok := remWinPoint(w, paneLeft, key)
	if !ok {
		t.Fatal("triangle hit point not found")
	}
	move(s, pt)
	if got := w.removedHoverLabel(); got != "Show Removed Lines · 1000" {
		t.Fatalf("hover label = %q, want %q", got, "Show Removed Lines · 1000")
	}

	click(s, pt)
	s.frame()

	// Should show first 10 rows + note "⋯ 990 more removed lines".
	blocks := ed.RowBlocks(w.cur.doc.Buf.Snapshot())
	if len(blocks) != 2 || len(blocks[0].Lines) != removedBlockShown || !blocks[1].Note {
		t.Fatalf("cut blocks = %d (first=%d), want 2 (first=%d + note)", len(blocks), len(blocks[0].Lines), removedBlockShown)
	}
	if want := "⋯ 990 more removed lines"; blocks[1].Lines[0] != want {
		t.Fatalf("note = %q, want %q", blocks[1].Lines[0], want)
	}

	// Hover note row -> pointer cursor; click note row -> expands to all 1,000 lines.
	np, ok := ed.NoteRowPoint(func(_ uint64, text string) bool { return strings.Contains(text, "990 more removed lines") })
	if !ok {
		t.Fatal("note row not painted")
	}
	body := w.lay.body[paneLeft]
	winNote := port.Point{X: body.Min.X + np.X, Y: body.Min.Y + np.Y}
	move(s, winNote)
	if s.h.cursor != port.CursorPointer {
		t.Fatalf("cursor over show-more note = %v, want CursorPointer", s.h.cursor)
	}
	click(s, winNote)
	s.frame()

	blocks = ed.RowBlocks(w.cur.doc.Buf.Snapshot())
	if len(blocks) != 1 || len(blocks[0].Lines) != 1000 {
		t.Fatalf("expanded blocks = %d (lines=%d), want 1 block of 1000 lines", len(blocks), len(blocks[0].Lines))
	}

	// Clicking the triangle again closes the whole block.
	ptOpen, ok := remWinPoint(w, paneLeft, key)
	if !ok {
		t.Fatal("open triangle hit point missing")
	}
	click(s, ptOpen)
	s.frame()
	if blocks := ed.RowBlocks(w.cur.doc.Buf.Snapshot()); len(blocks) != 0 {
		t.Fatalf("after close, %d blocks remain", len(blocks))
	}
}

// Attack 4: Soft wrap on (folds off): triangles work and removed rows wrap.
func TestRemovedTriangleSoftWrap(t *testing.T) {
	longRemoved := "removed " + strings.Repeat("word ", 60)
	base := "line0\n" + longRemoved + "\nline2\n"
	now := "line0\nline2\n"

	l, s := chgLoop(t, map[string]string{"wrap.txt": base}, map[string]string{"wrap.txt": now}, "wrap.txt")
	w := l.W
	s.size = port.Point{X: 360, Y: 500}
	ed := w.cur.ed
	ed.Wrap = true
	s.frame()
	s.frame()

	key := remHunkKey(t, w, w.cur, 1, 2)
	pt, ok := remWinPoint(w, paneLeft, key)
	if !ok {
		t.Fatal("triangle hit point not found under wrap")
	}
	hBefore := ed.ContentHeight()
	click(s, pt)
	s.frame()
	s.frame()
	if !paintedBlockText(ed, "removed word") {
		t.Fatal("removed block not painted under soft wrap")
	}
	// Wrapped long removed line must add > 1 row of height!
	hAfter := ed.ContentHeight()
	if hAfter-hBefore <= ed.LineHeight()*1.5 {
		t.Fatalf("wrapped removed line did not wrap: height delta = %v, lineH = %v", hAfter-hBefore, ed.LineHeight())
	}

	// Click again closes it.
	click(s, pt)
	s.frame()
	if paintedBlockText(ed, "removed word") {
		t.Fatal("block did not close under soft wrap")
	}
}

// Attack 5: Replaced range keeps its green bar and wash, and clicking the bar
// toggles the replacement's removed lines; pure additions are not clickable.
func TestRemovedTriangleReplacedBar(t *testing.T) {
	base := "a\nold1\nold2\nold3\nb\nc\n"
	now := "a\nnew1\nnew2\nb\nadded1\nc\n"

	l, s := chgLoop(t, map[string]string{"r.go": base}, map[string]string{"r.go": now}, "r.go")
	w := l.W
	s.frame()
	ed := w.cur.ed

	// Verify replaced range has Bar + LineBg + BarKey; pure addition has Bar + LineBg + BarKey==0.
	snap := w.cur.doc.Buf.Snapshot()
	var replSpan, addSpan *decor.Span
	for _, sp := range ed.Decor(snap, 0, snap.Text().Len()) {
		if sp.Tick == decor.TickChange && sp.Bar != 0 {
			cp := sp
			if sp.From == snap.Text().LineStart(1) {
				replSpan = &cp
			} else if sp.From == snap.Text().LineStart(4) {
				addSpan = &cp
			}
		}
	}
	if replSpan == nil || replSpan.LineBg == 0 || replSpan.BarKey == 0 {
		t.Fatalf("replacement span = %+v, want Bar+LineBg+BarKey", replSpan)
	}
	if addSpan == nil || addSpan.LineBg == 0 || addSpan.BarKey != 0 {
		t.Fatalf("pure addition span = %+v, want Bar+LineBg and BarKey==0", addSpan)
	}

	pt, ok := remWinPoint(w, paneLeft, replSpan.BarKey)
	if !ok {
		t.Fatal("replacement bar hit point not found")
	}
	move(s, pt)
	if got := w.removedHoverLabel(); got != "Show Removed Lines · 3" {
		t.Fatalf("hover over replaced bar = %q, want %q", got, "Show Removed Lines · 3")
	}
	if s.h.cursor != port.CursorPointer {
		t.Fatalf("cursor over replaced bar = %v, want CursorPointer", s.h.cursor)
	}

	// Click bar -> opens old1..old3 while keeping bar and wash on new1..new2.
	click(s, pt)
	s.frame()
	for _, old := range []string{"old1", "old2", "old3"} {
		if !paintedBlockText(ed, old) {
			t.Fatalf("replacement removed row %q not painted", old)
		}
	}
	// Bar and wash still present!
	hasBarWash := false
	for _, sp := range ed.Decor(snap, 0, snap.Text().Len()) {
		if sp.Tick == decor.TickChange && sp.Bar != 0 && sp.LineBg != 0 && sp.From == snap.Text().LineStart(1) {
			hasBarWash = true
		}
	}
	if !hasBarWash {
		t.Fatal("replacement bar and wash did not stay when removed block opened")
	}

	// Hover and click bar again -> closes!
	ptOpen, ok := remWinPoint(w, paneLeft, replSpan.BarKey)
	if !ok {
		t.Fatal("open replacement hit point missing")
	}
	move(s, ptOpen)
	if got := w.removedHoverLabel(); got != "Hide Removed Lines" {
		t.Fatalf("open hover = %q, want Hide Removed Lines", got)
	}
	click(s, ptOpen)
	s.frame()
	if paintedBlockText(ed, "old1") {
		t.Fatal("clicking replaced bar again did not close removed rows")
	}
}

// Attack 6: Undo/redo while open, typing elsewhere (open state follows hunk,
// not line number), typing that removes the whole hunk, and typing that
// changes which hunk sits there.
func TestRemovedTriangleEditsUndoHunkIdentity(t *testing.T) {
	ls := chgLines(20, "\n")
	now := append([]string{}, ls...)
	// Delete base lines 10..13 (4 lines).
	now = append(now[:10], now[14:]...)

	l, s := chgLoop(t, map[string]string{"e.go": strings.Join(ls, "")}, map[string]string{"e.go": strings.Join(now, "")}, "e.go")
	w := l.W
	s.frame()
	ed := w.cur.ed
	key := remHunkKey(t, w, w.cur, 10, 14)

	pt, ok := remWinPoint(w, paneLeft, key)
	if !ok {
		t.Fatal("triangle hit point not found")
	}
	click(s, pt)
	s.frame()
	if !paintedBlockText(ed, "line 10") {
		t.Fatal("block did not open")
	}

	// Insert 3 lines at top of file -> hunk shifts from line 10 to line 13, stays open!
	d := s.driver()
	snap := w.cur.doc.Buf.Snapshot()
	ed.SelectRange(paneHost{s.h}, 0, 0)
	s.frame()
	d.Type("top1\ntop2\ntop3\n")
	s.settle()
	blocks := ed.RowBlocks(w.cur.doc.Buf.Snapshot())
	if len(blocks) != 1 || blocks[0].Line != 13 || blocks[0].BaseLine != 10 {
		t.Fatalf("after top insert, blocks = %+v, want 1 block at Line=13 BaseLine=10", blocks)
	}

	// Undo and redo that unrelated edit -> block stays open throughout!
	d.Press("cmd-Z")
	s.settle()
	if blocks := ed.RowBlocks(w.cur.doc.Buf.Snapshot()); len(blocks) != 1 || blocks[0].BaseLine != 10 {
		t.Fatalf("after undo of unrelated edit, blocks = %+v", blocks)
	}
	d.Press("cmd-shift-Z")
	s.settle()
	if blocks := ed.RowBlocks(w.cur.doc.Buf.Snapshot()); len(blocks) != 1 || blocks[0].BaseLine != 10 {
		t.Fatalf("after redo of unrelated edit, blocks = %+v", blocks)
	}
	// Undo back so line 10 is at buffer line 10.
	d.Press("cmd-Z")
	s.settle()

	// Typing that changes which hunk sits there: delete line 10 in buffer (which is
	// base line 14), changing hunk from [10, 14) to [10, 15).
	snap = w.cur.doc.Buf.Snapshot()
	l10Start := snap.Text().LineStart(10)
	l11Start := snap.Text().LineStart(11)
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: l10Start, End: l11Start, Text: ""})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.cur.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if blocks := ed.RowBlocks(w.cur.doc.Buf.Snapshot()); len(blocks) != 0 {
		t.Fatalf("after changing hunk [10,14)->[10,15), stale block remained: %+v", blocks)
	}

	// Open the new [10, 15) hunk, then restore all 5 lines (removing the whole hunk) -> block goes away!
	key2 := remHunkKey(t, w, w.cur, 10, 15)
	pt2, ok := remWinPoint(w, paneLeft, key2)
	if !ok {
		t.Fatal("hit point for [10, 15) not found")
	}
	click(s, pt2)
	s.frame()
	if !paintedBlockText(ed, "line 14") {
		t.Fatal("new [10, 15) block did not open")
	}
	snap = w.cur.doc.Buf.Snapshot()
	ins := strings.Join(ls[10:15], "")
	at := snap.Text().LineStart(10)
	cs2, err := change.New(snap.Text().Len(), change.Replace{Start: at, End: at, Text: ins})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.cur.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: snap.Rev(), Changes: cs2}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if blocks := ed.RowBlocks(w.cur.doc.Buf.Snapshot()); len(blocks) != 0 {
		t.Fatalf("after restoring whole hunk, block remained: %+v", blocks)
	}
}

// Attack 7: Base moves (new commit, base override, review reload): open blocks
// show new removed lines or close; never stale rows.
func TestRemovedTriangleBaseMoves(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	gitBlameExec(t, dir, nil, "init", "-q", "-b", "main")
	gitBlameExec(t, dir, nil, "config", "user.name", "Test")
	gitBlameExec(t, dir, nil, "config", "user.email", "t@example.com")

	v1 := "line0\nold_v1_a\nold_v1_b\nline3\n"
	if err := os.WriteFile(filepath.Join(dir, "m.go"), []byte(v1), 0o644); err != nil {
		t.Fatal(err)
	}
	gitBlameExec(t, dir, nil, "add", "m.go")
	gitBlameExec(t, dir, nil, "commit", "-q", "-m", "v1")

	// Working tree deletes old_v1_a, old_v1_b.
	v2 := "line0\nline3\n"
	if err := os.WriteFile(filepath.Join(dir, "m.go"), []byte(v2), 0o644); err != nil {
		t.Fatal(err)
	}

	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	agent := fake.New(agentport.SessionInfo{ID: "s1", Title: "t1", Active: true, State: agentport.StateIdle})
	w, err := New(Config{
		Root: dir, Base: "HEAD", Store: filestore.Local{Poll: time.Hour},
		Font: testFont(), Book: book, Marks: reviewdoc.NewMemStore(), Port: agent,
		SolidCaret: true,
	}, "m.go")
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	s := newSurface(t, w)
	s.settle()

	ed := w.cur.ed
	key := remHunkKey(t, w, w.cur, 1, 3)
	pt, ok := remWinPoint(w, paneLeft, key)
	if !ok {
		t.Fatal("triangle not found")
	}
	click(s, pt)
	s.frame()
	if !paintedBlockText(ed, "old_v1_a") {
		t.Fatal("v1 removed lines not painted")
	}

	// (a) Make a new commit on HEAD with different content; trigger base look.
	v2Commit := "line0\ncommitted_v2\nline3\n"
	if err := os.WriteFile(filepath.Join(dir, "m.go"), []byte(v2Commit), 0o644); err != nil {
		t.Fatal(err)
	}
	gitBlameExec(t, dir, nil, "add", "m.go")
	gitBlameExec(t, dir, nil, "commit", "-q", "-m", "v2")
	// Restore working tree to v2 (so committed_v2 is now the deleted line vs HEAD).
	if err := os.WriteFile(filepath.Join(dir, "m.go"), []byte(v2), 0o644); err != nil {
		t.Fatal(err)
	}
	w.chgLook++
	s.settle()

	// Stale v1 rows MUST be gone!
	if paintedBlockText(ed, "old_v1_a") {
		t.Fatal("stale v1 removed rows remained after HEAD moved")
	}
	// Clicking the new triangle shows the new base's removed line ("committed_v2").
	keyNew := remHunkKey(t, w, w.cur, 1, 2)
	ptNew, ok := remWinPoint(w, paneLeft, keyNew)
	if !ok {
		t.Fatal("new triangle not found after HEAD moved")
	}
	click(s, ptNew)
	s.frame()
	if !paintedBlockText(ed, "committed_v2") {
		t.Fatal("new base's removed line not shown")
	}

	// (b) Base override (useHeadAsBase) + review reload: stale rows close.
	if err := os.WriteFile(filepath.Join(dir, "m.go"), []byte(v2), 0o644); err != nil {
		t.Fatal(err)
	}
	gitBlameExec(t, dir, nil, "add", "m.go")
	gitBlameExec(t, dir, nil, "commit", "-q", "-m", "v3")
	w.rv.baseGone = "missing"
	w.UseHeadAsBase(s.h)
	s.settle()
	if paintedBlockText(ed, "committed_v2") {
		t.Fatal("stale rows remained after UseHeadAsBase")
	}

	// (c) Review reload when base blob moves again: delete line0 in buffer + save,
	// open block, reload review (base unchanged -> stays open), then commit & reload review (-> closes).
	snap := w.cur.doc.Buf.Snapshot()
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: 0, End: snap.Text().LineStart(1), Text: ""})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.cur.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	w.Run(s.h, CmdSave)
	s.until("save completes", func() bool { return !w.cur.doc.Modified() && !w.Busy() })
	s.settle()
	key3 := remHunkKey(t, w, w.cur, 0, 1)
	pt3, ok := remWinPoint(w, paneLeft, key3)
	if !ok {
		t.Fatal("triangle for deleted line0 not found")
	}
	click(s, pt3)
	s.frame()
	if !paintedBlockText(ed, "line0") {
		t.Fatal("line0 removed row not painted")
	}
	// Reload review while base unchanged -> stays open.
	w.Run(s.h, CmdReviewReload)
	s.settle()
	if !paintedBlockText(ed, "line0") {
		t.Fatal("review reload with unchanged base unexpectedly closed block")
	}
	// Commit current tree so HEAD matches working tree -> review reload closes block.
	gitBlameExec(t, dir, nil, "add", "m.go")
	gitBlameExec(t, dir, nil, "commit", "-q", "-m", "v4")
	w.Run(s.h, CmdReviewReload)
	s.settle()
	if paintedBlockText(ed, "line0") {
		t.Fatal("stale rows remained after review reload on new HEAD")
	}
}

// Attack 8: No base (untracked file, binary base, workspace with no base) ->
// zero triangles at all.
func TestRemovedTriangleNoBase(t *testing.T) {
	t.Run("untracked file", func(t *testing.T) {
		ls := strings.Join(chgLines(10, "\n"), "")
		l, s := chgLoop(t, map[string]string{"a.go": ls}, map[string]string{"untracked.go": ls}, "untracked.go")
		s.frame()
		snap := l.W.cur.doc.Buf.Snapshot()
		for _, sp := range l.W.cur.ed.Decor(snap, 0, snap.Text().Len()) {
			if sp.Dot != 0 || sp.BarKey != 0 {
				t.Fatalf("untracked file has change mark: %+v", sp)
			}
		}
	})
	t.Run("binary base", func(t *testing.T) {
		l, s := chgLoop(t, map[string]string{"b.dat": "a\x00b\nc\n"}, map[string]string{"b.dat": "a\nc\n"}, "b.dat")
		s.frame()
		snap := l.W.cur.doc.Buf.Snapshot()
		for _, sp := range l.W.cur.ed.Decor(snap, 0, snap.Text().Len()) {
			if sp.Dot != 0 || sp.BarKey != 0 {
				t.Fatalf("binary base file has change mark: %+v", sp)
			}
		}
	})
	t.Run("workspace without base", func(t *testing.T) {
		dir := t.TempDir()
		root := filepath.Join(dir, "ws")
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "plain.go"), []byte("package p\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "plain.go", Font: testFont(), ManualAgent: true, Strict: true})
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		s := newSurface(t, l.W)
		s.settle()
		snap := l.W.cur.doc.Buf.Snapshot()
		for _, sp := range l.W.cur.ed.Decor(snap, 0, snap.Text().Len()) {
			if sp.Dot != 0 || sp.BarKey != 0 {
				t.Fatalf("no-base workspace has change mark: %+v", sp)
			}
		}
	})
}

// Attack 9: Same file in two panes -> open state is independent per tab.
func TestRemovedTriangleTwoPanesPerTab(t *testing.T) {
	base := "l0\ngoneA\nl2\nl3\ngoneB\nl5\n"
	now := "l0\nl2\nl3\nl5\n"
	l, s := chgLoop(t, map[string]string{"two.go": base}, map[string]string{"two.go": now}, "two.go")
	w := l.W
	s.size = port.Point{X: 1600, Y: 900}
	s.frame()

	// Split tab into second pane (cmd-\).
	w.splitTab(s.h)
	s.settle()
	if !w.twoSides() {
		t.Fatal("premise: expected two sides after splitTab")
	}
	vLeft := w.sides[paneLeft].cur
	vRight := w.sides[paneRight].cur
	if vLeft == nil || vRight == nil || vLeft.ed == vRight.ed {
		t.Fatal("premise: expected two distinct editors for the split file")
	}

	kA := remHunkKey(t, w, w.cur, 1, 2)
	kB := remHunkKey(t, w, w.cur, 4, 5)

	// Open hunk A in left pane only.
	ptA, ok := remWinPoint(w, paneLeft, kA)
	if !ok {
		t.Fatal("left pane triangle A not found")
	}
	click(s, ptA)
	s.frame()
	if !paintedBlockText(vLeft.ed, "goneA") {
		t.Fatal("left pane did not open goneA")
	}
	if paintedBlockText(vRight.ed, "goneA") {
		t.Fatal("opening goneA in left pane leaked into right pane")
	}

	// Open hunk B in right pane only.
	ptB, ok := remWinPoint(w, paneRight, kB)
	if !ok {
		t.Fatal("right pane triangle B not found")
	}
	click(s, ptB)
	s.frame()
	if !paintedBlockText(vRight.ed, "goneB") {
		t.Fatal("right pane did not open goneB")
	}
	if paintedBlockText(vLeft.ed, "goneB") {
		t.Fatal("opening goneB in right pane leaked into left pane")
	}
	if paintedBlockText(vRight.ed, "goneA") {
		t.Fatal("right pane unexpectedly shows goneA")
	}
}

// Attack 10: Caret and selection cannot enter removed rows; Copy across them
// does not copy them; Find does not match inside them; Go to line and line
// numbers skip them.
func TestRemovedTriangleReadOnlyAndExclusion(t *testing.T) {
	base := "first\nREMOVED_SENTINEL_XYZ\nREMOVED_SECOND_LINE\nsecond\nthird\n"
	now := "first\nsecond\nthird\n"
	l, s := chgLoop(t, map[string]string{"ro.go": base}, map[string]string{"ro.go": now}, "ro.go")
	w := l.W
	s.frame()
	ed := w.cur.ed

	key := remHunkKey(t, w, w.cur, 1, 3)
	pt, ok := remWinPoint(w, paneLeft, key)
	if !ok {
		t.Fatal("triangle not found")
	}
	click(s, pt)
	s.frame()
	if !paintedBlockText(ed, "REMOVED_SENTINEL_XYZ") {
		t.Fatal("removed block not painted")
	}

	// Put caret at start of line 0 ("first").
	ed.SelectRange(paneHost{s.h}, 0, 0)
	s.frame()
	beforeHead := ed.Selections().Main().Head

	// Clicking on a removed row does not move the caret.
	bp, ok := ed.BlockRowPoint(func(_ uint64, _ int, text string) bool {
		return strings.Contains(text, "REMOVED_SENTINEL_XYZ")
	})
	if !ok {
		t.Fatal("removed row point not found")
	}
	body := w.lay.body[paneLeft]
	// Click in text area of the removed row.
	click(s, port.Point{X: body.Min.X + 120, Y: body.Min.Y + bp.Y})
	if got := ed.Selections().Main().Head; got != beforeHead {
		t.Fatalf("click on removed row moved caret from %d to %d", beforeHead, got)
	}
	// LineNumAt on the removed row's line-number column returns false.
	numMin, numMax := ed.LineNumX()
	if _, ok := ed.LineNumAt(port.Point{X: (numMin + numMax) / 2, Y: bp.Y}); ok {
		t.Fatal("LineNumAt returned true on a removed row")
	}

	// Arrow Down from line 0 lands on line 1 ("second"), skipping removed rows.
	d := s.driver()
	d.Press("down")
	s.frame()
	snap := w.cur.doc.Buf.Snapshot()
	if got := snap.Text().OffsetToPoint(ed.Selections().Main().Head).Line; got != 1 {
		t.Fatalf("arrow down landed on line %d, want 1", got)
	}

	// Select across the removed rows (line 0 to line 2) and Copy -> no removed text!
	ed.SelectRange(paneHost{s.h}, 0, snap.Text().LineEnd(1))
	s.frame()
	d.Press("cmd-C")
	s.frame()
	if strings.Contains(s.h.clip, "REMOVED_SENTINEL_XYZ") {
		t.Fatalf("copy across removed rows copied removed text: %q", s.h.clip)
	}
	if s.h.clip != "first\nsecond" {
		t.Fatalf("copied text = %q, want %q", s.h.clip, "first\nsecond")
	}

	// Find does not match inside removed rows.
	d.Press("cmd-F")
	s.frame()
	d.Type("REMOVED_SENTINEL_XYZ")
	s.settle()
	if matches := w.findSpans(paneLeft, w.cur, 0, snap, 0, snap.Text().Len()); len(matches) != 0 {
		t.Fatalf("Find matched inside removed rows: %d matches", len(matches))
	}
	d.Press("esc")
	s.frame()

	// Go to line 2 lands on buffer line 1 ("second"), skipping removed rows.
	d.Press("cmd-G")
	s.frame()
	d.Type("2")
	d.Press("enter")
	s.frame()
	if got := snap.Text().OffsetToPoint(ed.Selections().Main().Head).Line; got != 1 {
		t.Fatalf("Go to line 2 landed on line %d, want 1", got)
	}
}

// Attack 11: Big file over chgLiveMax whose base text was dropped (and tab
// hidden then shown): clicking the triangle reads the base again off the UI
// goroutine and shows the removed rows; closing releases the base again.
func TestRemovedTriangleBigFileDroppedBase(t *testing.T) {
	var base, now strings.Builder
	// ~600 KiB file (> chgLiveMax = 512 KiB)
	pad := strings.Repeat("a", 95) + "\n"
	for i := range 6400 {
		if i == 3 {
			base.WriteString("BIG_REMOVED_ONE\nBIG_REMOVED_TWO\n")
			continue
		}
		fmt.Fprintf(&base, "%04d %s", i, pad)
		fmt.Fprintf(&now, "%04d %s", i, pad)
	}
	l, s := chgLoop(t,
		map[string]string{"big.txt": base.String(), "other.txt": "hello\n"},
		map[string]string{"big.txt": now.String(), "other.txt": "hello\n"},
		"big.txt",
	)
	w := l.W
	bigTab := w.cur
	if bigTab.chg.base != nil {
		t.Fatal("premise: base > chgLiveMax should have been dropped after initial diff")
	}

	// Hide big.txt by switching to other.txt, then switch back.
	if err := w.Open(s.h, "other.txt", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if err := w.Open(s.h, "big.txt", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if bigTab.chg.base != nil {
		t.Fatal("premise: base should still be nil after tab hide/show")
	}

	key := remHunkKey(t, w, bigTab, 3, 5)
	pt, ok := remWinPoint(w, paneLeft, key)
	if !ok {
		t.Fatal("triangle hit point not found on big file")
	}
	click(s, pt)
	// settle drives Frames (under diskguard.UI!) until off-UI readBase finishes.
	s.settle()

	if !paintedBlockText(bigTab.ed, "BIG_REMOVED_ONE") || !paintedBlockText(bigTab.ed, "BIG_REMOVED_TWO") {
		t.Fatal("big file removed rows did not appear after clicking triangle with dropped base")
	}

	// Closing the block drops the >chgLiveMax base text again.
	ptOpen, ok := remWinPoint(w, paneLeft, key)
	if !ok {
		t.Fatal("open triangle hit point missing on big file")
	}
	click(s, ptOpen)
	s.settle()
	if bigTab.chg.base != nil {
		t.Fatal("big file base was not released after closing removed block")
	}
}

// Attack 12: Hit target works at normal and compact density and at scale 2;
// pointer shape over it says clickable (CursorPointer).
func TestRemovedTriangleHitTargetDensityScale(t *testing.T) {
	base := "a\ngone1\ngone2\nb\n"
	now := "a\nb\n"
	for _, density := range []view.Density{view.DensityNormal, view.DensityCompact} {
		t.Run(density.String(), func(t *testing.T) {
			l, s := chgLoop(t, map[string]string{"d.go": base}, map[string]string{"d.go": now}, "d.go")
			w := l.W
			th := w.Theme()
			th.Density = density
			w.SetTheme(th)
			// Frame explicitly at Scale 2.
			w.Frame(s.h, port.FrameInfo{Now: time.Now(), Size: s.size, Scale: 2}, s.c, testShaper{W: 8})

			key := remHunkKey(t, w, w.cur, 1, 3)
			pt, ok := remWinPoint(w, paneLeft, key)
			if !ok {
				t.Fatalf("density %s: triangle hit point not found", density)
			}
			// Check hit rect has usable width and height.
			body := w.lay.body[paneLeft]
			_, hr, ok := w.cur.ed.ChangeHitAt(port.Point{X: pt.X - body.Min.X, Y: pt.Y - body.Min.Y})
			if !ok || hr.Dx() < 8 || hr.Dy() < 12 {
				t.Fatalf("density %s: hit rect too small: %+v (ok=%v)", density, hr, ok)
			}

			move(s, pt)
			if s.h.cursor != port.CursorPointer {
				t.Fatalf("density %s: cursor = %v, want CursorPointer", density, s.h.cursor)
			}
			click(s, pt)
			s.frame()
			if !paintedBlockText(w.cur.ed, "gone1") {
				t.Fatalf("density %s: click did not open block", density)
			}
		})
	}
}

// Attack 13: Removed place at line 0 and at the end of the file (both with
// trailing newline and without trailing newline).
func TestRemovedTriangleLine0AndEOF(t *testing.T) {
	t.Run("line 0", func(t *testing.T) {
		base := "gone_top_0\ngone_top_1\nkeep0\nkeep1\n"
		now := "keep0\nkeep1\n"
		l, s := chgLoop(t, map[string]string{"top.go": base}, map[string]string{"top.go": now}, "top.go")
		w := l.W
		s.frame()
		ed := w.cur.ed
		key := remHunkKey(t, w, w.cur, 0, 2)
		pt, ok := remWinPoint(w, paneLeft, key)
		if !ok {
			t.Fatal("line 0 triangle hit point not found")
		}
		click(s, pt)
		s.frame()
		s.frame()
		// Must be visible on screen (RevealBlock scrolled to top of block above line 0).
		if !paintedBlockText(ed, "gone_top_0") || !paintedBlockText(ed, "gone_top_1") {
			t.Fatal("line 0 removed block not visible on screen")
		}
		// Click again at the same spot closes it cleanly.
		click(s, pt)
		s.frame()
		if paintedBlockText(ed, "gone_top_0") {
			t.Fatal("line 0 block did not close")
		}
	})

	t.Run("EOF with trailing newline", func(t *testing.T) {
		base := "keep0\nkeep1\ngone_eof_0\ngone_eof_1\n"
		now := "keep0\nkeep1\n"
		l, s := chgLoop(t, map[string]string{"eof1.go": base}, map[string]string{"eof1.go": now}, "eof1.go")
		w := l.W
		s.frame()
		ed := w.cur.ed
		key := remHunkKey(t, w, w.cur, 2, 4)
		pt, ok := remWinPoint(w, paneLeft, key)
		if !ok {
			t.Fatal("EOF triangle hit point not found")
		}
		click(s, pt)
		s.frame()
		if !paintedBlockText(ed, "gone_eof_0") || !paintedBlockText(ed, "gone_eof_1") {
			t.Fatal("EOF removed block not painted")
		}
		// Esc on the last content line ("keep1", line 1) hides it.
		snap := w.cur.doc.Buf.Snapshot()
		ed.SelectRange(paneHost{s.h}, snap.Text().LineStart(1), snap.Text().LineStart(1))
		s.frame()
		s.driver().Press("esc")
		s.frame()
		if paintedBlockText(ed, "gone_eof_0") {
			t.Fatal("Esc on last content line did not hide EOF block")
		}
	})

	t.Run("EOF without trailing newline", func(t *testing.T) {
		base := "keep0\nkeep1\ngone_eof_no_nl"
		now := "keep0\nkeep1"
		l, s := chgLoop(t, map[string]string{"eof2.txt": base}, map[string]string{"eof2.txt": now}, "eof2.txt")
		w := l.W
		s.frame()
		ed := w.cur.ed
		// Note: keep1 lost its '\n', so diff treats lines 1..3 as replaced by keep1.
		snap := w.cur.doc.Buf.Snapshot()
		fs := w.changes(w.cur, snap)
		if len(fs) == 0 || len(w.cur.chg.baseLines) == 0 {
			t.Fatal("premise: expected change hunk at EOF")
		}
		bl := w.cur.chg.baseLines[len(w.cur.chg.baseLines)-1]
		key := remKey(baseRange{start: bl[0], end: bl[1]})
		pt, ok := remWinPoint(w, paneLeft, key)
		if !ok {
			t.Fatal("EOF (no newline) change hit point not found")
		}
		click(s, pt)
		s.frame()
		if !paintedBlockText(ed, "gone_eof_no_nl") {
			t.Fatal("EOF (no newline) removed row not painted")
		}
	})
}

func TestRemovedTriangleCommand(t *testing.T) {
	// No default key in any preset or standalone.
	for _, km := range []Keymap{PresetKeymap(PresetJetBrains), PresetKeymap(PresetVSCode), StandaloneKeymap()} {
		if ks := km.Keys(CmdToggleRemoved); len(ks) != 0 {
			t.Fatalf("CmdToggleRemoved has default keys %v, want none", ks)
		}
	}

	base := strings.Join(chgLines(12, "\n"), "")
	now := "line 0\nline 1\nline 2\nline 6\nline 7\nrepl\nline 10\nline 11\n"
	l, s := chgLoop(t, map[string]string{"cmd.go": base}, map[string]string{"cmd.go": now}, "cmd.go")
	w := l.W
	ed := w.cur.ed
	s.frame()

	// Caret away from any hunk -> Run returns true on a file tab without opening anything.
	snap := w.cur.doc.Buf.Snapshot()
	ed.SelectRange(paneHost{s.h}, snap.Text().LineStart(0), snap.Text().LineStart(0))
	s.frame()
	if !w.Run(s.h, CmdToggleRemoved) {
		t.Fatal("CmdToggleRemoved returned false on a file tab")
	}
	s.frame()
	if paintedBlockText(ed, "line 4") {
		t.Fatal("CmdToggleRemoved opened a block when caret was away from any hunk")
	}

	// Caret on line below pure deletion (line 3 = "line 6") -> toggles open, then closed.
	ed.SelectRange(paneHost{s.h}, snap.Text().LineStart(3), snap.Text().LineStart(3))
	s.frame()
	if !w.Run(s.h, CmdToggleRemoved) {
		t.Fatal("CmdToggleRemoved returned false on line below deletion")
	}
	s.frame()
	if !paintedBlockText(ed, "line 4") {
		t.Fatal("CmdToggleRemoved did not open deletion from line below")
	}
	// Caret on line above pure deletion (line 2 = "line 2") -> toggles closed.
	ed.SelectRange(paneHost{s.h}, snap.Text().LineStart(2), snap.Text().LineStart(2))
	s.frame()
	if !w.Run(s.h, CmdToggleRemoved) {
		t.Fatal("CmdToggleRemoved returned false on line above deletion")
	}
	s.frame()
	if paintedBlockText(ed, "line 4") {
		t.Fatal("CmdToggleRemoved did not close deletion from line above")
	}

	// Caret on replacement line (line 5 = "repl", replacing base lines 8..10) -> toggles open, then closed.
	ed.SelectRange(paneHost{s.h}, snap.Text().LineStart(5), snap.Text().LineStart(5))
	s.frame()
	if !w.Run(s.h, CmdToggleRemoved) {
		t.Fatal("CmdToggleRemoved returned false on replacement hunk")
	}
	s.frame()
	if !paintedBlockText(ed, "line 8") || !paintedBlockText(ed, "line 9") {
		t.Fatal("CmdToggleRemoved did not open replacement hunk")
	}
	if !w.Run(s.h, CmdToggleRemoved) {
		t.Fatal("CmdToggleRemoved returned false closing replacement hunk")
	}
	s.frame()
	if paintedBlockText(ed, "line 8") {
		t.Fatal("CmdToggleRemoved did not close replacement hunk")
	}
}
