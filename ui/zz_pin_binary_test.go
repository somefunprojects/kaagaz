package ui

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// The promise: section rows and binary items get no pin.
// In reviewcomp.Snapshot, binary items sit in segFile segments with headID
// and Card set, so scrolling onto a binary item pins its file header (and
// its item heading).
func TestZZPinBinaryItemGetsNoPin(t *testing.T) {
	png := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0, 1, 2, 0xff, 0xfe, 7}, 400)...)
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	base := callFiles(1, false)
	for i := range 20 {
		base[fmt.Sprintf("img/p%02d.png", i)] = string(append(bytes.Clone(png), byte(i)))
	}
	if _, err := NewScratchWorkspace(root, base); err != nil {
		t.Fatal(err)
	}
	o := LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "cmd/main.go", Font: testFont(), ManualAgent: true, Strict: true}
	l, err := OpenLoop(o)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	s := newSurface(t, l.W)
	s.settle()
	for i := range 20 {
		p := filepath.Join(root, fmt.Sprintf("img/p%02d.png", i))
		if err := os.WriteFile(p, append(png, byte(i), 9), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	l.W.Run(s.h, CmdReviewPane)
	l.W.Run(s.h, CmdShowBinary)
	l.W.Run(s.h, CmdReviewReload)
	s.until("binary items loaded", func() bool {
		return !l.W.Busy() && l.W.rv.shown != nil && len(ffItemsOf(l.W, "img/p00.png")) == 1
	})
	l.W.setFocus(s.h, paneRight)
	s.frame()
	s.frame()

	snap := l.W.ReviewComposite()
	bh := fileHeadID(t, l.W, "img/p00.png")
	bItem := ffItemsOf(l.W, "img/p00.png")[0]
	bi, ok := snap.Index(bItem)
	if !ok {
		t.Fatal("premise: no index for binary item")
	}
	if it := snap.ItemOf(bItem); it == nil || it.Section() != reviewdoc.SectionBinary {
		t.Fatalf("premise: item not in SectionBinary: %v", it)
	}
	if _, has := snap.PinHead(bi); has {
		t.Errorf("Snapshot.PinHead(%d) = true for binary item; binary items get no pin", bi)
	}

	list := l.W.ReviewList()
	list.ScrollToItem(bh)
	s.frame()
	// Scroll past the binary file's header onto its item row / tags row.
	list.Event(paneHost{s.h}, port.ScrollEvent{Delta: port.Point{Y: 36}})
	s.frame()
	s.frame()
	if id, r, ok := list.PinnedHead(); ok {
		t.Errorf("PinnedHead() = (%v, %v, true) over binary item; binary items get no pin", id, r)
	}
	if id, r, ok := list.PinnedCard(); ok {
		t.Errorf("PinnedCard() = (%v, %v, true) over binary item; binary items get no pin", id, r)
	}
}
