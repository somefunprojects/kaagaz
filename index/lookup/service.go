package lookup

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/somefunprojects/kaagaz/index"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/fileid"
	"github.com/somefunprojects/kaagaz/wire"
)

type service struct {
	ws    *workspace.Workspace
	ls    Answerer
	env   goEnv  // the External roots when an answer names none (SetGoEnv: tests' fakes)
	root  string // the workspace root (realpath)
	names *fileid.Names
}

// New returns the Service of ws. ls may be nil: then refs, definitions
// and implementations say ErrOff. The External roots come with each
// answer, from the `go env` of the gopls that gave it (Answer.GoRoot,
// ModCache), never from this process's own. A folder's workspace
// (workspace.OpenFolder) answers search only: ls is not asked, no `go env`
// runs, and refs, definitions and implementations say NoteFolder.
func New(ws *workspace.Workspace, ls Answerer) Service {
	root := ws.ID().Root
	if ws.ID().Folder {
		return &service{ws: ws, root: root, names: fileid.New(root)}
	}
	return &service{ws: ws, ls: ls, root: root, names: fileid.New(root)}
}

func (s *service) Lookup(ctx context.Context, r Request) (*Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r.Kind == KindSearch {
		if r.Pos != nil || r.Name != "" || r.Limit != 0 {
			return nil, fmt.Errorf("%w: search takes a query only", ErrBadRequest)
		}
		if r.Query.Pattern == "" {
			return nil, index.ErrEmptyPattern
		}
		snap, err := s.ws.Refresh(ctx)
		if err != nil {
			return nil, err
		}
		ir, err := index.Text(ctx, snap, r.Query)
		if err != nil {
			return nil, err
		}
		return s.fromIndex(r, ir, ""), nil
	}
	begun := time.Now() // the budget counts from here: the refresh's wait is part of it
	if r.Kind != KindRefs && r.Kind != KindDef && r.Kind != KindImpl {
		return nil, fmt.Errorf("%w: unknown kind", ErrBadRequest)
	}
	if s.ws.ID().Folder {
		return &Result{Kind: r.Kind, Fallback: NoteFolder, Notes: []string{NoteFolder}}, nil
	}
	if r.Kind == KindImpl && r.Pos == nil {
		return nil, fmt.Errorf("%w: implementations take a position", ErrBadRequest)
	}
	if r.Pos == nil && r.Name == "" || r.Query != (index.Query{}) {
		return nil, fmt.Errorf("%w: refs and def take a name (Foo or pkg.Foo)", ErrBadRequest)
	}
	at, outside, err := s.pos(r)
	if err != nil {
		return nil, err
	}

	// One snapshot per query (R49b): gopls is fed from it, and the guard,
	// classes and freshness read it. By name: one definition goes to gopls
	// by its position; otherwise the index lists the candidates (none,
	// several, or one in an unsaved file: R67a) and gopls is not asked.
	snap, err := s.ws.Refresh(ctx)
	if err != nil {
		return nil, err
	}
	if r.Pos == nil {
		defs, err := index.Definitions(ctx, snap, r.Name)
		if err != nil {
			return nil, err
		}
		if defs.Changed {
			return s.fromIndex(r, defs, ""), nil
		}
		note := byNameNote(r.Name, defs.Hits)
		if len(defs.Hits) == 1 {
			h := defs.Hits[0]
			at = Pos{Path: h.Path, Line: h.Line, Col: h.Col}
			if _, dirty := r.Dirty[h.Path]; dirty { // R67a: gopls would read at in other text
				note = h.Path + NoteUnsavedDef
			}
		}
		if note != "" { // the index's candidates, never a guess: gopls is not asked
			res := s.fromIndex(r, defs, note)
			stamp(snap, res.Hits)
			if r.Kind == KindRefs {
				res.Notes = append(res.Notes, NoteCandidates)
			}
			return res, nil
		}
	}
	switch {
	case path.Ext(at.Path) != ".go":
		return refusal(r, snap, "", "no language server for "+extName(at.Path)), nil
	case s.ls == nil:
		return refusal(r, snap, "", ErrOff.Error()), nil
	}
	return s.askGopls(ctx, r, at, outside, snap, begun, false)
}

