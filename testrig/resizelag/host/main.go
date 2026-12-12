//go:build darwin

// Command host measures how far the embedded editor's view trails the Fyne
// host's layout during a resize (testrig/resizelag; a
// measurement rig, not product code). macOS only; run in the guest:
//
//	KGZ_TRACE_RESIZE=/tmp/rl.trace ./host -mode split|edge|resize
//
// The window: an HSplit, a red raster on the left (its generator marks the
// host's paint), the editor's pane on the right. The app theme makes the
// window/editor canvas blue and the pane's own background green, so a
// strip of the host showing where the view should be is green in a grab.
// One pixel row across the window is grabbed from the window server as
// fast as it can go while a drag runs, and each grab is classified.
package main

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit -framework CoreGraphics
#include <stdint.h>
uint64_t rl_now_ns(void);
int rl_window_number(uintptr_t w);
double rl_fps(uintptr_t w);
double rl_scale(uintptr_t w);
void rl_content_rect(uintptr_t w, double *out);
void rl_window_rect(uintptr_t w, double *out);
void rl_front(uintptr_t w);
int rl_can_post(void);
int rl_can_grab(void);
int rl_sampler_start(int wid, double x, double y, double w, int npx, int max);
int rl_grab_once(int wid, double x, double y, double w, int npx, uint8_t *dst);
int rl_sampler_stop(void);
uint8_t *rl_sampler_buf(void);
void rl_sampler_free(void);
void rl_mouse(int kind, double x, double y);
void rl_cursor(double *out);
int rl_is_key(uintptr_t w);
int rl_front_app_is_us(void);
void rl_monitor(void);
void rl_observe_loop(void);
void rl_post_move(uintptr_t w, double x, double y);
void rl_wheel(uintptr_t w, double x, double y, int dy);
const char *rl_first_responder(uintptr_t w);
extern int rl_session_tap;
void rl_nsmouse(uintptr_t w, int kind, double x, double y);
void rl_counts(char *out, int n);
*/
import "C"

import (
	"flag"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
	"unsafe"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/somefunprojects/kaagaz/embed"
	fyneembed "github.com/somefunprojects/kaagaz/embed/fyne"
	"github.com/somefunprojects/kaagaz/internal/resizetrace"
)

type rlTheme struct{ fyne.Theme }

func (t rlTheme) Color(n fyne.ThemeColorName, v fyne.ThemeVariant) color.Color {
	switch n {
	case theme.ColorNameBackground:
		return color.NRGBA{0, 0, 255, 255}
	case theme.ColorNameInputBackground:
		return color.NRGBA{0, 255, 0, 255}
	case theme.ColorNameShadow, theme.ColorNameHover:
		return color.NRGBA{128, 128, 128, 255} // the split's divider, not red, green or blue
	}
	return t.Theme.Color(n, v)
}

var (
	nsev       = flag.Bool("nsevent", false, "post the drag's events into the app's queue (NSApp postEvent) instead of the window server's (CGEventPost)")
	tap        = flag.String("tap", "hid", "CGEventPost tap: hid or session")
	edgeIn     = flag.Float64("edgex", 1, "edge mode: the press's x from the window frame's right edge (positive: outside)")
	mode       = flag.String("mode", "split", "split (drag the splitter), edge (drag the window's right edge), resize (Fyne's Window.Resize at display rate)")
	steps      = flag.Int("steps", 40, "drag steps each way")
	dpt        = flag.Float64("step", 4, "points per step")
	rightFirst = flag.Bool("rightfirst", false, "split mode: drag right first, then left")
)

