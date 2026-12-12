package wire

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/somefunprojects/kaagaz/internal/display"
)

// Lookups is the editor's lookup interface for agents (note 17 §11): `dt
// search|refs|def`. It is optional: an Editor that does not implement it answers these ops
// with ErrUnsupported. None has a side effect, so none carries a retry key
// (DECISIONS 7a); the stream is one workspace (3a), so none names a root.
// Every layer failure (gopls off, crashed, not ready within the budget) is
// a Fallback in the answer with no hits, never an error and never an
// index answer in gopls's place.
type Lookups interface {
	// Search is a text search over the worktree (the index answers).
	Search(ctx context.Context, r SearchRequest) (LookupResult, error)
	// Refs lists the references of the identifier named Name.
	Refs(ctx context.Context, r SymbolRequest) (LookupResult, error)
	// Def finds its definition.
	Def(ctx context.Context, r SymbolRequest) (LookupResult, error)
}

// SearchRequest is a text search.
type SearchRequest struct {
	Pattern    string `json:"pattern"`
	Regexp     bool   `json:"regexp,omitempty"` // Pattern is a Go regular expression
	IgnoreCase bool   `json:"ignore_case,omitempty"`
	Limit      int    `json:"limit,omitempty"` // per group; 0 = the editor's default
}

// SymbolRequest asks refs or def of a name (R68: positions are looked up
// in the editor only, by cmd-click at the buffer's text).
type SymbolRequest struct {
	Name string `json:"name,omitempty"` // "ItemID", "view.ItemID", "T.M"
	// Limit is per group; 0 = default.
	Limit int `json:"limit,omitempty"`
	// BudgetMS is the longest gopls is waited for, in milliseconds; 0 =
	// DefaultBudget. Past it the answer is "not ready" (TimedOut), no hits.
	BudgetMS int `json:"budget_ms,omitempty"`
}

// DefaultBudget is the wait for gopls of every symbol lookup without a
// budget of its own (dt's BudgetMS 0, cmd-click): a cold start with room (measured 2026-12-01: kaagaz's first answer 0.7 to
// 3.3 s, kubernetes's first refs 11 to 22 s).
const DefaultBudget = 30 * time.Second

// NoteRefsElsewhere is the Fallback of references while another process
// holds the repo's gopls (index/lookup): the hits, if any, are the name's
// definitions by name, and an editor words them as definitions.
const NoteRefsElsewhere = "references need gopls (in the other window); the index lists definitions only"

// The layers that answer a lookup (LookupResult.Layer).
const (
	LayerGopls = "gopls"
	LayerIndex = "index"
)

// LookupResult answers search, refs and def. Every field is always
// present on the wire, so a script reads one shape.
type LookupResult struct {
	Layer    string `json:"layer"`     // LayerGopls or LayerIndex; "" = none answered, Fallback says why
	Fallback string `json:"fallback"`  // "" when the preferred layer answered; else why not
	TimedOut bool   `json:"timed_out"` // gopls gave no answer within the budget: not ready, no hits
	Build    string `json:"build"`     // gopls: the configuration it covers ("darwin/arm64 tags=...")
	// Groups are in group order: code, tests, strings and comments.
	Groups     []HitGroup `json:"groups"`
	Stale      bool       `json:"stale"`       // some hit (or the answer) is not proved fresh
	Partial    bool       `json:"partial"`     // part of the scope was not covered
	Truncated  bool       `json:"truncated"`   // the per-group limit (or the frame bound) cut hits
	Changed    bool       `json:"changed"`     // the worktree boundary, or the text fed to gopls, moved: no hits; ask again
	Dropped    int        `json:"dropped"`     // gopls hits dropped (outside the worktree, gitignored, ...): a note per reason
	NotCovered int        `json:"not_covered"` // Go files gopls does not load by rule (refs); the notes say which rules
	Notes      []string   `json:"notes"`
	Checked    time.Time  `json:"checked"` // the snapshot the answer was checked against
	// AskedFed is the revision of the buffer fed for the file asked in, the
	// text gopls read the question's position in (0: the disk's; -1: unsaved
	// but not fed, so the disk's); nil: not known. In-process only, as LookupHit.Disk.
	AskedFed *int64 `json:"-"`
	// Outside counts those of Dropped outside the worktree. In-process only.
	Outside int `json:"-"`
}

