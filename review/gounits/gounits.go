// Package gounits makes review units of Go files from go/ast (note 02 B2,
// A8): a unit is one top-level declaration, and a hunk that crosses a
// declaration boundary is split there. It also says what each unit does
// (note 02 B4, the tier-1 signals that fit): exported API changes, new and
// removed declarations, signatures, error handling, control flow,
// concurrency and weakened tests. They are hints for the review's order;
// none lowers an item (ruling R81).
//
// Structure is annotation over the line ledger, never its truth (A8). Split
// returns a change set whose hunks, applied, give exactly the same bytes as
// the original's (every piece is checked against the hunk it came from, and
// ledger.Verify re-applies them); it only cuts hunks and groups the pieces.
// A file that does not parse on a side that exists is left as it was, one
// unit per hunk, and Analyze says why, so the review can show the reason.
//
// No git, no file reads: everything comes from the change set's bytes.
package gounits

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/diffcore"
	"github.com/somefunprojects/kaagaz/review/pathkind"
)

// MaxBytes is the largest side parsed; a bigger Go file stays in hunk units
// with a reason.
var MaxBytes = 8 << 20

// Decl is one top-level declaration of one side of a file, or the header
// (the package clause and what precedes the first declaration).
type Decl struct {
	// Key names the declaration on its side: "func Name", "func (T) Name",
	// "type Name", "var a,b", "const X", "import", "package"; a repeated
	// key (two func init) gets "#2", "#3" on the base side; on the new side
	// a repeated key is that of the base declaration it pairs with by
	// content, or "#new1", "#new2" (pairRepeated).
	Key string
	// Kind is "func", "method", "type", "var", "const", "import" or
	// "package"; Name the first declared name ("" for import, package).
	Kind, Name string
	// Names are every name the declaration declares.
	Names []string
	// Exported: the declaration declares an exported name (a method only
	// when its receiver's type is exported too).
	Exported bool
	// Region is the declaration's lines: from its doc comment (or itself)
	// to the line before the next declaration's region. Lines are those of
	// bytetext (terminators included).
	Region bytetext.LineRange
	// Sig is the declaration's interface as tokens, comments dropped: a
	// function's header up to its body, a type, var or const declaration
	// whole. "" for import and package.
	Sig string
	// Head is the declaration's signature line as source code for an item
	// heading (receiver, name, params and result for funcs/methods; first line
	// plus "…" when spanning several lines). "" for package, import, and
	// parenthesised const/var/type blocks (which keep Place).
	Head string

	node ast.Decl
}

// Side is one side of a Go file, parsed.
type Side struct {
	Src   []byte
	Text  *bytetext.Text
	Decls []Decl
	// lineDecl[i] indexes Decls for line i.
	lineDecl []int
	file     *ast.File
	tfile    *token.File
	// idx is built on the first unit's use (index, toolcomments.go).
	idxOnce sync.Once
	idx     *sideIndex
}

// Analysis is a Go file change, both sides parsed.
type Analysis struct {
	Path     string
	Old, New *Side // nil for an absent side
	// Problem is why the file is not split into declaration units ("" when
	// it is): a side that does not parse, or is too large. NewProblem is set
	// when the new side does not parse: an agent left the file broken.
	Problem    string
	NewProblem bool
	// Generated is set when a present side carries Go's generated-code
	// header ("// Code generated ... DO NOT EDIT.").
	Generated bool
}

// IsGo reports whether path names a Go source file.
func IsGo(path string) bool { return strings.HasSuffix(path, ".go") }

// generated header, per https://go.dev/s/generatedcode, matched on every
// line (promote-only: anywhere is at least as wide as "before package").
var genPrefix, genSuffix = []byte("// Code generated "), []byte(" DO NOT EDIT.")

// IsGenerated reports whether src has a line "// Code generated ... DO NOT
// EDIT." (any line; a CR before the newline is allowed).
func IsGenerated(src []byte) bool {
	for len(src) > 0 {
		line := src
		if i := bytes.IndexByte(src, '\n'); i >= 0 {
			line, src = src[:i], src[i+1:]
		} else {
			src = nil
		}
		line = bytes.TrimSuffix(line, []byte("\r"))
		if bytes.HasPrefix(line, genPrefix) && bytes.HasSuffix(line, genSuffix) && len(line) >= len(genPrefix)+len(genSuffix) {
			return true
		}
	}
	return false
}