func main() {
	flag.Parse()
	if *tap == "session" {
		C.rl_session_tap = 1
	}
	runtime.LockOSThread()
	dir, _ := os.MkdirTemp("", "rl")
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "a.go")
	os.WriteFile(file, []byte("package a\n\nfunc A() {}\n"), 0o644)

	a := app.NewWithID("dev.kaagaz.resizelag")
	a.Settings().SetTheme(rlTheme{theme.DefaultTheme()})
	w := a.NewWindow("resizelag")
	pane, err := fyneembed.New(w, embed.Options{Root: dir}, fyneembed.Options{})
	if err != nil {
		fmt.Println("FAIL pane:", err)
		_ = os.RemoveAll(dir)
		os.Exit(1)
	}
	var left fyne.CanvasObject = canvas.NewRaster(func(wd, ht int) image.Image {
		resizetrace.Mark("host_paint", float64(wd), float64(ht))
		return image.NewUniform(color.NRGBA{255, 0, 0, 255})
	})
	var scroll *container.Scroll
	if *mode == "wheel" {
		box := container.NewVBox()
		for i := range 200 {
			box.Add(widget.NewLabel(fmt.Sprintf("host row %d", i)))
		}
		scroll = container.NewVScroll(box)
		left = scroll
	}
	split := container.NewHSplit(left, pane)
	split.SetOffset(0.4)
	w.SetContent(split)
	w.Resize(fyne.NewSize(720, 420))
	go func() {
		defer func() { fyne.Do(a.Quit) }()
		time.Sleep(1500 * time.Millisecond)
		fyne.DoAndWait(func() { _ = pane.Editor().Open(file, embed.Lines{}) })
		time.Sleep(2500 * time.Millisecond)
		if scroll != nil {
			runWheel(w, scroll)
			return
		}
		run(w, split)
	}()
	w.ShowAndRun()
}

//export rlGoMark
func rlGoMark(kind C.int) {
	if kind == 0 {
		resizetrace.Mark("turn_end")
	} else {
		resizetrace.Mark("commit_done")
	}
}

func nsWindow(w fyne.Window) (h uintptr) {
	fyne.DoAndWait(func() {
		w.(driver.NativeWindow).RunNative(func(ctx any) {
			if c, ok := ctx.(driver.MacWindowContext); ok {
				h = c.NSWindow
			}
		})
	})
	return h
}