// HitGroup is one group: its count before any cut, and the hits kept.
type HitGroup struct {
	Group string      `json:"group"` // "code", "tests", "strings and comments"
	Count int         `json:"count"`
	Hits  []LookupHit `json:"hits"`
}

// LookupHit is one location.
type LookupHit struct {
	Path       string `json:"path"` // root-relative slash path; absolute when External
	Line       int    `json:"line"`
	Col        int    `json:"col"` // bytes, unless ColsUnconverted
	Text       string `json:"text"`
	Group      string `json:"group"`
	Test       bool   `json:"test"`
	Classified bool   `json:"classified"`
	Stale      bool   `json:"stale"`
	External   bool   `json:"external"` // outside the root: absolute path, read-only (under GOROOT/GOMODCACHE, or an editor root's sibling)
	// Lib is where an External file under this machine's gopls's GOROOT or
	// GOMODCACHE is from ("net/http · go1.25.1"): such a file may open,
	// read-only. In-process only, as Disk: never on the wire, so a remote
	// answer's never opens.
	Lib string `json:"-"`
	// ColsUnconverted: Col is gopls's UTF-16 column, not checked (also Stale,
	// but for an External hit or a package's import spec the answer proved).
	ColsUnconverted bool `json:"cols_unconverted"`
	// Disk is the SHA-256 of the file's bytes in the snapshot the answer
	// was checked against, the text a disk position counts in; zero: not
	// known. In-process only (cmd-click, R68): never on the wire.
	Disk [32]byte `json:"-"`
	// Fed is the revision of the unsaved buffer fed to gopls for the
	// answer, the text its position counts in there; 0: none was fed.
	// In-process only, as Disk.
	Fed int64 `json:"-"`
}

var _ Lookups = (*Client)(nil)

// Search implements Lookups.
func (c *Client) Search(ctx context.Context, r SearchRequest) (LookupResult, error) {
	var v LookupResult
	_, err := c.call(ctx, "search", r, &v, nil)
	return v, err
}

// Refs implements Lookups.
func (c *Client) Refs(ctx context.Context, r SymbolRequest) (LookupResult, error) {
	var v LookupResult
	_, err := c.call(ctx, "refs", r, &v, nil)
	return v, err
}

// Def implements Lookups.
func (c *Client) Def(ctx context.Context, r SymbolRequest) (LookupResult, error) {
	var v LookupResult
	_, err := c.call(ctx, "def", r, &v, nil)
	return v, err
}

// answerSlack is what a RES frame adds around the answer's JSON: kind, id,
// the {"ok":...} wrapper.
const answerSlack = 64

// lookup serves the three lookup ops.
func (s *server) lookup(ctx context.Context, id uint64, env envelope) {
	lk, ok := s.ed.(Lookups)
	if !ok {
		s.answer(id, nil, Errorf(CodeUnsupported, "this editor does not answer %s", env.Op))
		return
	}
	limit := s.l.max - answerSlack
	var (
		v   LookupResult
		err error
	)
	if env.Op == "search" {
		var r SearchRequest
		if r, err = decode[SearchRequest](env.Args); err == nil {
			v, err = lk.Search(ctx, r)
		}
	} else {
		var r SymbolRequest
		if r, err = decode[SymbolRequest](env.Args); err == nil {
			if env.Op == "refs" {
				v, err = lk.Refs(ctx, r)
			} else {
				v, err = lk.Def(ctx, r)
			}
		}
	}
	if err == nil {
		v = fitLookup(v, limit)
	}
	s.answer(id, v, err)
}

// fitHits is how many hits per group an answer over a frame keeps: 300
// lines of at most 400 bytes (index.MaxExcerpt) fit a 1 MiB frame three
// times over unless their paths or escapes are unusually long.
const fitHits = 300

