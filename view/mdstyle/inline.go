package mdstyle

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Style is what a byte is drawn as.
type Style uint8

const (
	Plain  Style = iota
	Marker       // markup: dimmed, never hidden (but dropped from a table's grid cells, view/mdtable.go)
	Code
	Link
	Strike
	html // raw HTML: plain, and no emphasis in it
)

// Face is the weight and slant a byte is drawn in.
type Face uint8

const (
	Bold Face = 1 << iota
	Italic
)

type delim struct {
	pos, n, orig int
	c            byte
	open, close  bool
}

type bracket struct {
	pos, bottom int
	image       bool
}

func isPunct(r rune) bool { return unicode.IsPunct(r) || unicode.IsSymbol(r) }

// around is the rune before s[i] and the one at s[j]; a line's edge counts
// as a blank.
func around(s string, i, j int) (rune, rune) {
	b, a := ' ', ' '
	if i > 0 {
		b, _ = utf8.DecodeLastRuneInString(s[:i])
	}
	if j < len(s) {
		a, _ = utf8.DecodeRuneInString(s[j:])
	}
	return b, a
}

// inline styles the content s of a paragraph, heading or cell: st and fc
// have one entry per byte of s.
//
// It is linear in s: no scan for a closer is made twice over the same
// bytes (open records the closers found missing to the end), and matched
// emphasis leaves the delimiter list.
func inline(s string, st []Style, fc []Face) {
	var ds []delim
	var bs []bracket
	dead := 0              // brackets bs[:dead] can no longer open a link (one was made after them)
	var ticks map[int]bool // backtick run lengths with no closing run to the end (lazy)
	var open [5]bool       // no "-->", no closing '"', '\'', ')' of a title, or ')' of a link, to the end
	var span [3][]int32    // emphasis: where bold, italic and struck text start (+1) and end (-1) (lazy)
	set := func(a, b int, v Style) {
		for k := a; k < b; k++ {
			st[k] = v
		}
	}
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '\\' && i+1 < len(s) && (s[i+1] == '\n' || s[i+1] < 0x80 && isPunct(rune(s[i+1]))):
			st[i] = Marker
			i += 2
			continue
		case c == '`':
			n := run(s[i:], '`')
			if ticks != nil && ticks[n] {
				i += n
				continue
			}
			e := i + n
			for e < len(s) {
				k := strings.IndexByte(s[e:], '`')
				if k < 0 {
					e = len(s)
					break
				}
				if m := run(s[e+k:], '`'); m == n {
					set(i, i+n, Marker)
					set(i+n, e+k, Code)
					set(e+k, e+k+n, Marker)
					i = e + k + n
					break
				} else {
					e += k + m
				}
			}
			if e >= len(s) {
				if ticks == nil {
					ticks = map[int]bool{}
				}
				i, ticks[n] = i+n, true
			}
			continue
		case c == '<':
			if e := strings.IndexAny(s[i+1:], "<> \n"); e > 0 && s[i+1+e] == '>' && (strings.Contains(s[i+1:i+1+e], ":") && isScheme(s[i+1:i+1+e]) || strings.Contains(s[i+1:i+1+e], "@")) {
				set(i, i+1, Marker)
				set(i+1, i+1+e, Link)
				set(i+1+e, i+2+e, Marker)
				i += e + 2
				continue
			}
			if e := rawTag(s[i:], &open[0]); e > 0 {
				set(i, i+e, html)
				i += e
				continue
			}
		case c == '[' || c == '!' && i+1 < len(s) && s[i+1] == '[':
			bs = append(bs, bracket{pos: i, bottom: len(ds), image: c == '!'})
			if c == '!' {
				i++
			}
		case c == ']' && len(bs) > 0:
			b := bs[len(bs)-1]
			bs = bs[:len(bs)-1]
			active := len(bs) >= dead
			dead = min(dead, len(bs))
			end := linkEnd(s, i, &open)
			if !active || end < 0 {
				break
			}
			ds = emphasis(ds, b.bottom, st, &span)
			op := b.pos
			if b.image {
				op++
			}
			set(b.pos, op+1, Marker)
			for k := op + 1; k < i; k++ {
				if st[k] == Plain {
					st[k] = Link
				}
			}
			set(i, end, Marker)
			if !b.image {
				dead = len(bs)
			}
			i = end
			continue
		case c == '*' || c == '_' || c == '~':
			n := run(s[i:], c)
			b, a := around(s, i, i+n)
			left := !unicode.IsSpace(a) && (!isPunct(a) || unicode.IsSpace(b) || isPunct(b))
			right := !unicode.IsSpace(b) && (!isPunct(b) || unicode.IsSpace(a) || isPunct(a))
			d := delim{pos: i, n: n, orig: n, c: c, open: left, close: right}
			if c == '_' {
				d.open, d.close = left && (!right || isPunct(b)), right && (!left || isPunct(a))
			}
			if c != '~' || n <= 2 {
				ds = append(ds, d)
			}
			i += n
			continue
		}
		i++
	}
	if len(ds) > 0 {
		emphasis(ds, 0, st, &span)
	}
	if span[0] == nil && span[1] == nil && span[2] == nil {
		return
	}
	var on [3]int32
	for k := range s {
		if span[0] != nil {
			on[0] += span[0][k]
			if on[0] > 0 {
				fc[k] |= Bold
			}
		}
		if span[1] != nil {
			on[1] += span[1][k]
			if on[1] > 0 {
				fc[k] |= Italic
			}
		}
		if span[2] != nil {
			on[2] += span[2][k]
			if on[2] > 0 && st[k] == Plain {
				st[k] = Strike
			}
		}
	}
}