func run(w fyne.Window, split *container.Split) {
	h := nsWindow(w)
	if h == 0 {
		fmt.Println("FAIL: no NSWindow")
		return
	}
	var cr, wr [4]C.double
	var fps, scale float64
	fyne.DoAndWait(func() {
		C.rl_monitor()
		C.rl_observe_loop()
		C.rl_front(C.uintptr_t(h))
	})
	time.Sleep(500 * time.Millisecond)
	fyne.DoAndWait(func() {
		C.rl_content_rect(C.uintptr_t(h), &cr[0])
		C.rl_window_rect(C.uintptr_t(h), &wr[0])
		fps = float64(C.rl_fps(C.uintptr_t(h)))
		scale = float64(C.rl_scale(C.uintptr_t(h)))
	})
	wid := int(C.rl_window_number(C.uintptr_t(h)))
	fmt.Printf("INFO mode=%s fps=%.0f scale=%.1f canPost=%d canGrab=%d content=%.0f,%.0f %.0fx%.0f window=%.0f,%.0f %.0fx%.0f\n",
		*mode, fps, scale, C.rl_can_post(), C.rl_can_grab(), cr[0], cr[1], cr[2], cr[3], wr[0], wr[1], wr[2], wr[3])
	if fps <= 0 {
		fps = 60
	}
	frameMs := 1000 / fps

	// The row: 70% down the content (past the file's three lines), the
	// whole width plus what an edge drag can add.
	grow := float64(*steps) * *dpt
	rowX, rowY, rowW := float64(cr[0]), float64(cr[1])+0.7*float64(cr[3]), float64(cr[2])+grow+4
	npx := int(math.Round(rowW * scale))
	rest := make([]byte, npx*4)
	if C.rl_grab_once(C.int(wid), C.double(rowX), C.double(rowY), C.double(rowW), C.int(npx), (*C.uint8_t)(unsafe.Pointer(&rest[0]))) != 1 {
		fmt.Println("FAIL: grab")
		return
	}
	cal := classify(rest)
	fmt.Printf("REST runs: %s\n", runsString(rest))
	fmt.Printf("REST %+v\n", cal)

	// The clocks: the trace's µs and the grab's ns.
	t0us := resizetrace.Now()
	t0ns := uint64(C.rl_now_ns())
	resizetrace.Mark("clock", float64(t0us), float64(t0ns/1000))

	const maxSamples = 4000
	if C.rl_sampler_start(C.int(wid), C.double(rowX), C.double(rowY), C.double(rowW), C.int(npx), maxSamples) != 0 {
		fmt.Println("FAIL: sampler")
		return
	}
	time.Sleep(200 * time.Millisecond)
	var dragStart uint64
	period := time.Duration(float64(time.Second) / fps)
	tick := func() { time.Sleep(period) }
	midY := float64(cr[1]) + 0.5*float64(cr[3])
	// A click in the red first: the window is key and the app frontmost,
	// as when a person reaches for the splitter.
	C.rl_mouse(3, C.double(float64(cr[0])+50), C.double(midY))
	tick()
	C.rl_mouse(0, C.double(float64(cr[0])+50), C.double(midY))
	tick()
	C.rl_mouse(2, C.double(float64(cr[0])+50), C.double(midY))
	time.Sleep(300 * time.Millisecond)
	var curs [2]C.double
	C.rl_cursor(&curs[0])
	var key, front C.int
	fyne.DoAndWait(func() { key, front = C.rl_is_key(C.uintptr_t(h)), C.rl_front_app_is_us() })
	fmt.Printf("INFO cursor %.0f,%.0f key=%d frontmost=%d\n", curs[0], curs[1], key, front)
	dragStart = uint64(C.rl_now_ns())
	mouse := func(k int, x, y float64) {
		if *nsev {
			C.rl_nsmouse(C.uintptr_t(h), C.int(k), C.double(x), C.double(y))
			return
		}
		C.rl_mouse(C.int(k), C.double(x), C.double(y))
	}
	switch *mode {
	case "split":
		var off float64
		fyne.DoAndWait(func() { off = float64(split.Leading.Size().Width + theme.Padding()/2) })
		x := float64(cr[0]) + off + 2
		mouse(3, x, midY)
		tick()
		mouse(0, x, midY)
		tick()
		d := -*dpt
		if *rightFirst {
			d = -d
		}
		for i := 0; i < *steps; i++ {
			x += d
			mouse(1, x, midY)
			tick()
		}
		for i := 0; i < 2**steps; i++ {
			x -= d
			mouse(1, x, midY)
			tick()
		}
		mouse(2, x, midY)
	case "edge":
		x := float64(wr[0]+wr[2]) + *edgeIn
		mouse(3, x, midY)
		tick()
		mouse(0, x, midY)
		tick()
		for i := 0; i < *steps; i++ {
			x += *dpt
			mouse(1, x, midY)
			tick()
		}
		for i := 0; i < *steps; i++ {
			x -= *dpt
			mouse(1, x, midY)
			tick()
		}
		mouse(2, x, midY)
	case "resize":
		var sz fyne.Size
		fyne.DoAndWait(func() { sz = w.Canvas().Size() })
		for i := 0; i < *steps; i++ {
			sz.Width += float32(*dpt)
			s := sz
			fyne.Do(func() { w.Resize(s) })
			tick()
		}
		for i := 0; i < *steps; i++ {
			sz.Width -= float32(*dpt)
			s := sz
			fyne.Do(func() { w.Resize(s) })
			tick()
		}
	}
	dragEnd := uint64(C.rl_now_ns())
	C.rl_cursor(&curs[0])
	var cb [200]C.char
	fyne.DoAndWait(func() { C.rl_counts(&cb[0], 200) })
	var offAfter float64
	fyne.DoAndWait(func() { offAfter = split.Offset })
	fmt.Printf("INFO cursor after drag %.0f,%.0f events %s split offset %.3f\n", curs[0], curs[1], C.GoString(&cb[0]), offAfter)
	time.Sleep(400 * time.Millisecond)
	n := int(C.rl_sampler_stop())
	buf := unsafe.Slice((*byte)(unsafe.Pointer(C.rl_sampler_buf())), n*(16+npx*4))
	resizetrace.Mark("drag", float64((dragStart-t0ns)/1000)+float64(t0us), float64((dragEnd-t0ns)/1000)+float64(t0us))

	// Each grab, classified against the rest row.
	type sample struct {
		t     float64 // ms from the drag's start (grab midpoint)
		dt    float64 // grab took, ms
		c     rowClass
		state string
	}
	var ss []sample
	var gaps []float64
	for i := 0; i < n; i++ {
		rec := buf[i*(16+npx*4):]
		a := *(*uint64)(unsafe.Pointer(&rec[0]))
		b := *(*uint64)(unsafe.Pointer(&rec[8]))
		row := rec[16 : 16+npx*4]
		c := classify(row)
		s := sample{t: (float64(a+b)/2 - float64(dragStart)) / 1e6, dt: float64(b-a) / 1e6, c: c}
		s.state = judge(cal, c)
		ss = append(ss, s)
		if i > 0 {
			gaps = append(gaps, s.t-ss[i-1].t)
		}
	}
	fmt.Printf("GRABS n=%d median interval %.1f ms (p95 %.1f), median grab %.1f ms\n", n, pct(gaps, 50), pct(gaps, 95), pct(func() (d []float64) {
		for _, s := range ss {
			d = append(d, s.dt)
		}
		return
	}(), 50))
	// Runs of disagreement during the drag (and the settle after it).
	dragMs := float64(dragEnd-dragStart) / 1e6
	var inDrag, badInDrag int
	var runs []float64
	var runKinds []string
	var cur float64 = -1
	var kind string
	for i, s := range ss {
		if s.t >= 0 && s.t <= dragMs {
			inDrag++
			if s.state != "ok" {
				badInDrag++
			}
		}
		if s.state != "ok" && cur < 0 {
			cur, kind = s.t, s.state
		}
		if s.state == "ok" && cur >= 0 {
			runs = append(runs, ss[i].t-cur)
			runKinds = append(runKinds, kind)
			cur = -1
		}
	}
	if cur >= 0 {
		runs = append(runs, ss[len(ss)-1].t-cur)
		runKinds = append(runKinds, kind+"(unended)")
	}
	fmt.Printf("DRAG %.0f ms, %d grabs in it, %d (%.0f%%) show the editor's edge off the host's\n", dragMs, inDrag, badInDrag, 100*float64(badInDrag)/math.Max(1, float64(inDrag)))
	if len(runs) > 0 {
		fmt.Printf("RUNS %d runs of disagreement; duration ms median %.1f p95 %.1f max %.1f (frames %.2f / %.2f / %.2f)\n",
			len(runs), pct(runs, 50), pct(runs, 95), pct(runs, 100), pct(runs, 50)/frameMs, pct(runs, 95)/frameMs, pct(runs, 100)/frameMs)
		for i := range runs {
			if i < 30 {
				fmt.Printf("  run %.1f ms %s\n", runs[i], runKinds[i])
			}
		}
	}
	var lines []string
	for _, s := range ss {
		lines = append(lines, fmt.Sprintf("%.1f %s red=%d div=%d green=%d blueAt=%d rgreen=%d edge=%d", s.t, s.state, s.c.redEnd, s.c.div, s.c.green, s.c.blueAt, s.c.rGreen, s.c.edge))
	}
	if p := os.Getenv("KGZ_RL_SAMPLES"); p != "" {
		os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o644)
	}
	C.rl_sampler_free()
	if err := resizetrace.Flush(); err != nil {
		fmt.Println("trace:", err)
	}
}

