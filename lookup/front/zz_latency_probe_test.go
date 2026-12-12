//go:build latencyprobe

// Latency probe (research, not a test of behaviour): where one Go lookup
// spends its time on a large tree. It runs only with -tags latencyprobe and
// KGZ_PROBE_TREE set to a git worktree (a scratch copy: the writer
// conditions edit files in it and put them back). Run through
// scripts/bprobe:
//
//	KGZ_PROBE_TREE=/path/to/k8s-copy KGZ_PROBE_OUT=/path/out.md \
//	  scripts/bprobe ./lookup/front TestZZLatencyProbe -tags latencyprobe -v -count=1 -timeout 90m
//
// The query path is the product's: lookup.New(ws, answerer) with the
// answerer below, which is queryNow with a clock read between its steps
// (route, acquire, the f.mu wait, feed, the gopls call). The index refresh
// is the time from Lookup's start to the answerer's entry (nothing else
// runs between them for a question by position); finish is from the
// answerer's return to Lookup's end.
package front

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/lookup/goplsclient"
	"github.com/somefunprojects/kaagaz/review/gitobj"
)

type probeT struct {
	overlay, refresh, route, acquire, fmu, feed, gopls, conv, finish, total time.Duration
	ovBytes, ovSends, events, hits                                          int
	added                                                                   bool // the feed added the folder (a cold gopls)
	err                                                                     string
}

type probeAnswerer struct {
	fr          *Front
	cur         *probeT
	enter, exit time.Time
}

func (p *probeAnswerer) Definition(ctx context.Context, at lookup.Loc, snap *workspace.Snapshot) (lookup.Answer, error) {
	return p.q(ctx, at, snap, askDefinition)
}
func (p *probeAnswerer) References(ctx context.Context, at lookup.Loc, snap *workspace.Snapshot) (lookup.Answer, error) {
	return p.q(ctx, at, snap, askReferences)
}

// q is queryNow (query.go) with clocks; keep it in step with that.
func (p *probeAnswerer) q(ctx context.Context, at lookup.Loc, snap *workspace.Snapshot, call ask) (lookup.Answer, error) {
	p.enter = time.Now()
	defer func() { p.exit = time.Now() }()
	fr, c := p.fr, p.cur
	t := time.Now()
	lap := func(d *time.Duration) { now := time.Now(); *d = now.Sub(t); t = now }
	f, abs, err := fr.routeUse(ctx, at.Path, true, nil)
	lap(&c.route)
	if err != nil {
		return lookup.Answer{}, err
	}
	if snap.ID.Root != f.root {
		return lookup.Answer{}, fmt.Errorf("root mismatch %s %s", snap.ID.Root, f.root)
	}
	cl, err := fr.acquire(ctx, f, nil)
	defer fr.release(f)
	lap(&c.acquire)
	if err != nil {
		return lookup.Answer{}, err
	}
	// the f.mu wait, and the batch feed is about to send (read under it)
	f.mu.Lock()
	lap(&c.fmu)
	c.added = f.loaded != cl
	if !c.added {
		cur := map[string]workspace.Blob{}
		for p, b := range snap.Files {
			if goRelevant(p) {
				cur[p] = b
			}
		}
		c.events = len(diff(f.root, f.sent, cur))
	}
	f.mu.Unlock()
	t = time.Now()
	ans, err := fr.feed(ctx, f, cl, snap)
	lap(&c.feed)
	if err != nil {
		return lookup.Answer{}, fr.classify(f.r, cl, err)
	}
	pos := goplsclient.Position{Path: abs, Line: at.Line - 1, Col: at.Col - 1}
	locs, err := call(cl, ctx, pos)
	lap(&c.gopls)
	if err != nil {
		return lookup.Answer{}, fr.classify(f.r, cl, err)
	}
	// the client's own share of the call: it reads each answered file to
	// turn UTF-16 columns into bytes; re-done here to time it apart.
	files := map[string]bool{}
	for _, l := range locs {
		files[l.Path] = true
	}
	for p := range files {
		_, _ = os.ReadFile(p)
	}
	lap(&c.conv)
	fr.answered(f, cl)
	ans.Locs = make([]lookup.Loc, len(locs))
	for i, l := range locs {
		ans.Locs[i] = lookup.Loc{Path: l.Path, Line: l.Line + 1, Col: l.Col + 1, Unconverted: l.ColumnsUnconverted}
	}
	c.hits = len(locs)
	return ans, nil
}

type probeQ struct {
	name string
	kind lookup.Kind
	rel  string
	line int
	find string
	col  int
}

