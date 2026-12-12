// Package index is the product search layer of stream B (note 11, "Search
// and references", R38): text search, Go definitions and Go references by
// name over exactly one worktree, hits grouped into code, tests, and
// strings and comments.
//
// Every query takes a workspace.Snapshot, which holds only paths under its
// own root; a hit's path comes from the snapshot, never from the per-blob
// store, so no hit names a file of another worktree. Every result names the
// layer that answered (LayerIndex here; a language server's answer is a
// separate Result, never merged). The earlier tree-sitter prototype
// (index/proto) is archived at archive/index-proto-2026-11-27.
package index

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/index/classify"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

// Layer names what answered a query.
type Layer string

const (
	LayerIndex          Layer = "index"
	LayerLanguageServer Layer = "language server"
)

// Group is a hit's group, in display order.
type Group uint8

const (
	GroupCode Group = iota
	GroupTests
	GroupStringsComments
	NumGroups
)

func (g Group) String() string {
	switch g {
	case GroupTests:
		return "tests"
	case GroupStringsComments:
		return "strings and comments"
	}
	return "code"
}

// GroupOf is the grouping rule: a string or comment token goes to
// GroupStringsComments, else a test path to GroupTests, else GroupCode.
func GroupOf(test bool, tok classify.Token) Group {
	switch {
	case tok == classify.TokenString || tok == classify.TokenComment:
		return GroupStringsComments
	case test:
		return GroupTests
	}
	return GroupCode
}

// Hit is one match.
type Hit struct {
	Path       string         // slash path relative to Workspace.Root
	Line, Col  int            // 1-based; Col in bytes
	Text       string         // the line without its line ending; a line over MaxExcerpt bytes is cut to an excerpt around the match, each cut side marked by Elision
	Excerpt    bool           // Text is an excerpt; LineSum identifies the whole line
	LineSum    [32]byte       // SHA-256 of the whole line (without its line ending) when Excerpt
	Test       bool           // from the language's path rule
	Token      classify.Token // the token at the hit
	Classified bool           // false: unknown language, shown as code
	Lang       string         // language name, or the extension when unknown
	Group      Group
	Kind       string // definitions: func, method, type, field, const, var
	Container  string // definitions: receiver or enclosing type
}

// Result is a query's answer.
type Result struct {
	Workspace    workspace.ID
	Layer        Layer
	Counts       [NumGroups]int // per group, all hits, before any cut
	Hits         []Hit          // grouped, then path, then line, then column
	Unclassified []string       // languages with hits and no classifier: shown as code
	Notes        []string       // what the answer is and is not ("by name", "Go files only")
	Checked      time.Time      // the snapshot's "checked by stat at"
	Skipped      workspace.Skipped
	Truncated    bool // Hits holds the first Limit of the sorted hits
	Changed      bool // the workspace changed since the snapshot: no hits, see NoteChanged
}

// Query is a text search.
type Query struct {
	Pattern    string
	Regexp     bool // Pattern is a Go regular expression; otherwise literal
	IgnoreCase bool
	Limit      int // most hits kept after sorting; 0 means DefaultLimit
}

// DefaultLimit bounds the hits of a result.
const DefaultLimit = 2000

// ErrEmptyPattern is returned for an empty query.
var ErrEmptyPattern = errors.New("empty pattern")

func newResult(s *workspace.Snapshot) *Result {
	res := &Result{Workspace: s.ID, Layer: LayerIndex, Checked: s.Checked, Skipped: s.Skipped}
	if short := s.Skipped.Short(); short != "" { // a folder's walk cut short: said first
		res.Notes = append(res.Notes, short)
	}
	return res
}

// MaxExcerpt bounds Hit.Text, in bytes of the line (elision marks aside).
const MaxExcerpt = 400

// Elision marks the side of an excerpt where the line was cut.
const Elision = "…"

// excerptLead is how much of the line before the match an excerpt shows.
const excerptLead = 80

