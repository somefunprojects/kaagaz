package view

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// TestZZRevMdTabR2LoadingItemDoesNotParseMarkdown tests that while a review
// item reports Loading == true (painting only "loading…" and skipping
// ed.Frame), gridBoxes checks e.grid.hold before calling e.gridTabAt(-1) so
// rapid scrolling across loading Markdown files does not parse their full
// Markdown documents on the UI thread.
func TestZZRevMdTabR2LoadingItemDoesNotParseMarkdown(t *testing.T) {
	var b strings.Builder
	b.WriteString("# Big doc\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n")
	for k := range 500 {
		fmt.Fprintf(&b, "paragraph line %04d\n", k)
	}
	d := NewDocument(b.String(), buffer.Options{})
	d.Path = "big.md"

	it := Item{ID: 10, Kind: TextWindow, EstLines: 506, Text: &TextItem{Doc: d, Path: "big.md",
		Window:  func(*buffer.Snapshot) (Window, bool) { return Window{First: 0, Last: 505}, true },
		Loading: func(*buffer.Snapshot, int, int) bool { return true },
	}}
	src := &listSrc{snap: &listSnap{items: []Item{it}}}
	l := NewList(src, port.FontSpec{Family: "mono", Size: 12})
	l.Tables, l.Wrap = true, true
	t.Cleanup(l.Close)

	h := &nopHost{}
	l.Frame(h, port.FrameInfo{Now: time.Unix(1000, 0), Size: port.Point{X: 600, Y: 400}, Scale: 1}, &recCanvas{}, fakeShaper{W: 8})

	if n := d.md.Lines(); n != 0 {
		t.Fatalf("loading Markdown item parsed %d lines into Doc.md on the UI thread while painting only loading…", n)
	}
}
