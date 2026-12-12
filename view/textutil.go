package view

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

// ---------------------------------------------------------------- grapheme clusters
//
// Caret stops are extended grapheme clusters (UAX #29) of the line's text,
// decided here and not by the shaper: the same text must give the same
// stops whatever backend draws it, and tests need them without a GPU. All
// functions take one line's content (no terminator) and byte columns.

// safeStart returns a column at or before col that is certainly a cluster
// boundary: the line start, or the nearest place between two characters
// that are apart whatever stands around them (certainBoundary: two ASCII
// characters, two CJK characters, a letter and a digit; not a place inside
// a run of marks, joiners or regional indicators). Segmenting from there,
// not from column 0, keeps caret motion on a long line cheap, and costs the
// length of the run of characters that can join, not of the line.
func safeStart(s string, col int) int {
	i := min(col, len(s)-1)
	for i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	for i > 0 {
		if s[i] < 0x80 && s[i-1] < 0x80 {
			return i
		}
		p, n := utf8.DecodeLastRuneInString(s[:i])
		if c, _ := utf8.DecodeRuneInString(s[i:]); certainBoundary(p, c) {
			return i
		}
		i -= n
	}
	return 0
}

// clusterAround returns the boundaries a <= col < b of the cluster holding
// byte col; for col >= len(s) it returns the last boundary before the end
// and len(s).
func clusterAround(s string, col int) (a, b int) {
	if len(s) == 0 {
		return 0, 0
	}
	a = safeStart(s, min(col, len(s)-1))
	state := -1
	rest := s[a:]
	for len(rest) > 0 {
		var c string
		c, rest, _, state = uniseg.FirstGraphemeClusterInString(rest, state)
		b = a + len(c)
		if col < b || len(rest) == 0 {
			return a, b
		}
		a = b
	}
	return a, b
}

// NextStop returns the cluster boundary after col (len(s) at the end).
func NextStop(s string, col int) int {
	if col >= len(s) {
		return len(s)
	}
	_, b := clusterAround(s, col)
	return b
}

// PrevStop returns the cluster boundary before col (0 at the start).
func PrevStop(s string, col int) int {
	if col <= 0 {
		return 0
	}
	a, _ := clusterAround(s, min(col, len(s))-1)
	return a
}

// SnapStop returns the nearest cluster boundary at or before col.
func SnapStop(s string, col int) int {
	if col <= 0 {
		return 0
	}
	if col >= len(s) {
		return len(s)
	}
	a, _ := clusterAround(s, col)
	return a
}

// IsStop reports whether col is a cluster boundary of s.
func IsStop(s string, col int) bool {
	return col >= 0 && col <= len(s) && SnapStop(s, col) == col
}

// ---------------------------------------------------------------- words

type charClass uint8

const (
	classSpace charClass = iota
	classWord
	classPunct
)

func classOf(r rune) charClass {
	switch {
	case r == ' ' || r == '\t' || unicode.IsSpace(r):
		return classSpace
	case r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r):
		return classWord
	}
	return classPunct
}

// WordRight returns the end of the word after col: spaces are skipped, then
// one run of word characters or of punctuation.
func WordRight(s string, col int) int {
	i := col
	for i < len(s) {
		r, n := utf8.DecodeRuneInString(s[i:])
		if classOf(r) != classSpace {
			break
		}
		i += n
	}
	if i >= len(s) {
		return len(s)
	}
	first, _ := utf8.DecodeRuneInString(s[i:])
	c := classOf(first)
	for i < len(s) {
		r, n := utf8.DecodeRuneInString(s[i:])
		if classOf(r) != c {
			break
		}
		i += n
	}
	return NextStopAtOrAfter(s, i)
}

// WordLeft returns the start of the word before col.
func WordLeft(s string, col int) int {
	i := min(col, len(s))
	for i > 0 {
		r, n := utf8.DecodeLastRuneInString(s[:i])
		if classOf(r) != classSpace {
			break
		}
		i -= n
	}
	if i == 0 {
		return 0
	}
	last, _ := utf8.DecodeLastRuneInString(s[:i])
	c := classOf(last)
	for i > 0 {
		r, n := utf8.DecodeLastRuneInString(s[:i])
		if classOf(r) != c {
			break
		}
		i -= n
	}
	return SnapStop(s, i)
}

// NextStopAtOrAfter returns col if it is a boundary, else the next one.
func NextStopAtOrAfter(s string, col int) int {
	if IsStop(s, col) {
		return col
	}
	return NextStop(s, col)
}