// pos is r's position by its workspace name; outside: asked from an
// External file (gopls checks it is under its roots, front).
func (s *service) pos(r Request) (at Pos, outside bool, err error) {
	if r.Pos == nil {
		return Pos{}, false, nil
	}
	rel, err := s.rel(r.Pos.Path)
	if _, in := s.name(r.Pos.Path); !in && errors.Is(err, ErrOutside) && filepath.IsAbs(r.Pos.Path) && path.Ext(r.Pos.Path) == ".go" { // not the root's at all (a .git inside it stays refused, R48)
		rel, err, outside = filepath.Clean(r.Pos.Path), nil, true
	}
	if err != nil {
		return Pos{}, false, err
	}
	if r.Pos.Line < 1 || r.Pos.Col < 1 {
		return Pos{}, false, fmt.Errorf("%w: line and column are 1-based", ErrBadRequest)
	}
	return Pos{Path: rel, Line: r.Pos.Line, Col: r.Pos.Col}, outside, nil
}

func (s *service) LookupFast(ctx context.Context, r Request) (*Result, Confirm, error) {
	begun, last := time.Now(), s.ws.Last()
	at, outside, err := s.pos(r)
	_, dirty := r.Dirty[at.Path]
	quiet := err == nil && r.Kind == KindDef && r.Pos != nil && s.ls != nil && !outside && !dirty && path.Ext(at.Path) == ".go"
	fresh := quiet && last == nil
	if fresh { // no walk yet: this one, then as after any
		if last, err = s.ws.Refresh(ctx); err != nil {
			return nil, nil, err
		}
	}
	if !quiet {
		why := NoteWalkedOther
		switch {
		case err != nil || r.Kind != KindDef || r.Pos == nil || s.ls == nil || path.Ext(at.Path) != ".go": // its refusal says why
			why = ""
		case dirty:
			why = NoteWalked + "unsaved buffer"
		}
		res, err := s.Lookup(ctx, r)
		return Walked(res, why), nil, err
	}
	// the asked file changed since last: asked as is only for gopls's refusal
	// (its answer is of other text than finish reads: the clean-tab hole), briefly
	q, changed := r, !last.Unchanged(at.Path)
	if changed {
		q.Budget = time.Second
	}
	res, err := s.askGopls(ctx, q, at, false, last, begun, true)
	if err != nil {
		return nil, nil, err
	}
	if res.Fallback == NoteWalked+"gopls crashed" { // in the host's exact walk words
		res.Fallback = NoteWalked + "gopls not running"
	}
	away := strings.TrimPrefix(res.Fallback, NoteWalked) // the as-is check's reason
	switch {
	case slices.Contains([]string{"gopls not running", "gopls loading"}, away) && len(r.Dirty) == 0:
		if by, err := s.byName(ctx, r, at, last, fresh); by != nil || err != nil {
			return by, nil, err
		}
		fallthrough // the index has none: walk-first
	case changed || !res.TimedOut && (!allFresh(res, true) || res.Fallback != "" || res.Hits[0].External && res.Hits[0].Lib == ""): // that one is no jump
		why := whyNotFast(res)
		if changed {
			why = NoteWalkedOther
		}
		if fresh && res.Fallback == ErrElsewhere.Error() { // the walk just made: Lookup's answer
			return Walked(res, why), nil, nil
		}
		res, err := s.Lookup(ctx, r) // walk-first: nothing unconfirmed is shown
		if res != nil && res.Layer == index.LayerLanguageServer && (why == NoteWalked+"gopls not running" || why == NoteWalkedLoading) {
			why = "" // gopls answered: its state word is no longer true
		}
		return Walked(res, why), nil, err
	case res.TimedOut: // not ready: no walk-first after it
		return res, nil, nil
	}
	return res, func(ctx context.Context) (*Result, bool, error) {
		fresh, err := s.ws.RefreshAfter(ctx, begun)
		if err != nil {
			return nil, false, err
		}
		if !goChanged(last, fresh) {
			return res, true, nil
		}
		again, err := s.askGopls(ctx, r, at, false, fresh, time.Now(), false)
		switch {
		case err != nil:
		case len(again.Hits) == 0 && (again.Fallback != "" || again.Dropped > 0 || again.TimedOut): // a refusal, not "none"
			return nil, false, errors.New(cmp.Or(again.Fallback, "asked again, its answer dropped"))
		case len(again.Hits) > 0 && !allFresh(again, false): // any not fresh: not confirmed, never "same"
			return nil, false, errors.New("asked again, not a fresh answer")
		}
		return again, false, err
	}, nil
}