// HasGeneratedHeader reports whether src carries Go's generated-code
// header as go.dev/s/generatedcode defines it: a line that matches
// ^// Code generated .* DO NOT EDIT\.$ (a CR before the newline allowed)
// before the first text that is not a comment or blank. Unlike
// IsGenerated (promote-only, any line), it is the convention itself: a
// template or a string that quotes the line is not a header. It does not
// read the file's name; the convention is for Go files. A leading UTF-8
// byte order mark is skipped, as Go's scanner skips it.
func HasGeneratedHeader(src []byte) bool {
	src = bytes.TrimPrefix(src, []byte("\xef\xbb\xbf"))
	inBlock := false
	for len(src) > 0 {
		line := src
		if i := bytes.IndexByte(src, '\n'); i >= 0 {
			line, src = src[:i], src[i+1:]
		} else {
			src = nil
		}
		line = bytes.TrimSuffix(line, []byte("\r"))
		if !inBlock && bytes.HasPrefix(line, genPrefix) && bytes.HasSuffix(line, genSuffix) && len(line) >= len(genPrefix)+len(genSuffix) {
			return true
		}
		rest := bytes.TrimSpace(line)
		for len(rest) > 0 {
			switch {
			case inBlock:
				i := bytes.Index(rest, []byte("*/"))
				if i < 0 {
					rest = nil
					continue
				}
				inBlock, rest = false, bytes.TrimSpace(rest[i+2:])
			case bytes.HasPrefix(rest, []byte("//")):
				rest = nil
			case bytes.HasPrefix(rest, []byte("/*")):
				inBlock, rest = true, rest[2:]
			default:
				return false // the first text: no header before it
			}
		}
	}
	return false
}

// FoldLines is the most changed lines (added plus removed) a file may have
// and still be an ordinary change: one over it is a very large change
// (R114; the owner's case was a generated file of more than 8,000 lines).
const FoldLines = 8000

// ChangedLines counts the lines f's line hunks add and remove.
func ChangedLines(f *changeset.FileChange) (added, removed int) {
	for _, c := range f.Changes {
		if c.Kind != changeset.KindHunk {
			continue
		}
		for _, h := range c.Hunks {
			added, removed = added+h.Target.Len(), removed+h.Base.Len()
		}
	}
	return added, removed
}

// HeaderNow reports whether f is a Go file whose side the review places it
// by (its target, or its base when deleted) has Go's generated header
// (HasGeneratedHeader).
func HeaderNow(f *changeset.FileChange) bool {
	data := f.New.Data
	if f.Status == changeset.Deleted {
		data = f.Old.Data
	}
	return IsGo(f.Path()) && HasGeneratedHeader(data)
}

// Whole reports whether f is a file the review would rather show whole or
// not at all (R114): a generated file, by its name now
// (pathkind.IsGenerated) or its Go header now (HeaderNow), or one of more
// than FoldLines changed lines. Nothing acts on it yet: R114's landing 3
// starts such files folded at the file level. Units are never merged by it
// (landing 2's merge was withdrawn: its review's fallback).
func Whole(f *changeset.FileChange) bool {
	if pathkind.IsGenerated(f.Path()) || HeaderNow(f) {
		return true
	}
	a, r := ChangedLines(f)
	return a+r > FoldLines
}

