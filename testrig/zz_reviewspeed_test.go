package testrig

// Review speed (2026-12-02, measurement only): how long the review pane
// takes to open, to scroll, to show an edit and to step, headless (the text
// surface; no window, no Gio shaping or GPU). Skipped unless
// KAAGAZ_REVIEW_SPEED names a change set; scripts/review-speed sets it up
// and repeats it.
//
//	KAAGAZ_REVIEW_SPEED=a  the tree at KAAGAZ_REVIEW_ROOT (a repository whose
//	                       HEAD is the base, its working tree the change)
//	KAAGAZ_REVIEW_SPEED=b  synthetic: 1,000 Go files, 5 changed funcs each
//	KAAGAZ_REVIEW_SPEED=c  one 8,000-line generated Go file changed throughout
//
// KAAGAZ_REVIEW_PROF=DIR writes a CPU profile per phase there. One JSON
// line of results is printed, prefixed "REVIEWSPEED ".
//
// A frame's CPU is the UI thread's (CLOCK_THREAD_CPUTIME_ID: the test
// goroutine is locked to its thread and builds every frame); a load's is
// the process's (getrusage), background workers included.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"golang.org/x/sys/unix"
)

const rsCols, rsRows = 200, 60

// rsCPU is the process's CPU time (all threads), read around loads and
// typed keys; a frame's own CPU is the UI thread's (rsUI).
func rsCPU() time.Duration {
	var ru syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &ru)
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}

// rsUI is the CPU time of the calling thread: the test goroutine is locked
// to its thread and builds every frame, as the UI goroutine does.
func rsUI() time.Duration {
	var ts unix.Timespec
	_ = unix.ClockGettime(unix.CLOCK_THREAD_CPUTIME_ID, &ts)
	return time.Duration(ts.Nano())
}

type rsDist struct {
	N                    int
	MedMs, P95Ms, MaxMs  float64 // CPU per frame
	WallMedMs, WallMaxMs float64
	Over8, Over16        int // frames over 8 / 16 ms of CPU
}

