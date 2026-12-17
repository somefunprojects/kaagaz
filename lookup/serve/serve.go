// Package serve starts the lookup service an editor offers on its control
// channel (note 17): the index of the editor's git worktree and the gopls
// front, which starts gopls only on the first Go query (R49(1)). A root
// outside any git worktree gets search and quick open's file list only,
// from a folder index (workspace.OpenFolder): no gopls, no lookups by
// name or position. The
// standalone dt window and an embedded editor (embed.Editor.Serve) both
// start it here, so both keep R49a's one gopls per repo the same way.
package serve

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/somefunprojects/kaagaz/index"
	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/fileid"
	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/lookup/goplsclient"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/sock"
)

// Options are an editor's lookup settings: its mode, the limits of the
// process's front (front.Options; the last editor's nonzero ones hold),
// and where its gopls status goes (front.Handle).
type Options struct {
	Mode     front.Mode
	Idle     time.Duration
	Cap      int
	MemLimit uint64
	Status   func(front.Status)
	// WalkFirst: cmd-click's definition walks the tree before asking, as
	// before answer-first (off: answered from the last walk, confirmed after).
	WalkFirst bool
	// NoStartOnOpen: a person's own open of a Go file does not start
	// gopls (openFunc); the zero value starts it.
	NoStartOnOpen bool
}

// Lookups starts the lookup service of the worktree holding root; owner is
// the editor's wire address, written in R49a's per-repo lock. Editors of
// one process share one front (front.Shared): one gopls per repo, each
// worktree a folder; another process's editor on the repo gets
// lookup.ErrElsewhere (index answers). bufs, if not nil, lists the
// editor's unsaved buffers (names relative to root): they are fed to gopls
// before every request. A root outside any git worktree answers search
// only (Refs and Def are refused as unsupported). An error means no
// lookups (the root cannot be read). stop releases the editor's handle at
// once; gopls keeps its worktree until the idle time (front.Options.Idle).
func Lookups(root, owner string, bufs func() []ui.Unsaved) (l lookupwire.Lookups, stop func(), err error) {
	l, _, _, _, h, err := lookupsAll(root, owner, bufs, Options{})
	if err != nil {
		return nil, nil, err
	}
	return l, h.Release, nil
}

// lookups is Lookups, the editor's files as the index has them (quick
// open): names under root, sorted, and the editor's handle.
func lookups(root, owner string, bufs func() []ui.Unsaved, o Options) (l lookupwire.Lookups, paths ui.PathsFunc, h *front.Handle, err error) {
	l, paths, _, _, h, err = lookupsAll(root, owner, bufs, o)
	return l, paths, h, err
}