// Analyze parses both sides of a Go file change. It returns nil when f is
// not a Go file, or holds no line content on either side.
func Analyze(f *changeset.FileChange) *Analysis {
	if f == nil || !IsGo(f.Path()) {
		return nil
	}
	a := &Analysis{Path: f.Path()}
	oldIn := f.Old.Mode.IsRegular() && f.Status != changeset.Added && f.Status != changeset.Copied
	newIn := f.New.Mode.IsRegular() && f.Status != changeset.Deleted
	if f.Status == changeset.Ignored || f.Status == changeset.Unreadable || f.Status == changeset.WorktreeOnly {
		return nil
	}
	for _, s := range []struct {
		in   bool
		data []byte
		name string
		dst  **Side
	}{{oldIn, f.Old.Data, "base", &a.Old}, {newIn, f.New.Data, "new", &a.New}} {
		if !s.in {
			continue
		}
		if s.data == nil && f.Content != changeset.Text {
			a.Problem = fmt.Sprintf("the %s side was not read as text", s.name)
			return a
		}
		if bytes.Contains(s.data, genPrefix) && IsGenerated(s.data) {
			a.Generated = true
		}
		if len(s.data) > MaxBytes {
			a.Problem = fmt.Sprintf("the %s side is over %d bytes", s.name, MaxBytes)
			continue
		}
		side, err := parse(s.data)
		if err != nil {
			if a.Problem == "" {
				a.Problem = fmt.Sprintf("the %s side does not parse: %s", s.name, firstLine(err.Error()))
			}
			if s.name == "new" {
				a.NewProblem = true
			}
			continue
		}
		*s.dst = side
	}
	if a.Problem != "" {
		a.Old, a.New = nil, nil
	}
	if a.Old != nil && a.New != nil {
		pairRepeated(a.Old, a.New)
	}
	return a
}

// Package is the package clause's name, of the new side if it parses,
// else of the base ("" when neither does).
func (a *Analysis) Package() string {
	if a == nil {
		return ""
	}
	for _, s := range []*Side{a.New, a.Old} {
		if s != nil && s.file != nil && s.file.Name != nil {
			return s.file.Name.Name
		}
	}
	return ""
}

// pairRepeated gives the declarations of a repeated key ("func init",
// "var _", two "import" blocks) on the new side the keys of the base
// declarations they are, by content, not by their place among the
// repeats: deleting the first of three "var _ = register(..)" otherwise
// makes the second "var _" and compares it with the deleted one. Within
// one base key, pairs are made in order: first equal token streams with
// comments, then equal without comments, then the rest in order (as a
// key that is not repeated pairs by its name alone). A new declaration
// left over gets a key the base does not have ("#new1"), a base one keeps
// its key: one is an addition, the other a deletion.
func pairRepeated(old, new *Side) {
	base := func(k string) string { b, _, _ := strings.Cut(k, "#"); return b }
	type group struct{ o, n []int }
	groups := map[string]*group{}
	var order []string
	for i, d := range old.Decls {
		b := base(d.Key)
		if groups[b] == nil {
			groups[b] = &group{}
			order = append(order, b)
		}
		groups[b].o = append(groups[b].o, i)
	}
	for i, d := range new.Decls {
		b := base(d.Key)
		if groups[b] == nil {
			groups[b] = &group{}
			order = append(order, b)
		}
		groups[b].n = append(groups[b].n, i)
	}
	text := func(s *Side, i int, comments bool) string {
		r := s.Decls[i].Region
		return tokens(s.Src[s.Text.LineStart(r.Start):s.Text.LineStart(r.End)], comments)
	}
	for _, b := range order {
		g := groups[b]
		if len(g.o) < 2 && len(g.n) < 2 {
			continue
		}
		pairOf := make(map[int]int) // new index -> old index
		used := map[int]bool{}      // old indices paired
		for _, comments := range []bool{true, false} {
			// Each base declaration takes the first new one, in order, not
			// yet paired whose text equals its own: a queue per text, so
			// every declaration is tokenised once per pass, not once per
			// pair (a file of many "var _" is not read once per such var).
			waiting := map[string][]int{}
			for _, ni := range g.n {
				if _, done := pairOf[ni]; !done {
					t := text(new, ni, comments)
					waiting[t] = append(waiting[t], ni)
				}
			}
			for _, oi := range g.o {
				if used[oi] {
					continue
				}
				ot := text(old, oi, comments)
				if q := waiting[ot]; len(q) > 0 {
					pairOf[q[0]], used[oi] = oi, true
					waiting[ot] = q[1:]
				}
			}
		}
		var lo, ln []int
		for _, oi := range g.o {
			if !used[oi] {
				lo = append(lo, oi)
			}
		}
		for _, ni := range g.n {
			if _, done := pairOf[ni]; !done {
				ln = append(ln, ni)
			}
		}
		for k := 0; k < len(lo) && k < len(ln); k++ {
			pairOf[ln[k]] = lo[k]
		}
		extra := 0
		for _, ni := range g.n {
			if oi, ok := pairOf[ni]; ok {
				new.Decls[ni].Key = old.Decls[oi].Key
			} else {
				extra++
				new.Decls[ni].Key = fmt.Sprintf("%s#new%d", b, extra)
			}
		}
	}
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	if len(s) > 120 {
		n := 120
		for n > 0 && !utf8.RuneStart(s[n]) {
			n--
		}
		s = s[:n] + "…"
	}
	return s
}

