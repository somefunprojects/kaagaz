package ui

// Real-repository measurement of the review's cost to the UI thread
// (baseline for the review-catch-up work, 2026-11-26). It never runs in
// normal checks: it is skipped unless KAAGAZ_BIGREPO names a git working
// tree whose uncommitted changes (working tree against HEAD, as the embed
// host's pinned base sees them) are the review. scripts/bigrepo-bench runs
// it per fixture and collects the numbers.
//
// Everything the UI thread does in a host runs inside Workspace.Frame
// (poll, runJobs, the landed review, paint) or Workspace.Event; the test
// times those calls from outside, without a production hook. Each frame
// runs under a pprof label (frame=N, phase=...) so that a CPU profile
// (KAAGAZ_BIGREPO_CPU=file) attributes the slow frames to functions:
// focus on ui.(*Workspace).Frame to keep only the UI thread's samples
// (goroutines spawned inside a frame inherit its labels).
//
// Env:
//   KAAGAZ_BIGREPO       fixture root (required)
//   KAAGAZ_BIGREPO_OPEN  file (slash path under root) a host opens: "show me X"
//   KAAGAZ_BIGREPO_FIRST file the workspace starts on (default README.md)
//   KAAGAZ_BIGREPO_MODE  "review" (default) or "closed" (review tab closed before the first frame)
//   KAAGAZ_BIGREPO_OUT   JSON result file
//   KAAGAZ_BIGREPO_CPU   CPU profile file (1 kHz); KAAGAZ_BIGREPO_BLOCK block+mutex profile prefix
//   KAAGAZ_BIGREPO_WALL  1: sample the UI goroutine's stack every 2 ms while a
//                        frame or callback runs (wall time: syscalls, fsync and
//                        lock waits included; distorts timings, run it apart)

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

type bigFrame struct {
	N     int     `json:"n"`
	AtMS  float64 `json:"at_ms"` // since New
	MS    float64 `json:"ms"`
	Phase string  `json:"phase"`
	Note  string  `json:"note,omitempty"`
}

type bigResult struct {
	Fixture, Mode, Open string
	NewMS               float64 `json:"new_ms"`
	// review
	FirstRowsMS float64 `json:"first_rows_ms"` // New -> first frame painting review rows
	GitListMS   float64 `json:"git_list_ms"`   // New -> first frame with git's list up (0: never up)
	LoadedMS    float64 `json:"loaded_ms"`     // New -> !Busy for 3 frames after rows
	// `kgz review text` page 1 as the control channel makes it (control.go
	// Show AsText: reviewTextIn on the UI goroutine, reviewText off it),
	// asked at the first frame the loaded review is shown (Stage 2 L0)
	PageOneMS     float64  `json:"page1_ms"`      // New -> the text returned
	PageTextMS    float64  `json:"page1_text_ms"` // the reviewText call alone
	PageTextBytes int      `json:"page1_text_bytes"`
	LandingFrame  bigFrame `json:"landing_frame"` // the frame the loaded review was let in (rvRes taken)
	Items         int      `json:"items"`
	Loads         int      `json:"loads"`
	ReviewErr     string   `json:"review_err,omitempty"`
	SnapUpdates   int      `json:"snap_updates"` // frames after which the code view's snapshot was new (a reviewcomp.Update)
	SnapUpdateMax float64  `json:"snap_update_max_ms"`
	// "show me X"
	OpenCallMS  float64 `json:"open_call_ms"`  // the Open call itself (UI thread)
	OpenPaintMS float64 `json:"open_paint_ms"` // Open -> first frame painting X's lines
	OpenWhile   string  `json:"open_while"`    // review state when Open was issued
	// frames
	Frames      int        `json:"frames"`
	MaxMS       float64    `json:"max_ms"`
	Over16      int        `json:"over16"`
	Over50      int        `json:"over50"`
	Over100     int        `json:"over100"`
	Over1000    int        `json:"over1000"`
	Worst       []bigFrame `json:"worst"`
	ScrollMax   float64    `json:"scroll_max_ms"` // frames while scrolling the review (after rows, before loaded)
	ScrollMed   float64    `json:"scroll_med_ms"`
	ScrollN     int        `json:"scroll_n"`
	ScrollEvMax float64    `json:"scroll_event_max_ms"` // the Event call of a scroll
	// one mark (codeAction "mark", FileStore marks)
	MarkMS      float64 `json:"mark_ms"`
	MarkFrameMS float64 `json:"mark_frame_ms"`
	// MarkFrames: frames after the mark until one painted the item marked
	// (R103 Stage 0 part 3: 1); MarkBuild: the mark began a build of the
	// review
	MarkFrames int  `json:"mark_frames"`
	MarkBuild  bool `json:"mark_build"`
	// a reload while the review is in view (an agent's edit: reviewDirty),
	// scrolled meanwhile: ReloadWith holds the session lock off the UI thread
	ReloadMS     float64  `json:"reload_ms"`
	ReloadMaxMS  float64  `json:"reload_max_ms"`
	ReloadOver16 int      `json:"reload_over16"`
	ReloadLand   bigFrame `json:"reload_landing_frame"`
	// every UI-thread callback: the frames and the host's calls (Open,
	// scroll Event, mark codeAction)
	MaxCallbackMS   float64 `json:"max_callback_ms"`
	CallbacksOver50 int     `json:"callbacks_over50"`
	// memory
	PeakHeapInuseMB float64  `json:"peak_heap_inuse_mb"`
	PeakSysMB       float64  `json:"peak_sys_mb"`
	MaxRSSMB        float64  `json:"max_rss_mb"`
	Notes           []string `json:"notes,omitempty"`
	// Wall: per slow frame (and "mark"), the UI goroutine's sampled stacks,
	// most frequent first: "count kaagaz-chain <- leaf".
	Wall map[string][]string `json:"wall,omitempty"`
}