func (q *probeQ) resolve(t *testing.T, root string) {
	b, err := os.ReadFile(filepath.Join(root, q.rel))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(b), "\n")
	i := strings.Index(lines[q.line-1], q.find)
	if i < 0 {
		t.Fatalf("%s: %q not on line %d", q.rel, q.find, q.line)
	}
	q.col = i + 1
}

type probeRun struct {
	t      *testing.T
	root   string
	ws     *workspace.Workspace
	fr     *Front
	pa     *probeAnswerer
	svc    lookup.Service
	dirty  map[string]int64
	ovFile string // a buffer edited before each question ("": none)
	ovText string
	ovVer  int64
	peak   atomic.Uint64
}

func (r *probeRun) ask(q probeQ) probeT {
	var c probeT
	r.pa.cur = &c
	ctx := context.Background()
	if r.ovFile != "" { // as lookup/serve's feed: the whole text of a changed buffer
		r.ovVer++
		text := r.ovText + fmt.Sprintf("\n// probe edit %d\n", r.ovVer)
		t0 := time.Now()
		if err := r.fr.Open(filepath.Join(r.root, r.ovFile), r.ovVer, text); err != nil {
			r.t.Fatal(err)
		}
		c.overlay = time.Since(t0)
		c.ovBytes, c.ovSends = len(text), 1
		r.dirty = map[string]int64{r.ovFile: r.ovVer}
	}
	t0 := time.Now()
	r.pa.enter, r.pa.exit = time.Time{}, time.Time{}
	res, err := r.svc.Lookup(ctx, lookup.Request{Kind: q.kind, Pos: &lookup.Pos{Path: q.rel, Line: q.line, Col: q.col}, Dirty: r.dirty, Budget: time.Hour})
	end := time.Now()
	c.total = end.Sub(t0)
	if !r.pa.enter.IsZero() {
		c.refresh = r.pa.enter.Sub(t0)
		c.finish = end.Sub(r.pa.exit)
	}
	switch {
	case err != nil:
		c.err = err.Error()
	case res.Fallback != "":
		c.err = res.Fallback
	}
	return c
}

func probeTree(t *testing.T) string {
	root := os.Getenv("KGZ_PROBE_TREE")
	if root == "" {
		t.Skip("KGZ_PROBE_TREE not set")
	}
	return root
}

func probeEnv() []string {
	var env []string
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "GOFLAGS=") { // bprobe's -trimpath is not an editor's
			env = append(env, e)
		}
	}
	return env
}

func newProbeRun(t *testing.T, idle time.Duration) *probeRun {
	root := probeTree(t)
	ws, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	home, _ := os.UserHomeDir()
	fr := New(Options{Binary: filepath.Join(home, "go", "bin", "gopls"), Idle: idle, Env: probeEnv()})
	r := &probeRun{t: t, root: ws.ID().Root, ws: ws, fr: fr}
	r.pa = &probeAnswerer{fr: fr}
	r.svc = lookup.New(ws, r.pa)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = fr.Shutdown(ctx)
	})
	// footprint sampler: the peak of whichever gopls runs
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	go func() {
		tk := time.NewTicker(250 * time.Millisecond)
		defer tk.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tk.C:
			}
			if pid := r.pid(); pid > 0 {
				if fp, ok := footprint(pid); ok && fp > r.peak.Load() {
					r.peak.Store(fp)
				}
			}
		}
	}()
	return r
}

func (r *probeRun) pid() int {
	var rs []*repo
	withLock(&r.fr.mu, func() {
		for _, x := range r.fr.repos {
			rs = append(rs, x)
		}
	})
	for _, x := range rs {
		var cl *goplsclient.Client
		withLock(&x.mu, func() { cl = x.cl })
		if cl != nil {
			return cl.PID()
		}
	}
	return 0
}

// writer appends a comment line to rel every period (offset by half a
// period from the questions); stop puts the file back.
func (r *probeRun) writer(rel string, period time.Duration) (stop func()) {
	p := filepath.Join(r.root, rel)
	orig, err := os.ReadFile(p)
	if err != nil {
		r.t.Fatal(err)
	}
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		tk := time.NewTicker(period)
		defer tk.Stop()
		for n := 1; ; n++ {
			if err := os.WriteFile(p, append(slices.Clone(orig), fmt.Sprintf("\n// probe tick %d\n", n)...), 0o644); err != nil {
				r.t.Error(err)
			}
			select {
			case <-done:
				return
			case <-tk.C:
			}
		}
	}()
	return func() {
		close(done)
		wg.Wait()
		if err := os.WriteFile(p, orig, 0o644); err != nil {
			r.t.Error(err)
		}
	}
}

