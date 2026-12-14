// Package lookupwire answers the control channel's lookup ops (wire.Lookups:
// `dt search|refs|def`, note 17 §11), and cmd-click's definition at a
// buffer position in-process (DefAt), from a lookup.Service. It is the
// only place that knows both shapes; wire imports nothing of index.
//
// Decisions:
//   - Every symbol lookup waits for gopls up to one bound, counted from the
//     request (the feed and the refresh included): dt's budget_ms,
//     else wire.DefaultBudget (cmd-click's DefAt and At too, unless the
//     person moves on first, R72); then "not ready" (TimedOut). Dirty is
//     the editor's unsaved buffers, from the feed given to New
//     (lookup/serve), which fed them to gopls first.
//   - Layer "language server" is "gopls" on the wire, "index" stays.
//   - Groups are all three, in group order, even when empty, so a script
//     reads one shape; the hits of a group are the Result's hits of that
//     group, in the Result's order.
//   - gopls holds one text per file, the last fed: an answer from it is
//     given only if no other request's feed changed that text meanwhile
//     (R75 b). Else none, with Changed and why in Fallback.
//   - Errors: lookup.ErrBadRequest, index.ErrEmptyPattern, a bad regular
//     expression → bad-request (a negative limit is the default, a budget
//     of 0 or less wire.DefaultBudget);
//     lookup.ErrOutside → outside; a context error passes as is (the
//     channel answers it closed). Every layer failure is already a Fallback in the Result.
package lookupwire

import (
	"context"
	"errors"
	"fmt"
	"regexp/syntax"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/somefunprojects/kaagaz/index"
	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/wire"
)

// Lookups is the channel's lookup ops and cmd-click's.
type Lookups interface {
	wire.Lookups
	// DefAt is the definition of name at a buffer position (path
	// root-relative, line and col 1-based, col in bytes): cmd-click,
	// in-process only (R68: dt asks by name).
	DefAt(ctx context.Context, path string, line, col int, name string) (wire.LookupResult, error)
	// At is DefAt for kind k (KindDef or KindRefs: find references).
	At(ctx context.Context, k lookup.Kind, path string, line, col int, name string) (wire.LookupResult, error)
}

// Fast is cmd-click's definition answered first and confirmed after.
type Fast interface {
	// AtFast is DefAt answered from the last snapshot when the service may
	// (lookup.Fast); then confirm walks and checks it: same, or the answer
	// asked again. confirm nil: the answer is DefAt's.
	AtFast(ctx context.Context, path string, line, col int, name string) (v wire.LookupResult, confirm Confirm, err error)
}

// Hover: HoverAt is gopls's plain hover text at a buffer position, or ""
// and why (lookup.Hovers). Nothing is fed: an unsaved text is the caller's.
type Hover interface {
	HoverAt(ctx context.Context, path string, line, col int, seen [32]byte) (text, why string, err error)
}

// Confirm is AtFast's check of its answer, waited for up to the budget.
type Confirm func(ctx context.Context) (v wire.LookupResult, same bool, err error)

// New returns svc as the channel's lookup interface. feed, if not nil, runs
// before every request and returns its Dirty map and notes for the answer
// (said when a layer answered). It cannot say whether it changed what gopls
// holds, so every feed counts as a change (NewFed says).
func New(svc lookup.Service, feed func() (map[string]int64, []string)) Lookups {
	if feed == nil {
		return NewFed(svc, nil)
	}
	var gen uint64 // the feed runs under fedText's lock
	return NewFed(svc, func() (map[string]int64, uint64, []string) {
		gen++
		dirty, notes := feed()
		return dirty, gen, notes
	})
}

// NewFed is New for a feed that also returns its generation: a number it
// raises whenever it sends gopls a text or closes one.
func NewFed(svc lookup.Service, feed func() (dirty map[string]int64, gen uint64, notes []string)) Lookups {
	return NewFedTracked(svc, &FedTracker{}, feed)
}

// NewFedTracked is NewFed sharing tracker with sibling gopls operations (such
// as rename) so every overlay update advances one generation counter (R75b).
func NewFedTracked(svc lookup.Service, tracker *FedTracker, feed func() (dirty map[string]int64, gen uint64, notes []string)) Lookups {
	if tracker == nil {
		tracker = &FedTracker{}
	}
	return lookups{svc, feed, tracker}
}

type lookups struct {
	svc  lookup.Service
	feed func() (map[string]int64, uint64, []string)
	text *FedTracker
}

// noteFedMoved is the Fallback of an answer dropped for another's feed.
const noteFedMoved = "the unsaved text fed to gopls changed while it answered: ask again"

// FedTracker tracks whose text gopls answers in: the generation last fed. A
// request's answer is its own while that is still the one it fed.
type FedTracker struct {
	mu  sync.Mutex // held across each feed, so generations only rise
	gen uint64
}

// Feed runs fn under the tracker lock and records the returned generation.
func (t *FedTracker) Feed(fn func() (map[string]int64, uint64, []string)) (map[string]int64, uint64, []string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	dirty, gen, notes := fn()
	t.gen = gen
	return dirty, gen, notes
}