// byName answers a definition click at at while gopls does not hold the
// worktree (not running, crashed too, or loading it): the index's
// definitions of the name there, at once, from a walk made now (R64: snap
// when fresh, never an older Last), saying NoteByName only. nil when the index has none,
// or pkg.Name's pkg is imported from beyond the worktree (beyond): then the
// click waits for gopls.
// The caller starts gopls (lookup/serve's warm): the next click asks it.
func (s *service) byName(ctx context.Context, r Request, at Pos, snap *workspace.Snapshot, fresh bool) (*Result, error) {
	if !fresh {
		var err error
		if snap, err = s.ws.Refresh(ctx); err != nil {
			return nil, err
		}
	}
	name := cmp.Or(r.Name, index.IdentAt(snap, at.Path, at.Line, at.Col))
	if name == "" || beyond(snap, at) { // beyond: never in the index, so gopls's place
		return nil, nil
	}
	defs, err := index.Definitions(ctx, snap, name)
	if err != nil || defs.Changed || len(defs.Hits) == 0 {
		return nil, err
	}
	fallback := NoteByName
	if first := proven(snap, at, name, defs); first != "" { // the order only: one stays one, several stay several
		fallback += " · " + first
	}
	res := s.fromIndex(r, defs, fallback)
	stamp(snap, res.Hits)
	return res, nil
}

// WalkWord is why, a walk's word, for an answer of layer and fallback:
// NoteWalkedElsewhere for the index's answer while another process holds
// gopls; "" stays "" (none added).
func WalkWord[L ~string](layer L, fallback, why string) string {
	if why != "" && string(layer) == string(index.LayerIndex) && fallback == ErrElsewhere.Error() {
		return NoteWalkedElsewhere
	}
	return why
}

// whyNotFast is why gopls's answer res, asked as is, is no jump: a word
// only where its case proves it, else other.
func whyNotFast(res *Result) string {
	switch {
	case strings.HasPrefix(res.Fallback, NoteWalked): // NotAsIs
		return res.Fallback
	case allFresh(res, false) && !allFresh(res, true): // all fresh, more than one place
		return NoteWalked + "several places"
	case res.Fallback == "" && !res.Changed && !res.Truncated && res.Dropped == 0 && len(res.Hits) > 0 &&
		!slices.ContainsFunc(res.Hits, func(h Hit) bool { return !h.PkgName || elsewhere(res, h) }): // one unaliased spec
		return NoteWalked + "package name"
	}
	return NoteWalkedOther
}

// Walked ends res's notes with note, why a definition click walked first
// ("" adds none); notes already there stay first. A walk's index answer because
// another process holds gopls says so (NoteWalkedElsewhere).
func Walked(res *Result, note string) *Result {
	if res != nil {
		note = WalkWord(res.Layer, res.Fallback, note)
	}
	if res != nil && note != "" && res.Layer != "" { // no layer: nothing walked (lookups off)
		res.Notes = append(res.Notes, note)
	}
	return res
}

// allFresh: gopls's hits, every one fresh (not Stale, so whole and converted,
// or an import spec finish proved (importOf); not moved on disk), none dropped, nothing changed; one: all at one place
// (gopls may name it twice).
func allFresh(res *Result, one bool) bool {
	if res.Layer != index.LayerLanguageServer || res.Changed || res.Stale || res.Dropped > 0 || len(res.Hits) == 0 {
		return false
	}
	for _, h := range res.Hits {
		if h.Stale || h.Unconverted && h.External || h.Fed == FedMoved || one && elsewhere(res, h) {
			return false
		}
	}
	return true
}

// elsewhere: h is not at res's first hit's place.
func elsewhere(res *Result, h Hit) bool {
	return h.Path != res.Hits[0].Path || h.Line != res.Hits[0].Line || h.Col != res.Hits[0].Col
}

