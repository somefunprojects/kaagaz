package front

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/internal/gocmd"
	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/lookup/goplsclient"
)

// Definition answers gopls's definition at at (lookup.Answerer), after
// telling gopls of snap's changed Go files.
func (fr *Front) Definition(ctx context.Context, at lookup.Loc, snap *workspace.Snapshot) (lookup.Answer, error) {
	return fr.query(ctx, at, snap, askDefinition, nil)
}

// References answers gopls's references at at, declarations included.
func (fr *Front) References(ctx context.Context, at lookup.Loc, snap *workspace.Snapshot) (lookup.Answer, error) {
	return fr.query(ctx, at, snap, askReferences, nil)
}

// Implementations answers gopls's implementations at at (lookup.Implementer).
func (fr *Front) Implementations(ctx context.Context, at lookup.Loc, snap *workspace.Snapshot) (lookup.Answer, error) {
	return fr.query(ctx, at, snap, askImplementations, nil)
}

// ask is the gopls call a query makes at its position: the only thing the
// kinds differ in (query: one path, its feed, routing and asker the same).
type ask func(*goplsclient.Client, context.Context, goplsclient.Position) ([]goplsclient.Location, error)

var (
	askDefinition      ask = (*goplsclient.Client).Definition
	askImplementations ask = (*goplsclient.Client).Implementation
	askReferences      ask = func(cl *goplsclient.Client, ctx context.Context, pos goplsclient.Position) ([]goplsclient.Location, error) {
		return cl.References(ctx, pos, true) // declarations included
	}
)

func (fr *Front) query(ctx context.Context, at lookup.Loc, snap *workspace.Snapshot, call ask, a *asker) (lookup.Answer, error) {
	ans, err := fr.queryNow(ctx, at, snap, call, a)
	return handBack(fr, ans, err)
}

func (fr *Front) queryNow(ctx context.Context, at lookup.Loc, snap *workspace.Snapshot, call ask, a *asker) (lookup.Answer, error) {
	if at.Line < 1 || at.Col < 1 || snap == nil {
		return lookup.Answer{}, lookup.ErrBadRequest
	}
	if err := fr.usable(); err != nil {
		return lookup.Answer{}, err
	}
	path, module := at.Path, true
	if at.Outside { // a file under GOROOT or GOMODCACHE: the asking worktree's gopls, by its root
		path, module = filepath.Join(snap.ID.Root, "go.mod"), false
	}
	f, abs, err := fr.routeUse(ctx, path, module, a)
	if err != nil {
		return lookup.Answer{}, err
	}
	if snap.ID.Root != f.root {
		return lookup.Answer{}, fmt.Errorf("%w: a snapshot of %s for a file in %s", lookup.ErrBadRequest, snap.ID.Root, f.root)
	}
	if a != nil && a.asIs { // never starts gopls: none holds f, walk first
		var held, running *goplsclient.Client
		var st Status
		var failed time.Time
		var starting bool
		withLock(&f.mu, func() { held = f.live() })
		var crashed bool
		withLock(&f.r.mu, func() {
			running, failed, starting = f.r.cl, f.r.failedAt, f.r.up != nil
			crashed = time.Since(f.r.crashedAt) < f.r.crashWait()
		})
		withLock(&fr.mu, func() { st = f.status })
		switch {
		case running == nil && fr.heldElsewhere(ctx, f.r.common): // walk first: the index answers, as a start would find
			return lookup.Answer{}, lookup.ErrElsewhere
		case running == nil && starting: // a start under way (a warm's): it runs, loading
			return lookup.Answer{}, &lookup.NotAsIs{Why: "gopls loading"}
		case running == nil && (time.Since(failed) < failBackoff || crashed): // as acquire would say
			return lookup.Answer{}, &lookup.NotAsIs{Why: "gopls crashed"}
		case running == nil:
			return lookup.Answer{}, &lookup.NotAsIs{Why: "gopls not running"}
		case held == nil || st == StatusLoading: // the repo's gopls has not loaded this worktree, or answered in it yet
			return lookup.Answer{}, &lookup.NotAsIs{Why: "gopls loading"}
		}
	}
	cl, err := fr.acquire(ctx, f, a)
	defer fr.release(f)
	if err != nil {
		return lookup.Answer{}, err
	}
	var ans lookup.Answer
	got := false // gopls answered the question after the send (recheck)
	if a != nil && a.asIs {
		ans, err = fr.asIs(ctx, f, cl, snap)
	} else {
		var b *batch
		ans, b, err = fr.send(ctx, f, cl, snap, a != nil && a.hover)
		if err == nil {
			defer func() { fr.recheckCtx(ctx, f, cl, b, got) }() // every return from here: ErrOutside too
		}
	}
	if err != nil {
		return lookup.Answer{}, fr.classify(f.r, cl, err)
	}
	if at.Outside {
		if abs, err = outsideFile(at.Path, goEnv{goroot: ans.GoRoot, modcache: ans.ModCache}); err != nil { // as feed read them under f.mu
			return lookup.Answer{}, err
		}
	}
	var h *Handle // nil: a Front asked directly
	if a != nil {
		h = a.h
	}
	others := map[string]bool{} // before and after the call
	c0 := f.churn.Load()
	f.others(h, cl, others)
	pos := goplsclient.Position{Path: abs, Line: at.Line - 1, Col: at.Col - 1}
	locs, err := call(cl, ctx, pos)
	got = err == nil || noIdent(err) || noMeta(err)
	if err != nil {
		if got { // a loaded gopls's answer, though an error: the worktree is not loading
			fr.answered(f, cl)
		}
		return lookup.Answer{}, fr.classify(f.r, cl, err)
	}
	f.others(h, cl, others)
	if f.moved(c0) { // an overlay came or went during the call: every place, and the question's own file
		others[abs] = true
		for _, l := range locs {
			others[l.Path] = true
		}
	}
	ans.Others = slices.Sorted(maps.Keys(others))
	if a != nil && a.asIs { // a feed, open or close since: not the text it was asked in
		if _, err := fr.asIs(ctx, f, cl, snap); err != nil {
			return lookup.Answer{}, &lookup.NotAsIs{Why: "other"} // changed during the call
		}
	}
	fr.answered(f, cl)
	ans.Locs = make([]lookup.Loc, len(locs))
	for i, l := range locs {
		ans.Locs[i] = lookup.Loc{Path: l.Path, Line: l.Line + 1, Col: l.Col + 1, Unconverted: l.ColumnsUnconverted}
	}
	return ans, nil
}