func rsSummar(cpu, wall []time.Duration) rsDist {
	if len(cpu) == 0 {
		return rsDist{}
	}
	ms := func(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
	c, w := slices.Clone(cpu), slices.Clone(wall)
	slices.Sort(c)
	slices.Sort(w)
	d := rsDist{N: len(c), MedMs: ms(c[len(c)/2]), P95Ms: ms(c[len(c)*95/100]), MaxMs: ms(c[len(c)-1]), WallMedMs: ms(w[len(w)/2]), WallMaxMs: ms(w[len(w)-1])}
	for _, x := range c {
		if x > 8*time.Millisecond {
			d.Over8++
		}
		if x > 16*time.Millisecond {
			d.Over16++
		}
	}
	return d
}

type rsResult struct {
	Set                   string
	Items, Files          int
	FirstRowsMs           float64 // key to the first frame that shows a row of the change
	LoadMs, LoadCPUMs     float64 // key to idle with the review shown
	KeyFrameMs            float64 // the first frame, from the window's open
	ReloadKeyMs           float64 // ctrl-alt-L: its own frame
	ReloadMs, ReloadCPUMs float64 // ctrl-alt-L to the reload landed
	ScrollFrames          int
	Scroll, Scroll200     rsDist
	EditKey               rsDist  // a typed character in a live excerpt: key + frame
	EditProc              rsDist  // the same, the process's CPU (background work it starts included)
	EditFrames            int     // frames until the frame shows it
	SaveReloadMs          float64 // save to the whole review verified (idle)
	SaveReloadCPUMs       float64
	SaveRowsMs            float64 // save to the first load landed: the saved file's rows current
	CallNext, ItemNext    rsDist
	Comments              int
	Batches               int    // sealed batches of 4 of those comments
	ScrollSealed          rsDist // scroll with them sealed
	Notes                 []string
}

func TestZZReviewSpeed(t *testing.T) {
	set := os.Getenv("KAAGAZ_REVIEW_SPEED")
	if set == "" {
		t.Skip("KAAGAZ_REVIEW_SPEED not set (scripts/review-speed)")
	}
	runtime.LockOSThread() // rsUI: frames are built on this one thread
	defer runtime.UnlockOSThread()
	o := Options{WaitFor: 5 * time.Minute}
	sc := &Scenario{Path: "review-speed", Sections: map[string]string{}}
	var write func(root string) error // the change, written over the base
	var needle string                 // text of a changed line to type before
	var rowMark string                // text only a row of the change shows
	switch set {
	case "a":
		o.Root = os.Getenv("KAAGAZ_REVIEW_ROOT") // the tip checked out
		if o.Root == "" {
			t.Fatal("KAAGAZ_REVIEW_ROOT not set")
		}
		needle, rowMark = os.Getenv("KAAGAZ_REVIEW_NEEDLE"), os.Getenv("KAAGAZ_REVIEW_ROWMARK")
	case "b":
		for i := range 1000 {
			name := fmt.Sprintf("gen/d%02d/f%04d.go", i/100, i)
			sc.Sections[name] = rsGoFile(i, -1)
			sc.Order = append(sc.Order, name)
		}
		write = func(root string) error {
			for i := range 1000 {
				p := filepath.Join(root, fmt.Sprintf("gen/d%02d/f%04d.go", i/100, i))
				if err := os.WriteFile(p, []byte(rsGoFile(i, 1)), 0o644); err != nil {
					return err
				}
			}
			return nil
		}
		needle, rowMark = "y := x + 1000 + 1", "f0000.go"
	case "c":
		sc.Sections["gen/big.pb.go"] = rsGenerated(false)
		sc.Order = append(sc.Order, "gen/big.pb.go")
		write = func(root string) error {
			return os.WriteFile(filepath.Join(root, "gen/big.pb.go"), []byte(rsGenerated(true)), 0o644)
		}
		needle, rowMark = "x := 400 + 7", "big.pb.go"
	default:
		t.Fatalf("KAAGAZ_REVIEW_SPEED=%q: a, b or c", set)
	}
	r := &run{t: t, sc: sc, o: o, dir: t.TempDir(), cols: rsCols, rows: rsRows, clock: time.Now(), gate: newReadGate()}
	defer r.close()
	do := func(s string) {
		t.Helper()
		words, err := split(s)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.do(Line{N: 1, Raw: s, Words: words}); err != nil {
			t.Fatalf("%s: %v\n%s", s, err, r.dump())
		}
	}
	res := rsResult{Set: set}
	note := func(f string, a ...any) { res.Notes = append(res.Notes, fmt.Sprintf(f, a...)) }
	prof := os.Getenv("KAAGAZ_REVIEW_PROF")
	startProf := func(name string) func() {
		if prof == "" {
			return func() {}
		}
		f, err := os.Create(filepath.Join(prof, set+"-"+name+".pprof"))
		if err != nil {
			t.Fatal(err)
		}
		if err := pprof.StartCPUProfile(f); err != nil {
			t.Fatal(err)
		}
		return func() { pprof.StopCPUProfile(); f.Close() }
	}

	// The tree: (a) as given, base KAAGAZ_REVIEW_BASE; (b), (c) a scratch
	// repository of the sections, its commit the base, then the change
	// written. The loop opens with that base (cmd/dt -base): the review
	// tab is shown beside the file from the first frame.
	base := os.Getenv("KAAGAZ_REVIEW_BASE")
	open := "go.mod"
	if set != "a" {
		sc.Sections["README.md"] = "speed\n"
		sc.Order = append(sc.Order, "README.md")
		files, err := r.files(r.root())
		if err != nil {
			t.Fatal(err)
		}
		if base, err = ui.NewScratchWorkspace(r.root(), files); err != nil {
			t.Fatal(err)
		}
		if err := write(r.root()); err != nil {
			t.Fatal(err)
		}
		open = "README.md"
	}
	dbg := os.Getenv("KAAGAZ_REVIEW_DEBUG") != ""
	ms := func(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
	rowsShown := func() bool {
		d := r.sf.Dump()
		ok := strings.Contains(d, rowMark) && strings.Contains(d, "+") // a file head's +N -M
		if ok && dbg {
			fmt.Printf("FIRST ROWS\n%s\n", d)
		}
		return ok
	}
	// frames as a window would draw them: when asked, else every 8 ms
	pace := func(cond func() bool, limit time.Duration) (frames int, ok bool) {
		end := time.Now().Add(limit)
		last := time.Now()
		for time.Now().Before(end) {
			if r.sf.Dirty() || time.Since(last) >= 8*time.Millisecond {
				r.sf.Frame(r.now())
				last = time.Now()
				frames++
				if cond() {
					return frames, true
				}
				continue
			}
			time.Sleep(200 * time.Microsecond)
		}
		return frames, false
	}

	// 1. Open: the window opening on the change, to the first rows of it
	// painted, and to the load complete; then a reload (ctrl-alt-L).
	runtime.GC()
	stop := startProf("open")
	c0, t0 := rsCPU(), time.Now()
	l, err := ui.OpenLoop(ui.LoopOptions{Root: r.root(), Base: base, StateDir: filepath.Join(r.dir, "state"), Open: open, Font: Font,
		ManualAgent: true, SolidCaret: true}) // the plain local store: with a base, the review needs files on disk
	if err != nil {
		t.Fatal(err)
	}
	r.loop, r.lastOpen = l, open
	r.ed, r.doc = l.W.FileEditor(), l.W.Document()
	r.sf = textsurface.New(l.W, textsurface.Options{Cols: rsCols, Rows: rsRows, CellW: cellW, CellH: cellH, Palette: Palette()})
	l.W.Run(r.sf, ui.CmdShowGenerated) // hidden at first since hide-sections: c is one generated file
	r.sf.Frame(r.now())
	res.KeyFrameMs = ms(time.Since(t0))
	w := l.W
	if rowsShown() {
		res.FirstRowsMs = res.KeyFrameMs
	} else if _, ok := pace(rowsShown, 2*time.Minute); ok {
		res.FirstRowsMs = ms(time.Since(t0))
	} else {
		note("no rows within 2 min")
		if dbg {
			fmt.Printf("NO ROWS loads %d busy %v\n%s\n", w.ReviewLoads(), r.loop.Busy(), r.sf.Dump())
		}
	}
	if _, ok := pace(func() bool { return w.ReviewLoads() > 0 && !r.loop.Busy() }, 5*time.Minute); !ok {
		t.Fatalf("review never loaded\n%s", r.dump())
	}
	res.LoadMs, res.LoadCPUMs = ms(time.Since(t0)), ms(rsCPU()-c0)
	stop()
	if dbg {
		fmt.Printf("LOADED\n%s\n", r.sf.Dump())
	}
	do("wait idle")
	{
		st, _ := parseChord("cmd-alt-R") // the review gets the keys
		r.sf.Send(st, port.KeyRelease{Key: st.Key, Rune: st.Rune})
		r.sf.Frame(r.now())
		do("wait idle")
		stop := startProf("reload")
		loads := w.ReviewLoads()
		rl, _ := parseChord("ctrl-alt-l")
		c0, t0 := rsCPU(), time.Now()
		r.sf.Send(rl, port.KeyRelease{Key: rl.Key, Rune: rl.Rune})
		r.sf.Frame(r.now())
		res.ReloadKeyMs = ms(time.Since(t0))
		if _, ok := pace(func() bool { return w.ReviewLoads() > loads && !r.loop.Busy() }, 5*time.Minute); !ok {
			note("reload never landed")
		}
		res.ReloadMs, res.ReloadCPUMs = ms(time.Since(t0)), ms(rsCPU()-c0)
		stop()
	}
	st, _ := parseChord("cmd-alt-R")
	do("wait idle")
	items := w.ReviewItems()
	res.Items = len(items)
	files := map[string]bool{}
	for _, it := range items {
		files[it.Path] = true
	}
	res.Files = len(files)

	// 2. Scroll the whole review, 5 rows a step (a steady trackpad), one frame a step.
	scroll := func(name string) (rsDist, int) {
		do("wait idle")
		pos := port.Point{X: float32(rsCols * 3 / 4 * cellW), Y: float32(rsRows / 2 * cellH)} // the review, the right pane
		r.sf.Send(port.ScrollEvent{Pos: pos, Delta: port.Point{Y: -1e9}})                     // to the top
		r.sf.Frame(r.now())
		do("wait idle")
		runtime.GC()
		stop := startProf(name)
		defer stop()
		var cpu, wall []time.Duration
		prev, same := "", 0
		// A profiled run reads no clock and dumps one frame in 20: macOS
		// credits the profiler's samples to syscalls, so the timed loop's
		// clock reads took most of them.
		for n := 1; n < 200000; n++ {
			if prof != "" {
				r.sf.Send(port.ScrollEvent{Pos: pos, Delta: port.Point{Y: 5 * cellH}})
				r.sf.Frame(r.now())
				if n%20 != 0 {
					continue
				}
			} else {
				c, t1 := rsUI(), time.Now()
				r.sf.Send(port.ScrollEvent{Pos: pos, Delta: port.Point{Y: 5 * cellH}})
				r.sf.Frame(r.now())
				wall = append(wall, time.Since(t1))
				cpu = append(cpu, rsUI()-c)
			}
			d := r.sf.Dump()
			if d == prev {
				if same++; same >= 3 {
					break
				}
			} else {
				same = 0
			}
			prev = d
		}
		return rsSummar(cpu, wall), len(cpu)
	}
	res.Scroll, res.ScrollFrames = scroll("scroll")

	// 4. Step: alt-F6 (call order) and the next item, key to frame painted.
	step := func(name, chord string, n int) rsDist {
		top, _ := parseChord("cmd-up")
		r.sf.Send(top)
		r.sf.Frame(r.now())
		do("wait idle")
		stop := startProf(name)
		defer stop()
		st, err := parseChord(chord)
		if err != nil {
			t.Fatal(err)
		}
		var cpu, wall []time.Duration
		for range n {
			c, t1 := rsUI(), time.Now()
			r.sf.Send(st)
			r.sf.Send(port.KeyRelease{Key: st.Key, Rune: st.Rune})
			r.sf.Frame(r.now())
			wall = append(wall, time.Since(t1))
			cpu = append(cpu, rsUI()-c)
			r.settled() // reads the step started land before the next press
		}
		return rsSummar(cpu, wall)
	}
	res.CallNext = step("callnext", "alt-F6", 40)
	res.ItemNext = step("itemnext", "ctrl-alt-shift-down", 40)

	// 3. Edit: one typed character in a live excerpt of the review, to the
	// frame that shows it; then the save, to the reload landed.
	if needle != "" {
		do("wait idle")
		if err := w.CodeGoTo(r.sf, needle); err != nil {
			note("edit: code-goto %q: %v", needle, err)
		} else {
			r.sf.Frame(r.now())
			do("wait idle")
			stop := startProf("edit")
			var cpu, wall, proc []time.Duration
			keys := 20
			if prof != "" {
				keys = 60 // more samples to profile; a longer line leaves the pane
			}
			for i := range keys {
				ch := 'A' + rune(i%26)
				c, pc, t1 := rsUI(), rsCPU(), time.Now()
				r.sf.Type(string(ch))
				r.sf.Frame(r.now())
				r.sf.Send(port.KeyRelease{Key: port.KeyRune, Rune: ch})
				wall = append(wall, time.Since(t1))
				cpu = append(cpu, rsUI()-c)
				proc = append(proc, rsCPU()-pc)
				want := string(ch) + needle[:4]
				n, ok := 1, strings.Contains(r.sf.Dump(), want)
				if !ok {
					k, ok2 := pace(func() bool { return strings.Contains(r.sf.Dump(), want) }, 10*time.Second)
					n += k
					if !ok2 {
						note("edit: %q never shown", want)
					}
				}
				res.EditFrames = max(res.EditFrames, n)
			}
			stop()
			res.EditKey = rsSummar(cpu, wall)
			res.EditProc = rsSummar(proc, wall)
			// remove what was typed, save, and time the reload
			bs, _ := parseChord("backspace")
			for range keys {
				r.sf.Send(bs)
			}
			r.sf.Frame(r.now())
			do("type \"Z\"")
			stop = startProf("save")
			sv, _ := parseChord("cmd-s")
			loads := w.ReviewLoads()
			c, t1 := rsCPU(), time.Now()
			r.sf.Send(sv)
			r.sf.Frame(r.now())
			if _, ok := pace(func() bool { return w.ReviewLoads() > loads }, 5*time.Minute); ok {
				res.SaveRowsMs = ms(time.Since(t1))
			} else {
				note("save: no load landed")
			}
			if _, ok := pace(func() bool { return !r.loop.Busy() }, 5*time.Minute); !ok {
				note("save: never idle")
			}
			res.SaveReloadMs, res.SaveReloadCPUMs = ms(time.Since(t1)), ms(rsCPU()-c)
			stop()
		}
	}

	// 2b. 200 comments on lines of the reviewed files, then scroll again.
	var paths []string
	for p := range files {
		if fi, err := os.Stat(filepath.Join(r.root(), p)); err == nil && !fi.IsDir() && strings.HasSuffix(p, ".go") {
			paths = append(paths, p)
		}
	}
	slices.Sort(paths)
	if len(paths) > 0 {
		for i := range 200 {
			p := paths[i%len(paths)]
			line := 1 + (i/len(paths))*3
			if err := r.control([]string{"comment", fmt.Sprintf("%s:%d", p, line), fmt.Sprintf("speed note %d", i)}); err != nil {
				note("comment %d on %s:%d: %v", i, p, line, err)
				break
			}
			res.Comments++
		}
		r.sf.Send(st) // the review again
		r.sf.Send(port.KeyRelease{Key: st.Key, Rune: st.Rune})
		r.sf.Frame(r.now())
		res.Scroll200, _ = scroll("scroll200")

		// 2c. the same comments sealed in 50 batches of 4 (the audit's #1:
		// Book.Batches deep-copied per frame), then scroll again
		var ids []comments.ID
		for _, p := range paths {
			for _, v := range r.loop.Book.List(p) {
				if v.State == comments.Open {
					ids = append(ids, v.ID)
				}
			}
		}
		for len(ids) > 0 && res.Batches < 50 {
			k := min(4, len(ids))
			except := map[comments.ID]bool{}
			for _, id := range ids[k:] {
				except[id] = true
			}
			if _, err := r.loop.Book.Seal(comments.SealOptions{Note: "speed batch", Except: except}); err != nil {
				note("seal: %v", err)
				break
			}
			ids = ids[k:]
			res.Batches++
		}
		r.sf.Frame(r.now())
		res.ScrollSealed, _ = scroll("scrollsealed")
	}

	out, _ := json.Marshal(res)
	fmt.Printf("REVIEWSPEED %s\n", out)
}

// rsGoFile is file i of the synthetic set: 20 funcs; with d >= 0, funcs 1,
// 5, 9, 13 and 17 changed (one item each).
func rsGoFile(i, d int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "package d%02d\n\n", i/100)
	for k := range 20 {
		extra := ""
		if d >= 0 && k%4 == 1 {
			extra = fmt.Sprintf(" + %d", d)
		}
		fmt.Fprintf(&b, "// F%04d_%02d adds.\nfunc F%04d_%02d(x int) int {\n\ty := x + %d%s\n\treturn y\n}\n\n", i, k, i, k, k*1000+i, extra)
	}
	return b.String()
}

// rsGenerated is an 8,000-line generated Go file of 800 ten-line funcs;
// changed, one line of every func differs (800 one-line hunks through the
// whole file).
func rsGenerated(changed bool) string {
	var b strings.Builder
	b.WriteString("// Code generated by protoc-gen-go. DO NOT EDIT.\n\npackage gen\n\ntype M struct{}\n\n")
	for i := range 799 {
		v := fmt.Sprintf("%d", i)
		if changed {
			v += " + 7"
		}
		fmt.Fprintf(&b, "func Get%04d(m *M) int {\n\tif m == nil {\n\t\treturn 0\n\t}\n\tx := %s\n\ty := x * 2\n\t_ = y\n\treturn x\n}\n\n", i, v)
	}
	return b.String()
}
