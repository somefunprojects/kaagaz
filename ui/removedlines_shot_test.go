package ui

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/giosurface"
	"github.com/somefunprojects/kaagaz/port"
)

// TestRemovedTriangleShot renders a headless PNG of a file tab showing one
// removed-lines block open (red rows + downward triangle) and one closed
// (small red right-pointing triangle), when KGZ_PIECE11_SHOT names the output path.
func TestRemovedTriangleShot(t *testing.T) {
	out := os.Getenv("KGZ_PIECE11_SHOT")
	if out == "" {
		t.Skip("KGZ_PIECE11_SHOT not set")
	}
	base := `package demo

import "fmt"

// Sum adds all numbers.
func Sum(xs []int) int {
	n := 0
	for _, x := range xs {
		n += x
	}
	return n
}

// LegacySum was the old version.
func LegacySum(xs []int) int {
	total := 0
	for i := range xs {
		total += xs[i]
	}
	return total
}

func Keep() string {
	return "keep"
}

// DeprecatedHelper is gone.
func DeprecatedHelper() {
	fmt.Println("old")
}

func Done() bool {
	return true
}
`
	now := `package demo

import "fmt"

// Sum adds all non-negative numbers.
func Sum(xs []int) int {
	n := 0
	for _, x := range xs {
		if x < 0 {
			continue
		}
		n += x
	}
	return n
}

func Keep() string {
	return "keep"
}

func Done() bool {
	fmt.Println("done")
	return true
}
`
	l := chgLoopBare(t, map[string]string{"demo.go": base}, map[string]string{"demo.go": now}, "demo.go")
	w := l.W
	o, err := giosurface.NewOffscreen(w, giosurface.OffscreenOptions{Width: 960, Height: 720, Scale: 2, SystemFonts: true})
	if err != nil {
		t.Skip("no offscreen surface:", err)
	}
	defer o.Release()

	nowT := time.Now()
	for end := nowT.Add(20 * time.Second); w.cur == nil || w.Busy() || chgMarked(w) == ""; {
		if time.Now().After(end) {
			t.Fatal("change marks did not settle")
		}
		o.Frame(nowT)
		time.Sleep(10 * time.Millisecond)
	}
	for range 3 {
		o.Frame(nowT)
	}

	// Open the first pure deletion (LegacySum, base lines 13..22), leave the
	// second pure deletion (DeprecatedHelper, base lines 26..31) closed as a red triangle.
	kOpen := remHunkKey(t, w, w.cur, 13, 22)
	pt, ok := remWinPoint(w, paneLeft, kOpen)
	if !ok {
		t.Fatal("first triangle hit point not found")
	}
	w.Event(nopHost{}, port.PointerEvent{Kind: port.PointerPress, Pos: pt, Clicks: 1})
	w.Event(nopHost{}, port.PointerEvent{Kind: port.PointerRelease, Pos: pt})
	for range 5 {
		o.Frame(nowT)
	}
	if !paintedBlockText(w.cur.ed, "func LegacySum") {
		t.Fatal("LegacySum removed block not painted in shot")
	}
	// Hover over the second (closed) triangle so the shot shows the closed triangle
	// and its "Show Removed Lines · 5" hover label alongside the open red block.
	kClosed := remHunkKey(t, w, w.cur, 26, 31)
	pt2, ok := remWinPoint(w, paneLeft, kClosed)
	if !ok {
		t.Fatal("second (closed) triangle not painted in shot viewport")
	}
	w.Event(nopHost{}, port.PointerEvent{Kind: port.PointerMove, Pos: pt2})
	for range 3 {
		o.Frame(nowT)
	}

	img, _, err := o.Render()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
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
	t.Logf("wrote %s (hover=%q)", out, w.removedHoverLabel())
}
