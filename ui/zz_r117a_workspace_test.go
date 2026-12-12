package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// BIG (Open Question #2): patchTinted() builds options with w.codeOptions()
// (which calls w.paintBase() using w.rv.shown) and restores Claim/ClaimMore/
// Hide/Unsaved/BaseGone from cv.shown, but forgets to restore o.Base =
// cv.shown.Base. When a base move (R25a) arrives so w.rv.shown has Base2 while
// cur.Doc is still showing Base1 during a stepped build, patchTinted patches
// cur.Doc (Base1) with o.Base = Base2 — replacing s.tints[doc] with a diff
// against Base2 while the screen still shows Base1's review.
func TestZZR117APatchTintedUsesMovedBaseOnOldDoc(t *testing.T) {
	gitIsolate(t)
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")

	oldA1 := "package a\n\nfunc A() int {\n\tx := 1 // BASE1_OLD\n\treturn x\n}\n"
	oldA2 := "package a\n\nfunc A() int {\n\tx := 2 // BASE2_OLD\n\treturn x\n}\n"
	nowA := "package a\n\nfunc A() int {\n\tx := 9 // NOW_ADDED\n\treturn x\n}\n"

	baseFiles := map[string]string{
		"main.go": "package main\n\nfunc main() {}\n",
		"a/a.go":  oldA1,
	}
	for i := 1; i <= 8; i++ {
		baseFiles[tintPath(i)] = tintFile(i, false)
	}
	c1, err := NewScratchWorkspace(root, baseFiles)
	if err != nil {
		t.Fatal(err)
	}
	// Make a feature branch "feat" with commit c2 changing a/a.go to oldA2.
	// Initially main is at c1, so merge-base(feat, main) == c1 (Base1).
	runGit(t, root, "branch", "-M", "main")
	runGit(t, root, "checkout", "-b", "feat")
	writeFile(t, root, "a/a.go", oldA2)
	runGit(t, root, "add", "a/a.go")
	runGit(t, root, "commit", "-m", "c2")

	// Write working tree: a/a.go = nowA, plus 8 modified files so reload build steps across frames.
	writeFile(t, root, "a/a.go", nowA)
	for i := 1; i <= 8; i++ {
		writeFile(t, root, tintPath(i), tintFile(i, true))
	}

	// OpenLoop with Base == "" and MergeBase: true uses R25a auto merge-base (initially c1).
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Base: "", MergeBase: true, Open: "main.go", Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	r := &tintRig{t: t, l: l, w: l.W, h: &testHost{}, c: newTintCanvas(), size: port.Point{X: 1100, Y: 1400}, root: root}
	r.w.SetWake(func() {})
	r.frame()
	r.w.Event(r.h, port.FocusEvent{Focused: true})
	deadline := time.Now().Add(60 * time.Second)
	for !(r.w.CodeView() && len(r.w.ReviewItems()) >= 9 && !r.w.Busy()) {
		r.frame()
		if time.Now().After(deadline) {
			t.Fatalf("premise: initial review did not load (items=%d busy=%v)", len(r.w.ReviewItems()), r.w.Busy())
		}
		time.Sleep(time.Millisecond)
	}
	r.frame()

	curDoc1 := r.w.ReviewComposite().Doc
	if curDoc1 == nil || curDoc1.Ledger == nil || curDoc1.Ledger.ChangeSet == nil || curDoc1.Ledger.ChangeSet.Base.ID != c1 {
		t.Fatalf("premise: initial base = %q, want c1 = %q", curDoc1.Ledger.ChangeSet.Base.ID, c1)
	}
	ta := r.w.tabs["a/a.go"]
	if ta == nil {
		t.Fatal("premise: a/a.go tab not open")
	}

	// Verify a/a.go currently paints BASE1_OLD as removed (pinned to c1).
	findALive := func() view.Item {
		comp := r.w.ReviewComposite()
		for i := range comp.Len() {
			if it := comp.Item(i); it.Kind == view.TextWindow && it.Text != nil && it.Text.Doc == ta.doc && it.Text.Window != nil {
				return it
			}
		}
		return view.Item{}
	}
	live0 := findALive()
	if live0.Text == nil {
		t.Fatal("premise: a/a.go live excerpt not found")
	}
	w0, ok := live0.Text.Window(ta.doc.Buf.Snapshot())
	if !ok || len(w0.Blocks) != 1 || !strings.Contains(strings.Join(w0.Blocks[0].Lines, "\n"), "BASE1_OLD") {
		t.Fatalf("premise: expected BASE1_OLD removed initially, got ok=%v blocks=%+v", ok, w0.Blocks)
	}

	// Move main to feat (c2) so merge-base moves from c1 -> c2 (R25a).
	runGit(t, root, "branch", "-f", "main", "feat")

	// Slow down code view build so Load 2 (Base2) stays in flight across frames
	// while cur.Doc is still Load 1 (Base1).
	defer func(n int) { codeStep = n }(codeStep)
	codeStep = 64

	loads := r.w.rv.loads
	r.w.Run(r.h, CmdReviewReload)
	deadline = time.Now().Add(30 * time.Second)
	for r.w.rv.loads == loads || !r.w.codeBuilding() {
		r.frame()
		if time.Now().After(deadline) {
			t.Fatalf("premise: reload did not start stepped build (loads=%d building=%v)", r.w.rv.loads, r.w.codeBuilding())
		}
		time.Sleep(time.Millisecond)
	}
	if r.w.ReviewComposite().Doc != curDoc1 {
		t.Fatal("premise: cur.Doc already switched to Base2 before testing mid-build patchTinted")
	}
	if r.w.rv.shown == curDoc1 || r.w.rv.shown.Ledger.ChangeSet.Base.ID == c1 {
		t.Fatal("premise: w.rv.shown did not move to Base2")
	}

	// Trigger SettleTints for a/a.go (e.g. change line ending of line 0 to CRLF,
	// changing its badge without touching the focus range).
	// Frame 1: patchTinted patches cur.Doc (Base1) with o.Base = Base2!
	text := ta.doc.Buf.Snapshot().Text().String()
	nl := strings.IndexByte(text, '\n')
	human(t, ta.doc, nl, nl+1, "\r\n")
	r.frame()

	// Wait for the Base2 git read started by patchTinted to settle while Load 2's
	// build is still in flight (cur.Doc is STILL Base1).
	deadline = time.Now().Add(10 * time.Second)
	for r.w.rv.code.src.TintsBusy() && r.w.codeBuilding() {
		r.frame()
		if time.Now().After(deadline) {
			t.Fatal("premise: tint job did not finish")
		}
		time.Sleep(time.Millisecond)
	}
	// One more frame so patchTinted puts the live excerpt back on cur.Doc (Base1).
	r.frame()

	if r.w.ReviewComposite().Doc != curDoc1 {
		t.Fatal("premise: build finished before we could observe cur.Doc (Base1)")
	}
	liveMid := findALive()
	if liveMid.Text == nil {
		t.Fatal("premise: a/a.go live excerpt not restored on cur.Doc")
	}
	wMid, ok := liveMid.Text.Window(ta.doc.Buf.Snapshot())
	if !ok {
		t.Fatal("premise: no window on cur.Doc")
	}
	for _, b := range wMid.Blocks {
		joined := strings.Join(b.Lines, "\n")
		if strings.Contains(joined, "BASE2_OLD") {
			t.Fatalf("cur.Doc is still pinned to Base1 (%s) yet patchTinted painted removed rows from Base2 (%q)",
				c1[:8], joined)
		}
	}
}