// feed is send without its batch (no recheck follows).
func (fr *Front) feed(ctx context.Context, f *folder, cl *goplsclient.Client, snap *workspace.Snapshot) (lookup.Answer, error) {
	ans, _, err := fr.send(ctx, f, cl, snap, false)
	return ans, err
}

// send brings gopls up to snap (f.mu held across the writes). The first
// query to reach a gopls adds f as a folder and replays f's overlays; later
// ones forward the Go-relevant files whose content hash changed since the
// last query as one didChangeWatchedFiles, and return that batch for
// recheck. No stat, no time window, no walk.
func (fr *Front) send(ctx context.Context, f *folder, cl *goplsclient.Client, snap *workspace.Snapshot, hover bool) (lookup.Answer, *batch, error) {
	n, nd := unfed(snap)
	cur := map[string]workspace.Blob{}
	for p, b := range snap.Files {
		if goRelevant(p) {
			cur[p] = b
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.applyMarks()
	if hover && len(f.ov) > 0 { // no didOpen at a load, no answer in an unsaved text
		return lookup.Answer{}, nil, &lookup.NotAsIs{Why: "unsaved buffer"}
	}
	if hover && (f.loaded != cl || f.load.Load() != nil) { // a rest never begins or joins a load
		return lookup.Answer{}, nil, &lookup.NotAsIs{Why: "gopls loading"}
	}
	var b *batch
	if f.loaded != cl {
		f.env = goEnvIn(f.root, fr.o.Env)
		// fr.ctx, not ctx: a folder add cut by the query's deadline might
		// or might not have been written.
		if err := cl.AddFolders(fr.ctx, f.root); err != nil {
			return lookup.Answer{}, nil, err
		}
		f.loaded, f.sent = cl, cur
		f.load.Store(&loadRec{cl: cl, since: loadSince(snap), table: maps.Clone(cur)})
		for p, o := range f.ov {
			if err := cl.DidOpen(fr.ctx, p, int(o.version), o.text); err != nil {
				return lookup.Answer{}, nil, err
			}
			o.sentTo = cl
		}
		f.own()
		withLock(&f.r.mu, func() {
			if f.r.cl == cl && !f.in {
				f.in = true
				f.r.nloaded++
				fr.setStatus(f, StatusLoading) // ready once a question here is answered (answered)
			}
		})
	} else if ev := diff(f.root, f.sent, cur); len(ev) > 0 {
		b = &batch{snap: snap, paths: make([]string, len(ev))}
		for i, e := range ev {
			rel, _ := filepath.Rel(f.root, e.Path) // diff joined it to f.root
			b.paths[i] = filepath.ToSlash(rel)
		}
		if err := cl.DidChangeWatchedFiles(ctx, ev...); err != nil {
			// Cut by ctx or failed, it may still be written whole (a write
			// once begun finishes): gopls may hold any of its files' new
			// bytes, so each goes again.
			for _, p := range b.paths {
				f.sent[p] = resend
			}
			return lookup.Answer{}, nil, err
		}
		f.sent = cur
	}
	return lookup.Answer{Build: f.env.build, Unfed: n, UnfedDirs: nd, GoRoot: f.env.goroot, ModCache: f.env.modcache, GoVersion: f.env.version}, b, nil
}

// batch is the files one send told gopls had changed (slash, relative to
// the folder's root), with the snapshot whose bytes it recorded in f.sent.
type batch struct {
	snap  *workspace.Snapshot
	paths []string
}

// resend stands in f.sent for bytes gopls may hold differently: it equals
// no file's hash, so the next send sends the file again (or its deletion).
var resend = workspace.Blob{}

// loadSince is the time (unix ns) from which a file's mtime sends it
// again once its load is answered: the walk's start, before the load's
// (now if the snapshot has none).
func loadSince(snap *workspace.Snapshot) int64 {
	if t := time.Now(); snap.Checked.IsZero() || snap.Checked.After(t) {
		return t.UnixNano()
	}
	return snap.Checked.UnixNano()
}

// loadRec is a load not yet swept: its gopls, loadSince, and f.sent as
// the load set it (a copy: f.sent changes in place).
type loadRec struct {
	cl    *goplsclient.Client
	since int64
	table map[string]workspace.Blob
}

// mark: gopls cl may hold path differently from f.sent's entry, which was
// blob (absent: the file was not in it) when checked.
type mark struct {
	cl     *goplsclient.Client
	path   string
	blob   workspace.Blob
	absent bool
}

// queue adds ms for the next applyMarks (f.mu not needed).
func (f *folder) queue(ms []mark) {
	if len(ms) > 0 {
		withLock(&f.pmu, func() { f.marks = append(f.marks, ms...) })
	}
}

// applyMarks (f.mu held) turns each queued mark's entry into resend if
// gopls is still the one it was made for and the entry is still the one
// checked; a mark for another gopls is dropped.
func (f *folder) applyMarks() {
	var ms []mark
	withLock(&f.pmu, func() { ms, f.marks = f.marks, nil })
	for _, m := range ms {
		if m.cl != f.loaded {
			continue
		}
		if got, in := f.sent[m.path]; m.absent && !in || !m.absent && in && got == m.blob {
			f.sent[m.path] = resend
		}
	}
}

// noIdent: gopls answered that there is no identifier at the position.
func noIdent(err error) bool {
	var rpc *goplsclient.RPCError
	return errors.As(err, &rpc) && strings.Contains(rpc.Message, "no identifier found")
}

// noMeta: gopls v0.24.0's answer for a file its build leaves out (a tag, GOOS, cgo); it comes after the load.
func noMeta(err error) bool {
	var rpc *goplsclient.RPCError
	return errors.As(err, &rpc) && strings.Contains(rpc.Message, "no package metadata for file")
}

// recheck runs once a send's question is over (answered: gopls answered
// it, "no identifier found" included). gopls reads the disk itself, after
// the walk read it: f.sent may name bytes gopls never read. (a) A batch's
// files are hashed again from disk, and each whose bytes are not those
// recorded goes again; a batch whose question was not answered goes again
// whole (gopls may read it later). (b) After a load, the first answered
// question stats every file of the load's table, and each whose mtime is
// not before loadSince goes again. Neither takes f.mu: the files found are
// queued and applied by the next send or asIs. mtime only ever sends more
// (R64): a file it passes was read by the walk before the load. The disk
// work is bounded by ctx and recheckBudget (checked): a file not reached in
// time goes again.
func (fr *Front) recheckCtx(ctx context.Context, f *folder, cl *goplsclient.Client, b *batch, answered bool) {
	if b != nil {
		again := b.paths
		if answered {
			again = fr.checked(ctx, b.paths, func(p string) bool { return onDisk(b.snap, p) })
		}
		ms := make([]mark, len(again))
		for i, p := range again {
			blob, ok := b.snap.Files[p]
			ms[i] = mark{cl: cl, path: p, blob: blob, absent: !ok}
		}
		f.queue(ms)
	}
	ld := f.load.Load()
	if !answered || ld == nil || ld.cl != cl {
		return
	}
	paths := slices.Collect(maps.Keys(ld.table))
	again := fr.checked(ctx, paths, func(p string) bool {
		fi, err := diskguard.Lstat(filepath.Join(f.root, filepath.FromSlash(p)))
		return err == nil && fi.ModTime().UnixNano() < ld.since
	})
	ms := make([]mark, len(again))
	for i, p := range again {
		ms[i] = mark{cl: cl, path: p, blob: ld.table[p]}
	}
	f.queue(ms)                                        // before the load is cleared: asIs applies them
	if !f.load.CompareAndSwap(ld, nil) || f.r == nil { // first, so asIs sees them once it sees no load
		return // a later load's sweep tells; a Front asked directly has no handles
	}
	var tells []func()
	withLock(&f.r.mu, func() { // a gopls no longer live tells nothing (its load cleared is harmless)
		if f.r.cl != cl || !f.in {
			return
		}
		withLock(&fr.mu, func() {
			fr.setStatusLocked(f, StatusReady) // answered's, first: whichever query swept (Rename answers after)
			for h := range fr.handles {
				if fn := h.loaded.Load(); h.root == f.root && fn != nil && *fn != nil { // the func set at the sweep
					tells = append(tells, func() { // fed when it runs (SetMode, Release since)
						if h.feeds() {
							(*fn)()
						}
					})
				}
			}
		})
	})
	for _, tell := range tells {
		safego.Go("lookup/front: telling a load swept", fr.die, tell) // off the query, as a status is
	}
}

// recheck is recheckCtx with no deadline but recheckBudget.
func (fr *Front) recheck(f *folder, cl *goplsclient.Client, b *batch, answered bool) {
	fr.recheckCtx(context.Background(), f, cl, b, answered)
}

// recheckBudget bounds recheck's disk work in one question (a stalled
// mount): about twice an 18k-file batch's re-hash on a loaded machine.
const recheckBudget = 2 * time.Second

// checked runs ok on each path on a helper goroutine, waiting until ctx
// ends or recheckBudget passes, and returns the paths ok refused or did
// not reach in time. A helper still stuck in a read is left behind; it
// records nothing once given up on.
func (fr *Front) checked(ctx context.Context, paths []string, ok func(string) bool) []string {
	var mu sync.Mutex
	n, stop := 0, false // paths[:n] done, under mu
	var bad []string
	done := make(chan struct{})
	carried := diskguard.Carry() // the question waits: the helper's reads are its (R102)
	safego.Go("lookup/front: recheck", fr.die, func() {
		defer close(done)
		defer carried.As()()
		for _, p := range paths {
			good, quit := ok(p), false
			withLock(&mu, func() {
				if quit = stop; !quit {
					if !good {
						bad = append(bad, p)
					}
					n++
				}
			})
			if quit {
				return
			}
		}
	})
	t := time.NewTimer(recheckBudget)
	defer t.Stop()
	select {
	case <-done:
	case <-ctx.Done():
	case <-t.C:
	}
	mu.Lock()
	defer mu.Unlock()
	stop = true
	return append(slices.Clip(bad), paths[n:]...)
}

// onDisk: p's bytes on disk now are those snap recorded, or p is absent
// from both. A plain read (5x a walk's per-file checks): a path the walk
// would no longer read (a symlink, a nested root) is missing from the next
// snapshot, and its deletion goes then.
func onDisk(snap *workspace.Snapshot, p string) bool {
	b, err := diskguard.ReadFile(filepath.Join(snap.ID.Root, filepath.FromSlash(p)))
	want, ok := snap.Files[p]
	if !ok {
		return errors.Is(err, fs.ErrNotExist)
	}
	return err == nil && workspace.Blob(sha256.Sum256(b)) == want
}

// asIs is feed for a question that sends nothing (answer first): gopls
// must hold f already, with no overlay open, and snap's Go-relevant files
// be exactly those last sent to it (f.sent, compared in place: nothing
// built per Go file); else a lookup.NotAsIs, and the question walks first.
func (fr *Front) asIs(_ context.Context, f *folder, cl *goplsclient.Client, snap *workspace.Snapshot) (lookup.Answer, error) {
	n, nd := unfed(snap)
	f.mu.Lock()
	defer f.mu.Unlock()
	// The load first: recheck queues a sweep's marks, then clears the load,
	// so marks applied after a nil load include that sweep's.
	loading := f.load.Load() != nil
	f.applyMarks()
	switch {
	case f.loaded != cl, loading: // not added, or its load not yet answered and swept (recheck)
		return lookup.Answer{}, &lookup.NotAsIs{Why: "gopls loading"}
	case len(f.ov) > 0: // an overlay: its text, or a closed one's, is not in sent
		return lookup.Answer{}, &lookup.NotAsIs{Why: "unsaved buffer"}
	case !asSent(f.sent, snap): // a file changed, or one unsent (a closed overlay)
		return lookup.Answer{}, &lookup.NotAsIs{Why: "other"}
	}
	return lookup.Answer{Build: f.env.build, Unfed: n, UnfedDirs: nd, GoRoot: f.env.goroot, ModCache: f.env.modcache, GoVersion: f.env.version}, nil
}

// asSent: diff(sent, snap's Go-relevant files) is empty, with no allocation.
func asSent(sent map[string]workspace.Blob, snap *workspace.Snapshot) bool {
	n := 0
	for p, b := range snap.Files {
		if goRelevant(p) {
			if got, ok := sent[p]; !ok || got != b {
				return false
			}
			n++
		}
	}
	return n == len(sent) // and none in sent that snap lacks
}

// answered: gopls cl answered a question in f; a worktree it was loading
// is ready.
func (fr *Front) answered(f *folder, cl *goplsclient.Client) {
	withLock(&f.r.mu, func() { // statuses change under it (tell)
		if f.r.cl != cl || !f.in {
			return
		}
		f.r.crashes = 0                                                 // an answer: the next failure restarts at once
		withLock(&fr.mu, func() { fr.setStatusLocked(f, StatusReady) }) // a handle that came back since is told too (push sends a change only)
	})
}

// GoRelevant: the files whose changes gopls must hear about (.go, go.mod,
// go.sum, go.work, go.work.sum); Open and Close ignore any other.
func GoRelevant(name string) bool { return goRelevant(name) }

func goRelevant(name string) bool { return lookup.GoRelevant(name) }

// unfed counts what gopls may load that snap lacks, whose edits
// therefore never reach gopls (R49b), as of snap, with no file system
// call: files, the Go-relevant gitignored files, files over
// workspace.MaxFile and symlinks the snapshot's walk skipped; dirs, the
// collapsed untracked folders it did not list, which may hold Go files.
// A gitignored folder is neither walked nor counted: ignoring it is the
// person's choice, and gopls skipping its edits is expected (manager's
// ruling, 2026-11-26). Nothing under ".x", "_x", testdata or
// node_modules (gopls skips them).
func unfed(snap *workspace.Snapshot) (files, dirs int) {
	ign, _ := snap.IgnoredPaths()
	for _, p := range slices.Concat(ign, snap.Skipped.TooLarge, snap.Skipped.Symlinks) {
		if goRelevant(p) && goVisible(p) {
			files++
		}
	}
	for _, f := range snap.Skipped.Collapsed {
		if goVisible(f.Dir) {
			dirs++
		}
	}
	return files, dirs
}

// goVisible: no element of the slash path p starts with "." or "_" or is
// testdata or node_modules.
func goVisible(p string) bool {
	for _, e := range strings.Split(p, "/") {
		if e == "" || e[0] == '.' || e[0] == '_' || e == "testdata" || e == "node_modules" {
			return false
		}
	}
	return true
}

// classify maps a client error to the Answerer's errors.
func (fr *Front) classify(r *repo, cl *goplsclient.Client, err error) error {
	switch {
	case errors.Is(err, lookup.ErrRetry):
		return err
	case errors.Is(err, goplsclient.ErrExited):
		fr.stopRepo(r, cl, StatusFailed, nil)
		return &lookup.RetryError{Reason: "crashed"}
	case errors.Is(err, goplsclient.ErrClosed):
		return &lookup.RetryError{Reason: "restarting"}
	case noIdent(err):
		return lookup.ErrNoIdent
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	}
	return fmt.Errorf("gopls: %w", err)
}

func diff(root string, old, cur map[string]workspace.Blob) []goplsclient.FileEvent {
	var ev []goplsclient.FileEvent
	abs := func(rel string) string { return filepath.Join(root, filepath.FromSlash(rel)) }
	for p, b := range cur {
		if ob, ok := old[p]; !ok {
			ev = append(ev, goplsclient.FileEvent{Path: abs(p), Type: goplsclient.FileCreated})
		} else if ob != b {
			ev = append(ev, goplsclient.FileEvent{Path: abs(p), Type: goplsclient.FileChanged})
		}
	}
	for p := range old {
		if _, ok := cur[p]; !ok {
			ev = append(ev, goplsclient.FileEvent{Path: abs(p), Type: goplsclient.FileDeleted})
		}
	}
	return ev
}

// goEnv is what one `go env` in a folder says, run with gopls's own
// environment once per gopls start (feed): the build gopls answers for,
// and the roots an External location must lie under.
type goEnv struct {
	build            string // "GOOS/GOARCH" (plus " tags=..." from GOFLAGS); "" if unknown
	goroot, modcache string // real paths; "" when unset, relative or unresolvable
	version          string // GOVERSION, "go1.25.1"
}

// goBuild is goEnvIn's build.
func goBuild(dir string, env []string) string { return goEnvIn(dir, env).build }

// goEnvIn runs `go env` in dir with env (nil: this process's, as gopls
// gets it). The go binary is the one gopls runs: the same PATH, the same
// working directory, so a version manager's shim picks the same Go.
func goEnvIn(dir string, env []string) goEnv {
	cmd := gocmd.Command(env, "env", "GOROOT", "GOMODCACHE", "GOVERSION", "GOOS", "GOARCH", "GOFLAGS")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return goEnv{}
	}
	lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
	for len(lines) < 6 {
		lines = append(lines, "")
	}
	g := goEnv{goroot: realRoot(lines[0]), modcache: realRoot(lines[1]), version: lines[2]}
	if lines[3] == "" || lines[4] == "" {
		return g
	}
	g.build = lines[3] + "/" + lines[4]
	for _, f := range strings.Fields(lines[5]) { // GOFLAGS entries are -flag=value
		if t, ok := strings.CutPrefix(strings.TrimLeft(f, "-"), "tags="); ok {
			g.build += " tags=" + t
		}
	}
	return g
}

// realRoot: a root is used only if non-empty, absolute and resolvable.
func realRoot(p string) string {
	if p == "" || !filepath.IsAbs(p) {
		return ""
	}
	r, err := diskguard.EvalSymlinks(p)
	if err != nil {
		return ""
	}
	return r
}

// outsideFile is p's real path if it is a regular file under the roots
// this gopls reported at its start: the one exception to asking only
// inside the worktree (an External file asked from, read-only).
func outsideFile(p string, g goEnv) (string, error) {
	real, err := diskguard.EvalSymlinks(p)
	if err == nil && (under(real, g.goroot) || under(real, g.modcache)) {
		if fi, err := diskguard.Stat(real); err == nil && fi.Mode().IsRegular() {
			return real, nil
		}
	}
	return "", fmt.Errorf("%w: not under this gopls's GOROOT or GOMODCACHE", lookup.ErrOutside)
}

// under: p lies below root by whole path components.
func under(p, root string) bool {
	return root != "" && strings.HasPrefix(p, root+string(filepath.Separator))
}