// WordAt returns the run of one character class around col: the word a
// double click selects. At the end of the line it is the run before.
func WordAt(s string, col int) (a, b int) {
	if len(s) == 0 {
		return 0, 0
	}
	col = max(0, min(col, len(s)))
	at := col
	if at == len(s) {
		_, n := utf8.DecodeLastRuneInString(s)
		at -= n
	}
	for at > 0 && !utf8.RuneStart(s[at]) {
		at--
	}
	r, _ := utf8.DecodeRuneInString(s[at:])
	c := classOf(r)
	a, b = at, at
	for a > 0 {
		r, n := utf8.DecodeLastRuneInString(s[:a])
		if classOf(r) != c {
			break
		}
		a -= n
	}
	for b < len(s) {
		r, n := utf8.DecodeRuneInString(s[b:])
		if classOf(r) != c {
			break
		}
		b += n
	}
	return SnapStop(s, a), NextStopAtOrAfter(s, b)
}

// ---------------------------------------------------------------- indentation

// leadingWS returns the length of the run of spaces and tabs s starts with.
func leadingWS(s string) int {
	return len(s) - len(strings.TrimLeft(s, " \t"))
}

// visualCol returns the column the first n bytes of s (ASCII indentation)
// reach, with tab stops every tab columns.
func visualCol(s string, n, tab int) int {
	c := 0
	for i := 0; i < n && i < len(s); i++ {
		if s[i] == '\t' {
			c += tab - c%tab
		} else {
			c++
		}
	}
	return c
}

// detectIndent returns the unit one level of indentation uses: "\t", or
// a run of spaces, from sample: pieces of the text, each starting at a
// line start (Editor.unit takes them spread through the file, so that one
// block, a docstring or a usage text, does not decide alone). Makefiles
// always use tabs (a recipe must start with one). Otherwise, tabs if more
// lines with text start with a tab than with two spaces or more; else the
// width is the most common step of 2 to 8 between the space indentation
// of a line and that of the line of text before it (as VS Code and
// Sublime; the smaller on a tie). With neither: tabs for Go and names
// without a dot, four spaces otherwise. One pass over plain bytes.
func detectIndent(sample []string, name string) string {
	base := name[strings.LastIndexAny(name, "/\\")+1:]
	if base == "Makefile" || base == "makefile" || base == "GNUmakefile" || strings.HasSuffix(base, ".mk") {
		return "\t"
	}
	tabs, spaces := 0, 0
	var steps [9]int
	for _, s := range sample {
		prev := -1 // the indentation of the line of text before; -1: none known
		for len(s) > 0 {
			l := s
			if i := strings.IndexByte(s, '\n'); i >= 0 {
				l, s = s[:i], s[i+1:]
			} else {
				s = ""
			}
			n := 0
			for n < len(l) && (l[n] == ' ' || l[n] == '\t') {
				n++
			}
			if n == len(l) || l[n] == '\r' {
				continue // no text: its blanks say nothing
			}
			if l[0] == '\t' {
				tabs++
			} else if n >= 2 {
				spaces++
			}
			if strings.IndexByte(l[:n], '\t') >= 0 {
				prev = -1 // a tab in it: no step of spaces from or to it
				continue
			}
			if d := max(n-prev, prev-n); prev >= 0 && d >= 2 && d <= 8 {
				steps[d]++
			}
			prev = n
		}
	}
	w := 0
	for d := 2; d <= 8; d++ {
		if steps[d] > steps[w] {
			w = d
		}
	}
	switch {
	case tabs > spaces:
		return "\t"
	case spaces > 0 && w > 0:
		return strings.Repeat(" ", w)
	case strings.HasSuffix(name, ".go") || !strings.Contains(base, "."):
		return "\t"
	}
	return "    "
}

// lineComments is the line comment marker by lower-case extension, or by
// whole name for files that have none of their own (edit.toggleComment).
// Languages outside it get no marker: block comments are not promised.
var lineComments = func() map[string]string {
	m := map[string]string{}
	for marker, keys := range map[string]string{
		"//": ".go .c .h .cc .cpp .cxx .hh .hpp .hxx .m .mm .js .mjs .cjs .jsx .ts .mts .cts .tsx " +
			".java .rs .swift .kt .kts .cs .scala .sc .proto .dart .zig .groovy .gradle .jsonc .scss .less",
		"#": ".sh .bash .zsh .fish .py .pyi .yaml .yml .toml .rb .pl .r .mk .cmake .tf .hcl .nix " +
			"Makefile makefile GNUmakefile Dockerfile Containerfile .gitignore .dockerignore .bashrc .zshrc .profile",
	} {
		for _, k := range strings.Fields(keys) {
			m[k] = marker
		}
	}
	return m
}()

// lineComment is the line comment marker of the file at path, or "".
func lineComment(path string) string {
	base := path[strings.LastIndexAny(path, `/\`)+1:]
	if m, ok := lineComments[base]; ok {
		return m
	}
	if i := strings.LastIndexByte(base, '.'); i > 0 {
		return lineComments[strings.ToLower(base[i:])]
	}
	return ""
}