func lookupsAll(root, owner string, bufs func() []ui.Unsaved, o Options) (l lookupwire.Lookups, paths ui.PathsFunc, symbols ui.SymbolsFunc, rename ui.RenameFunc, h *front.Handle, err error) {
	ws, err := workspace.Open(context.Background(), root)
	if errors.Is(err, workspace.ErrNotWorktree) {
		ws, err = workspace.OpenFolder(root, folderLimits)
	}
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	folder := ws.ID().Folder // no git: search and the file list only
	sub := ""
	if real, err := filepath.EvalSymlinks(root); err == nil && !folder {
		if s, err := filepath.Rel(ws.ID().Root, real); err == nil && s != "." {
			sub = filepath.ToSlash(s) + "/"
		}
	}
	// R49a: one gopls per repo across editors, by a lock in the socket
	// directory; without that directory, no lock and no cap.
	lockDir, _ := sock.Dir()
	fr := front.Shared(front.Options{LockDir: lockDir, Owner: owner, Idle: o.Idle, Cap: o.Cap, MemLimit: o.MemLimit})
	h = fr.Handle(ws.ID().Root, o.Mode, o.Status)
	var dirty func() (map[string]int64, uint64, []string)
	if bufs != nil {
		f := &feed{bufs: bufs, ov: h, mode: h.ModeNow, root: ws.ID().Root, sub: sub}
		if folder { // Dirty for the labels, as index only: nothing to gopls
			f.ov, f.mode = noOverlay{}, func() (front.Mode, uint64) {
				m, gen := h.ModeNow()
				if m == front.ModeGopls {
					m = front.ModeIndex
				}
				return m, gen
			}
		}
		dirty = f.update
	}
	tracker := &lookupwire.FedTracker{}
	l = lookupwire.NewFedTracked(offGate{lookup.New(ws, h), h}, tracker, dirty)
	if sub != "" {
		l = rooted{l, ws.ID().Root, sub}
	}
	if folder {
		l = searchOnly{l}
	}
	// A refresh walks the tree under the index's lock (610 ms warm on
	// 100k files): cmd-click waits behind it. So the last snapshot is
	// listed at once, and refreshed only when it is over 5 s old (the
	// lookups refresh it at each query).
	paths = func(ctx context.Context, fresh bool) ([]string, error) {
		snap := ws.Last()
		switch {
		case fresh && snap != nil && time.Since(snap.Checked) < 5*time.Second:
			return nil, nil // nothing newer
		case fresh || snap == nil:
			var err error
			if snap, err = ws.Refresh(ctx); err != nil {
				return nil, err
			}
		}
		all := snap.Paths()
		out := all[:0] // the root's files only, named from it
		for _, p := range all {
			if q, ok := strings.CutPrefix(p, sub); ok {
				out = append(out, q)
			}
		}
		// A collapsed untracked folder is one row, "dir/"; choosing it
		// opens it (its files listed from the next refresh on).
		var folders map[string]int
		for _, f := range snap.Skipped.Collapsed {
			if q, ok := strings.CutPrefix(f.Dir, sub); ok && q != "" {
				if folders == nil {
					folders = map[string]int{}
				}
				folders[q] = f.Files
				out = append(out, q+"/")
			}
		}
		if folders != nil {
			sort.Strings(out)
		}
		if short := snap.Skipped.Short(); short != "" { // a folder's walk cut by a cap, folders collapsed
			return out, &ui.ListShort{Why: short, Folders: folders, Open: func(ctx context.Context, dir string) error {
				ws.OpenCollapsed(sub + dir) // false: no longer collapsed; the refresh lists it either way
				_, err := ws.Refresh(ctx)
				return err
			}}
		}
		return out, nil
	}
	symbols = func(ctx context.Context, query string, limit int) (ui.WorkspaceSymbols, error) {
		snap := ws.Last()
		if snap == nil || time.Since(snap.Checked) >= 5*time.Second {
			var err error
			if snap, err = ws.Refresh(ctx); err != nil {
				return ui.WorkspaceSymbols{}, err
			}
		}
		res, err := index.SymbolsUnder(ctx, snap, sub, query, limit)
		if err != nil {
			return ui.WorkspaceSymbols{}, err
		}
		short := res.Skipped.Short()
		var notes []string
		for _, n := range res.Notes {
			if n != "" && n != short {
				notes = append(notes, n)
			}
		}
		syms := make([]ui.WorkspaceSymbol, len(res.Symbols))
		for i, s := range res.Symbols {
			syms[i] = ui.WorkspaceSymbol{
				Name:      s.Name,
				Kind:      s.Kind,
				Container: s.Container,
				Pkg:       s.Pkg,
				Path:      s.Path,
				Line:      s.Line,
				Col:       s.Col,
				Test:      s.Test,
			}
		}
		return ui.WorkspaceSymbols{
			Symbols:   syms,
			Total:     res.Total,
			Truncated: res.Truncated,
			Changed:   res.Changed,
			Short:     short,
			Notes:     notes,
		}, nil
	}
	rename = makeRenameFunc(ws, h, tracker, dirty, folder, sub)
	return l, paths, symbols, rename, h, nil
}