// BIG/SMALL (Open Question #3): Workspace.Busy() checks src.TintsBusy()
// unconditionally, even when the review tab is closed (w.reviewTab() == nil).
// Because patchTinted() returns early when w.reviewTab() == nil, SettleTints()
// never runs to call t.land() and clear t.job, leaving w.Busy() == true
// forever after closing the review tab while an off-UI diff job is in flight.
func TestZZR117ABusyStuckAfterClosingReviewTab(t *testing.T) {
	var oldBig, newBig strings.Builder
	oldBig.WriteString("package big\n\nfunc Big() {\n")
	newBig.WriteString("package big\n\nfunc Big() {\n")
	for i := range 30000 {
		if i == 50 {
			fmt.Fprintf(&oldBig, "\tv%05d := %d // GONE big\n", i, i)
			fmt.Fprintf(&newBig, "\tv%05d := %d // ADDED big\n", i, i+1)
			continue
		}
		fmt.Fprintf(&oldBig, "\tv%05d := %d\n", i, i)
		fmt.Fprintf(&newBig, "\tv%05d := %d\n", i, i)
	}
	oldBig.WriteString("}\n")
	newBig.WriteString("}\n")

	r := newTintRigFiles(t,
		map[string]string{"big/big.go": oldBig.String()},
		map[string]string{"big/big.go": newBig.String()},
		1,
	)
	tb := r.w.tabs["big/big.go"]
	if tb == nil {
		t.Fatal("premise: big/big.go not open")
	}
	// Open big/big.go as a file tab too so closing the review tab closes it
	// immediately instead of asking about unsaved changes shown only in review.
	r.w.Open(r.h, "big/big.go", nil)
	r.frame()
	// Make a >128 KB edit so big/big.go starts an off-UI tintJob (TintsBusy() == true).
	text := tb.doc.Buf.Snapshot().Text().String()
	pasted := slowEdit(text, "\tv00052 := 52\n", "\tw00052 := 1 // ADDED pasted\n")
	human(t, tb.doc, 0, len(text), pasted)
	r.frame()
	if !r.w.rv.code.src.TintsBusy() {
		t.Fatal("premise: expected TintsBusy() == true after large edit")
	}

	// Close the review tab while the tint job is in flight.
	r.w.Run(r.h, CmdReviewPane)
	r.w.Run(r.h, CmdTabClose)
	if r.w.reviewTab() != nil {
		t.Fatal("premise: review tab did not close")
	}

	// Premise: the file tab's change marks (two serial jobs on this 500 KB file, ~0.45 s alone,
	// many times that under the full check) also hold Busy(); let them settle first (30 s cap).
	settle := time.Now().Add(30 * time.Second)
	for r.w.MarksSettling() && time.Now().Before(settle) {
		r.frame()
		time.Sleep(10 * time.Millisecond)
	}
	// Wait well past the background diff (~50 ms) and pump frames: Busy() must settle to false.
	deadline := time.Now().Add(3 * time.Second)
	for r.w.Busy() {
		r.frame()
		if time.Now().After(deadline) {
			t.Fatalf("Workspace.Busy() stuck true after closing review tab (TintsBusy=%v, MarksSettling=%v)", r.w.rv.code.src.TintsBusy(), r.w.MarksSettling())
		}
		time.Sleep(10 * time.Millisecond)
	}
}
