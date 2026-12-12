package index

import (
	"bytes"
	"regexp"
	"regexp/syntax"
	"unicode"
	"unicode/utf8"
)

// foldMatcher finds a UTF-8 literal ignoring case with Unicode simple case
// folding, exactly as regexp's (?i) over QuoteMeta(literal) does (a rune
// matches a pattern rune when it is in the pattern rune's SimpleFold
// orbit; the input is decoded as regexp decodes it, an invalid byte being
// U+FFFD of width 1), without regexp: no allocation per match. A literal
// holding U+FFFD itself (which regexp also matches against invalid bytes)
// goes to regexp instead.
type foldMatcher struct {
	orbits [][]rune // per pattern rune: every rune equal to it under simple folding
	first  [][]byte // UTF-8 of the first rune's orbit: where a match can start
	re     matcher  // set when the literal holds U+FFFD
}

func newFoldMatcher(lit string) *foldMatcher {
	m := &foldMatcher{}
	for _, r := range lit {
		if r == utf8.RuneError {
			m.re, _ = regexpMatcher(regexp.QuoteMeta(lit), true)
			return m
		}
		orbit := []rune{r}
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			orbit = append(orbit, f)
		}
		m.orbits = append(m.orbits, orbit)
	}
	for _, r := range m.orbits[0] {
		m.first = append(m.first, utf8.AppendRune(nil, r))
	}
	return m
}

func (m *foldMatcher) match(src []byte, f func(m0, m1 int) bool) {
	if m.re != nil {
		m.re(src, f)
		return
	}
	// next[i]: the next offset of first[i] at or after off (-1: none left);
	// each variant's search moves forward only, so the scan is linear.
	var buf [8]int
	next := buf[:0]
	if len(m.first) > len(buf) {
		next = make([]int, 0, len(m.first))
	}
	for range m.first {
		next = append(next, -2)
	}
	for off := 0; off < len(src); {
		cand := -1
		for i, v := range m.first {
			if next[i] == -1 {
				continue
			}
			if next[i] < off {
				next[i] = -1
				if j := bytes.Index(src[off:], v); j >= 0 {
					next[i] = off + j
				}
			}
			if next[i] >= 0 && (cand < 0 || next[i] < cand) {
				cand = next[i]
			}
		}
		if cand < 0 {
			return
		}
		// A valid encoding never starts inside another decoded rune, so cand
		// is where regexp's decoding would try a match too.
		if end, ok := m.at(src, cand); ok {
			if !f(cand, end) {
				return
			}
			off = end
			continue
		}
		_, w := utf8.DecodeRune(src[cand:])
		off = cand + w
	}
}

// at reports whether the literal matches at i, and where the match ends.
func (m *foldMatcher) at(src []byte, i int) (int, bool) {
	for _, orbit := range m.orbits {
		if i >= len(src) {
			return 0, false
		}
		r, w := utf8.DecodeRune(src[i:])
		hit := false
		for _, o := range orbit {
			if r == o {
				hit = true
				break
			}
		}
		if !hit {
			return 0, false
		}
		i += w
	}
	return i, true
}

// regexpMatcher matches a Go regular expression ((?m), and (?i) when
// ignoring case) one match at a time from the end of the previous one,
// with the same matches as FindAllIndex: no slice of a file's matches is
// built. Searching from an offset loses what lies before it, which only ^,
// \A, \b and \B look at; for a pattern holding one of those, the search
// from off starts one rune earlier with that rune consumed by
// \A(?s:.)(?s:.*?) and the pattern as group 1, so the assertions see the
// real preceding rune and the earliest match at or after off is found.
func regexpMatcher(pat string, ignoreCase bool) (matcher, error) {
	if ignoreCase {
		pat = "(?i)" + pat
	}
	pat = "(?m)" + pat
	re, err := regexp.Compile(pat)
	if err != nil {
		return nil, err
	}
	tree, err := syntax.Parse(pat, syntax.Perl)
	if err != nil {
		return nil, err
	}
	var next *regexp.Regexp
	if looksBack(tree) {
		if next, err = regexp.Compile(`\A(?s:.)(?s:.*?)(` + pat + `)`); err != nil {
			return nil, err
		}
	}
	return func(src []byte, f func(m0, m1 int) bool) {
		for off := 0; off <= len(src); {
			var m0, m1 int
			if off == 0 || next == nil {
				loc := re.FindIndex(src[off:])
				if loc == nil {
					return
				}
				m0, m1 = off+loc[0], off+loc[1]
			} else {
				_, w := utf8.DecodeLastRune(src[:off])
				q := off - w
				loc := next.FindSubmatchIndex(src[q:])
				if loc == nil {
					return
				}
				m0, m1 = q+loc[2], q+loc[3]
			}
			if m1 > m0 { // zero-width matches are not hits
				if !f(m0, m1) {
					return
				}
				off = m1
				continue
			}
			if m0 >= len(src) {
				return
			}
			_, w := utf8.DecodeRune(src[m0:])
			off = m0 + w
		}
	}, nil
}

// looksBack reports whether a pattern holds an assertion about what lies
// before a position.
func looksBack(re *syntax.Regexp) bool {
	switch re.Op {
	case syntax.OpBeginLine, syntax.OpBeginText, syntax.OpWordBoundary, syntax.OpNoWordBoundary:
		return true
	}
	for _, s := range re.Sub {
		if looksBack(s) {
			return true
		}
	}
	return false
}

func asciiLower(dst, src []byte) []byte {
	for _, c := range src {
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		dst = append(dst, c)
	}
	return dst
}
