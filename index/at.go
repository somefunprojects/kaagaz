package index

import (
	"bytes"
	"unicode"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/index/classify"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

// Offset returns the byte offset of the 1-based line and byte column in
// p's snapshot bytes, and the bytes; ok is false when p is not in the
// snapshot or the position is past its line's end.
func Offset(s *workspace.Snapshot, p string, line, col int) (src []byte, off int, ok bool) {
	src, ok = s.Content(p)
	if !ok || line < 1 || col < 1 {
		return nil, 0, false
	}
	start := 0
	for l := 1; l < line; l++ {
		i := bytes.IndexByte(src[start:], '\n')
		if i < 0 {
			return nil, 0, false
		}
		start += i + 1
	}
	end := len(src)
	if i := bytes.IndexByte(src[start:], '\n'); i >= 0 {
		end = start + i
	}
	if col-1 > end-start { // not start+col-1: a huge col overflows
		return nil, 0, false
	}
	return src, start + col - 1, true
}

// HitAt is the hit the index would give at the position: its line text,
// language, test rule, token class and group, by the index's own code.
func HitAt(s *workspace.Snapshot, p string, line, col int) (Hit, bool) {
	src, off, ok := Offset(s, p, line, col)
	if !ok {
		return Hit{}, false
	}
	return hitAt(s, p, src, off, newCursor(src)), true
}

func hitAt(s *workspace.Snapshot, p string, src []byte, off int, c *cursor) Hit {
	lang, known := classify.For(p)
	classified := known && lang.Classified()
	tok := classify.TokenCode
	if classified {
		tok = classify.At(StoreFor(s.ID).spans(lang, s.Files[p], src), off)
	}
	test := lang.TestPath != nil && lang.TestPath(p)
	h := Hit{Path: p, Test: test, Token: tok, Classified: classified, Lang: lang.Name, Group: GroupOf(test, tok)}
	c.hit(&h, off)
	return h
}

// Lines answers Offset, HitAt and IdentAt for many positions in one
// snapshot, finding each file's line starts once (not a scan from byte 0
// per position). It is for one call's positions: it keeps nothing else.
type Lines struct {
	s      *workspace.Snapshot
	starts map[string][]int
}

func NewLines(s *workspace.Snapshot) *Lines { return &Lines{s: s, starts: map[string][]int{}} }

// at is Offset with the line's bounds (end excludes the newline).
func (t *Lines) at(p string, line, col int) (src []byte, off, start, end int, ok bool) {
	src, ok = t.s.Content(p)
	if !ok || line < 1 || col < 1 {
		return nil, 0, 0, 0, false
	}
	st, seen := t.starts[p]
	if !seen {
		st = []int{0}
		for from := 0; ; {
			i := bytes.IndexByte(src[from:], '\n')
			if i < 0 {
				break
			}
			from += i + 1
			st = append(st, from)
		}
		t.starts[p] = st
	}
	if line > len(st) {
		return nil, 0, 0, 0, false
	}
	start, end = st[line-1], len(src)
	if line < len(st) {
		end = st[line] - 1
	}
	if col-1 > end-start {
		return nil, 0, 0, 0, false
	}
	return src, start + col - 1, start, end, true
}

func (t *Lines) Offset(p string, line, col int) ([]byte, int, bool) {
	src, off, _, _, ok := t.at(p, line, col)
	return src, off, ok
}

func (t *Lines) HitAt(p string, line, col int) (Hit, bool) {
	src, off, start, end, ok := t.at(p, line, col)
	if !ok {
		return Hit{}, false
	}
	return hitAt(t.s, p, src, off, &cursor{src: src, line: line, start: start, end: end}), true
}

func (t *Lines) IdentAt(p string, line, col int) string {
	src, off, ok := t.Offset(p, line, col)
	if !ok {
		return ""
	}
	return IdentIn(src, off)
}

// IdentAt returns the whole Go identifier that starts at, or contains, the
// position ("" when none), by Go's rules (letters, digits, underscore,
// Unicode included).
func IdentAt(s *workspace.Snapshot, p string, line, col int) string {
	src, off, ok := Offset(s, p, line, col)
	if !ok {
		return ""
	}
	return IdentIn(src, off)
}

// IdentLine is IdentAt in one line's bytes, col 1-based in bytes: for a
// file no snapshot holds (an External file asked from).
func IdentLine(line []byte, col int) string {
	if col < 1 || col > len(line)+1 {
		return ""
	}
	return IdentIn(line, col-1)
}

// IdentIn is the whole identifier at, or containing, src[off:].
func IdentIn(src []byte, off int) string {
	a, b := off, off
	for a > 0 {
		r, n := utf8.DecodeLastRune(src[:a])
		if !identRune(r) {
			break
		}
		a -= n
	}
	for b < len(src) {
		r, n := utf8.DecodeRune(src[b:])
		if !identRune(r) {
			break
		}
		b += n
	}
	if a == b {
		return ""
	}
	if r, _ := utf8.DecodeRune(src[a:]); unicode.IsDigit(r) {
		return ""
	}
	return string(src[a:b])
}

func identRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
}
