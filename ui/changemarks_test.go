package ui

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/giosurface"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// chgLines is n lines "line i".
func chgLines(n int, eol string) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("line %d%s", i, eol)
	}
	return out
}

// chgLoop is a workspace on a repository whose base holds files, with
// disk's text in the working tree, open at open.
func chgLoop(t *testing.T, base, disk map[string]string, open string) (*Loop, *surface) {
	t.Helper()
	l := chgLoopBare(t, base, disk, open)
	s := newSurface(t, l.W)
	s.settle()
	return l, s
}

// chgLoopBare is chgLoop with no surface: the caller paints it.
func chgLoopBare(t *testing.T, base, disk map[string]string, open string) *Loop {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	head, err := NewScratchWorkspace(root, base)
	if err != nil {
		t.Fatal(err)
	}
	for p, s := range disk {
		if err := os.WriteFile(filepath.Join(root, p), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	l, err := OpenLoop(LoopOptions{Root: root, Base: head, StateDir: filepath.Join(dir, "state"), Open: open, Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l
}

// chgMarked is the file tab's change places as "Lfirst-Llast" (1-based, lines
// added or changed) and "^Ln" (lines removed before line n).
func chgMarked(w *Workspace) string {
	t := w.cur
	snap := t.doc.Buf.Snapshot()
	text := snap.Text()
	var out []string
	for _, r := range w.changes(t, snap) {
		a := text.OffsetToPoint(r.from).Line + 1
		if r.to == r.from {
			out = append(out, fmt.Sprintf("^L%d", a))
			continue
		}
		b := text.OffsetToPoint(r.to-1).Line + 1
		out = append(out, fmt.Sprintf("L%d-L%d", a, b))
	}
	return strings.Join(out, " ")
}

func chgCaretLine(w *Workspace) int {
	ed := w.cur.ed
	return ed.TextView().Text.OffsetToPoint(ed.Selections().Main().Head).Line + 1
}

func TestChangeMarksOwnDiff(t *testing.T) {
	ls := chgLines(30, "\n")
	now := append([]string{}, ls...)
	now[0] = "first changed\n"                                                       // L1 changed
	now = append(now[:6], append([]string{"added a\n", "added b\n"}, now[6:]...)...) // L7-L8 added
	now = append(now[:14], now[16:]...)                                              // base lines 12, 13 (0-based) removed
	now[len(now)-1] = "last changed\n"
	l, s := chgLoop(t, map[string]string{"a.go": strings.Join(ls, "")}, map[string]string{"a.go": strings.Join(now, "")}, "a.go")
	w := l.W
	want := "L1-L1 L7-L8 ^L15 L30-L30"
	if got := chgMarked(w); got != want {
		t.Fatalf("marks %q, want %q", got, want)
	}
	// painted: a bar and wash on changed lines, a dot where lines went
	snap := w.cur.doc.Buf.Snapshot()
	var bars, dots int
	for _, sp := range w.cur.ed.Decor(snap, 0, snap.Text().Len()) {
		if sp.Tick == decor.TickChange && sp.Bar != 0 && sp.LineBg != 0 {
			bars++
		}
		if sp.Tick == decor.TickChange && sp.Dot != 0 {
			dots++
		}
	}
	if bars != 3 || dots != 3 { // replaced L1 and L30 carry the triangle too (front, 2026-12-12)
		t.Errorf("decor: %d bars, %d dots; want 3, 3", bars, dots)
	}

	// typing outside a change marks that line once the diff lands
	d := s.driver()
	if err := d.GoTo("line 3\n"); err != nil {
		t.Fatal(err)
	}
	d.Type("x")
	s.settle()
	if got, want := chgMarked(w), "L1-L1 L4-L4 L7-L8 ^L15 L30-L30"; got != want {
		t.Errorf("after typing on L4: %q, want %q", got, want)
	}
	// undo takes it back
	d.Press("cmd-Z")
	s.settle()
	if got := chgMarked(w); got != want {
		// cmd-Z may first show (R110): a second press undoes
		d.Press("cmd-Z")
		s.settle()
	}
	if got := chgMarked(w); got != "L1-L1 L7-L8 ^L15 L30-L30" {
		t.Errorf("after undo: %q", got)
	}

	// next and previous, round from the ends
	steps := []struct {
		key  string
		line int
	}{{"alt-F3", 7}, {"alt-F3", 15}, {"alt-F3", 30}, {"alt-F3", 1}, {"alt-shift-F3", 30}, {"alt-shift-F3", 15}}
	if err := d.GoTo("line 2\n"); err != nil {
		t.Fatal(err)
	}
	for i, st := range steps {
		d.Press(st.key)
		s.frame()
		if got := chgCaretLine(w); got != st.line {
			t.Fatalf("step %d %s: caret on L%d, want L%d", i, st.key, got, st.line)
		}
	}
}

// A file the base does not hold shows no marks, not every line marked.
func TestChangeMarksNewFileNone(t *testing.T) {
	ls := strings.Join(chgLines(10, "\n"), "")
	l, _ := chgLoop(t, map[string]string{"a.go": ls}, map[string]string{"new.go": ls}, "new.go")
	if got := chgMarked(l.W); got != "" {
		t.Fatalf("an untracked file is marked: %q", got)
	}
}

// CRLF in the base and on disk: only the changed line.
func TestChangeMarksCRLF(t *testing.T) {
	ls := chgLines(10, "\r\n")
	now := append([]string{}, ls...)
	now[4] = "five\r\n"
	l, _ := chgLoop(t, map[string]string{"a.go": strings.Join(ls, "")}, map[string]string{"a.go": strings.Join(now, "")}, "a.go")
	if got := chgMarked(l.W); got != "L5-L5" {
		t.Fatalf("marks %q, want L5-L5", got)
	}
}

// Removed lines at the end of the file: a dot after the last line; and
// nothing changed: no marks, and the keys do nothing.
func TestChangeMarksRemovedAtEnd(t *testing.T) {
	ls := chgLines(10, "\n")
	l, s := chgLoop(t, map[string]string{"a.go": strings.Join(ls, ""), "b.go": "same\n"}, map[string]string{"a.go": strings.Join(ls[:8], "")}, "a.go")
	if got := chgMarked(l.W); got != "^L9" {
		t.Fatalf("marks %q, want ^L9", got)
	}
	if err := l.W.Open(s.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if got := chgMarked(l.W); got != "" {
		t.Fatalf("unchanged file marked: %q", got)
	}
	before := chgCaretLine(l.W)
	s.driver().Press("alt-F3")
	s.frame()
	if chgCaretLine(l.W) != before || l.W.Message() != "" && strings.Contains(l.W.Message(), "Change") {
		t.Fatalf("Next Change with no changes moved or spoke: L%d, %q", chgCaretLine(l.W), l.W.Message())
	}
}

// An outside write to the file (an agent's) is diffed again: its lines are
// marked without a save of his.
func TestChangeMarksAgentWrite(t *testing.T) {
	ls := chgLines(10, "\n")
	l, s := chgLoop(t, map[string]string{"a.go": strings.Join(ls, "")}, nil, "a.go")
	if got := chgMarked(l.W); got != "" {
		t.Fatalf("unchanged file marked: %q", got)
	}
	now := append([]string{}, ls...)
	now[2] = "agent\n"
	if err := os.WriteFile(filepath.Join(l.W.cfg.Root, "a.go"), []byte(strings.Join(now, "")), 0o644); err != nil {
		t.Fatal(err)
	}
	s.until("the agent's line marked", func() bool { return chgMarked(l.W) == "L3-L3" })
}

// The brief's PNG, when KGZ_CHANGE_SHOT names the file to write.
func TestChangeMarksShot(t *testing.T) {
	out := os.Getenv("KGZ_CHANGE_SHOT")
	if out == "" {
		t.Skip("KGZ_CHANGE_SHOT not set")
	}
	base := "package demo\n\nimport \"fmt\"\n\n// Sum adds the numbers.\nfunc Sum(xs []int) int {\n\tn := 0\n\tfor _, x := range xs {\n\t\tn += x\n\t}\n\treturn n\n}\n\n// Old is gone.\nfunc Old() {\n\tfmt.Println(\"old\")\n}\n\nfunc Keep() string {\n\treturn \"keep\"\n}\n"
	now := "package demo\n\nimport \"fmt\"\n\n// Sum adds the numbers, skipping negatives.\nfunc Sum(xs []int) int {\n\tn := 0\n\tfor _, x := range xs {\n\t\tif x < 0 {\n\t\t\tcontinue\n\t\t}\n\t\tn += x\n\t}\n\treturn n\n}\n\nfunc Keep() string {\n\treturn \"keep\"\n}\n\nfunc Hello() { fmt.Println(\"hi\") }\n"
	l := chgLoopBare(t, map[string]string{"demo.go": base}, map[string]string{"demo.go": now}, "demo.go")
	w := l.W
	o, err := giosurface.NewOffscreen(w, giosurface.OffscreenOptions{Width: 900, Height: 560, Scale: 2, SystemFonts: true})
	if err != nil {
		t.Skip("no offscreen surface:", err)
	}
	defer o.Release()
	for end := time.Now().Add(20 * time.Second); w.cur == nil || w.Busy() || chgMarked(w) == ""; {
		if time.Now().After(end) {
			t.Fatal("no marks")
		}
		o.Frame(time.Now())
		time.Sleep(10 * time.Millisecond)
	}
	for range 5 {
		o.Frame(time.Now())
	}
	img, _, err := o.Render()
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	t.Logf("marks %s", chgMarked(w))
}

// R102: a 5000-line file with 200 changes costs a frame little: the marks
// of the lines in view, the lane's of the whole text, and after an edit
// (the ranges moved through it once).
func TestChangeMarksFrameCost(t *testing.T) {
	ls := chgLines(5000, "\n")
	now := append([]string{}, ls...)
	for i := 0; i < 5000; i += 25 {
		now[i] = "changed\n"
	}
	l, s := chgLoop(t, map[string]string{"a.go": strings.Join(ls, "")}, map[string]string{"a.go": strings.Join(now, "")}, "a.go")
	w := l.W
	if n := len(w.changes(w.cur, w.cur.doc.Buf.Snapshot())); n != 200 {
		t.Fatalf("%d changes, want 200", n)
	}
	ed := w.cur.ed
	snap := ed.Doc.Buf.Snapshot()
	const n = 200
	t0 := time.Now()
	for range n {
		ed.Decor(snap, 0, 4000)
		ed.LaneSpans(snap)
	}
	still := time.Since(t0) / n
	s.driver().Type("x") // every range is moved through the edit once
	snap = ed.Doc.Buf.Snapshot()
	t0 = time.Now()
	w.changes(w.cur, snap)
	moved := time.Since(t0)
	t.Logf("a frame's marks: %v; moving 200 ranges through an edit: %v", still, moved)
	if still > 2*time.Millisecond || moved > 5*time.Millisecond {
		t.Errorf("too slow for a frame: %v, %v", still, moved)
	}
}