const maxHeadRunes = 256

// headLine turns a declaration's signature source into one display-safe line.
// When raw spans several non-empty lines, it returns the first line plus "…".
func headLine(raw string) string {
	first, rest, multi := strings.Cut(raw, "\n")
	first = strings.TrimRight(strings.TrimSuffix(first, "\r"), " \t")
	if first == "" {
		return ""
	}
	first = strings.ReplaceAll(first, "\t", " ")
	first = display.SafeLine(first)
	if multi && strings.TrimSpace(rest) != "" {
		if utf8.RuneCountInString(first) >= maxHeadRunes {
			return clipRunes(first, maxHeadRunes)
		}
		return first + "…"
	}
	return clipRunes(first, maxHeadRunes)
}

// parse parses src and finds its declarations and their regions.
// parses counts parse calls (tests: each side parsed once per load).
var parses atomic.Int64

func parse(src []byte) (*Side, error) {
	parses.Add(1)
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	s := &Side{Src: src, Text: bytetext.New(src), file: f}
	tf := fset.File(f.Pos())
	s.tfile = tf
	off := func(p token.Pos) int { return tf.Offset(p) }
	lines := s.Text.Lines()
	s.lineDecl = make([]int, lines)
	starts := []int{} // first line of each decl's region
	count := map[string]int{}
	s.Decls = append(s.Decls, Decl{Key: "package", Kind: "package"})
	starts = append(starts, 0)
	for _, d := range f.Decls {
		pos := d.Pos()
		var doc *ast.CommentGroup
		dd := Decl{node: d}
		switch d := d.(type) {
		case *ast.FuncDecl:
			doc = d.Doc
			dd.Kind, dd.Name, dd.Names = "func", d.Name.Name, []string{d.Name.Name}
			dd.Key = "func " + d.Name.Name
			dd.Exported = ast.IsExported(d.Name.Name)
			end := d.End()
			if d.Body != nil {
				end = d.Body.Lbrace
			}
			if d.Recv != nil && len(d.Recv.List) > 0 {
				rt := recvType(d.Recv.List[0].Type)
				dd.Kind, dd.Key = "method", "func ("+rt+") "+d.Name.Name
				dd.Exported = dd.Exported && ast.IsExported(rt)
			}
			dd.Sig = tokens(src[off(d.Pos()):off(end)], false)
			dd.Head = headLine(string(src[off(d.Pos()):off(end)]))
		case *ast.GenDecl:
			doc = d.Doc
			dd.Kind = d.Tok.String()
			for _, sp := range d.Specs {
				switch sp := sp.(type) {
				case *ast.TypeSpec:
					dd.Names = append(dd.Names, sp.Name.Name)
				case *ast.ValueSpec:
					for _, n := range sp.Names {
						dd.Names = append(dd.Names, n.Name)
					}
				}
			}
			for _, n := range dd.Names {
				if ast.IsExported(n) {
					dd.Exported = true
				}
			}
			if len(dd.Names) > 0 {
				dd.Name = dd.Names[0]
			}
			dd.Key = dd.Kind
			if d.Tok != token.IMPORT {
				dd.Key += " " + strings.Join(dd.Names, ",")
				// A variable's interface is its names and types, not its
				// initial value (a constant's value is part of it).
				from, var_ := off(d.Pos()), []byte(nil)
				for _, sp := range d.Specs {
					vs, ok := sp.(*ast.ValueSpec)
					if !ok || d.Tok != token.VAR || len(vs.Values) == 0 {
						continue
					}
					cut := vs.Names[len(vs.Names)-1].End()
					if vs.Type != nil {
						cut = vs.Type.End()
					}
					var_ = append(var_, src[from:off(cut)]...)
					from = off(vs.Values[len(vs.Values)-1].End())
				}
				var_ = append(var_, src[from:off(d.End())]...)
				dd.Sig = tokens(var_, false)
				if !d.Lparen.IsValid() && len(d.Specs) == 1 {
					end := d.End()
					if sp, ok := d.Specs[0].(*ast.TypeSpec); ok {
						switch st := sp.Type.(type) {
						case *ast.StructType:
							if st.Fields != nil && st.Fields.Opening.IsValid() && tf.Line(st.Fields.Opening) != tf.Line(st.Fields.Closing) {
								end = st.Fields.Opening
							}
						case *ast.InterfaceType:
							if st.Methods != nil && st.Methods.Opening.IsValid() && tf.Line(st.Methods.Opening) != tf.Line(st.Methods.Closing) {
								end = st.Methods.Opening
							}
						}
					}
					dd.Head = headLine(string(src[off(d.Pos()):off(end)]))
				}
			}
		default:
			continue
		}
		if doc != nil && doc.Pos() < pos {
			pos = doc.Pos()
		}
		count[dd.Key]++
		if n := count[dd.Key]; n > 1 {
			dd.Key += fmt.Sprintf("#%d", n)
		}
		s.Decls = append(s.Decls, dd)
		starts = append(starts, lineOf(s.Text, off(pos)))
	}
	// Regions: each declaration from its first line to the next one's.
	for i := range s.Decls {
		end := lines
		if i+1 < len(starts) {
			end = starts[i+1]
		}
		st := starts[i]
		if end < st { // a doc comment on the line of the previous declaration
			end = st
		}
		s.Decls[i].Region = bytetext.LineRange{Start: st, End: end}
		for l := st; l < end; l++ {
			s.lineDecl[l] = i
		}
	}
	return s, nil
}