// Moved reports whether the recorded generation has changed since gen.
func (t *FedTracker) Moved(gen uint64) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.gen != gen
}

func (l lookups) Search(ctx context.Context, r wire.SearchRequest) (wire.LookupResult, error) {
	q := index.Query{Pattern: r.Pattern, Regexp: r.Regexp, IgnoreCase: r.IgnoreCase, Limit: r.Limit}
	return l.lookup(ctx, lookup.Request{Kind: lookup.KindSearch, Query: q})
}

func (l lookups) Refs(ctx context.Context, r wire.SymbolRequest) (wire.LookupResult, error) {
	return l.symbol(ctx, lookup.KindRefs, r)
}

func (l lookups) Def(ctx context.Context, r wire.SymbolRequest) (wire.LookupResult, error) {
	return l.symbol(ctx, lookup.KindDef, r)
}

func (l lookups) DefAt(ctx context.Context, path string, line, col int, name string) (wire.LookupResult, error) {
	return l.At(ctx, lookup.KindDef, path, line, col, name)
}

func (l lookups) At(ctx context.Context, k lookup.Kind, path string, line, col int, name string) (wire.LookupResult, error) {
	at := &lookup.Pos{Path: path, Line: line, Col: col}
	return l.lookup(ctx, lookup.Request{Kind: k, Pos: at, Name: name, Budget: wire.DefaultBudget})
}

func (l lookups) AtFast(ctx context.Context, path string, line, col int, name string) (wire.LookupResult, Confirm, error) {
	req := lookup.Request{Kind: lookup.KindDef, Pos: &lookup.Pos{Path: path, Line: line, Col: col}, Name: name, Budget: wire.DefaultBudget}
	f, ok := l.svc.(lookup.Fast)
	if !ok {
		v, err := l.lookup(ctx, req)
		return v, nil, err
	}
	return l.timed(ctx, req, func() (wire.LookupResult, Confirm, error) {
		q, gen, notes := l.fed(req)
		res, conf, err := f.LookupFast(ctx, q)
		if err != nil || conf == nil {
			v, err := l.answer(res, err, gen, notes, q)
			return v, nil, err
		}
		if l.feed != nil && l.text.Moved(gen) { // fed again meanwhile: walk-first, fed again
			v, err := l.ask(ctx, req)
			if err == nil && v.Layer != "" { // no layer: nothing walked (lookups off)
				v.Notes = append(v.Notes, lookup.WalkWord(v.Layer, v.Fallback, lookup.NoteWalkedOther))
			}
			return v, nil, err
		}
		v, _ := l.answer(res, nil, gen, notes, q)
		return v, func(ctx context.Context) (wire.LookupResult, bool, error) {
			ctx, cancel := context.WithTimeout(ctx, req.Budget)
			defer cancel()
			res, same, err := conf(ctx)
			if err == nil && same && !(l.feed != nil && l.text.Moved(gen)) {
				return v, true, nil
			}
			again, err := l.answer(res, err, gen, notes, q)
			return again, false, err
		}, nil
	})
}

func (l lookups) HoverAt(ctx context.Context, path string, line, col int, seen [32]byte) (string, string, error) {
	hv, ok := l.svc.(lookup.Hovers)
	if !ok {
		return "", lookup.ErrOff.Error(), nil
	}
	text, why, err := hv.LookupHover(ctx, lookup.Request{Pos: &lookup.Pos{Path: path, Line: line, Col: col}, Seen: seen})
	return text, why, lookupErr(err)
}

func (l lookups) symbol(ctx context.Context, k lookup.Kind, r wire.SymbolRequest) (wire.LookupResult, error) {
	budget := time.Duration(r.BudgetMS) * time.Millisecond
	if budget <= 0 {
		budget = wire.DefaultBudget
	}
	return l.lookup(ctx, lookup.Request{Kind: k, Name: r.Name, Limit: r.Limit, Budget: budget})
}

// lookup answers req. A symbol lookup is waited for up to req.Budget from
// here, the feed included: the feed and the query run on their own
// goroutine, and past the budget the caller gets "not ready" while that
// goroutine is left to finish (it may wait behind a hung gopls until gopls
// exits or is stopped), its answer dropped. Nothing in the gopls plumbing
// is cancelled for it.
func (l lookups) lookup(ctx context.Context, req lookup.Request) (wire.LookupResult, error) {
	if req.Kind == lookup.KindSearch || req.Budget <= 0 {
		return l.ask(ctx, req)
	}
	v, _, err := l.timed(ctx, req, func() (wire.LookupResult, Confirm, error) {
		v, err := l.ask(ctx, req)
		return v, nil, err
	})
	return v, err
}