// wallSampler samples one goroutine's stack while label is set.
type wallSampler struct {
	gid   string
	label atomic.Value // string
	mu    sync.Mutex
	got   map[string]map[string]int
	stop  chan struct{}
	done  sync.WaitGroup
}

func newWallSampler() *wallSampler {
	buf := make([]byte, 64)
	buf = buf[:runtime.Stack(buf, false)]
	f := strings.Fields(string(buf))
	ws := &wallSampler{gid: "goroutine " + f[1] + " ", got: map[string]map[string]int{}, stop: make(chan struct{})}
	ws.label.Store("")
	ws.done.Add(1)
	go func() {
		defer ws.done.Done()
		big := make([]byte, 8<<20)
		for {
			select {
			case <-ws.stop:
				return
			case <-time.After(2 * time.Millisecond):
			}
			lbl := ws.label.Load().(string)
			if lbl == "" {
				continue
			}
			all := string(big[:runtime.Stack(big, true)])
			i := strings.Index(all, ws.gid)
			if i < 0 {
				continue
			}
			g := all[i:]
			if j := strings.Index(g, "\n\n"); j >= 0 {
				g = g[:j]
			}
			key := wallKey(g)
			ws.mu.Lock()
			if ws.got[lbl] == nil {
				ws.got[lbl] = map[string]int{}
			}
			ws.got[lbl][key]++
			ws.mu.Unlock()
		}
	}()
	return ws
}

// wallKey is the stack's innermost kaagaz functions (up to 5, innermost
// first) and its leaf.
func wallKey(g string) string {
	var fns []string
	for _, ln := range strings.Split(g, "\n")[1:] {
		if ln == "" || ln[0] == '\t' {
			continue
		}
		if k := strings.LastIndex(ln, "("); k > 0 {
			ln = ln[:k]
		}
		fns = append(fns, ln)
	}
	if len(fns) == 0 {
		return "?"
	}
	leaf := fns[0]
	var ours []string
	for _, f := range fns {
		if strings.Contains(f, "kaagaz/") && !strings.Contains(f, "TestZZBigrepoBench") {
			ours = append(ours, strings.TrimPrefix(f, "github.com/somefunprojects/kaagaz/"))
			if len(ours) == 5 {
				break
			}
		}
	}
	return strings.Join(ours, " < ") + "  <-leaf " + leaf
}