// cursor walks one file's lines forward, for hits in offset order: each
// line's bounds and (for a long line) its hash are found once, so work is
// linear in the file however many hits share a line.
type cursor struct {
	src        []byte
	line       int // 1-based line of [start, end)
	start, end int // end excludes the newline; -1: not found yet
	sum        [32]byte
	summed     bool
}

func newCursor(src []byte) *cursor { return &cursor{src: src, line: 1, end: -1} }

// hit fills h's Line, Col and Text for a match at m0, not before
// the previous call's.
func (c *cursor) hit(h *Hit, m0 int) {
	if c.end < 0 || m0 > c.end {
		// A new line: count only the bytes not yet counted.
		from := c.start
		if c.end >= 0 {
			from = c.end + 1
			c.line++
		}
		c.start = from
		if n := bytes.Count(c.src[from:m0], []byte{'\n'}); n > 0 {
			c.line += n
			c.start = bytes.LastIndexByte(c.src[from:m0], '\n') + from + 1
		}
		c.end = len(c.src)
		if i := bytes.IndexByte(c.src[c.start:], '\n'); i >= 0 {
			c.end = c.start + i
		}
		c.summed = false
	}
	ls, le := c.start, c.end
	if le > ls && c.src[le-1] == '\r' {
		le--
	}
	h.Line, h.Col = c.line, m0-c.start+1
	if le-ls <= MaxExcerpt {
		h.Text = string(c.src[ls:le])
		return
	}
	if !c.summed {
		c.sum = sha256.Sum256(c.src[ls:le])
		c.summed = true
	}
	h.Excerpt, h.LineSum = true, c.sum
	a := max(ls, min(m0, le)-excerptLead)
	b := min(le, a+MaxExcerpt)
	a = max(ls, b-MaxExcerpt)
	// Cut on rune boundaries where the bytes are UTF-8.
	for k := 0; k < utf8.UTFMax-1 && a > ls && a < b && !utf8.RuneStart(c.src[a]); k++ {
		a++
	}
	for k := 0; k < utf8.UTFMax-1 && b < le && b > a && !utf8.RuneStart(c.src[b]); k++ {
		b--
	}
	var t strings.Builder
	t.Grow(b - a + 2*len(Elision))
	if a > ls {
		t.WriteString(Elision)
	}
	t.Write(c.src[a:b])
	if b < le {
		t.WriteString(Elision)
	}
	h.Text = t.String()
}

// collector applies the cut while hits are found: every hit is counted,
// but each group keeps at most limit hits (the first ones in its order,
// which is the order hits arrive in: paths sorted, offsets ascending), and
// only a kept hit gets its line and text. Memory is bounded by the cut,
// not by the number of matches.
type collector struct {
	res          *Result
	limit        int
	kept         [NumGroups][]Hit
	unclassified map[string]bool
}

func newCollector(res *Result, limit int) *collector {
	if limit <= 0 {
		limit = DefaultLimit
	}
	return &collector{res: res, limit: limit, unclassified: map[string]bool{}}
}

// add counts a hit of group g and reports whether it is kept.
func (c *collector) add(g Group) bool {
	c.res.Counts[g]++
	return len(c.kept[g]) < c.limit
}

func (c *collector) keep(h Hit) { c.kept[h.Group] = append(c.kept[h.Group], h) }

func (c *collector) finish() {
	res := c.res
	total := 0
	for _, n := range res.Counts {
		total += n
	}
	for g := range c.kept {
		res.Hits = append(res.Hits, c.kept[g]...)
	}
	sort.SliceStable(res.Hits, func(i, j int) bool {
		a, b := res.Hits[i], res.Hits[j]
		if a.Group != b.Group {
			return a.Group < b.Group
		}
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Col < b.Col
	})
	if len(res.Hits) > c.limit {
		res.Hits = res.Hits[:c.limit:c.limit]
	}
	res.Truncated = total > len(res.Hits)
	for l := range c.unclassified {
		res.Unclassified = append(res.Unclassified, l)
	}
	sort.Strings(res.Unclassified)
	for _, l := range res.Unclassified {
		res.Notes = append(res.Notes, "no classifier for "+l+": its hits are shown as code")
	}
}