// GoRelevant: the files whose changes gopls must hear about (.go, go.mod,
// go.sum, go.work, go.work.sum).
func GoRelevant(name string) bool {
	switch path.Base(name) {
	case "go.mod", "go.sum", "go.work", "go.work.sum":
		return true
	}
	return strings.HasSuffix(name, ".go")
}

// goChanged: a Go-relevant file differs, came or went between a and b
// (the feed's rule: a file that left Files counts).
func goChanged(a, b *workspace.Snapshot) bool {
	for p, blob := range b.Files {
		if was, ok := a.Files[p]; GoRelevant(p) && (!ok || was != blob) {
			return true
		}
	}
	for p := range a.Files {
		if _, ok := b.Files[p]; GoRelevant(p) && !ok {
			return true
		}
	}
	return false
}

// NotReady is the answer's one line when gopls gave none within budget.
func NotReady(budget time.Duration) string {
	return fmt.Sprintf("%s within %s: ask again", NoteNotReady, budget)
}

// refusal is an answer with no hits: why, and the layer that said so ("":
// none answered).
func refusal(r Request, snap *workspace.Snapshot, layer index.Layer, why string) *Result {
	return &Result{Workspace: snap.ID, Kind: r.Kind, Layer: layer, Fallback: why, Notes: []string{why}, Checked: snap.Checked}
}

// LookupHover is hover as is. When leg 1 says to (the tab ahead of the
// walk, or the as-is check refused), it walks once and asks again, sending
// first (HoverSender), once.
func (s *service) LookupHover(ctx context.Context, r Request) (string, string, error) {
	again := false
	text, why, err := s.hover(ctx, r, nil, &again)
	if hs, ok := s.ls.(HoverSender); ok && again {
		return s.hover(ctx, r, hs)
	}
	return text, why, err
}

// hover is gopls's hover at r.Pos asked as LookupFast's leg 1 asks a
// definition: on Last, no walk, the asked file Last's on disk before and
// after the call, gopls holding Last as sent (Hoverer, as AsIs); with hs,
// on a walk made now, sent first. Leg 1 sets again when leg 2 is to run.
func (s *service) hover(ctx context.Context, r Request, hs HoverSender, again ...*bool) (string, string, error) {
	if err := ctx.Err(); err != nil || r.Pos == nil { // the context's first
		return "", "", cmp.Or(err, fmt.Errorf("%w: hover takes a position", ErrBadRequest))
	}
	hv, ok := s.ls.(Hoverer)
	at, outside, err := s.pos(r)
	last := s.ws.Last()
	switch {
	case err != nil || ctx.Err() != nil: // the context's first
		return "", "", cmp.Or(ctx.Err(), err)
	case !ok || outside || path.Ext(at.Path) != ".go":
		return "", ErrOff.Error(), nil
	case r.Seen == (workspace.Blob{}): // no text shown to tie an answer to
		return "", "not the text shown", nil
	case last == nil || hs != nil && last.Files[at.Path] == (workspace.Blob{}): // never walked (gitignored, large, a symlink): never sent
		return "", "changed since walked", nil
	case hs == nil && (last.Files[at.Path] == r.Seen) != last.Unchanged(at.Path): // the tab not reloaded, or behind the walk: no walk
		return "", "not the text shown", nil
	case hs == nil && last.Files[at.Path] != r.Seen: // the tab ahead of the walk (saved, reloaded): leg 2
		again = append(again, new(bool))
		*again[0] = true
		return "", "changed since walked", nil
	}
	ask, qctx := hv.Hover, ctx
	if hs != nil {
		if rd, ok := hs.(interface{ HoverReady() string }); ok {
			if why := rd.HoverReady(); why != "" { // gopls not running or not loaded: no walk
				return "", why, nil
			}
		}
		if last, err = s.ws.Refresh(ctx); cmp.Or(err, ctx.Err()) != nil { // a move during the walk sends nothing
			return "", "", cmp.Or(err, ctx.Err())
		}
		if last.Files[at.Path] != r.Seen { // changed again since the rest: nothing sent
			return "", "not the text shown", nil
		}
		var cancel context.CancelFunc // a move never cuts a send begun: its answer is dropped
		qctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), wire.DefaultBudget)
		defer cancel()
		ask = hs.HoverSend
	}
	text, err := ask(qctx, Loc{Path: filepath.Join(s.root, filepath.FromSlash(at.Path)), Line: at.Line, Col: at.Col}, last)
	var na *NotAsIs
	switch {
	case ctx.Err() != nil:
		return "", "", ctx.Err()
	case err == nil && !last.Unchanged(at.Path): // during the call (on leg 1: no leg 2, nothing walked)
		return "", "changed since walked", nil
	case err == nil && text == "":
		return "", "no hover", nil
	case err == nil:
		return text, "", nil
	case errors.As(err, &na): // on leg 1, leg 2 runs: HoverReady says the state's word before any walk
		again = append(again, new(bool))
		*again[0] = true
		return "", na.Why, nil
	}
	// for logs: no path, one line, 80 bytes; silent always says why
	why, _, _ := strings.Cut(err.Error(), string(filepath.Separator))
	why = display.SafeLine(cmp.Or(why, "gopls error"))
	return "", strings.ToValidUTF8(why[:min(len(why), 80)], ""), nil
}