func makeRenameFunc(ws *workspace.Workspace, h *front.Handle, tracker *lookupwire.FedTracker, dirty func() (map[string]int64, uint64, []string), folder bool, sub string) ui.RenameFunc {
	return func(ctx context.Context, r ui.RenameRequest) (ui.RenameResult, error) {
		if folder {
			return ui.RenameResult{}, fmt.Errorf("rename needs gopls: %s", lookup.NoteFolder)
		}
		switch h.Mode() {
		case front.ModeOff:
			return ui.RenameResult{}, fmt.Errorf("rename needs gopls: %s", lookup.NoteLookupsOff)
		case front.ModeIndex:
			return ui.RenameResult{}, errors.New("rename needs gopls: turn gopls on")
		}
		var dirtyMap map[string]int64
		var gen uint64
		if dirty != nil {
			var notes []string
			if tracker != nil {
				dirtyMap, gen, notes = tracker.Feed(dirty)
			} else {
				dirtyMap, gen, notes = dirty()
			}
			for _, n := range notes {
				if strings.Contains(n, lookup.NoteUnfed) {
					return ui.RenameResult{}, errors.New("rename refused: an unsaved file is too large to feed to gopls")
				}
				if strings.Contains(n, "still open in gopls") {
					return ui.RenameResult{}, errors.New("rename refused: a closed buffer could not be cleared from gopls")
				}
			}
			for name, rev := range dirtyMap {
				if rev < 0 && front.GoRelevant(name) {
					return ui.RenameResult{}, errors.New("rename refused: could not send unsaved edits to gopls")
				}
			}
		}
		snap, err := ws.Refresh(ctx)
		if err != nil {
			return ui.RenameResult{}, err
		}
		at := lookup.Loc{
			Path: filepath.Join(ws.ID().Root, filepath.FromSlash(sub+r.Path)),
			Line: r.Line,
			Col:  r.Col,
		}
		res, err := h.Rename(ctx, at, snap, r.NewName)
		if err != nil {
			var rpc *goplsclient.RPCError
			switch {
			case errors.Is(err, lookup.ErrOff):
				return ui.RenameResult{}, errors.New("rename needs gopls: gopls is not available")
			case errors.Is(err, lookup.ErrIndexOnly):
				return ui.RenameResult{}, errors.New("rename needs gopls: turn gopls on")
			case errors.Is(err, lookup.ErrElsewhere):
				return ui.RenameResult{}, errors.New("rename unavailable: another kaagaz window owns gopls for this repository")
			case errors.Is(err, lookup.ErrNoIdent):
				return ui.RenameResult{}, errors.New("no Go identifier at the caret to rename")
			case errors.Is(err, lookup.ErrNoFolder):
				return ui.RenameResult{}, errors.New("rename needs a Go module (go.mod or go.work)")
			case errors.As(err, &rpc):
				return ui.RenameResult{}, fmt.Errorf("rename refused by gopls: %s", rpc.Message)
			default:
				return ui.RenameResult{}, err
			}
		}
		if h.Mode() != front.ModeGopls {
			return ui.RenameResult{}, errors.New("rename needs gopls: turn gopls on")
		}
		if dirty != nil && tracker != nil && tracker.Moved(gen) {
			return ui.RenameResult{}, errors.New("rename aborted: the unsaved text fed to gopls changed while it answered; try again")
		}
		if len(res.Others) > 0 { // another editor's unsaved text: gopls renamed in it (ui/rename.go's words)
			rel, _ := filepath.Rel(filepath.Join(ws.ID().Root, sub), res.Others[0])
			return ui.RenameResult{}, fmt.Errorf("Rename refused: %s saved state differs from gopls", filepath.ToSlash(rel))
		}
		realEditorRoot := fileid.Real(filepath.Join(ws.ID().Root, filepath.FromSlash(sub)))
		out := make([]ui.RenameFileEdit, 0, len(res.Edits))
		for _, fe := range res.Edits {
			relTop, rerr := filepath.Rel(ws.ID().Root, fe.Path)
			if rerr != nil || relTop == "." || relTop == ".." || strings.HasPrefix(relTop, ".."+string(filepath.Separator)) {
				return ui.RenameResult{}, errors.New("rename refused: gopls returned an edit outside the workspace")
			}
			slashTop := filepath.ToSlash(relTop)
			relOut := slashTop
			if sub != "" {
				var ok bool
				relOut, ok = strings.CutPrefix(slashTop, sub)
				if !ok {
					return ui.RenameResult{}, errors.New("rename refused: gopls returned an edit outside the workspace")
				}
			}
			realTarget := fileid.Real(fe.Path)
			relReal, rerr := filepath.Rel(realEditorRoot, realTarget)
			if rerr != nil || relReal == "." || relReal == ".." || strings.HasPrefix(relReal, ".."+string(filepath.Separator)) {
				return ui.RenameResult{}, errors.New("rename refused: gopls returned an edit outside the workspace")
			}
			rfe := ui.RenameFileEdit{
				Path:     relOut,
				FromOpen: fe.FromOpen,
				DiskHash: fe.DiskHash,
				Edits:    make([]ui.RenameTextEdit, len(fe.Edits)),
			}
			if fe.FromOpen && dirtyMap != nil {
				rfe.FedRev = dirtyMap[slashTop]
			}
			for i, e := range fe.Edits {
				rfe.Edits[i] = ui.RenameTextEdit{Start: e.Start, End: e.End, NewText: e.NewText}
			}
			out = append(out, rfe)
		}
		return ui.RenameResult{Files: out}, nil
	}
}

// folderLimits caps a folder's walk (tests lower them).
var folderLimits = workspace.FolderLimits

// noOverlay is a folder's feed target: it never sends (the feed's mode is
// index only); if it were asked, it refuses.
type noOverlay struct{}