func (ws *wallSampler) report(labels []string) map[string][]string {
	close(ws.stop)
	ws.done.Wait()
	out := map[string][]string{}
	for _, l := range labels {
		m := ws.got[l]
		type kv struct {
			k string
			n int
		}
		var kvs []kv
		for k, n := range m {
			kvs = append(kvs, kv{k, n})
		}
		slices.SortFunc(kvs, func(a, b kv) int { return b.n - a.n })
		for _, e := range kvs[:min(8, len(kvs))] {
			out[l] = append(out[l], fmt.Sprintf("%d %s", e.n, e.k))
		}
	}
	return out
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func TestZZBigrepoBench(t *testing.T) {
	root := os.Getenv("KAAGAZ_BIGREPO")
	if root == "" {
		t.Skip("KAAGAZ_BIGREPO not set: real-repository measurement only")
	}
	root, _ = filepath.Abs(root)
	mode := cmpOrStr(os.Getenv("KAAGAZ_BIGREPO_MODE"), "review")
	first := cmpOrStr(os.Getenv("KAAGAZ_BIGREPO_FIRST"), "README.md")
	target := os.Getenv("KAAGAZ_BIGREPO_OPEN")
	res := &bigResult{Fixture: root, Mode: mode, Open: target}

	head, err := testgit.Command(root, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	base := strings.TrimSpace(string(head))

	if f := os.Getenv("KAAGAZ_BIGREPO_CPU"); f != "" {
		out, err := os.Create(f)
		if err != nil {
			t.Fatal(err)
		}
		runtime.SetCPUProfileRate(1000)
		if err := pprof.StartCPUProfile(out); err != nil {
			t.Fatal(err)
		}
		defer func() { pprof.StopCPUProfile(); out.Close() }()
	}
	if p := os.Getenv("KAAGAZ_BIGREPO_BLOCK"); p != "" {
		runtime.SetBlockProfileRate(int(100 * time.Microsecond))
		runtime.SetMutexProfileFraction(5)
		defer func() {
			for _, n := range []string{"block", "mutex"} {
				f, err := os.Create(p + "." + n)
				if err == nil {
					_ = pprof.Lookup(n).WriteTo(f, 0)
					f.Close()
				}
			}
		}()
	}

	// memory sampler
	var peakHeap, peakSys uint64
	stopMem := make(chan struct{})
	var memWG sync.WaitGroup
	memWG.Add(1)
	go func() {
		defer memWG.Done()
		tk := time.NewTicker(50 * time.Millisecond)
		defer tk.Stop()
		for {
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			peakHeap, peakSys = max(peakHeap, m.HeapInuse), max(peakSys, m.Sys)
			select {
			case <-stopMem:
				return
			case <-tk.C:
			}
		}
	}()

	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	marks := reviewdoc.NewFileStore(filepath.Join(t.TempDir(), "marks.json"))

	var wall *wallSampler
	if os.Getenv("KAAGAZ_BIGREPO_WALL") != "" {
		wall = newWallSampler()
	}
	setWall := func(l string) {
		if wall != nil {
			wall.label.Store(l)
		}
	}
	start := time.Now()
	w, err := New(Config{Root: root, Base: base, BaseRef: "HEAD", Book: book, Marks: marks, Port: fake.New(), Strict: true}, first)
	if err != nil {
		t.Fatal(err)
	}
	res.NewMS = ms(time.Since(start))
	defer w.Close()
	w.SetWake(func() {})
	h := &testHost{}
	c := &testCanvas{}
	sh := testShaper{W: 8}
	size := port.Point{X: 1600, Y: 1000}
	if mode == "closed" {
		if v := w.reviewTab(); v != nil {
			w.closeReviewNow(h, w.whereIs(v), v)
		}
	}

	var frames []bigFrame
	phase := "loading"
	n := 0
	var lastSnap any
	frame := func(note string) time.Duration {
		n++
		lbl := pprof.Labels("frame", strconv.Itoa(n), "phase", phase)
		before := w.rv.loading
		t0 := time.Now()
		setWall(strconv.Itoa(n))
		pprof.Do(context.Background(), lbl, func(context.Context) {
			w.Frame(h, port.FrameInfo{Now: t0, Size: size, Scale: 2}, c, sh)
		})
		setWall("")
		d := time.Since(t0)
		if res.GitListMS == 0 && w.GitListShown() >= 0 {
			res.GitListMS = ms(time.Since(start))
		}
		f := bigFrame{N: n, AtMS: ms(t0.Sub(start)), MS: ms(d), Phase: phase, Note: note}
		if before && !w.rv.loading && res.LandingFrame.N == 0 {
			f.Note = strings.TrimSpace(f.Note + " landing")
			res.LandingFrame = f
		}
		if w.rv.code.src != nil {
			if s := w.rv.code.src.Current(); s != nil && any(s) != lastSnap {
				if lastSnap != nil || s.Doc != nil {
					res.SnapUpdates++
					res.SnapUpdateMax = max(res.SnapUpdateMax, f.MS)
					f.Note = strings.TrimSpace(f.Note + " snap")
				}
				lastSnap = s
			}
		}
		frames = append(frames, f)
		// 60 Hz pacing, as a host's vsync: a frame over budget delays the next
		if rest := 16667*time.Microsecond - d; rest > 0 {
			time.Sleep(rest)
		}
		return d
	}
	targetPainted := func() bool {
		tb := w.tabs[target]
		if tb == nil || w.Summary().File != target {
			return false
		}
		snap, lines := tb.ed.PaintedRows()
		return snap != nil && len(lines) > 0
	}
	rowsPainted := func() bool {
		return w.rv.shown != nil && w.rv.painted && len(w.rv.code.list.PaintedItems()) > 0
	}
	reviewBody := func() port.Rect {
		if v := w.reviewTab(); v != nil {
			if at := w.whereIs(v); at != paneNone {
				return w.lay.body[at]
			}
		}
		return port.Rect{}
	}

	frame("first")
	var openAt time.Time
	if target != "" {
		res.OpenWhile = fmt.Sprintf("loading=%v shown=%v", w.rv.loading, w.rv.shown != nil)
		openAt = time.Now()
		if err := w.Open(h, target, nil); err != nil {
			t.Fatal(err)
		}
		res.OpenCallMS = ms(time.Since(openAt))
	}
	deadline := start.Add(10 * time.Minute)
	var rowsAt, loadedAt time.Time
	idle := 0
	var scrollFrames []float64
	scrolls := 0
	var pageDone chan struct{}
	for time.Now().Before(deadline) {
		note := ""
		if !rowsAt.IsZero() && scrolls < 12 {
			// a page down the review every other frame from its first rows (it settles meanwhile)
			if b := reviewBody(); b.Dy() > 0 && n%2 == 0 {
				p := port.Point{X: (b.Min.X + b.Max.X) / 2, Y: (b.Min.Y + b.Max.Y) / 2}
				t0 := time.Now()
				w.Event(h, port.ScrollEvent{Delta: port.Point{Y: b.Dy() * 0.9}, Pos: p})
				res.ScrollEvMax = max(res.ScrollEvMax, ms(time.Since(t0)))
				scrolls++
				note = "scroll"
			}
		}
		d := frame(note)
		if note == "scroll" {
			scrollFrames = append(scrollFrames, ms(d))
		}
		if res.OpenPaintMS == 0 && target != "" && targetPainted() {
			res.OpenPaintMS = ms(time.Since(openAt))
		}
		if mode == "closed" {
			if res.OpenPaintMS > 0 && n > 30 {
				break
			}
			continue
		}
		if pageDone == nil && w.rv.shown != nil {
			pageDone = make(chan struct{})
			in := w.reviewTextIn()
			go func() {
				defer close(pageDone)
				t0 := time.Now()
				// Page 1 of the streamed text (review text now builds in pages: 79472890).
				var text string
				b, err := w.reviewPages(context.Background(), in, 1<<20)
				if err == nil {
					text = b.pageText(1)
				}
				res.PageTextMS, res.PageOneMS, res.PageTextBytes = ms(time.Since(t0)), ms(time.Since(start)), len(text)
				if err != nil {
					res.Notes = append(res.Notes, "review text: "+err.Error())
				}
			}()
		}
		if rowsAt.IsZero() && rowsPainted() {
			rowsAt = time.Now()
			res.FirstRowsMS = ms(rowsAt.Sub(start))
			phase = "settling"
		}
		if w.rv.err != "" && res.ReviewErr == "" {
			res.ReviewErr = w.rv.err
		}
		if !rowsAt.IsZero() && !w.Busy() {
			idle++
			if idle >= 3 && loadedAt.IsZero() {
				loadedAt = time.Now()
				res.LoadedMS = ms(loadedAt.Sub(start))
				phase = "idle"
			}
		} else {
			idle = 0
		}
		if !loadedAt.IsZero() && scrolls >= 12 && (target == "" || res.OpenPaintMS > 0) && time.Since(loadedAt) > time.Second {
			break
		}
		if res.ReviewErr != "" && !w.Busy() && n > 60 {
			break
		}
	}
	if pageDone != nil {
		<-pageDone
	}
	if mode == "review" && loadedAt.IsZero() {
		res.Notes = append(res.Notes, "review did not settle within the deadline")
	}
	if w.rv.shown != nil {
		res.Items = len(w.rv.shown.Items)
	}
	res.Loads = w.rv.loads

	// one mark on the first item, in view
	if mode == "review" && w.rv.shown != nil && len(w.rv.shown.Items) > 0 {
		snap := w.rv.code.src.Current()
		if id, ok := snap.Head(w.rv.shown.Items[0].Content); ok {
			w.rv.code.list.ScrollToItem(id)
			frame("to-mark")
			phase = "mark"
			t0 := time.Now()
			setWall("mark")
			pprof.Do(context.Background(), pprof.Labels("frame", "mark", "phase", "mark"), func(context.Context) {
				w.codeAction(h, id, "mark")
			})
			setWall("")
			res.MarkMS = ms(time.Since(t0))
			res.MarkBuild = w.rv.code.src.Building()
			if res.MarkBuild {
				res.Notes = append(res.Notes, "the mark was built whole: "+w.rv.code.src.Refusal())
			}
			res.MarkFrameMS = ms(frame("after-mark"))
			c := w.rv.shown.Items[0].Content
			for res.MarkFrames = 1; res.MarkFrames < 400; res.MarkFrames++ {
				if p, ok := w.rv.code.list.Painted().(*reviewcomp.Snapshot); ok && p != nil {
					if hd, ok := p.Head(c); ok {
						if i, ok := p.Index(hd); ok && p.Item(i).Head != nil && slices.ContainsFunc(p.Item(i).Head.Cells, func(x view.HeadCell) bool {
							return x.Role == view.CellMark && x.Mark != view.MarkOpen
						}) {
							break
						}
					}
				}
				frame("to-mark-shown")
			}
			if it, ok := w.rv.shown.Item(w.rv.shown.Items[0].Content); !ok || !(it.State == reviewdoc.Reviewed) {
				res.Notes = append(res.Notes, "mark did not take")
			}
		}
	}

	// a reload, as after an agent's edit, scrolling a page every 4th frame
	if mode == "review" && w.rv.shown != nil {
		phase = "reload"
		loads0 := w.rv.loads
		rl := time.Now()
		w.reviewDirty.Store(true)
		idle := 0
		for k := 0; time.Since(rl) < 5*time.Minute; k++ {
			if b := reviewBody(); b.Dy() > 0 && k%4 == 0 {
				w.Event(h, port.ScrollEvent{Delta: port.Point{Y: -b.Dy() * 0.9}, Pos: port.Point{X: (b.Min.X + b.Max.X) / 2, Y: (b.Min.Y + b.Max.Y) / 2}})
			}
			wasLoading := w.rv.loading
			d := frame("reload")
			f := frames[len(frames)-1]
			if wasLoading && !w.rv.loading {
				res.ReloadLand = f
			}
			res.ReloadMaxMS = max(res.ReloadMaxMS, ms(d))
			if ms(d) > 16 {
				res.ReloadOver16++
			}
			if w.rv.loads > loads0 && !w.Busy() {
				if idle++; idle >= 3 {
					break
				}
			} else {
				idle = 0
			}
		}
		res.ReloadMS = ms(time.Since(rl))
		if w.rv.loads == loads0 {
			res.Notes = append(res.Notes, "reload did not happen")
		}
	}

	close(stopMem)
	memWG.Wait()
	res.PeakHeapInuseMB = float64(peakHeap) / (1 << 20)
	res.PeakSysMB = float64(peakSys) / (1 << 20)
	var ru syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &ru) == nil {
		res.MaxRSSMB = float64(ru.Maxrss) / (1 << 20) // bytes on darwin
		if runtime.GOOS == "linux" {
			res.MaxRSSMB = float64(ru.Maxrss) / 1024
		}
	}
	res.Frames = len(frames)
	for _, f := range frames {
		res.MaxMS = max(res.MaxMS, f.MS)
		if f.MS > 16 {
			res.Over16++
		}
		if f.MS > 50 {
			res.Over50++
		}
		if f.MS > 100 {
			res.Over100++
		}
		if f.MS > 1000 {
			res.Over1000++
		}
	}
	res.MaxCallbackMS, res.CallbacksOver50 = res.MaxMS, res.Over50
	for _, cb := range []float64{res.OpenCallMS, res.ScrollEvMax, res.MarkMS} {
		res.MaxCallbackMS = max(res.MaxCallbackMS, cb)
		if cb > 50 {
			res.CallbacksOver50++
		}
	}
	worst := slices.Clone(frames)
	slices.SortFunc(worst, func(a, b bigFrame) int {
		switch {
		case a.MS > b.MS:
			return -1
		case a.MS < b.MS:
			return 1
		}
		return 0
	})
	res.Worst = worst[:min(8, len(worst))]
	if wall != nil {
		labels := []string{"mark"}
		if res.ReloadLand.N > 0 {
			labels = append(labels, strconv.Itoa(res.ReloadLand.N))
		}
		for _, f := range res.Worst[:min(4, len(res.Worst))] {
			labels = append(labels, strconv.Itoa(f.N))
		}
		res.Wall = wall.report(labels)
	}
	if len(scrollFrames) > 0 {
		res.ScrollN = len(scrollFrames)
		res.ScrollMax = slices.Max(scrollFrames)
		s := slices.Clone(scrollFrames)
		slices.Sort(s)
		res.ScrollMed = s[len(s)/2]
	}
	b, _ := json.MarshalIndent(res, "", "  ")
	t.Logf("%s", b)
	// the front's promise table (R103): rows within ~1 s, no UI callback
	// over 50 ms, show-me-X as with the review closed, peak memory under 500 MB
	fmt.Printf("PROMISE %s mode=%s first_rows_ms=%.0f max_callback_ms=%.0f callbacks_over50=%d show_x_ms=%.0f peak_heap_mb=%.0f max_rss_mb=%.0f\n",
		filepath.Base(root), mode, res.FirstRowsMS, res.MaxCallbackMS, res.CallbacksOver50, res.OpenPaintMS, res.PeakHeapInuseMB, res.MaxRSSMB)
	if out := os.Getenv("KAAGAZ_BIGREPO_OUT"); out != "" {
		if err := os.WriteFile(out, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func cmpOrStr(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
