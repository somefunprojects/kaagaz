package ui

// The owner, 2026-12-02: "send png/binary to orbit as well". In the pane a
// binary file is in the last section, its item one row of facts with no
// copy of its bytes and no name=value line; the call order (alt-F6) does not
// stop on it.

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

func TestBinaryOrbitPaneRowAndCallOrder(t *testing.T) {
	png := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0, 1, 2, 0xff, 0xfe, 7}, 400)...) // 2408 bytes
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	base := callFiles(1, false)
	base["img/logo.png"] = string(png)
	if _, err := NewScratchWorkspace(root, base); err != nil {
		t.Fatal(err)
	}
	r := &callRig{root: root}
	o := LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "cmd/main.go", Font: testFont(), ManualAgent: true, Strict: true}
	l, err := OpenLoop(o)
	if err != nil {
		t.Fatal(err)
	}
	r.foldRig = foldRig{t: t, l: l, o: o, w: l.W, s: newSurface(t, l.W)}
	t.Cleanup(func() { r.l.Close() })
	r.s.settle()
	r.write(callFiles(2, false))
	if err := os.WriteFile(filepath.Join(root, "img/logo.png"), append(png, 9, 9), 0o644); err != nil {
		t.Fatal(err)
	}
	r.w.Run(r.s.h, CmdReviewPane)
	r.w.Run(r.s.h, CmdShowBinary) // the binary row: the section shown (hidden by default)
	r.w.Run(r.s.h, CmdReviewReload)
	r.s.until("a review of 5 items, 4 in call order", func() bool {
		return !r.w.Busy() && len(r.w.ReviewItems()) == 5 && r.w.rv.order != nil && len(r.w.rv.order.keys) == 4
	})
	r.w.setFocus(r.s.h, paneRight)
	full := r.s.size
	r.s.size.Y = 9000
	r.frames()
	r.s.size = full
	r.frames()

	snap := r.w.ReviewComposite()
	var img *reviewdoc.Item
	for _, it := range snap.Doc.Items {
		if it.NewPath == "img/logo.png" {
			img = it
		}
	}
	if img == nil || img.Section() != reviewdoc.SectionBinary || snap.Doc.Items[len(snap.Doc.Items)-1] != img {
		t.Fatalf("premise: the png is the last item, in the binary section: %v", img)
	}
	heads := r81Heads(snap, img)
	want := "modified · binary · 2408 B → 2410 B · bytes not shown"
	if !slices.ContainsFunc(heads, func(h string) bool { return strings.HasPrefix(h, want) }) {
		t.Errorf("the png's head %q, want it to say %q", heads, want)
	}
	for _, h := range heads {
		for _, bad := range []string{"whole file", "oldblob", "content=", "mode=", "hidden or unusual characters", "@@"} {
			if strings.Contains(h, bad) {
				t.Errorf("the png's rows say %q: %q", bad, h)
			}
		}
	}
	if !slices.ContainsFunc(heads, func(h string) bool { return strings.HasPrefix(h, "tags: binary") }) {
		t.Errorf("the tags row is gone (piece 2 changes it, not this): %q", heads)
	}
	for i := range snap.Len() {
		if x := snap.Item(i); x.Kind == view.TextWindow {
			if of := snap.ItemOf(x.ID); of != nil && of.Content == img.Content {
				t.Errorf("the png has a text window (its bytes copied)")
			}
		}
	}
	// the section row
	var secs []string
	for i := range snap.Len() {
		if x := snap.Item(i); x.Head != nil && x.Head.Kind == view.HeadLane {
			secs = append(secs, headWords(x.Head))
		}
	}
	if len(secs) == 0 || !strings.HasPrefix(secs[len(secs)-1], "Binary") {
		t.Errorf("section rows %q: the last is not Binary", secs)
	}

	// alt-F6 walks the four Go items and stops: never on the png
	r.wantSteps(CmdCallNext,
		"func main | call order 1/4",
		"func Handle | call order 2/4",
		"func helper | call order 3/4",
		"func Zed | call order 4/4",
		"func Zed | No more items in call order",
	)
	for _, c := range r.w.rv.order.seq {
		if c == img.Content {
			t.Errorf("the call order holds the png")
		}
	}
}