func (noOverlay) Open(string, int64, string) error { return lookup.ErrOff }
func (noOverlay) Close(string) error               { return nil }

// searchOnly is a folder's lookups: search; refs and def by name are
// unsupported, as on an editor with no lookups, and say why.
type searchOnly struct{ lookupwire.Lookups }

func (searchOnly) refused(op string) error {
	return wire.Errorf(wire.CodeUnsupported, "this editor does not answer %s: %s", op, lookup.NoteFolder)
}

func (s searchOnly) Refs(context.Context, wire.SymbolRequest) (wire.LookupResult, error) {
	return wire.LookupResult{}, s.refused("refs")
}

func (s searchOnly) Def(context.Context, wire.SymbolRequest) (wire.LookupResult, error) {
	return wire.LookupResult{}, s.refused("def")
}

func (s searchOnly) DefAt(context.Context, string, int, int, string) (wire.LookupResult, error) {
	return wire.LookupResult{}, s.refused("def")
}

func (s searchOnly) At(context.Context, lookup.Kind, string, int, int, string) (wire.LookupResult, error) {
	return wire.LookupResult{}, s.refused("lookups at a position")
}

// offGate refuses every lookup while the editor's mode is ModeOff: it
// gates the one method every lookup goes through (search, by name, and at
// a position: cmd-click, references, implementations, dt's), so no path
// passes it. ModeIndex is the handle's (the index answers by name,
// labelled as it always is).
type offGate struct {
	lookup.Service
	h *front.Handle
}

// LookupFast is Lookup's gate on both legs. A confirm is refused, so the
// answer marked not confirmed, when the mode left gopls or changed since
// the answer (a bounce drops the fed texts), or another gopls holds the
// worktree now (a restart).
func (g offGate) LookupFast(ctx context.Context, r lookup.Request) (*lookup.Result, lookup.Confirm, error) {
	f, ok := g.Service.(lookup.Fast)
	m, gen := g.h.ModeNow()
	if !ok || m != front.ModeGopls {
		res, err := g.Lookup(ctx, r)
		return res, nil, err
	}
	was := g.h.Gopls()
	res, conf, err := f.LookupFast(ctx, r)
	if err == nil && g.h.Mode() == front.ModeOff {
		return &lookup.Result{Kind: r.Kind, Fallback: lookup.NoteLookupsOff}, nil, nil
	}
	cl := g.h.Gopls()
	if conf != nil && was != nil && cl != was { // restarted under leg 1: walk-first
		res, err := g.Lookup(ctx, r)
		return lookup.Walked(res, lookup.NoteWalkedOther), nil, err
	}
	if conf == nil || err != nil {
		return res, nil, err
	}
	same := func() error {
		switch m2, gen2 := g.h.ModeNow(); {
		case m2 == front.ModeOff:
			return errors.New(lookup.NoteLookupsOff)
		case m2 != m || gen2 != gen:
			return errors.New("lookups mode changed")
		case g.h.Gopls() != cl:
			return errors.New("gopls restarted")
		}
		return nil
	}
	return res, func(ctx context.Context) (*lookup.Result, bool, error) {
		if err := same(); err != nil {
			return nil, false, err
		}
		res, ok, err := conf(ctx)
		if err == nil {
			err = same()
		}
		return res, ok, err
	}, nil
}

// LookupHover is the service's, gated as Lookup is (ModeOff after it too);
// a service that cannot hover says lookups off. With no confirm step, the
// mode changed under the call (LookupFast's confirm asks it) is silence.
func (g offGate) LookupHover(ctx context.Context, r lookup.Request) (string, string, error) {
	hv, ok := g.Service.(lookup.Hovers)
	m, gen := g.h.ModeNow()
	text, why, err := "", lookup.NoteLookupsOff, ctx.Err()
	if ok && m != front.ModeOff && err == nil {
		text, why, err = hv.LookupHover(ctx, r)
	}
	switch m2, gen2 := g.h.ModeNow(); {
	case err != nil || ctx.Err() != nil: // the context's (or the call's) whatever the mode did
		return "", "", cmp.Or(ctx.Err(), err)
	case m2 == front.ModeOff:
		return "", lookup.NoteLookupsOff, nil
	case text != "" && (m2 != m || gen2 != gen):
		return "", "lookups mode changed", nil
	}
	return text, why, err
}

func (g offGate) Lookup(ctx context.Context, r lookup.Request) (*lookup.Result, error) {
	if g.h.Mode() == front.ModeOff {
		return &lookup.Result{Kind: r.Kind, Fallback: lookup.NoteLookupsOff}, nil
	}
	res, err := g.Service.Lookup(ctx, r)
	if err == nil && g.h.Mode() == front.ModeOff { // turned off while it ran: nothing lands
		return &lookup.Result{Kind: r.Kind, Fallback: lookup.NoteLookupsOff}, nil
	}
	return res, err
}