func pct(v []float64, p float64) float64 {
	if len(v) == 0 {
		return math.NaN()
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	i := int(math.Ceil(p/100*float64(len(s)))) - 1
	return s[max(0, min(i, len(s)-1))]
}

// ---------------------------------------------------------------- rows

func px(row []byte, i int) (r, g, b, a byte) { return row[i*4+2], row[i*4+1], row[i*4], row[i*4+3] }

func cls(row []byte, i int) byte {
	r, g, b, a := px(row, i)
	switch {
	case a < 128:
		return '.' // not the window
	case r > 150 && g < 90 && b < 90:
		return 'R'
	case g > 150 && r < 90 && b < 90:
		return 'G'
	case b > 150 && r < 90 && g < 90:
		return 'B'
	}
	return 'o'
}

func runsString(row []byte) string {
	n := len(row) / 4
	var b strings.Builder
	start := 0
	for i := 1; i <= n; i++ {
		if i == n || cls(row, i) != cls(row, start) {
			r, g, bb, _ := px(row, start)
			fmt.Fprintf(&b, "%c%d(%d,%d,%d) ", cls(row, start), i-start, r, g, bb)
			start = i
		}
	}
	return b.String()
}

// rowClass: from the left, the red run's end, the divider's width (not red,
// green or blue), then the green run, then where blue (the editor's
// canvas) starts; at the right, the window's edge (last pixel of it) and the
// green just inside it.
type rowClass struct {
	redEnd, div, green, blueAt int
	edge, rGreen               int
}

func classify(row []byte) rowClass {
	n := len(row) / 4
	var c rowClass
	i := 0
	for i < n && i < 12 && cls(row, i) != 'R' { // the window's own margin
		i++
	}
	for i < n && cls(row, i) == 'R' {
		i++
	}
	c.redEnd = i
	for i < n && cls(row, i) == 'o' {
		i++
	}
	c.div = i - c.redEnd
	j := i
	for i < n && cls(row, i) == 'G' {
		i++
	}
	c.green = i - j
	for i < n && cls(row, i) != 'B' {
		i++
	}
	c.blueAt = i
	e := n - 1
	for e > 0 && cls(row, e) == '.' {
		e--
	}
	c.edge = e
	k := e
	for k > 0 && cls(row, k) != 'G' && e-k < 6 { // skip the window border
		k--
	}
	for k > 0 && cls(row, k) == 'G' {
		k--
		c.rGreen++
	}
	return c
}

// judge says whether the editor's edges sit where the host's are, against
// the rest row: the divider (host) is followed by the same green margin as
// at rest, and no green shows at the right edge beyond rest's.
func judge(rest, c rowClass) string {
	var bad []string
	if c.div < rest.div-1 {
		bad = append(bad, "overlapL")
	}
	if c.green > rest.green+1 {
		bad = append(bad, "stripL")
	}
	if c.rGreen > rest.rGreen+1 {
		bad = append(bad, "stripR")
	}
	if len(bad) == 0 {
		return "ok"
	}
	return strings.Join(bad, "+")
}

// runWheel: the editor gets the keyboard (a click in it), then the pointer
// moves over the host's scroll and a wheel turns there. Does the host's
// scroll move? (notes/from-host-2026-11-26c.md)
func runWheel(w fyne.Window, scroll *container.Scroll) {
	h := nsWindow(w)
	var cr [4]C.double
	fyne.DoAndWait(func() {
		C.rl_front(C.uintptr_t(h))
	})
	time.Sleep(500 * time.Millisecond)
	fyne.DoAndWait(func() { C.rl_content_rect(C.uintptr_t(h), &cr[0]) })
	midY := float64(cr[1]) + 0.5*float64(cr[3])
	edX, hostX := float64(cr[0])+0.7*float64(cr[2]), float64(cr[0])+0.15*float64(cr[2])
	offset := func() (y float32) { fyne.DoAndWait(func() { y = scroll.Offset.Y }); return }
	responder := func() (s string) {
		fyne.DoAndWait(func() { s = C.GoString(C.rl_first_responder(C.uintptr_t(h))) })
		return
	}
	wheel := func(x float64) {
		fyne.DoAndWait(func() { C.rl_wheel(C.uintptr_t(h), C.double(x), C.double(midY), -3) })
		time.Sleep(300 * time.Millisecond)
	}
	// The host has the keyboard: the wheel over its scroll scrolls (control).
	C.rl_post_move(C.uintptr_t(h), C.double(hostX), C.double(midY))
	time.Sleep(300 * time.Millisecond)
	o0 := offset()
	wheel(hostX)
	o1 := offset()
	fmt.Printf("WHEEL first wheel, first responder %s: offset %.0f -> %.0f\n", responder(), o0, o1)
	// The editor takes the keyboard (a click in it).
	C.rl_nsmouse(C.uintptr_t(h), 3, C.double(edX), C.double(midY))
	time.Sleep(200 * time.Millisecond)
	C.rl_nsmouse(C.uintptr_t(h), 0, C.double(edX), C.double(midY))
	C.rl_nsmouse(C.uintptr_t(h), 2, C.double(edX), C.double(midY))
	time.Sleep(600 * time.Millisecond)
	// The pointer moves over the host's scroll; the wheel turns there.
	C.rl_post_move(C.uintptr_t(h), C.double(hostX), C.double(midY))
	time.Sleep(300 * time.Millisecond)
	o2 := offset()
	wheel(hostX)
	o3 := offset()
	fmt.Printf("WHEEL after a click in the editor, first responder %s: offset %.0f -> %.0f: %s\n", responder(), o2, o3, map[bool]string{true: "SCROLLS", false: "DOES NOT SCROLL"}[o3 != o2])
}