// askGopls asks the Answerer and waits for it until r.Budget (0:
// wire.DefaultBudget) runs out: then "not ready", TimedOut. A failure is
// a refusal saying why; never an index answer.
func (s *service) askGopls(ctx context.Context, r Request, at Pos, outside bool, snap *workspace.Snapshot, begun time.Time, asIs bool) (*Result, error) {
	budget := r.Budget
	if budget <= 0 {
		budget = wire.DefaultBudget
	}
	gctx, cancel := context.WithDeadline(ctx, begun.Add(budget))
	loc := Loc{Path: filepath.Join(s.root, filepath.FromSlash(at.Path)), Line: at.Line, Col: at.Col}
	if outside {
		loc = Loc{Path: at.Path, Line: at.Line, Col: at.Col, Outside: true}
	}
	var ans Answer
	var err error
	switch im, ok := s.ls.(Implementer); {
	case r.Kind == KindDef && asIs: // answer first: gopls is sent nothing (else it walks first)
		if a, ok := s.ls.(AsIs); ok {
			ans, err = a.DefinitionAsIs(gctx, loc, snap)
		} else { // an Answerer with no feed of its own (tests' fakes)
			ans, err = s.ls.Definition(gctx, loc, snap)
		}
	case r.Kind == KindDef:
		ans, err = s.ls.Definition(gctx, loc, snap)
	case r.Kind != KindImpl:
		ans, err = s.ls.References(gctx, loc, snap)
	case ok:
		ans, err = im.Implementations(gctx, loc, snap)
	default:
		err = ErrOff
	}
	// an answer at the edge is still an answer, and so is a reason gopls gave
	timedOut := gctx.Err() != nil && (errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled))
	cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err == nil {
		return s.finish(ctx, r, at, outside, snap, ans)
	}
	var re *RetryError
	var na *NotAsIs
	switch {
	case timedOut:
		res := refusal(r, snap, "", NotReady(budget))
		res.TimedOut = true
		return res, nil
	case errors.As(err, &re):
		return refusal(r, snap, "", re.Error()), nil
	case errors.As(err, &na): // not asked: the click walks first, saying why
		return refusal(r, snap, "", na.Error()), nil
	case errors.Is(err, ErrNoIdent): // gopls answered, with its reason
		return refusal(r, snap, index.LayerLanguageServer, ErrNoIdent.Error()), nil
	case errors.Is(err, ErrElsewhere): // R49a: another process's gopls; the index answers by name
		return s.elsewhere(ctx, r, at, outside, snap)
	}
	for _, e := range []error{ErrOff, ErrRetry, ErrNoFolder, ErrIndexOnly, ErrOutside} {
		if errors.Is(err, e) {
			return refusal(r, snap, "", e.Error()), nil
		}
	}
	msg := strings.TrimPrefix(err.Error(), "gopls: ")
	if len(msg) > 80 {
		msg = msg[:80]
	}
	return refusal(r, snap, index.LayerLanguageServer, "gopls error: "+msg), nil
}

