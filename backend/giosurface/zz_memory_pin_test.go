package giosurface

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// Pins for view/DECISIONS.md "Memory, 2026-11-20". Both fail on the code of
// that day; see the note for the numbers and the suggested fixes.

func heapInuseMB() float64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return float64(m.HeapInuse) / (1 << 20)
}

// TestZZMemorySystemFontsFixedCost: a surface with system fonts, drawing a
// file with no emoji or CJK, must not hold more than 150 MB of Go heap and
// 250 MB resident. On 2026-11-20 it held 610 MB heap and 1,000 MB RSS, almost
// all of it the eagerly parsed fallback faces (Apple Color Emoji alone: two
// faces, each a 194 MB heap copy of the sbix table, plus the 183 MB mapping
// left resident after go-text copied out of it). It runs in a child process
// because the fallback faces are loaded once per process.
func TestZZMemorySystemFontsFixedCost(t *testing.T) {
	if os.Getenv("DT_MEM_CHILD") != "" {
		ed := view.NewEditor(view.NewDocument(strings.Repeat("func f() { return nil }\n", 1000), buffer.Options{}), port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14})
		o, err := NewOffscreen(ed, OffscreenOptions{Width: 1100, Height: 800, Scale: 2, SystemFonts: true})
		if err != nil {
			t.Skipf("no offscreen GPU target: %v", err)
		}
		defer o.Release()
		for range 10 {
			o.Frame(time.Now())
			if err := o.win.Frame(&o.ops); err != nil {
				t.Fatal(err)
			}
		}
		heap, rss := heapInuseMB(), rssMB(t)
		t.Logf("heap %.0f MB, rss %.0f MB", heap, rss)
		if raceEnabled {
			// The race detector's shadow memory is resident too (311 MB
			// against 106 MB without it, 2026-11-21) and the Go heap is
			// the same either way: only the heap bound holds under it.
			t.Logf("race detector on: rss %.0f MB not held to 250 MB; heap bound still applies", rss)
			rss = 0
		}
		if heap > 150 || rss > 250 {
			t.Errorf("system fonts cost heap %.0f MB (want <= 150), rss %.0f MB (want <= 250) for a file with no fallback glyphs", heap, rss)
		}
		return
	}
	if runtime.GOOS != "darwin" || testing.Short() {
		t.Skip("darwin fallback fonts; not in -short")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestZZMemorySystemFontsFixedCost$", "-test.v")
	cmd.Env = append(os.Environ(), "DT_MEM_CHILD=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Errorf("child: %v\n%s", err, out)
	} else if strings.Contains(string(out), "SKIP") {
		t.Skipf("child skipped:\n%s", out)
	} else {
		t.Logf("%s", out)
	}
}

// TestZZMemoryStatusLineChurn: a spinning editor's Go heap must stop growing
// once the view is warm. On 2026-11-20 it grew by about 40 MB over 1,500
// frames (12 -> 58 MB, flat after about 1,200), all of it in Gio's glyph
// path cache: the status bar's frame stats are a new string every frame, so
// each frame's run of glyphs is a new 1,000-entry LRU key holding a fresh
// outline path (renderer.Glyphs -> text.Shaper.Shape -> clip.Path).
func TestZZMemoryStatusLineChurn(t *testing.T) {
	if testing.Short() {
		t.Skip("not in -short")
	}
	src, err := os.ReadFile("../../view/editor.go")
	if err != nil {
		t.Fatal(err)
	}
	ed := view.NewEditor(view.NewDocument(string(src), buffer.Options{}), port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14})
	ed.Continuous = true
	o, err := NewOffscreen(ed, OffscreenOptions{Width: 1100, Height: 800, Scale: 2})
	if err != nil {
		t.Skipf("no offscreen GPU target: %v", err)
	}
	defer o.Release()
	frames := func(n int) {
		for range n {
			o.Frame(time.Now())
		}
	}
	frames(100)
	warm := heapInuseMB()
	frames(1400)
	grew := heapInuseMB() - warm
	t.Logf("heap after 100 frames %.1f MB, grew %.1f MB over the next 1,400", warm, grew)
	if grew > 8 {
		t.Errorf("heap grew %.1f MB over 1,400 identical frames (want <= 8): a per-frame string is caching new glyph paths", grew)
	}
}
