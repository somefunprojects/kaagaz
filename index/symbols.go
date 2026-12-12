package index

import (
	"context"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/index/classify"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

// DefaultSymbolLimit bounds the symbols returned by Symbols when limit <= 0.
const DefaultSymbolLimit = 200

// Symbol is one Go declaration in a workspace snapshot.
type Symbol struct {
	Name      string // declaration identifier
	Kind      string // "func", "method", "type", "field", "const", "var"
	Container string // receiver or enclosing type ("" for package-level)
	Pkg       string // Go package name
	Path      string // slash path relative to the queried root
	Line      int    // 1-based line number
	Col       int    // 1-based byte column
	Test      bool   // from Go's test-path rule (*_test.go or testdata)
}

// SymbolResult is the answer to Symbols / SymbolsUnder.
type SymbolResult struct {
	Workspace workspace.ID
	Symbols   []Symbol // ranked best-first, at most limit
	Total     int      // total matching symbols before limit
	Truncated bool     // Total > len(Symbols)
	Changed   bool     // workspace or boundary changed: no symbols, see Notes
	Skipped   workspace.Skipped
	Notes     []string
	Checked   time.Time
}

// Symbols returns Go declarations in snapshot s matching query (smart-case
// subsequence against Name and Container.Name), ranked best-first, capped
// at limit (DefaultSymbolLimit if <= 0).
func Symbols(ctx context.Context, s *workspace.Snapshot, query string, limit int) (*SymbolResult, error) {
	return SymbolsUnder(ctx, s, "", query, limit)
}

// SymbolsUnder is Symbols restricted to snapshot paths starting with prefix
// ("" or "dir/"), with prefix stripped from each returned Symbol.Path.
func SymbolsUnder(ctx context.Context, s *workspace.Snapshot, prefix, query string, limit int) (*SymbolResult, error) {
	if limit <= 0 {
		limit = DefaultSymbolLimit
	}
	res, fence, ok, err := begin(s)
	if !ok {
		if err != nil {
			return nil, err
		}
		return &SymbolResult{
			Workspace: res.Workspace,
			Changed:   res.Changed,
			Skipped:   res.Skipped,
			Notes:     res.Notes,
			Checked:   res.Checked,
		}, nil
	}
	defer fence.Close()

	st := StoreFor(s.ID)
	fold := strings.IndexFunc(query, unicode.IsUpper) < 0
	q := query
	if fold {
		q = strings.ToLower(q)
	}

	type scored struct {
		sym   Symbol
		tier  int // 0 exact, 1 prefix, 2 substr, 3 subseq(name), 4 prefix/substr(qual), 5 subseq(qual)
		runs  int // fewer contiguous runs is better
		start int // earlier match start is better
	}
	var all []scored

	for _, p := range s.Paths() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		rel := p
		if prefix != "" {
			var has bool
			rel, has = strings.CutPrefix(p, prefix)
			if !has {
				continue
			}
		}
		lang, known := classify.For(p)
		if !known || lang.Name != "Go" {
			continue
		}
		src, has := s.Content(p)
		if !has {
			continue
		}
		defs := st.goDefs(s.Files[p], src)
		if len(defs) == 0 {
			continue
		}
		test := lang.TestPath != nil && lang.TestPath(p)
		var cur *cursor
		for _, d := range defs {
			tier, runs, start, matched := matchSymbol(d.Name, d.Container, q, fold)
			if !matched {
				continue
			}
			if cur == nil {
				if in, dir := fence.Inside(p); !in {
					bm := boundaryMoved(s, dir, true)
					return &SymbolResult{
						Workspace: bm.Workspace,
						Changed:   true,
						Skipped:   bm.Skipped,
						Notes:     bm.Notes,
						Checked:   bm.Checked,
					}, nil
				}
				cur = newCursor(src)
			}
			off := d.Off
			if off < 0 {
				off = 0
			} else if off > len(src) {
				off = len(src)
			}
			var h Hit
			cur.hit(&h, off)
			all = append(all, scored{
				sym: Symbol{
					Name:      d.Name,
					Kind:      d.Kind,
					Container: d.Container,
					Pkg:       d.Pkg,
					Path:      rel,
					Line:      h.Line,
					Col:       h.Col,
					Test:      test,
				},
				tier:  tier,
				runs:  runs,
				start: start,
			})
		}
	}

	sort.SliceStable(all, func(i, j int) bool {
		a, b := all[i], all[j]
		if a.tier != b.tier {
			return a.tier < b.tier
		}
		if a.runs != b.runs {
			return a.runs < b.runs
		}
		if a.start != b.start {
			return a.start < b.start
		}
		if a.sym.Test != b.sym.Test {
			return !a.sym.Test
		}
		if q != "" && len(a.sym.Name) != len(b.sym.Name) {
			return len(a.sym.Name) < len(b.sym.Name)
		}
		if a.sym.Path != b.sym.Path {
			return a.sym.Path < b.sym.Path
		}
		if a.sym.Line != b.sym.Line {
			return a.sym.Line < b.sym.Line
		}
		return a.sym.Col < b.sym.Col
	})

	total := len(all)
	keep := min(total, limit)
	out := make([]Symbol, keep)
	for i := 0; i < keep; i++ {
		out[i] = all[i].sym
	}
	return &SymbolResult{
		Workspace: res.Workspace,
		Symbols:   out,
		Total:     total,
		Truncated: total > keep,
		Skipped:   res.Skipped,
		Notes:     res.Notes,
		Checked:   res.Checked,
	}, nil
}