// begin starts a query's result and its fence: if the snapshot's root no
// longer names its worktree, or a nested root the walk stopped at no longer
// holds a .git, the result says "workspace changed" and holds no hits (ok
// false). The caller closes the fence.
func begin(s *workspace.Snapshot) (res *Result, f *workspace.Fence, ok bool, err error) {
	res = newResult(s)
	f, err = s.Fence()
	if err != nil {
		if errors.Is(err, workspace.ErrWorkspaceChanged) {
			res.Changed = true
			if s.ID.Folder {
				res.Notes = append(res.Notes, NoteFolderChanged)
			} else {
				res.Notes = append(res.Notes, NoteChanged)
			}
			return res, nil, false, nil
		}
		return nil, nil, false, err
	}
	if d := f.Moved(); d != "" {
		f.Close()
		return boundaryMoved(s, d, false), nil, false, nil
	}
	return res, f, true, nil
}

// boundaryMoved is the answer when the worktree's boundary moved since the
// snapshot: no hits, Changed, and which directory moved.
func boundaryMoved(s *workspace.Snapshot, dir string, nowNested bool) *Result {
	res := newResult(s)
	res.Changed = true
	if nowNested {
		res.Notes = append(res.Notes, NoteBoundary+": "+dir+" now holds a .git or is a registered worktree (another worktree); refresh")
	} else {
		res.Notes = append(res.Notes, NoteBoundary+": "+dir+" no longer holds a .git and is not a registered worktree; refresh")
	}
	return res
}

// NoteChanged is the note of a result whose workspace changed.
const NoteChanged = "workspace changed: the root no longer names the worktree this snapshot was taken from; refresh"

// NoteFolderChanged is NoteChanged for a folder (workspace.OpenFolder).
const NoteFolderChanged = "the folder was moved, removed or replaced since it was listed"

// NoteBoundary starts the note of a result whose worktree boundary moved
// since the snapshot (a directory gained or lost a .git or a registry entry).
const NoteBoundary = "workspace changed: the worktree boundary moved"

// matcher calls f for each non-empty match [m0, m1) in src, in order,
// until f returns false. It holds no match it has reported: memory is
// constant whatever the number of matches.
type matcher func(src []byte, f func(m0, m1 int) bool)

// textMatcher: a literal is bytes, matched as bytes (any encoding); a
// literal ignoring case folds ASCII letters only when it is not UTF-8, and
// Unicode simple case folding otherwise (as regexp's (?i) does). A regular
// expression is Go's RE2 syntax and must be UTF-8.
func textMatcher(q Query) (matcher, error) {
	lit := []byte(q.Pattern)
	switch {
	case !q.Regexp && !q.IgnoreCase:
		return func(src []byte, f func(int, int) bool) {
			for off := 0; ; {
				i := bytes.Index(src[off:], lit)
				if i < 0 || !f(off+i, off+i+len(lit)) {
					return
				}
				off += i + len(lit)
			}
		}, nil
	case !q.Regexp && !utf8.Valid(lit):
		low := asciiLower(nil, lit)
		var buf []byte
		return func(src []byte, f func(int, int) bool) {
			buf = asciiLower(buf[:0], src)
			for off := 0; ; {
				i := bytes.Index(buf[off:], low)
				if i < 0 || !f(off+i, off+i+len(low)) {
					return
				}
				off += i + len(low)
			}
		}, nil
	case !q.Regexp:
		return newFoldMatcher(q.Pattern).match, nil
	}
	return regexpMatcher(q.Pattern, q.IgnoreCase)
}