// feed hands the editor's unsaved Go buffers to the front before every
// request: pulled then, so typing sends nothing and each query goes after
// the latest text, however many edits came between. A buffer saved or
// closed since the last request has its overlay closed: gopls reads the
// file from disk again; a close the front refuses is tried again before
// each request, and said while it fails. A buffer over workspace.MaxFile
// is not fed (R49b): gopls reads it from disk, and it is Dirty at -1. update
// returns the request's Dirty, the unsaved buffers by worktree name (fileid:
// a symlink's target; -1: changed, not fed), the generation, raised by every send and close
// taken (lookupwire.NewFed), and the notes for the answer.
type feed struct {
	bufs func() []ui.Unsaved
	ov   interface {
		Open(path string, version int64, text string) error
		Close(path string) error
	}
	mode      func() (front.Mode, uint64) // the editor's mode and its change count; nil: gopls
	root, sub string                      // the worktree top, and the editor's root below it ("" or "dir/")
	mu        sync.Mutex
	modeGen   uint64 // the change count sent was fed under
	names     *fileid.Names
	sent      map[string]*buffer.Snapshot // absolute path → the text fed (kept until its close is taken)
	version   int64
	gen       uint64
}

func (f *feed) update() (map[string]int64, uint64, []string) { return f.run(false) }

// run is update, or with rest a pointer rest's (rule 4, form S): while any
// buffer of the editor is unsaved (Go or not, sent or not) it closes and
// sends nothing; with none it closes what was sent, and sends nothing.
func (f *feed) run(rest bool) (map[string]int64, uint64, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	mode := front.ModeGopls
	if f.mode != nil {
		var gen uint64
		if mode, gen = f.mode(); gen != f.modeGen {
			f.modeGen, f.sent = gen, nil // the front dropped what was fed when the mode changed
			f.gen++
		}
	}
	if mode == front.ModeOff {
		return nil, f.gen, nil // lookups off: no buffer is read, nothing goes anywhere
	}
	if l, ok := f.ov.(interface{ Lost() []string }); ok { // another editor's close took them out of gopls
		for _, abs := range l.Lost() {
			delete(f.sent, abs) // sent again below if still unsaved
		}
	}
	if f.names == nil {
		f.names = fileid.New(f.root)
	}
	dirty := map[string]int64{}
	now := map[string]*buffer.Snapshot{}
	var notes []string
	large := 0
	for _, u := range f.bufs() {
		if rest { // the generation moves only by the mode change above, as in update
			return nil, f.gen, nil
		}
		name := f.sub + u.Path
		if n, err := f.names.Name(name); err == nil {
			name = n
		}
		if u.Text.Text().Len() > workspace.MaxFile { // Dirty (its hits Stale), no text of it fed
			dirty[name] = -1
			if front.GoRelevant(name) {
				large++
			}
			continue
		}
		dirty[name] = int64(u.Text.Rev())
		if !front.GoRelevant(name) || mode != front.ModeGopls { // index only: Dirty for its labels, nothing to gopls
			continue
		}
		abs := filepath.Join(f.root, filepath.FromSlash(name))
		now[abs] = u.Text
		// the text, not its snapshot: a marker's (a scroll's) is another of the same
		was := f.sent[abs]
		if was == u.Text || was != nil && was.Text().String() == u.Text.Text().String() {
			continue
		}
		f.version++
		if err := f.ov.Open(abs, f.version, u.Text.Text().String()); errors.Is(err, front.ErrNotFed) {
			delete(now, abs) // the mode changed under this feed: the count says so next time
			dirty[name] = -1
		} else if err != nil {
			display.Logf("lookups: feed %s: %v", name, err)
			delete(now, abs) // sent again next time
			dirty[name] = -1 // unsaved still, and no revision of it fed
		} else {
			f.gen++ // a send refused moved nothing
		}
	}
	unclosed := 0
	for abs := range f.sent {
		if _, ok := now[abs]; !ok {
			if err := f.ov.Close(abs); err != nil {
				display.Logf("lookups: close %s: %v", abs, err)
				now[abs], unclosed = f.sent[abs], unclosed+1 // gopls holds it still; tried again next time
			} else {
				f.gen++
			}
		}
	}
	f.sent = now
	if large > 0 {
		notes = append(notes, fmt.Sprintf("%s (%d unsaved here)", lookup.NoteUnfed, large))
	}
	if unclosed > 0 {
		notes = append(notes, fmt.Sprintf("%d saved or closed buffers are still open in gopls (it refused to close them): it may answer from their old unsaved text", unclosed))
	}
	return dirty, f.gen, notes
}