func recvType(e ast.Expr) string {
	for {
		switch t := e.(type) {
		case *ast.StarExpr:
			e = t.X
		case *ast.ParenExpr:
			e = t.X
		case *ast.IndexExpr:
			e = t.X
		case *ast.IndexListExpr:
			e = t.X
		case *ast.Ident:
			return t.Name
		default:
			return "?"
		}
	}
}

// lineOf returns the bytetext line holding byte off.
func lineOf(t *bytetext.Text, off int) int {
	lo, hi := 0, t.Lines()
	for lo+1 < hi {
		m := (lo + hi) / 2
		if t.LineStart(m) <= off {
			lo = m
		} else {
			hi = m
		}
	}
	return lo
}

// tokens returns src's token stream as text: one token per line, kind and
// literal; comments kept when withComments. An automatic semicolon and a
// written one are the same token.
func tokens(src []byte, withComments bool) string {
	var b strings.Builder
	eachToken(src, withComments, func(_ int, t token.Token, lit string) {
		if t == token.SEMICOLON {
			lit = ""
		}
		fmt.Fprintf(&b, "%d %q\n", t, lit)
	})
	return b.String()
}

// eachToken calls fn for every token of src with its byte offset. Errors
// are ignored: the caller compares streams, and an error shows as a
// difference (ILLEGAL tokens).
func eachToken(src []byte, withComments bool, fn func(off int, t token.Token, lit string)) {
	fset := token.NewFileSet()
	f := fset.AddFile("", -1, len(src))
	var s scanner.Scanner
	mode := scanner.Mode(0)
	if withComments {
		mode = scanner.ScanComments
	}
	s.Init(f, src, func(token.Position, string) {}, mode)
	for {
		pos, t, lit := s.Scan()
		if t == token.EOF {
			return
		}
		fn(f.Offset(pos), t, lit)
	}
}

// ---- Split.

