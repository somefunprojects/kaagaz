package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

type clLateRig struct {
	t          *testing.T
	l          *Loop
	w          *Workspace
	s          *surface
	root       string
	modPath    string // never-seen past-cap modified file (Doc == nil)
	delPath    string // never-seen deferred deleted file (Doc == nil, 210 lines)
	modContent reviewdoc.ContentID
	delContent reviewdoc.ContentID
}

// newCLLateRig builds a real workspace with 66 modified Go files (> MaxFiles=64)
// and 260 deleted files (each 210 lines, > MaxFiles=64 even across async-read
// rebuilds), opens the review, and verifies that at least one past-cap modified
// copy and one deferred deleted copy have Doc == nil (never made).
func newCLLateRig(t *testing.T) *clLateRig {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	files := map[string]string{
		"open.txt": "open line 1\nopen line 2\n",
	}
	for i := range 66 {
		p := fmt.Sprintf("m%02d.go", i)
		files[p] = fmt.Sprintf("package p\n\nfunc M%02d() int {\n\t// removed %02d\n\treturn 1\n}\n", i, i)
	}
	for i := range 260 {
		p := fmt.Sprintf("zdel%03d.txt", i)
		var b strings.Builder
		for ln := 1; ln <= 210; ln++ {
			fmt.Fprintf(&b, "gone %03d line %03d\n", i, ln)
		}
		files[p] = b.String()
	}
	if _, err := NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	for i := range 66 {
		p := fmt.Sprintf("m%02d.go", i)
		body := fmt.Sprintf("package p\n\nfunc M%02d() int {\n\t// added %02d\n\treturn 2\n}\n", i, i)
		if err := os.WriteFile(filepath.Join(root, p), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 260 {
		p := fmt.Sprintf("zdel%03d.txt", i)
		if err := os.Remove(filepath.Join(root, p)); err != nil {
			t.Fatal(err)
		}
	}
	l, err := OpenLoop(LoopOptions{
		Root:        root,
		Base:        "HEAD",
		StateDir:    filepath.Join(dir, "state"),
		Open:        "open.txt",
		Font:        testFont(),
		ManualAgent: true,
		Strict:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s := newSurface(t, l.W)
	s.size = port.Point{X: 1100, Y: 400}
	s.settle()
	s.until("review loaded", func() bool { return l.W.CodeView() && len(l.W.ReviewItems()) >= 326 && !l.W.Busy() })
	for range 3 {
		s.frame()
	}

	snap := l.W.ReviewComposite()
	r := &clLateRig{t: t, l: l, w: l.W, s: s, root: root}
	for i := range snap.Len() {
		x := snap.Item(i)
		if x.Kind != view.TextWindow || x.Text == nil || x.Text.Doc != nil || x.Text.EnsureDoc == nil {
			continue
		}
		ri := snap.ItemOf(x.ID)
		if ri == nil {
			continue
		}
		if ri.NewPath != "" {
			r.modPath, r.modContent = ri.NewPath, ri.Content
		}
		if ri.NewPath == "" && ri.OldPath != "" {
			r.delPath, r.delContent = ri.OldPath, ri.Content
		}
	}
	if r.modPath == "" || r.delPath == "" {
		t.Fatalf("premise: expected unmaterialized modPath (%q) and delPath (%q)", r.modPath, r.delPath)
	}
	return r
}

// TestZZCLTickPastCapCopyRefusesUnsavedEdits checks R115 ("An item with unsaved
// edits is not ticked ('Unsaved changes — save to tick'; a bulk tick skips and
// counts it)") for a past-cap copy (>MaxFiles=64) that has never been on screen
// and has unsaved edits in its open file tab.
func TestZZCLTickPastCapCopyRefusesUnsavedEdits(t *testing.T) {
	r := newCLLateRig(t)

	// Open the never-seen past-cap file in the left pane and make an unsaved edit.
	r.w.setFocus(r.s.h, paneLeft)
	if err := r.w.Open(r.s.h, r.modPath, nil); err != nil {
		t.Fatal(err)
	}
	r.s.until("modPath open", func() bool { return r.w.cur != nil && r.w.cur.path == r.modPath })
	r.s.driver().Type("/*unsaved-edit*/ ")
	r.s.frame()
	if !r.w.cur.doc.Modified() {
		t.Fatal("premise: tab is not modified")
	}

	// Verify the review copy is still unmaterialized (never been on screen).
	snap := r.w.ReviewComposite()
	for _, tid := range snap.Texts(r.modContent) {
		i, _ := snap.Index(tid)
		if x := snap.Item(i); x.Text == nil || x.Text.Doc != nil {
			t.Fatalf("premise: %q copy was materialized prematurely", r.modPath)
		}
	}

	// Direct tick must refuse.
	it, ok := r.w.rv.shown.Item(r.modContent)
	if !ok {
		t.Fatal("premise: item missing from shown doc")
	}
	r.w.markItem(it)
	r.s.frame()

	after, _ := r.w.rv.shown.Item(r.modContent)
	if after.State == reviewdoc.Reviewed {
		t.Errorf("markItem ticked unmaterialized past-cap file %q despite unsaved edits in open tab (msg=%q)", r.modPath, r.w.Message())
	}
}

// TestZZCLTickedPastCapCopyEditedUnsavedNotDrawnDone checks that when a
// never-seen past-cap copy is ticked while clean and then edited unsaved in its
// file tab, its item head and file head boxes do not remain drawn as MarkDone.
func TestZZCLTickedPastCapCopyEditedUnsavedNotDrawnDone(t *testing.T) {
	r := newCLLateRig(t)
	it, _ := r.w.rv.shown.Item(r.modContent)
	r.w.markItem(it)
	r.s.frame()
	if cur, _ := r.w.rv.shown.Item(r.modContent); cur.State != reviewdoc.Reviewed {
		t.Fatalf("premise: clean tick failed (state=%v msg=%q)", cur.State, r.w.Message())
	}

	// Now open the file in the left pane and make an unsaved edit.
	r.w.setFocus(r.s.h, paneLeft)
	if err := r.w.Open(r.s.h, r.modPath, nil); err != nil {
		t.Fatal(err)
	}
	r.s.until("modPath open", func() bool { return r.w.cur != nil && r.w.cur.path == r.modPath })
	r.s.driver().Type("/*unsaved-after-tick*/ ")
	r.s.frame()

	snap := r.w.ReviewComposite()
	hd, ok := snap.Head(r.modContent)
	if !ok {
		t.Fatal("premise: no head for modContent")
	}
	hi, _ := snap.Index(hd)
	headItem := snap.Item(hi)
	for _, c := range headItem.Head.Cells {
		if c.Role == view.CellMark && c.Mark == view.MarkDone {
			t.Errorf("item head for %q still drawn as MarkDone despite unsaved edits in open tab", r.modPath)
		}
	}
	// File head must not remain drawn as MarkDone either.
	for i := range snap.Len() {
		x := snap.Item(i)
		if x.Kind == view.Header && x.Head != nil && x.Head.Kind == view.HeadFile {
			if ri := snap.ItemOf(x.ID); ri != nil && ri.NewPath == r.modPath {
				for _, c := range x.Head.Cells {
					if c.Role == view.CellMark && c.Mark == view.MarkDone {
						t.Errorf("file head for %q still drawn as MarkDone despite unsaved edits in open tab", r.modPath)
					}
				}
			}
		}
	}
}

// TestR117BStopgapBulkAndFileTickSkipUnsavedPastCapCopy verifies single-tick
// refusal wording, file tick (markMany), and section/bulk tick (tickSome) on
// a past-cap copy with unsaved edits.
func TestR117BStopgapBulkAndFileTickSkipUnsavedPastCapCopy(t *testing.T) {
	r := newCLLateRig(t)
	r.w.setFocus(r.s.h, paneLeft)
	if err := r.w.Open(r.s.h, r.modPath, nil); err != nil {
		t.Fatal(err)
	}
	r.s.until("modPath open", func() bool { return r.w.cur != nil && r.w.cur.path == r.modPath })
	r.s.driver().Type("/*unsaved-bulk*/ ")
	r.s.frame()

	it, ok := r.w.rv.shown.Item(r.modContent)
	if !ok {
		t.Fatal("premise: item missing")
	}
	// 1. Single tick refuses with the folded-file unsaved message.
	r.w.markItem(it)
	r.s.frame()
	if got := r.w.Message(); got != "Unsaved changes — save to tick" {
		t.Errorf("single tick msg = %q, want %q", got, "Unsaved changes — save to tick")
	}
	if cur, _ := r.w.rv.shown.Item(r.modContent); cur.State == reviewdoc.Reviewed {
		t.Fatal("single tick marked unsaved past-cap copy")
	}

	// 2. File tick skips and counts unsaved.
	var fileItems []*reviewdoc.Item
	for _, x := range r.w.rv.shown.Items {
		if x.NewPath == r.modPath {
			fileItems = append(fileItems, x)
		}
	}
	r.w.markMany(fileItems, r.modPath)
	r.s.frame()
	if cur, _ := r.w.rv.shown.Item(r.modContent); cur.State == reviewdoc.Reviewed {
		t.Fatal("file tick marked unsaved past-cap copy")
	}
	if !strings.Contains(r.w.Message(), "unsaved") {
		t.Errorf("file tick msg = %q, want mention of unsaved", r.w.Message())
	}

	// 3. Section/bulk tick skips and counts unsaved.
	sec := it.Section()
	var secItems []*reviewdoc.Item
	for _, x := range r.w.rv.shown.Items {
		if x.Section() == sec {
			secItems = append(secItems, x)
		}
	}
	var c tickCount
	if err := r.w.tickSome(secItems, true, &c); err != nil {
		t.Fatal(err)
	}
	r.s.frame()
	if cur, _ := r.w.rv.shown.Item(r.modContent); cur.State == reviewdoc.Reviewed {
		t.Fatal("section/bulk tick marked unsaved past-cap copy")
	}
	if c.unsaved == 0 {
		t.Errorf("section/bulk tick reported unsaved=0, want >= 1")
	}
}