// matchSymbol matches q (already lowered if fold) against name and, when
// container is non-empty, container+"."+name. Lower tier/runs/start is better.
func matchSymbol(name, container, q string, fold bool) (tier, runs, start int, ok bool) {
	if q == "" {
		return 0, 0, 0, true
	}
	ns := name
	if fold {
		ns = strings.ToLower(name)
	}
	if !strings.ContainsRune(q, '.') {
		if ns == q {
			return 0, 1, 0, true
		}
		if strings.HasPrefix(ns, q) {
			return 1, 1, 0, true
		}
		if idx := strings.Index(ns, q); idx >= 0 {
			return 2, 1, idx, true
		}
		if r, st, m := symSubseq(ns, q); m {
			return 3, r, st, true
		}
	}
	if container == "" {
		return 0, 0, 0, false
	}
	qual := container + "." + name
	qs := qual
	if fold {
		qs = strings.ToLower(qual)
	}
	if qs == q {
		return 0, 1, 0, true
	}
	if strings.HasPrefix(qs, q) {
		return 1, 1, 0, true
	}
	if idx := strings.Index(qs, q); idx >= 0 {
		return 4, 1, idx, true
	}
	if r, st, m := symSubseq(qs, q); m {
		return 5, r, st, true
	}
	return 0, 0, 0, false
}

// symSubseq matches q's runes in s in order, returning the number of
// contiguous runs and the starting byte offset.
func symSubseq(s, q string) (runs, start int, ok bool) {
	i, prev := 0, -1
	for k := 0; k < len(q); {
		if c := q[k]; c < utf8.RuneSelf {
			for i < len(s) && s[i] != c {
				i++
			}
			if i == len(s) {
				return 0, 0, false
			}
			k++
		} else {
			_, sz := utf8.DecodeRuneInString(q[k:])
			j := strings.Index(s[i:], q[k:k+sz])
			if j < 0 {
				return 0, 0, false
			}
			i += j
			k += sz
		}
		if prev < 0 {
			start = i
		}
		if i != prev {
			runs++
		}
		for i++; i < len(s) && !utf8.RuneStart(s[i]); i++ {
		}
		prev = i
	}
	return runs, start, true
}