// Split returns a copy of cs in which every line hunk of a Go file whose
// sides parse is cut at top-level declaration boundaries, and the file's
// changes are grouped into one unit per declaration (FileChange.Units). A
// hunk whose pieces cannot be paired in order on both sides stays whole,
// and its declarations share one unit. Files that are not Go, do not parse
// or are too large are copied as they are. cs is not modified; bytes are
// shared.
func Split(cs *changeset.ChangeSet) *changeset.ChangeSet { return SplitWith(cs, nil) }

// SplitWith is Split, keeping each Go file's analysis in an for the same
// load's document build (Analyses.Analyze), so it is not parsed again.
func SplitWith(cs *changeset.ChangeSet, an *Analyses) *changeset.ChangeSet {
	if cs == nil {
		return nil
	}
	out := *cs
	out.Files = make([]*changeset.FileChange, len(cs.Files))
	for i, f := range cs.Files {
		out.Files[i] = splitFileWith(f, an)
	}
	return &out
}

func splitFile(f *changeset.FileChange) *changeset.FileChange { return splitFileWith(f, nil) }

func splitFileWith(f *changeset.FileChange, an *Analyses) *changeset.FileChange {
	a := an.analyze(f)
	if a == nil || a.Problem != "" || f.Grouped || f.Status == changeset.Deleted || (a.Old == nil && a.New == nil) {
		return f
	}
	nf := *f
	nf.Changes = nil
	// keys of each new change, for grouping
	var keys [][]string
	for i := range f.Changes {
		c := f.Changes[i]
		if c.Kind != changeset.KindHunk || len(c.Hunks) != 1 {
			nf.Changes = append(nf.Changes, c)
			keys = append(keys, []string{fmt.Sprintf("\x00change %d", i)})
			continue
		}
		pieces, ks := a.cut(c.Hunks[0])
		for j, p := range pieces {
			nc := c
			nc.Hunks = []diffcore.Hunk{p}
			nf.Changes = append(nf.Changes, nc)
			if f.Status == changeset.Added && slices.ContainsFunc(ks[j], func(k string) bool { return k == "import" || strings.HasPrefix(k, "import#") }) {
				ks[j] = append(slices.Clone(ks[j]), "package") // an added file's package clause and imports are one unit
			}
			keys = append(keys, ks[j])
		}
	}
	nf.Units = group(keys)
	return &nf
}

// group partitions changes into units: changes sharing a key are in one
// unit (transitively). Units are in order of their first change.
func group(keys [][]string) [][]int {
	parent := make([]int, len(keys))
	for i := range parent {
		parent[i] = i
	}
	find := func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	owner := map[string]int{}
	for i, ks := range keys {
		for _, k := range ks {
			if j, ok := owner[k]; ok {
				a, b := find(i), find(j)
				if a != b {
					parent[max(a, b)] = min(a, b)
				}
			} else {
				owner[k] = i
			}
		}
	}
	var units [][]int
	at := map[int]int{}
	for i := range keys {
		r := find(i)
		if u, ok := at[r]; ok {
			units[u] = append(units[u], i)
			continue
		}
		at[r] = len(units)
		units = append(units, []int{i})
	}
	return units
}

// seg is a run of lines of one side in one declaration's region.
type seg struct {
	key        string
	start, end int
}

// byKey is the first declaration of s with key k, or nil.
func (s *Side) byKey(k string) *Decl {
	if s == nil {
		return nil
	}
	if ds := s.index().keyDecls[k]; len(ds) > 0 {
		return &s.Decls[ds[0]]
	}
	return nil
}

func (s *Side) segs(r bytetext.LineRange) []seg {
	var out []seg
	for l := r.Start; l < r.End; l++ {
		k := s.Decls[s.lineDecl[l]].Key
		if n := len(out); n > 0 && out[n-1].key == k {
			out[n-1].end = l + 1
			continue
		}
		out = append(out, seg{k, l, l + 1})
	}
	return out
}