// withLookups is a control with the lookup ops: the wire server finds them
// by asserting wire.Lookups.
type withLookups struct {
	*ui.Control
	wire.Lookups
}

// Editor is what an editor's control channel serves: ctl and the lookups
// of its worktree; outside a git worktree, ctl and search (searchOnly).
// stop releases the lookups at once (Lookups).
func Editor(ctl *ui.Control, owner string) (ed wire.Editor, stop func()) {
	ed, _, stop = EditorWith(ctl, owner, Options{})
	return ed, stop
}

// EditorWith is Editor with o; h is the editor's handle (nil when the root
// cannot be read): its mode, stop-now and status. Outside a git worktree
// the mode gates search (ModeOff: nothing answers) and gopls never runs.
func EditorWith(ctl *ui.Control, owner string, o Options) (ed wire.Editor, h *front.Handle, stop func()) {
	l, h, bind, stop, err := Late(ctl.Root(), owner, ctl.Unsaved, o)
	if err != nil {
		display.Logf("lookups off: %v", err)
		return ctl, nil, func() {}
	}
	bind(ctl)
	return withLookups{ctl, l}, h, stop
}

// Late starts the lookups of root's worktree for an editor whose control
// may come later than its socket (an embedded editor with no file open
// answers dt search, refs and def at once): unsaved is the editor's open
// buffers (none before there is a control). bind gives the lookups to the
// control once it exists (cmd-click, cmd-shift-F, quick open, symbols,
// rename); a bind after stop does nothing. stop takes them back from a
// bound control and releases them at once.
func Late(root, owner string, unsaved func() []ui.Unsaved, o Options) (l wire.Lookups, h *front.Handle, bind func(*ui.Control), stop func(), err error) {
	lk, paths, symbols, rename, h, err := lookupsAll(root, owner, unsaved, o)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	var (
		mu      sync.Mutex
		bound   *ui.Control
		stopped bool
	)
	life, endLife := context.WithCancel(context.Background()) // a confirm's walk ends with stop
	bind = func(ctl *ui.Control) {
		mu.Lock()
		defer mu.Unlock()
		if stopped || bound != nil {
			return
		}
		bound = ctl
		if _, folder := lk.(searchOnly); !folder {
			ctl.SetDef(defFunc(lk)) // a folder's cmd-click says what it says with no lookups
			ctl.SetDoing(h.Doing)   // the waiting line says what gopls does
			if f, ok := lk.(lookupwire.Fast); ok && !o.WalkFirst {
				ctl.SetDefFast(defFastFunc(f, life)) // answer first, confirm after (LookDef)
			}
			if !o.NoStartOnOpen {
				ctl.SetOpened(openFunc(lk, h, root, life)) // a person's own open of a .go file starts gopls
			}
			ctl.SetHover(hoverFunc(lk, unsaved)) // a rest's hover (ui/hoverpop.go); nil when lk cannot hover
			h.SetLoaded(ctl.HoverAgain)          // a rest answered "gopls loading" asks once more
		}
		ctl.SetSearch(lk.Search) // cmd-shift-F asks what dt search asks, in-process
		ctl.SetPaths(paths)      // quick open lists the index's files, in-process
		ctl.SetSymbols(symbols)  // workspace symbols from the index, in-process
		ctl.SetRename(rename)    // Go rename via gopls, in-process
	}
	stop = func() {
		mu.Lock()
		ctl := bound
		first := !stopped
		stopped = true
		mu.Unlock()
		endLife()
		if ctl != nil && first {
			ctl.SetDef(nil)
			ctl.SetDefFast(nil)
			ctl.SetHover(nil)
			ctl.SetOpened(nil)
			ctl.SetDoing(nil)
			ctl.SetSearch(nil)
			ctl.SetPaths(nil)
			ctl.SetSymbols(nil)
			ctl.SetRename(nil)
		}
		if first {
			h.Release()
		}
	}
	return lk, h, bind, stop, nil
}

// defFunc is what the editor's cmd-click and find references ask: the
// lookups dt asks, in-process, at a buffer position.
func defFunc(l lookupwire.Lookups) ui.DefFunc {
	kinds := [...]lookup.Kind{ui.LookDef: lookup.KindDef, ui.LookRefs: lookup.KindRefs, ui.LookImpl: lookup.KindImpl}
	return func(ctx context.Context, r ui.DefRequest) (wire.LookupResult, error) {
		return l.At(ctx, kinds[r.Kind], r.Path, r.Line, r.Col, r.Name)
	}
}