func isScheme(s string) bool {
	k := strings.IndexByte(s, ':')
	if k < 2 || k > 32 || !unicode.IsLetter(rune(s[0])) {
		return false
	}
	for _, r := range s[:k] {
		if !(r < 0x80 && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == '+' || r == '.' || r == '-')) {
			return false
		}
	}
	return true
}

// rawTag is the length of an HTML tag or comment at the start of s, or 0.
// noEnd is set once no "-->" is left to the end, and then read.
func rawTag(s string, noEnd *bool) int {
	if strings.HasPrefix(s, "<!--") {
		if *noEnd {
			return 0
		}
		if e := strings.Index(s[4:], "-->"); e >= 0 {
			return e + 7
		}
		*noEnd = true
		return 0
	}
	k := 1
	if k < len(s) && s[k] == '/' {
		k++
	}
	if k >= len(s) || !(s[k] >= 'a' && s[k] <= 'z' || s[k] >= 'A' && s[k] <= 'Z') {
		return 0
	}
	q := byte(0)
	for j := k; j < len(s); j++ {
		switch {
		case q != 0:
			if s[j] == q {
				q = 0
			}
		case s[j] == '"' || s[j] == '\'':
			q = s[j]
		case s[j] == '<':
			return 0
		case s[j] == '>':
			return j + 1
		}
	}
	return 0
}

// maxParenDepth is the CommonMark 0.31.2 balanced parenthesis limit in link destinations.
const maxParenDepth = 32

// linkEnd is where the inline link whose text ends at the "]" at i ends,
// or -1: "(", a destination ("<...>", or no blanks and balanced parens), an
// optional title in quotes or parens, ")". Reference links are not styled:
// they show as plain text. noEnd[1..3]: no closer of a title in '"', '\”
// or ')' is left to the end; noEnd[4]: no ')' is left to the end.
func linkEnd(s string, i int, noEnd *[5]bool) int {
	if noEnd[4] || i+1 >= len(s) || s[i+1] != '(' {
		return -1
	}
	ws := func(k int) int {
		for k < len(s) && (s[k] == ' ' || s[k] == '\t' || s[k] == '\n') {
			k++
		}
		return k
	}
	k := ws(i + 2)
	if k < len(s) && s[k] == '<' {
		e := strings.IndexAny(s[k+1:], "<>\n")
		if e < 0 || s[k+1+e] != '>' {
			return -1
		}
		k += e + 2
	} else {
		sawClose := false
		for depth := 0; k < len(s) && s[k] > ' ' && (s[k] != ')' || depth > 0); k++ {
			switch s[k] {
			case '\\':
				k++
			case '(':
				depth++
				if depth > maxParenDepth {
					return -1
				}
			case ')':
				sawClose = true
				depth--
			}
		}
		if k >= len(s) {
			if !sawClose {
				noEnd[4] = true
			}
			return -1
		}
	}
	j := ws(k)
	if q := strings.IndexByte("\"'(", s[min(j, len(s)-1)]); j > k && j < len(s) && q >= 0 { // a title
		e := j + 1
		for e < len(s) && !noEnd[q+1] && s[e] != "\"')"[q] {
			if s[e] == '\\' {
				e++
			}
			e++
		}
		if e >= len(s) || noEnd[q+1] {
			noEnd[q+1] = true
			return -1
		}
		j = ws(e + 1)
	}
	if j < len(s) && s[j] == ')' {
		return j + 1
	}
	return -1
}

// emphasis matches the delimiters ds[bottom:] (CommonMark's "process
// emphasis") and adds what they enclose to span (+1 where a span starts,
// -1 where it ends; by Bold, Italic and strike). It returns ds[:bottom].
func emphasis(ds []delim, bottom int, st []Style, span *[3][]int32) []delim {
	n := len(ds) - bottom
	if n <= 0 {
		return ds[:bottom]
	}
	var floor [18]int // by closer char, whether it can open, length mod 3: openers below are no use
	for k := range floor {
		floor[k] = bottom
	}
	key := func(d delim) int {
		k := strings.IndexByte("*_~", d.c)*6 + d.orig%3
		if d.open {
			k += 3
		}
		return k
	}
	prev := make([]int, n) // prev[k-bottom] is the delimiter before ds[k] still in the list
	for k := range prev {
		prev[k] = bottom + k - 1
	}
	for k := bottom; k < len(ds); k++ {
		cl := &ds[k]
		for cl.close && cl.n > 0 {
			j := prev[k-bottom]
			for ; j >= floor[key(*cl)]; j = prev[j-bottom] {
				op := &ds[j]
				if op.c != cl.c || !op.open || op.n == 0 || op.c == '~' && op.n != cl.n {
					continue
				}
				if (op.close || cl.open) && (op.orig+cl.orig)%3 == 0 && (op.orig%3 != 0 || cl.orig%3 != 0) && op.c != '~' {
					continue
				}
				break
			}
			if j < floor[key(*cl)] {
				floor[key(*cl)] = k
				break
			}
			op := &ds[j]
			use, f := 1, 1
			switch {
			case cl.c == '~':
				use, f = cl.n, 2
			case op.n >= 2 && cl.n >= 2:
				use, f = 2, 0
			}
			a, b := op.pos+op.n, cl.pos
			for q := a - use; q < a; q++ {
				st[q] = Marker
			}
			for q := b; q < b+use; q++ {
				st[q] = Marker
			}
			if span[f] == nil {
				span[f] = make([]int32, len(st)+1)
			}
			span[f][a]++
			span[f][b]--
			op.n -= use
			cl.n -= use
			cl.pos += use
			prev[k-bottom] = j // the delimiters between leave the list
			if op.n == 0 {
				prev[k-bottom] = prev[j-bottom]
			}
		}
	}
	return ds[:bottom]
}