type probeRow struct {
	cond string
	ts   []probeT
	note string
}

func med(ds []time.Duration) (time.Duration, time.Duration) {
	if len(ds) == 0 {
		return 0, 0
	}
	s := slices.Clone(ds)
	slices.Sort(s)
	return s[len(s)/2], s[len(s)-1]
}

func (row probeRow) col(get func(probeT) time.Duration) string {
	var ds []time.Duration
	for _, c := range row.ts {
		ds = append(ds, get(c))
	}
	m, x := med(ds)
	return fmt.Sprintf("%d / %d", m.Milliseconds(), x.Milliseconds())
}

func TestZZLatencyProbe(t *testing.T) {
	root := probeTree(t)
	qDef := probeQ{name: "def SetNewReplicaSetAnnotations", kind: lookup.KindDef, rel: "pkg/controller/deployment/sync.go", line: 165, find: "SetNewReplicaSetAnnotations"}
	qRefs := probeQ{name: "refs SetNewReplicaSetAnnotations", kind: lookup.KindRefs, rel: "pkg/controller/deployment/util/deployment_util.go", line: 232, find: "SetNewReplicaSetAnnotations"}
	qWide := probeQ{name: "refs metav1.ObjectMeta", kind: lookup.KindRefs, rel: "staging/src/k8s.io/apimachinery/pkg/apis/meta/v1/types.go", line: 131, find: "ObjectMeta"}
	for _, q := range []*probeQ{&qDef, &qRefs, &qWide} {
		q.resolve(t, root)
	}
	n := 15
	if s := os.Getenv("KGZ_PROBE_N"); s != "" {
		fmt.Sscan(s, &n)
	}
	var rows []probeRow
	var out strings.Builder
	logf := func(format string, a ...any) {
		s := fmt.Sprintf(format, a...)
		t.Log(s)
		out.WriteString(s + "\n")
	}
	one := func(r *probeRun, label string, q probeQ) probeT {
		c := r.ask(q)
		logf("%-34s total=%6dms refresh=%5d route=%4d acquire=%6d fmu=%4d feed=%5d(ev=%d added=%v) gopls=%6d conv=%4d finish=%5d overlay=%3d(%dB) hits=%d err=%q",
			label, c.total.Milliseconds(), c.refresh.Milliseconds(), c.route.Milliseconds(), c.acquire.Milliseconds(), c.fmu.Milliseconds(),
			c.feed.Milliseconds(), c.events, c.added, c.gopls.Milliseconds(), c.conv.Milliseconds(), c.finish.Milliseconds(), c.overlay.Milliseconds(), c.ovBytes, c.hits, c.err)
		return c
	}
	series := func(r *probeRun, cond string, q probeQ, k int, gap time.Duration, note string) {
		row := probeRow{cond: cond + ": " + q.name, note: note}
		for i := 0; i < k; i++ {
			start := time.Now()
			row.ts = append(row.ts, one(r, row.cond, q))
			if gap > 0 {
				if d := gap - time.Since(start); d > 0 {
					time.Sleep(d)
				}
			}
		}
		rows = append(rows, row)
	}

	r := newProbeRun(t, time.Hour)
	// the index walk alone, before any lookup: cold, then warm
	for i := 0; i < 6; i++ {
		before := r.ws.Stats()
		t0 := time.Now()
		snap, err := r.ws.Refresh(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		after := r.ws.Stats()
		logf("refresh alone #%d: %d ms, %d files, hashed %d, stat'ed %d", i, time.Since(t0).Milliseconds(), len(snap.Files), after.Hashed-before.Hashed, after.Stats-before.Stats)
	}
	// the very first question: gopls starts and loads the tree
	first := probeRow{cond: "cold start (first ever): " + qDef.name}
	first.ts = append(first.ts, one(r, first.cond, qDef))
	rows = append(rows, first)
	logf("gopls footprint after load: %d MB (peak %d MB)", fpMB(r), r.peak.Load()>>20)
	one(r, "warm-up refs", qRefs)
	if os.Getenv("KGZ_PROBE_ONLY") == "d" { // the wide refs only (for a profile of finish)
		one(r, "(d) prime", qWide)
		series(r, "(d) warm quiet", qWide, max(n/3, 3), 0, "")
		return
	}

	// (a) warm and quiet
	series(r, "(a) warm quiet", qDef, n, 0, "")
	series(r, "(a) warm quiet", qRefs, n, 0, "")
	// (a') warm, one unsaved buffer (the asked file) changed before each question
	b, err := os.ReadFile(filepath.Join(root, qDef.rel))
	if err != nil {
		t.Fatal(err)
	}
	r.ovFile, r.ovText = qDef.rel, string(b)
	series(r, "(a') warm + unsaved asked file", qDef, n, 0, "")
	r.ovFile = ""
	if err := r.fr.Close(filepath.Join(r.root, qDef.rel)); err != nil {
		t.Fatal(err)
	}
	r.dirty = nil
	one(r, "settle", qDef)

	// (b) a writer every second: a file the asked package imports, then an
	// unrelated leaf, then the widely imported meta/v1 package
	for _, w := range []struct{ name, rel string }{
		{"(b1) writer on imported pkg (deployment/util)", "pkg/controller/deployment/util/deployment_util.go"},
		{"(b2) writer on unrelated leaf (kubelet)", "pkg/kubelet/kubelet_pods.go"},
		{"(b3) writer on meta/v1 helpers", "staging/src/k8s.io/apimachinery/pkg/apis/meta/v1/helpers.go"},
	} {
		stop := r.writer(w.rel, time.Second)
		time.Sleep(500 * time.Millisecond)
		series(r, w.name, qDef, n, time.Second, "")
		series(r, w.name, qRefs, n, time.Second, "")
		if strings.HasPrefix(w.name, "(b3)") { // the worst case: wide refs while their package changes
			series(r, w.name, qWide, max(n/3, 3), time.Second, "")
		}
		stop()
		one(r, "settle", qDef)
	}

	// (d) references on a widely used type, warm and quiet
	series(r, "(d) warm quiet", qWide, max(n/3, 3), 0, "")
	logf("gopls footprint after wide refs: %d MB (peak %d MB)", fpMB(r), r.peak.Load()>>20)

	// (c) the first question after the idle drop: a short Idle on a new
	// front (one gopls at a time: the first is stopped before)
	_ = r.fr.Shutdown(context.Background())
	rc := newProbeRun(t, 3*time.Second)
	stops := make(chan string, 16)
	rc.fr.onStop = func(_, why string) { stops <- why }
	one(rc, "(c) prime", qDef)
	var crow probeRow
	crow.cond = "(c) first after idle drop: " + qDef.name
	for i := 0; i < 3; i++ {
		select {
		case why := <-stops:
			logf("gopls stopped: %s", why)
		case <-time.After(2 * time.Minute):
			t.Fatal("no idle stop")
		}
		crow.ts = append(crow.ts, one(rc, crow.cond, qDef))
		one(rc, "(c) second after drop", qDef)
	}
	rows = append(rows, crow)
	logf("peak footprint (c): %d MB", rc.peak.Load()>>20)

	// the table: median / max ms per phase
	logf("\n| condition | n | total | overlay | refresh | route | acquire | f.mu | feed (events) | gopls | conv | finish |")
	logf("|---|---|---|---|---|---|---|---|---|---|---|---|")
	for _, row := range rows {
		ev := 0
		for _, c := range row.ts {
			ev = max(ev, c.events)
		}
		logf("| %s | %d | %s | %s | %s | %s | %s | %s | %s (≤%d) | %s | %s | %s |", row.cond, len(row.ts),
			row.col(func(c probeT) time.Duration { return c.total }),
			row.col(func(c probeT) time.Duration { return c.overlay }),
			row.col(func(c probeT) time.Duration { return c.refresh }),
			row.col(func(c probeT) time.Duration { return c.route }),
			row.col(func(c probeT) time.Duration { return c.acquire }),
			row.col(func(c probeT) time.Duration { return c.fmu }),
			row.col(func(c probeT) time.Duration { return c.feed }), ev,
			row.col(func(c probeT) time.Duration { return c.gopls }),
			row.col(func(c probeT) time.Duration { return c.conv }),
			row.col(func(c probeT) time.Duration { return c.finish }))
	}
	st := r.ws.Stats()
	logf("workspace stats: %+v; files in last snapshot: %d", st, len(r.ws.Last().Files))
	if p := os.Getenv("KGZ_PROBE_OUT"); p != "" {
		_ = os.WriteFile(p, []byte(out.String()), 0o644)
	}
}

func fpMB(r *probeRun) uint64 {
	if pid := r.pid(); pid > 0 {
		if fp, ok := footprint(pid); ok {
			return fp >> 20
		}
	}
	return 0
}

// TestZZWalkGuardProbe: is a refresh's wall time the stats or the guard
// around each one? The snapshot's paths are Lstat'ed plainly, then each
// inside gitobj.GuardValue (as walker.file does), then with an empty
// guarded call. No gopls.
func TestZZWalkGuardProbe(t *testing.T) {
	root := probeTree(t)
	ws, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := ws.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var abs []string
	for p := range snap.Files {
		abs = append(abs, filepath.Join(ws.ID().Root, filepath.FromSlash(p)))
	}
	b := gitobj.NewBudget(context.Background(), 0, 0)
	for round := 0; round < 3; round++ {
		t0 := time.Now()
		for _, p := range abs {
			_, _ = os.Lstat(p)
		}
		plain := time.Since(t0)
		t0 = time.Now()
		for _, p := range abs {
			_, _ = gitobj.GuardValue(b, func() (os.FileInfo, error) { return os.Lstat(p) })
		}
		guarded := time.Since(t0)
		t0 = time.Now()
		for range abs {
			_, _ = gitobj.GuardValue(b, func() (int, error) { return 0, nil })
		}
		empty := time.Since(t0)
		t0 = time.Now()
		if _, err := ws.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
		refresh := time.Since(t0)
		t.Logf("%d files: plain lstat %d ms, guarded lstat %d ms, guard alone %d ms, refresh %d ms",
			len(abs), plain.Milliseconds(), guarded.Milliseconds(), empty.Milliseconds(), refresh.Milliseconds())
	}
}

// TestLatencyDefWarmQuiet is answer-first's target (P1): on a warm, quiet
// tree, a definition by position is shown (AtFast returns) in under 100 ms
// at p50 and 150 ms at p90, N=20 (KGZ_PROBE_N), every confirm "same";
// confirmed (the walk and check) is recorded, not gated.
func TestLatencyDefWarmQuiet(t *testing.T) {
	r := newProbeRun(t, 0)
	q := probeQ{name: "def SetNewReplicaSetAnnotations", kind: lookup.KindDef, rel: "pkg/controller/deployment/sync.go", line: 165, find: "SetNewReplicaSetAnnotations"}
	q.resolve(t, r.root)
	h := r.fr.Handle(r.root, ModeGopls, nil) // the editor's: its first leg sends gopls nothing (DefinitionAsIs)
	f := lookupwire.New(lookup.New(r.ws, h), nil).(lookupwire.Fast)
	ctx := context.Background()
	n := 20
	if s := os.Getenv("KGZ_PROBE_N"); s != "" {
		fmt.Sscan(s, &n)
	}
	var shown, confirmed []time.Duration
	outcomes := map[string]int{}
	for i := -2; i < n; i++ { // two warm-ups: the first walks (no Last), the second loads gopls's packages
		t0 := time.Now()
		v, conf, err := f.AtFast(ctx, q.rel, q.line, q.col, "SetNewReplicaSetAnnotations")
		s := time.Since(t0)
		if err != nil || v.Fallback != "" {
			t.Fatalf("ask %d: %v %q", i, err, v.Fallback)
		}
		out := "walk-first"
		if conf != nil {
			v2, same, err := conf(ctx)
			switch {
			case err != nil:
				out = "stale: " + err.Error()
			case same:
				out = "same"
			case fmt.Sprint(v2.Groups) == fmt.Sprint(v.Groups):
				out = "same (asked again)"
			default:
				out = "replaced"
			}
		}
		c := time.Since(t0)
		if i < 0 {
			continue
		}
		shown, confirmed = append(shown, s), append(confirmed, c)
		outcomes[out]++
		time.Sleep(100 * time.Millisecond)
	}
	pct := func(ds []time.Duration, p int) time.Duration {
		s := slices.Clone(ds)
		slices.Sort(s)
		return s[(len(s)-1)*p/100]
	}
	line := fmt.Sprintf("N=%d shown p50 %d ms p90 %d ms max %d ms; confirmed p50 %d ms p90 %d ms max %d ms; outcomes %v",
		n, pct(shown, 50).Milliseconds(), pct(shown, 90).Milliseconds(), pct(shown, 100).Milliseconds(),
		pct(confirmed, 50).Milliseconds(), pct(confirmed, 90).Milliseconds(), pct(confirmed, 100).Milliseconds(), outcomes)
	t.Log(line)
	if p := os.Getenv("KGZ_PROBE_OUT"); p != "" {
		os.WriteFile(p, []byte(line+"\n"), 0o644)
	}
	if pct(shown, 50) >= 100*time.Millisecond || pct(shown, 90) >= 150*time.Millisecond || outcomes["same"] != n {
		t.Fatal("target missed: " + line)
	}
}
