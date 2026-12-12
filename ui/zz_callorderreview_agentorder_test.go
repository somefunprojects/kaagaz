package ui

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// BIG (order-places-reads-layout): kgz review places must be unchanged in both
// layouts (built from the rank). ui/agentorder.go:placesText appends items left
// out of CallOrder (SectionBinary) in doc.Items order rather than doc.Ranked().
// When a binary file has two items split in rank order by another binary file
// (content replacement [Decisions 80] and mode change [Decisions 50]), ByCalls
// groups the file's items together and changes kgz review places output.
func TestZZCallOrderReviewPlacesBinarySplit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	uiMBGit(t, root, "init", "-q", "-b", "main")
	uiMBWrite(t, root, "a.go", "package p\n\nfunc A() int { return 1 }\n")
	if err := os.WriteFile(filepath.Join(root, "a.bin"), []byte{0, 1, 2, 3}, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "b.bin"), []byte{0, 4, 5, 6}, 0o644); err != nil {
		t.Fatal(err)
	}
	uiMBGit(t, root, "add", ".")
	uiMBGit(t, root, "commit", "-q", "-m", "base")

	// Modify a.bin content AND chmod +x (2 items in SectionBinary: Replace[80] and Mode[50]);
	// modify b.bin content (1 item in SectionBinary: Replace[80]).
	uiMBWrite(t, root, "a.go", "package p\n\nfunc A() int { return 2 }\n")
	if err := os.WriteFile(filepath.Join(root, "a.bin"), []byte{0, 9, 8, 7}, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(root, "a.bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "b.bin"), []byte{0, 6, 5, 4}, 0o644); err != nil {
		t.Fatal(err)
	}

	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "a.go", Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	r := &orderRig{foldRig: foldRig{t: t, l: l, w: l.W, s: newSurface(t, l.W)}, root: root, ctl: NewControl(l.W, wire.NewHub(nil))}
	r.s.settle()
	r.w.Run(r.s.h, CmdReviewPane)
	r.reload()

	placesDefault := r.places()
	loads := r.w.rv.loads
	r.w.Run(r.s.h, CmdOrderByCalls)
	r.s.until("calls load", func() bool {
		return r.w.rv.loads > loads && !r.w.Busy() && r.w.rv.order != nil && r.w.rv.order.doc == r.w.rv.shown
	})
	placesCalls := r.places()

	if placesCalls != placesDefault {
		t.Fatalf("kgz review places changed under call layout:\n--- default ---\n%s--- calls ---\n%s", placesDefault, placesCalls)
	}
}

// BIG (order-places-reads-layout): kgz review order must be unchanged in both
// layouts (built from the rank). ui/agentorder.go:newOrderIndex iterates
// doc.Items instead of doc.Ranked(), so x.newOf[file] and x.baseOf[file] follow
// the layout order. When a Go file's items reorder under ByCalls (callee above
// caller), kgz review order's refusal lists the file's changed lines in layout
// order instead of rank order.
func TestZZCallOrderReviewOrderRefusalMatchesRank(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, map[string]string{
		"keep.go": "package k\n\nfunc Keep() int { return 1 }\n",
	}); err != nil {
		t.Fatal(err)
	}
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "keep.go", Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	r := &orderRig{foldRig: foldRig{t: t, l: l, w: l.W, s: newSurface(t, l.W)}, root: root, ctl: NewControl(l.W, wire.NewHub(nil))}
	r.s.settle()

	// Added Go file with callee above caller: rank puts Sub (3-4) before Top (5);
	// ByCalls puts Top (5) before Sub (3-4).
	addGo := "package q\n\nfunc Sub() int { return 1 }\n\nfunc Top() int { return Sub() }\n"
	if err := os.WriteFile(filepath.Join(root, "q.go"), []byte(addGo), 0o644); err != nil {
		t.Fatal(err)
	}
	r.w.Run(r.s.h, CmdReviewPane)
	r.reload()

	_, errDefault := r.order("base:q.go:1\n")
	if errDefault == nil {
		t.Fatal("premise: base:q.go:1 on an added file should be refused")
	}

	loads := r.w.rv.loads
	r.w.Run(r.s.h, CmdOrderByCalls)
	r.s.until("calls load", func() bool {
		return r.w.rv.loads > loads && !r.w.Busy() && r.w.rv.order != nil && r.w.rv.order.doc == r.w.rv.shown
	})

	_, errCalls := r.order("base:q.go:1\n")
	if errCalls == nil || errCalls.Error() != errDefault.Error() {
		t.Fatalf("kgz review order refusal changed under call layout:\ndefault: %v\ncalls:   %v", errDefault, errCalls)
	}
}

// BIG (order-places-reads-layout): alt-F6 with an agent order must be unchanged
// in both layouts. Because newOrderIndex iterates doc.Items instead of
// doc.Ranked(), deriveWalk builds p.items for a stop spanning multiple items of
// one file in layout order. When those items are folded, alt-F6 (landPlace)
// lands on shown[0], which is a different item in the calls layout than in the
// default layout.
func TestZZCallOrderReviewAgentOrderFoldedStopLanding(t *testing.T) {
	files := func(v int) map[string]string {
		return map[string]string{
			"p/p.go": fmt.Sprintf("package p\n\nfunc Callee() int { return %d }\n\nfunc Caller() int { return Callee() + %d }\n", v, v),
		}
	}
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, files(1)); err != nil {
		t.Fatal(err)
	}
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "p/p.go", Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	r := &orderRig{foldRig: foldRig{t: t, l: l, w: l.W, s: newSurface(t, l.W)}, root: root, ctl: NewControl(l.W, wire.NewHub(nil))}
	r.s.settle()
	for p, data := range files(2) {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(p)), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	r.w.Run(r.s.h, CmdReviewPane)
	r.reload()

	r.w.setFolds(true, r.w.rv.shown.Items[0].Content, r.w.rv.shown.Items[1].Content)
	r.frames()
	if _, err := r.order("p/p.go:3-5\n"); err != nil {
		t.Fatal(err)
	}
	r.w.Run(r.s.h, CmdCallNext)
	r.frames()
	defIt, ok := r.w.rv.shown.Item(r.w.rv.code.lastFold)
	if !ok {
		t.Fatal("premise: default alt-F6 did not land on a folded item head")
	}
	defDecls := strings.Join(defIt.Decls, "+")

	loads := r.w.rv.loads
	r.w.Run(r.s.h, CmdOrderByCalls)
	r.s.until("calls load", func() bool {
		return r.w.rv.loads > loads && !r.w.Busy() && r.w.rv.order != nil && r.w.rv.order.doc == r.w.rv.shown &&
			(r.w.rv.agent == nil || r.w.rv.agentWalk != nil && r.w.rv.agentWalk.co == r.w.rv.order)
	})
	r.frames()
	if _, err := r.order("p/p.go:3-5\n"); err != nil {
		t.Fatal(err)
	}
	r.w.Run(r.s.h, CmdCallNext)
	r.frames()
	callsIt, ok := r.w.rv.shown.Item(r.w.rv.code.lastFold)
	if !ok {
		t.Fatal("calls alt-F6 did not land on a folded item head")
	}
	callsDecls := strings.Join(callsIt.Decls, "+")

	if callsDecls != defDecls {
		t.Fatalf("alt-F6 on folded multi-item stop landed on %q in calls layout, want %q (default layout)", callsDecls, defDecls)
	}
}