// timed is lookup's wait for ask, up to req.Budget.
func (l lookups) timed(ctx context.Context, req lookup.Request, ask func() (wire.LookupResult, Confirm, error)) (wire.LookupResult, Confirm, error) {
	type out struct {
		v   wire.LookupResult
		c   Confirm
		err error
	}
	ch := make(chan out, 1) // the answer of an abandoned ask lands here, unread
	timer := time.NewTimer(req.Budget)
	defer timer.Stop()
	safego.Go("lookupwire: lookup", func(what string, r any, stack []byte) {
		safego.Unowned(what, r, stack)
		ch <- out{err: fmt.Errorf("lookup failed: %v", r)}
	}, func() {
		v, c, err := ask()
		ch <- out{v, c, err}
	})
	select {
	case o := <-ch:
		return o.v, o.c, o.err
	case <-ctx.Done():
		return wire.LookupResult{}, nil, ctx.Err()
	case <-timer.C:
		why := lookup.NotReady(req.Budget)
		return wire.LookupResult{Fallback: why, TimedOut: true, Notes: []string{why}, Groups: emptyGroups()}, nil, nil
	}
}

// fed is req with the editor's unsaved texts fed first: its Dirty, the
// feed's generation and notes.
func (l lookups) fed(req lookup.Request) (lookup.Request, uint64, []string) {
	var notes []string
	var gen uint64
	if l.feed != nil {
		req.Dirty, gen, notes = l.text.Feed(l.feed)
	}
	return req, gen, notes
}

func (l lookups) ask(ctx context.Context, req lookup.Request) (wire.LookupResult, error) {
	req, gen, notes := l.fed(req)
	res, err := l.svc.Lookup(ctx, req)
	return l.answer(res, err, gen, notes, req)
}

// answer is the wire's answer of res, asked under the feed's generation gen.
func (l lookups) answer(res *lookup.Result, err error, gen uint64, notes []string, req lookup.Request) (wire.LookupResult, error) {
	if err != nil {
		return wire.LookupResult{}, lookupErr(err)
	}
	moved := false
	if l.feed != nil && res.Layer == index.LayerLanguageServer { // only gopls's waits for a feed
		moved = l.text.Moved(gen)
	}
	if moved {
		res = &lookup.Result{Workspace: res.Workspace, Kind: res.Kind, Checked: res.Checked,
			Changed: true, Fallback: noteFedMoved, Notes: []string{noteFedMoved}}
	}
	if res.Layer != "" {
		i := len(res.Notes)
		if i > 0 && strings.HasPrefix(res.Notes[i-1], lookup.NoteWalked) { // a walk's reason stays last (lookup.Walked)
			i--
		}
		res.Notes = slices.Insert(res.Notes, i, notes...)
	}
	return convert(res, req), nil
}

// lookupErr maps the request errors of lookup.Service.Lookup.
func lookupErr(err error) error {
	var se *syntax.Error
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, lookup.ErrBadRequest), errors.Is(err, index.ErrEmptyPattern), errors.As(err, &se):
		return &wire.Error{Code: wire.CodeBadRequest, Msg: err.Error()}
	case errors.Is(err, lookup.ErrOutside):
		return &wire.Error{Code: wire.CodeOutside, Msg: err.Error()}
	}
	return err
}

// emptyGroups is every group, in order, with no hits.
func emptyGroups() []wire.HitGroup {
	gs := make([]wire.HitGroup, index.NumGroups)
	for g := range index.NumGroups {
		gs[g] = wire.HitGroup{Group: g.String(), Hits: []wire.LookupHit{}}
	}
	return gs
}

// layerName is a layer's name on the wire.
func layerName(l index.Layer) string {
	if l == index.LayerLanguageServer {
		return wire.LayerGopls
	}
	return string(l)
}

func convert(res *lookup.Result, req lookup.Request) wire.LookupResult {
	out := wire.LookupResult{
		Layer:      layerName(res.Layer),
		Fallback:   res.Fallback,
		TimedOut:   res.TimedOut,
		Build:      res.Build,
		Groups:     emptyGroups(),
		Stale:      res.Stale,
		Partial:    res.Partial,
		Truncated:  res.Truncated,
		Changed:    res.Changed,
		Dropped:    res.Dropped,
		NotCovered: res.NotCovered,
		Notes:      append([]string{}, res.Notes...),
		Checked:    res.Checked,
		Outside:    res.Outside,
	}
	if res.Layer == index.LayerLanguageServer {
		out.AskedFed = &res.Asked
	}
	for g := range index.NumGroups {
		out.Groups[g].Count = res.Counts[g]
	}
	for _, h := range res.Hits {
		g := h.Group
		if g >= index.NumGroups {
			g = index.GroupCode
		}
		out.Groups[g].Hits = append(out.Groups[g].Hits, hit(h))
	}
	return out
}

func hit(h lookup.Hit) wire.LookupHit {
	return wire.LookupHit{
		Path:            h.Path,
		Line:            h.Line,
		Col:             h.Col,
		Text:            h.Text,
		Group:           h.Group.String(),
		Test:            h.Test,
		Classified:      h.Classified,
		Stale:           h.Stale,
		External:        h.External,
		Lib:             h.Lib,
		ColsUnconverted: h.Unconverted,
		Disk:            h.Disk,
		Fed:             h.Fed,
	}
}