// fitLookup keeps an answer larger than limit bytes of JSON to fitHits hits
// per group, or none if that is still too large; Truncated and a note say
// how many were not sent; counts keep what was found. r is not changed.
func fitLookup(r LookupResult, limit int) LookupResult {
	size := func(v LookupResult) int { b, _ := json.Marshal(v); return len(b) }
	if size(r) <= limit {
		return r
	}
	out := r
	sent, all := 0, 0
	for _, k := range []int{fitHits, 0} {
		out.Groups = make([]HitGroup, len(r.Groups))
		sent, all = 0, 0
		for i, g := range r.Groups {
			all += len(g.Hits)
			g.Hits = g.Hits[:min(k, len(g.Hits))]
			sent += len(g.Hits)
			out.Groups[i] = g
		}
		if size(out) <= limit-512 { // room for the note
			break
		}
	}
	out.Truncated = true
	out.Notes = append(append([]string(nil), r.Notes...), fmt.Sprintf("%d hits not sent: the answer is larger than the control channel carries; ask with a smaller limit", all-sent))
	return out
}

// HitRefs is v's hits as references to show (R65): one per line, in the
// answer's order, at most MaxRefs. External hits (a ref outside the
// workspace fails the whole request) and stale ones are left out; said
// tells what was left out or cut. `dt search --show` and the editor's
// search (cmd-shift-F) both say it: these words exist once.
func HitRefs(v LookupResult) (refs []Ref, said []string) {
	seen := map[string]bool{}
	ext, stale := 0, 0
	for _, g := range v.Groups {
		for _, h := range g.Hits {
			switch r := (Ref{Path: h.Path, Lines: &LineRange{From: h.Line, To: h.Line}}); {
			case h.External:
				ext++
			case h.Stale:
				stale++
			case !seen[r.String()]:
				seen[r.String()] = true
				refs = append(refs, r)
			}
		}
	}
	if ext+stale > 0 {
		said = append(said, fmt.Sprintf("%d hits not shown: %d outside the workspace, %d stale", ext+stale, ext, stale))
	}
	if n := len(refs); n > MaxRefs {
		said = append(said, fmt.Sprintf("showing first %d of %d", MaxRefs, n))
		refs = refs[:MaxRefs]
	}
	return refs, said
}

// HitCols is, per ref of HitRefs(v), the 1-based byte columns of v's hits
// on its line, in the answer's order (ShowRequest.Cols); nil for a ref
// with a hit whose column is not in bytes (ColsUnconverted).
func HitCols(v LookupResult, refs []Ref) [][]int {
	at := make(map[string]int, len(refs))
	for i, r := range refs {
		at[r.String()] = i
	}
	cols := make([][]int, len(refs))
	bad := make([]bool, len(refs))
	for _, g := range v.Groups {
		for _, h := range g.Hits {
			i, ok := at[Ref{Path: h.Path, Lines: &LineRange{From: h.Line, To: h.Line}}.String()]
			switch {
			case !ok || h.External || h.Stale:
			case h.ColsUnconverted || h.Col < 1:
				bad[i] = true
			default:
				cols[i] = append(cols[i], h.Col)
			}
		}
	}
	for i := range cols {
		if bad[i] {
			cols[i] = nil
		}
	}
	return cols
}

// Coverage is what v does not cover, in short parts (R49b: never silent):
// the build, files not covered, hits dropped, staleness, a cut, a change.
// dt's footer and the editor's search say these.
func Coverage(v LookupResult) []string {
	var parts []string
	if v.Build != "" {
		parts = append(parts, display.SafeLine(v.Build))
	}
	if v.NotCovered == 1 {
		parts = append(parts, "1 file not covered")
	} else if v.NotCovered > 1 {
		parts = append(parts, fmt.Sprintf("%d files not covered", v.NotCovered))
	}
	if v.Dropped > 0 {
		parts = append(parts, fmt.Sprintf("%d dropped", v.Dropped))
	}
	if v.Stale {
		parts = append(parts, "stale: not proved fresh")
	}
	if v.Truncated {
		parts = append(parts, "truncated")
	}
	if v.Changed {
		parts = append(parts, "the worktree changed: ask again")
	}
	return parts
}