// hoverFunc is the editor's hover (piece 2 binds it beside SetDefFast):
// gopls's text at a buffer position, or "" and why; nil when l cannot hover
// (rooted below the worktree: as AtFast, never answered first). Silent while
// any Go buffer is unsaved, before or after the call, as AtFast's feed asks
// again (unsaved: the editor's; none given or nil: unknown).
func hoverFunc(l lookupwire.Lookups, unsaved ...func() []ui.Unsaved) func(ctx context.Context, r ui.DefRequest) (text, why string, err error) {
	return hoverRest(l, nil, nil, unsaved...)
}

// hoverRest is hoverFunc with f's rest step (f.run(true) under tr) in the
// slot after its unsaved check; f nil: no step.
func hoverRest(l lookupwire.Lookups, f *feed, tr *lookupwire.FedTracker, unsaved ...func() []ui.Unsaved) func(ctx context.Context, r ui.DefRequest) (text, why string, err error) {
	hv, ok := l.(lookupwire.Hover)
	if !ok {
		return nil
	}
	dirty := func() bool {
		return len(unsaved) == 0 || unsaved[0] == nil || slices.ContainsFunc(unsaved[0](), func(u ui.Unsaved) bool { return front.GoRelevant(u.Path) })
	}
	slot := make(chan struct{}, 1) // one hover at a time per editor: a second waits, never sends again
	return func(ctx context.Context, r ui.DefRequest) (string, string, error) {
		if ctx.Err() == nil && dirty() { // a cancelled context: the service says so
			return "", "unsaved buffer", nil
		}
		select {
		case slot <- struct{}{}:
			defer func() { <-slot }()
			if ctx.Err() == nil && dirty() { // made unsaved while it waited
				return "", "unsaved buffer", nil
			}
		case <-ctx.Done():
		}
		if f != nil && ctx.Err() == nil {
			tr.Feed(func() (map[string]int64, uint64, []string) { return f.run(true) })
		}
		text, why, err := hv.HoverAt(ctx, r.Path, r.Line, r.Col, r.Seen)
		if text != "" && dirty() {
			return "", "unsaved buffer", nil
		}
		return text, why, err
	}
}

// defFastFunc is defFunc's answer-first definition; its confirm also ends
// with life (the lookups stopped). An answer by name while gopls loads
// (lookup.ByName) starts one warm at a time: the walk-first question,
// its answer dropped, within the budget and life, so the next click asks a
// loaded gopls. It adds no Busy.
func defFastFunc(l lookupwire.Fast, life context.Context) ui.DefFastFunc {
	var warming atomic.Bool
	at, _ := l.(interface {
		DefAt(ctx context.Context, path string, line, col int, name string) (wire.LookupResult, error)
	})
	return func(ctx context.Context, r ui.DefRequest) (wire.LookupResult, ui.Confirm, error) {
		v, conf, err := l.AtFast(ctx, r.Path, r.Line, r.Col, r.Name)
		if err == nil && strings.HasPrefix(v.Fallback, lookup.ByName) && at != nil {
			warm(&warming, life, func(ctx context.Context) { _, _ = at.DefAt(ctx, r.Path, r.Line, r.Col, r.Name) })
		}
		if conf == nil {
			return v, nil, err
		}
		return v, func(ctx context.Context) (wire.LookupResult, bool, error) {
			ctx, cancel := context.WithCancel(ctx)
			defer context.AfterFunc(life, cancel)()
			defer cancel()
			return conf(ctx)
		}, err
	}
}

// warm runs fn in the background, one at a time per busy (the click's and
// the open's are apart), within the budget and life; no Busy.
func warm(busy *atomic.Bool, life context.Context, fn func(ctx context.Context)) {
	if busy.CompareAndSwap(false, true) {
		safego.Go("lookup/serve: warm gopls", safego.Unowned, func() {
			defer busy.Store(false)
			ctx, cancel := context.WithTimeout(life, wire.DefaultBudget)
			defer cancel()
			if ctx.Err() == nil { // the editor closed meanwhile: nothing runs (R100)
				fn(ctx)
			}
		})
	}
}

