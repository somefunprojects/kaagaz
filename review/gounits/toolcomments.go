package gounits

import (
	"bytes"
	"fmt"
	"go/token"
	"slices"
	"strings"
)

// A comment that a tool reads is not a comment (ruling R14; review of M3):
// the go command reads build constraints ("//go:build", the legacy
// "// +build") and "//go:embed"; the compiler reads "//go:linkname",
// "//go:noinline" and the other "//go:" pragmas and "//line"; cgo compiles
// the comment before `import "C"` as C and reads "//export"; linters obey
// "//lint:ignore", "//nolint" and "#nosec"; tools treat a file with the
// generated-code header differently. Where such a comment sits matters
// too: a blank line between a build constraint and the package clause, or
// between a preamble and `import "C"`, changes what it does.
//
// So a unit whose declarations hold a different list of such comments on
// its two sides (text, and the line breaks on either side of each) carries
// SigToolComment, a suspicion. It looks at both sides, so a removal counts
// as much as an addition, and a suspicion is never demoted (R14).

// IsToolComment reports whether the comment text c (as the scanner gives
// it, with its "//" or "/*") is one a tool reads by its text: go/ast's
// directive form ("//name:args" with no space, "//line ", "//extern ",
// "//export "), the syscall generators' "//sys ", "//sysnb ", a legacy
// build constraint, a linter's suppression, the generated-code header. The
// cgo preamble is found by where it is, not by its text (see toolComments).
func IsToolComment(c string) bool {
	if rest, ok := strings.CutPrefix(c, "/*"); ok {
		return strings.HasPrefix(rest, "line ")
	}
	body, ok := strings.CutPrefix(c, "//")
	if !ok {
		return false
	}
	body = strings.TrimSuffix(body, "\r")
	for _, p := range []string{"line ", "extern ", "export ", "sys ", "sysnb "} {
		if strings.HasPrefix(body, p) {
			return true
		}
	}
	if i := strings.IndexByte(body, ':'); i > 0 && i+1 < len(body) && lowerDigits(body[:i]) && lowerDigits(body[i+1:i+2]) {
		return true
	}
	t := strings.TrimLeft(body, " \t")
	for _, p := range []string{"+build", "nolint", "#nosec", "lint:"} {
		if strings.HasPrefix(t, p) {
			return true
		}
	}
	line := []byte("//" + body)
	return bytes.HasPrefix(line, genPrefix) && bytes.HasSuffix(line, genSuffix) && len(line) >= len(genPrefix)+len(genSuffix)
}

func lowerDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if !(s[i] >= 'a' && s[i] <= 'z' || s[i] >= '0' && s[i] <= '9') {
			return false
		}
	}
	return s != ""
}

// toolComment is one tool-read comment: its text, and the line breaks (0,
// 1, or 2 for "a blank line or more") between it and the token or comment
// before it, and after it.
type toolComment struct {
	text          string
	before, after int
}

// toolComments returns the tool-read comments of side s that start inside
// the regions of the declarations keys, in file order. It reads the side's
// index (index), built once: what it returns for a unit is the comments of
// that unit's declarations, so no unit re-reads the file.
func (s *Side) toolComments(keys []string) []toolComment {
	x := s.index()
	var ds []int
	for _, k := range keys {
		ds = append(ds, x.keyDecls[k]...)
	}
	slices.Sort(ds)
	ds = slices.Compact(ds)
	var at []toolAt
	for _, d := range ds {
		at = append(at, x.tools[d]...)
	}
	// A comment belongs to the declaration of the line it starts on; the
	// declarations' regions need not be in file order, the comments are.
	slices.SortFunc(at, func(a, b toolAt) int { return a.off - b.off })
	out := make([]toolComment, 0, len(at))
	for _, t := range at {
		out = append(out, t.c)
	}
	return out
}