// Text searches every file of the snapshot.
func Text(ctx context.Context, s *workspace.Snapshot, q Query) (*Result, error) {
	if q.Pattern == "" {
		return nil, ErrEmptyPattern
	}
	match, err := textMatcher(q)
	if err != nil {
		return nil, err
	}
	res, fence, ok, err := begin(s)
	if !ok {
		return res, err
	}
	defer fence.Close()
	st := StoreFor(s.ID)
	c := newCollector(res, q.Limit)
	crossed := ""
	for _, p := range s.Paths() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		src, ok := s.Content(p)
		if !ok {
			continue
		}
		var (
			started    bool
			lang       classify.Lang
			classified bool
			spans      []classify.Span
			test       bool
			cur        *cursor
		)
		match(src, func(m0, m1 int) bool {
			if !started {
				started = true
				if in, d := fence.Inside(p); !in {
					crossed = d
					return false
				}
				var known bool
				lang, known = classify.For(p)
				classified = known && lang.Classified()
				if classified {
					spans = st.spans(lang, s.Files[p], src)
				}
				test = lang.TestPath != nil && lang.TestPath(p)
				cur = newCursor(src)
			}
			tok := classify.TokenCode
			if classified {
				tok = classify.At(spans, m0)
			} else {
				c.unclassified[lang.Name] = true
			}
			g := GroupOf(test, tok)
			if !c.add(g) {
				return true
			}
			h := Hit{Path: p, Test: test, Token: tok, Classified: classified, Lang: lang.Name, Group: g}
			cur.hit(&h, m0)
			c.keep(h)
			return true
		})
		if crossed != "" {
			return boundaryMoved(s, crossed, true), nil
		}
	}
	c.finish()
	return res, nil
}

// Definitions finds Go definitions by Name, pkg.Name or Type.Method (the
// prototype's forms): with a qualifier, a definition matches when its
// container or package name equals the last qualifier.
func Definitions(ctx context.Context, s *workspace.Snapshot, name string) (*Result, error) {
	qual, base := "", name
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		qual, base = name[:i], name[i+1:]
		if j := strings.LastIndexByte(qual, '.'); j >= 0 {
			qual = qual[j+1:]
		}
	}
	if base == "" {
		return nil, ErrEmptyPattern
	}
	res, fence, ok, err := begin(s)
	if !ok {
		return res, err
	}
	defer fence.Close()
	st := StoreFor(s.ID)
	res.Notes = append(res.Notes, "definitions from Go files only (go/parser), matched by name")
	c := newCollector(res, 0)
	for _, p := range s.Paths() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		lang, known := classify.For(p)
		if !known || lang.Name != "Go" {
			continue
		}
		src, ok := s.Content(p)
		if !ok || !bytes.Contains(src, []byte(base)) {
			continue
		}
		test := lang.TestPath(p)
		var cur *cursor
		for _, d := range st.goDefs(s.Files[p], src) { // sorted by offset
			if d.Name != base || qual != "" && d.Container != qual && d.Pkg != qual {
				continue
			}
			if cur == nil {
				if in, d := fence.Inside(p); !in {
					return boundaryMoved(s, d, true), nil
				}
				cur = newCursor(src)
			}
			g := GroupOf(test, classify.TokenCode)
			if !c.add(g) {
				continue
			}
			h := Hit{Path: p, Test: test, Token: classify.TokenCode, Classified: true, Lang: lang.Name,
				Kind: d.Kind, Container: d.Container, Group: g}
			cur.hit(&h, d.Off)
			c.keep(h)
		}
	}
	c.finish()
	return res, nil
}

// Recheck checks a shown hit against the file's current bytes, read from
// inside the snapshot's root only: "same", "moved" (with the new line) or
// "gone" (also when the workspace changed). An excerpt is checked by its
// whole line's hash.
func Recheck(s *workspace.Snapshot, h Hit) (workspace.Check, int) {
	if h.Excerpt {
		return s.RecheckFunc(h.Path, h.Line, func(l []byte) bool { return sha256.Sum256(l) == h.LineSum })
	}
	return s.Recheck(h.Path, h.Line, h.Text)
}
