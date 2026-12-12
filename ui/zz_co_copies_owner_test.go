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

func coItemHead(t *testing.T, w *Workspace, c reviewdoc.ContentID) view.Item {
	t.Helper()
	snap := w.ReviewComposite()
	hd, ok := snap.Head(c)
	if !ok {
		t.Fatalf("no head for content %v", c)
	}
	i, ok := snap.Index(hd)
	if !ok {
		t.Fatalf("no index for head %v", hd)
	}
	return snap.Item(i)
}

func coHeadMark(it view.Item) view.MarkState {
	if it.Head == nil {
		return view.MarkOpen
	}
	for _, c := range it.Head.Cells {
		if c.Role == view.CellMark {
			return c.Mark
		}
	}
	return view.MarkOpen
}

// Finding (R115): A ticked past-cap copy auto-folds, then when edited unsaved
// in its open tab, Snapshot.Item clears MarkDone to MarkChanged on its head
// via copyChanged(st), but changedUnderFold(st) only checks st.drifted() and
// dropDriftedFolds() only scans LiveItems() — leaving the changed copy FOLDED
// with its body hidden and "unfold" + "N lines" on the head (R115: "a changed
// item un-ticks and comes back open").
func TestZZCOTickedPastCapCopyEditedUnsavedComesBackOpen(t *testing.T) {
	r := newCLLateRig(t)

	it, ok := r.w.rv.shown.Item(r.modContent)
	if !ok {
		t.Fatal("premise: missing modContent")
	}
	r.w.markItem(it)
	r.s.frame()
	if cur, _ := r.w.rv.shown.Item(r.modContent); cur.State != reviewdoc.Reviewed {
		t.Fatalf("premise: clean tick failed (state=%v)", cur.State)
	}
	if !coItemHead(t, r.w, r.modContent).Head.Folded {
		t.Fatalf("premise: ticked past-cap copy did not auto-fold")
	}

	// Open the past-cap file in a tab and make an unsaved edit.
	r.w.setFocus(r.s.h, paneLeft)
	if err := r.w.Open(r.s.h, r.modPath, nil); err != nil {
		t.Fatal(err)
	}
	r.s.until("modPath open", func() bool { return r.w.cur != nil && r.w.cur.path == r.modPath })
	r.s.driver().Type("/*unsaved-after-tick*/ ")
	for range 3 {
		r.s.frame()
	}

	head := coItemHead(t, r.w, r.modContent)
	if coHeadMark(head) == view.MarkDone {
		t.Fatalf("item head still shows MarkDone over unsaved edits")
	}
	if head.Head.Folded {
		t.Errorf("ticked past-cap copy %q stayed folded (Head.Folded=true) after unsaved edit in open tab; R115 requires changed item to come back open", r.modPath)
	}
	snap := r.w.ReviewComposite()
	for _, tid := range snap.Texts(r.modContent) {
		i, _ := snap.Index(tid)
		if snap.Item(i).Folded {
			t.Errorf("ticked past-cap copy %q body item %v stayed Folded=true after unsaved edit in open tab", r.modPath, tid)
		}
	}
}

// Finding (R115): Workspace.changedFolded skips any file with
// snap.HasLiveFile(name) == true (ui/foldfile.go:351-357). When a live file
// (under MaxFiles=64) has one live item AND one read-only copy item (e.g. a
// function containing a hidden zero-width character), editing the copy item
// unsaved in the open tab does not mark it in changedFolded and does not drift
// any live excerpt of that copy item — so markItem ticks it over unsaved edits
// and a previously ticked copy item stays drawn as MarkDone.
func TestZZCOLiveFileWithCopyItemRefusesTickOverUnsavedEdits(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	// mixed.go has two top-level functions far apart:
	//   Clean(): plain ASCII -> binds LIVE (so snap.HasLiveFile("mixed.go") == true)
	//   Hidden(): contains U+200B zero-width space -> non-exact cause -> COPY (IsCopy == true, no live excerpt)
	var oldB, newB strings.Builder
	oldB.WriteString("package p\n\nfunc Clean() int {\n\treturn 1\n}\n")
	newB.WriteString("package p\n\nfunc Clean() int {\n\treturn 2\n}\n")
	for i := range 25 {
		fmt.Fprintf(&oldB, "// filler %02d\n", i)
		fmt.Fprintf(&newB, "// filler %02d\n", i)
	}
	oldB.WriteString("func Hidden() string {\n\treturn \"old\"\n}\n")
	newB.WriteString("func Hidden() string {\n\treturn \"new\u200bval\"\n}\n")

	if _, err := NewScratchWorkspace(root, map[string]string{
		"open.txt": "open\n",
		"mixed.go": oldB.String(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "mixed.go"), []byte(newB.String()), 0o644); err != nil {
		t.Fatal(err)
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
	s.size = port.Point{X: 1100, Y: 500}
	s.settle()
	s.until("review loaded", func() bool { return l.W.CodeView() && len(l.W.ReviewItems()) >= 2 && !l.W.Busy() })
	for range 3 {
		s.frame()
	}

	snap := l.W.ReviewComposite()
	if !snap.HasLiveFile("mixed.go") {
		t.Fatal("premise: mixed.go should have a live item (HasLiveFile == true)")
	}
	var copyIt *reviewdoc.Item
	for _, it := range l.W.rv.shown.Items {
		if it.NewPath == "mixed.go" && snap.IsCopy(it.Content) {
			copyIt = it
			break
		}
	}
	if copyIt == nil {
		t.Fatal("premise: mixed.go should have a read-only copy item (Hidden with U+200B)")
	}

	// Open mixed.go in left pane and make an unsaved edit inside Hidden().
	l.W.setFocus(s.h, paneLeft)
	if err := l.W.Open(s.h, "mixed.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("mixed.go open", func() bool { return l.W.cur != nil && l.W.cur.path == "mixed.go" })
	if err := s.driver().GoTo("func Hidden"); err != nil {
		t.Fatal(err)
	}
	s.driver().Type("/*unsaved-in-copy-item*/ ")
	for range 3 {
		s.frame()
	}
	if !l.W.cur.doc.Modified() {
		t.Fatal("premise: mixed.go tab is not modified")
	}

	// Tick on the copy item MUST be refused (R115).
	l.W.markItem(copyIt)
	s.frame()
	after, _ := l.W.rv.shown.Item(copyIt.Content)
	if after.State == reviewdoc.Reviewed {
		t.Fatalf("markItem ticked copy item %q in mixed.go despite unsaved edits in mixed.go (HasLiveFile=true caused changedFolded to skip it; msg=%q)",
			copyIt.Header.Title, l.W.Message())
	}
}