// sideIndex is what a Side's units look up instead of reading the whole
// side again: the declarations of each key, and the tool-read comments of
// each declaration. It is built on the first unit's use (Side.index) and
// lives as long as its Analysis, which review/reviewdoc makes for one
// build of one file.
type sideIndex struct {
	keyDecls map[string][]int // indices into Decls, ascending
	tools    [][]toolAt       // by index into Decls, in file order
}

// toolAt is a tool-read comment and its byte offset in Src.
type toolAt struct {
	off int
	c   toolComment
}

// index returns s's index, building it on first use. The keys of Decls
// must not change after that (pairRepeated runs inside Analyze, before).
func (s *Side) index() *sideIndex {
	s.idxOnce.Do(func() { s.idx = s.buildIndex() })
	return s.idx
}

// buildIndex tokenises Src once and files every tool-read comment under
// the declaration whose region holds the line it starts on.
func (s *Side) buildIndex() *sideIndex {
	x := &sideIndex{keyDecls: map[string][]int{}, tools: make([][]toolAt, len(s.Decls))}
	for i, d := range s.Decls {
		x.keyDecls[d.Key] = append(x.keyDecls[d.Key], i)
	}
	type tok struct {
		off, end int
		t        token.Token
		lit      string
	}
	var all []tok
	eachToken(s.Src, true, func(off int, t token.Token, lit string) {
		if t == token.SEMICOLON && lit == "\n" {
			return // an automatic semicolon is no text
		}
		end := off + len(lit)
		if lit == "" {
			end = off + len(t.String())
		}
		all = append(all, tok{off, min(end, len(s.Src)), t, lit})
	})
	breaks := func(from, to int) int {
		if from > to {
			return 0
		}
		return min(2, bytes.Count(s.Src[from:to], []byte("\n")))
	}
	// next[i] is the first token after i that is not a comment (len(all)
	// if none): one pass from the end, so a long run of comments is not
	// walked once per comment in it.
	next := make([]int, len(all))
	n := len(all)
	for i := len(all) - 1; i >= 0; i-- {
		next[i] = n
		if all[i].t != token.COMMENT {
			n = i
		}
	}
	isC := func(i int) bool { return i < len(all) && all[i].t == token.STRING && all[i].lit == `"C"` }
	for i, c := range all {
		if c.t != token.COMMENT {
			continue
		}
		// The cgo preamble: comments right before `import "C"` (or before
		// "C" in an import block).
		j := next[i]
		preamble := j < len(all) && (all[j].t == token.IMPORT && isC(j+1) || isC(j))
		if !preamble && !IsToolComment(c.lit) {
			continue
		}
		prevEnd, nextOff := 0, len(s.Src)
		if i > 0 {
			prevEnd = all[i-1].end
		}
		if i+1 < len(all) {
			nextOff = all[i+1].off
		}
		d := s.lineDecl[lineOf(s.Text, c.off)]
		x.tools[d] = append(x.tools[d], toolAt{c.off, toolComment{strings.TrimSuffix(c.lit, "\r"), breaks(prevEnd, c.off), breaks(c.end, nextOff)}})
	}
	return x
}

// toolCommentChange compares the tool-read comments of the declarations
// keys on the two sides; "" when they are the same, else evidence.
func (a *Analysis) toolCommentChange(keys []string) string {
	var o, n []toolComment
	if a.Old != nil {
		o = a.Old.toolComments(keys)
	}
	if a.New != nil {
		n = a.New.toolComments(keys)
	}
	if slices.Equal(o, n) {
		return ""
	}
	for i := 0; i < max(len(o), len(n)); i++ {
		switch {
		case i >= len(o):
			return "added " + firstLine(n[i].text)
		case i >= len(n):
			return "removed " + firstLine(o[i].text)
		case o[i].text != n[i].text:
			return firstLine(o[i].text) + " → " + firstLine(n[i].text)
		case o[i] != n[i]:
			return fmt.Sprintf("%s moved (line breaks around it %d,%d → %d,%d)", firstLine(o[i].text), o[i].before, o[i].after, n[i].before, n[i].after)
		}
	}
	return ""
}