// elsewhere answers r while another process holds the repo's gopls
// (R49a): the index's definitions of the name (r.Name, else the identifier
// at a saved position), as a name gopls is not asked is answered; for
// references too, the Fallback (the strip's line) saying they are not
// references: the index has none, never by text (gopls-wait 2026-12-01).
// The front tries the lock again at the next question. Implementations
// and a file outside the root stay a refusal.
func (s *service) elsewhere(ctx context.Context, r Request, at Pos, outside bool, snap *workspace.Snapshot) (*Result, error) {
	name := r.Name
	if _, dirty := r.Dirty[at.Path]; name == "" && !dirty && !outside {
		name = index.IdentAt(snap, at.Path, at.Line, at.Col)
	}
	if name == "" || outside || r.Kind == KindImpl {
		return refusal(r, snap, "", ErrElsewhere.Error()), nil
	}
	defs, err := index.Definitions(ctx, snap, name)
	if err != nil {
		return nil, err
	}
	why := ErrElsewhere.Error()
	if r.Kind == KindRefs {
		why = NoteRefsElsewhere
	}
	res := s.fromIndex(r, defs, why)
	stamp(snap, res.Hits)
	return res, nil
}

// fromIndex wraps an index answer, applies the request's per-group limit
// and marks unsaved buffers (§6).
func (s *service) fromIndex(r Request, ir *index.Result, fallback string) *Result {
	res := &Result{Workspace: ir.Workspace, Kind: r.Kind, Layer: index.LayerIndex, Fallback: fallback,
		Counts: ir.Counts, Notes: ir.Notes, Checked: ir.Checked, Truncated: ir.Truncated, Changed: ir.Changed}
	if fallback != "" {
		res.Notes = append([]string{fallback}, res.Notes...)
	}
	hits := make([]Hit, len(ir.Hits))
	for i, h := range ir.Hits {
		hits[i] = Hit{Hit: h}
	}
	res.Hits = hits
	if r.Kind != KindSearch {
		res.Hits, res.Truncated = cut(res.Hits, r.Limit, res.Counts, res.Truncated)
	}
	s.dirtyIndex(r, res)
	return res
}

// dirtyIndex: the index reads disk only. Hits in a dirty path are Stale,
// and any dirty path makes the result Stale (§6).
func (s *service) dirtyIndex(r Request, res *Result) {
	if len(r.Dirty) == 0 {
		return
	}
	for i := range res.Hits {
		if _, ok := r.Dirty[res.Hits[i].Path]; ok {
			res.Hits[i].Stale = true
		}
	}
	res.Stale = true
	res.Notes = append(res.Notes, fmt.Sprintf("%d unsaved files not searched (the index reads disk)", len(r.Dirty)))
}

// rel turns a request path into its root-relative name. A path inside
// any .git is outside (R48): never sent to gopls.
func (s *service) rel(p string) (string, error) {
	if p == "" {
		return "", fmt.Errorf("%w: empty path", ErrBadRequest)
	}
	rel, ok := s.name(p)
	if !ok || slices.Contains(strings.Split(rel, "/"), ".git") {
		return "", ErrOutside
	}
	return rel, nil
}

// name is p's workspace name as ui names files (internal/fileid): one
// root-relative slash path for every spelling of a file inside the root,
// a symlinked spelling of the root included.
func (s *service) name(p string) (string, bool) {
	n, err := s.names.Name(p)
	if err != nil && filepath.IsAbs(p) {
		n, err = s.names.Name(fileid.Real(p))
	}
	return n, err == nil
}

func extName(p string) string {
	if e := path.Ext(p); e != "" {
		return e
	}
	return "this file"
}

// byNameNote is why a name is not asked of gopls: none or several
// definitions ("" for one).
func byNameNote(name string, hits []index.Hit) string {
	switch len(hits) {
	case 1:
		return ""
	case 0:
		return "no Go definition named " + name
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d definitions named %s:", len(hits), name)
	for i, h := range hits {
		if i == 5 {
			b.WriteString(" …")
			break
		}
		fmt.Fprintf(&b, " %s:%d:%d", h.Path, h.Line, h.Col)
	}
	return b.String()
}