// cut splits h at declaration boundaries. It returns the pieces and, for
// each, the keys of the declarations it touches. When the pieces cannot be
// paired in order, or do not give back h's bytes, h is returned whole with
// all its keys.
func (a *Analysis) cut(h diffcore.Hunk) ([]diffcore.Hunk, [][]string) {
	var os, ns []seg
	if a.Old != nil {
		os = a.Old.segs(h.Base)
	}
	if a.New != nil {
		ns = a.New.segs(h.Target)
	}
	whole := func() ([]diffcore.Hunk, [][]string) {
		var ks []string
		seen := map[string]bool{}
		for _, s := range append(slices.Clone(os), ns...) {
			if !seen[s.key] {
				seen[s.key] = true
				ks = append(ks, s.key)
			}
		}
		if len(ks) == 0 {
			ks = []string{"package"}
		}
		return []diffcore.Hunk{h}, [][]string{ks}
	}
	if len(os)+len(ns) <= 1 || (len(os) <= 1 && len(ns) <= 1 && (len(os) == 0 || len(ns) == 0 || os[0].key == ns[0].key)) {
		return whole()
	}
	// has(lastOf, from, k): k is among ss[from:], by the last index of each
	// key in ss, so a hunk of n pieces is not scanned once per piece.
	last := func(ss []seg) map[string]int {
		m := make(map[string]int, len(ss))
		for i, s := range ss {
			m[s.key] = i
		}
		return m
	}
	lastO, lastN := last(os), last(ns)
	has := func(lastOf map[string]int, from int, k string) bool {
		i, ok := lastOf[k]
		return ok && i >= from
	}
	bpos, tpos := h.Base.Start, h.Target.Start
	// Sized once: a piece per segment at most, and one backing array for
	// the pieces' one-key lists (fewer allocations, fewer collections of a
	// heap that holds the parsed file).
	pieces := make([]diffcore.Hunk, 0, len(os)+len(ns))
	keys := make([][]string, 0, len(os)+len(ns))
	keyStore := make([]string, 0, len(os)+len(ns))
	emit := func(ob, oe, nb, ne int, k string) {
		p := diffcore.Hunk{
			Base: bytetext.LineRange{Start: ob, End: oe}, Target: bytetext.LineRange{Start: nb, End: ne},
		}
		p.BaseOff, p.Old = span(a.Old, h, ob, oe, true)
		p.TargetOff, p.New = span(a.New, h, nb, ne, false)
		pieces = append(pieces, p)
		keyStore = append(keyStore, k)
		keys = append(keys, keyStore[len(keyStore)-1:len(keyStore):len(keyStore)])
	}
	i, j := 0, 0
	for i < len(os) || j < len(ns) {
		switch {
		case i < len(os) && j < len(ns) && os[i].key == ns[j].key:
			emit(os[i].start, os[i].end, ns[j].start, ns[j].end, os[i].key)
			bpos, tpos = os[i].end, ns[j].end
			i++
			j++
		case i < len(os) && !has(lastN, j, os[i].key):
			emit(os[i].start, os[i].end, tpos, tpos, os[i].key)
			bpos = os[i].end
			i++
		case j < len(ns) && !has(lastO, i, ns[j].key):
			emit(bpos, bpos, ns[j].start, ns[j].end, ns[j].key)
			tpos = ns[j].end
			j++
		default:
			return whole()
		}
	}
	// The pieces must give back h exactly.
	ob, nb := make([]byte, 0, len(h.Old)), make([]byte, 0, len(h.New))
	for _, p := range pieces {
		ob = append(ob, p.Old...)
		nb = append(nb, p.New...)
	}
	if !bytes.Equal(ob, h.Old) || !bytes.Equal(nb, h.New) || len(pieces) == 0 ||
		pieces[0].BaseOff != h.BaseOff || pieces[0].TargetOff != h.TargetOff {
		return whole()
	}
	return pieces, keys
}

// span returns the offset and bytes of lines [b, e) of side s; for an
// absent side (an added or deleted file) the offset is h's.
func span(s *Side, h diffcore.Hunk, b, e int, old bool) (int, []byte) {
	if s == nil {
		if old {
			return h.BaseOff, nil
		}
		return h.TargetOff, nil
	}
	from, to := s.Text.LineStart(b), s.Text.LineStart(e)
	if from == to {
		return from, nil
	}
	return from, s.Src[from:to]
}