// openFunc is a person's own open of a .go file (ui SetOpened; R124): the
// click's own definition at 1:1, answer dropped, starts gopls as a click
// does, at failed, elsewhere and cap too (the front's back-off holds); gopls
// answers there with no place, or "no package metadata", and either is
// ready. The stat runs off the UI goroutine, before the slot is taken.
func openFunc(l lookupwire.Lookups, h *front.Handle, root string, life context.Context) func(abs string) {
	var warming atomic.Bool
	may := func() bool { // StopNow, memory and a dead front must not start; every other status may, any added later too
		st := h.Status()
		return life.Err() == nil && h.Mode() == front.ModeGopls && !(st == front.StatusStopped && !h.ModeStopped() || st == front.StatusMemory || st == front.StatusDead)
	}
	return func(abs string) {
		rel, err := filepath.Rel(root, abs)
		if err != nil || !filepath.IsLocal(rel) || !may() {
			return
		}
		safego.Go("lookup/serve: an open's file", safego.Unowned, func() {
			if life.Err() == nil && inside(root, abs) {
				warm(&warming, life, func(ctx context.Context) {
					if may() && !h.Holds() { // again just before the ask: a stop since the act; a running or starting gopls needs nothing, whatever the status last said
						_, _ = l.DefAt(ctx, filepath.ToSlash(rel), 1, 1, "")
					}
				})
			}
		})
	}
}

// inside: abs is a regular file whose real path is under root's: no link
// out, no ".." through a link, no folder named x.go. It reads the disk.
func inside(root, abs string) bool {
	r, err1 := filepath.EvalSymlinks(root)
	p, err2 := filepath.EvalSymlinks(abs)
	rel, err3 := filepath.Rel(r, p)
	fi, err4 := os.Stat(p)
	f, err5 := os.OpenFile(p, os.O_RDONLY|syscall.O_NONBLOCK, 0) // unreadable: gopls would stay loading (no fifo wait)
	return errors.Join(err1, err2, err3, err4, err5, f.Close()) == nil && filepath.IsLocal(rel) && fi.Mode().IsRegular()
}

// rooted answers for an editor whose root is the directory sub of the
// worktree top: the one place editor paths and lookup paths meet, both
// ways, for every request. cmd-click's root-relative path becomes
// top-relative (DefAt); answers' top-relative paths become root-relative
// (fix). A hit outside the root is External (absolute, read-only), as dt
// counts it.
type rooted struct {
	lookupwire.Lookups
	top, sub string
}

func (r rooted) fix(v wire.LookupResult, err error) (wire.LookupResult, error) {
	out := 0
	conv := func(hs []wire.LookupHit) {
		for i := range hs {
			h := &hs[i]
			if h.External {
				continue
			}
			if p, ok := strings.CutPrefix(h.Path, r.sub); ok {
				h.Path = p
			} else {
				h.Path, h.External = filepath.Join(r.top, filepath.FromSlash(h.Path)), true
				out++
			}
		}
	}
	for _, g := range v.Groups {
		conv(g.Hits)
	}
	if out > 0 {
		v.Notes = append(v.Notes, fmt.Sprintf("%d hits outside the editor's root %s (full paths)", out, r.sub))
	}
	return v, err
}

func (r rooted) Search(ctx context.Context, q wire.SearchRequest) (wire.LookupResult, error) {
	return r.fix(r.Lookups.Search(ctx, q))
}

func (r rooted) Refs(ctx context.Context, q wire.SymbolRequest) (wire.LookupResult, error) {
	return r.fix(r.Lookups.Refs(ctx, q))
}

func (r rooted) Def(ctx context.Context, q wire.SymbolRequest) (wire.LookupResult, error) {
	return r.fix(r.Lookups.Def(ctx, q))
}

// At: the tab's path is under the editor's root, or an outside file's
// own absolute path (ui/libfiles.go).
func (r rooted) At(ctx context.Context, k lookup.Kind, path string, line, col int, name string) (wire.LookupResult, error) {
	return r.fix(r.Lookups.At(ctx, k, r.in(path), line, col, name))
}

// AtFast walks first: an editor rooted below the worktree is never
// answered from the last walk (its hits are fixed into its root once, by
// DefAt, and one outside the root would land as no jump).
func (r rooted) AtFast(ctx context.Context, path string, line, col int, name string) (wire.LookupResult, lookupwire.Confirm, error) {
	v, err := r.DefAt(ctx, path, line, col, name)
	return v, nil, err
}

// DefAt: as At.
func (r rooted) DefAt(ctx context.Context, path string, line, col int, name string) (wire.LookupResult, error) {
	return r.fix(r.Lookups.DefAt(ctx, r.in(path), line, col, name))
}

func (r rooted) in(path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return r.sub + path
}
