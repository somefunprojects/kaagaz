package reviewdoc

import (
	"bytes"
	"slices"
	"strings"

	"github.com/somefunprojects/kaagaz/review/bytetext"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// Blanks: a change of spaces and tabs alone is an ordinary change, drawn
// as the file's own lines with those blanks made visible (tf-review-ws).
// The review text escapes a line's trailing blanks (\t, \x20) and names
// its ending (\r\n, \ (no newline)) so that the plain text shows them; a
// drawer that draws blanks visibly itself, as the pane does, may show
// such a line as the file's bytes (Line.Trail) where no ending changed
// (Part.EndsKept). A line's ending ("\n", "\r\n", or none at the end) is
// never a blank: it is taken off before every test here.

// lineSpan is one line of a side: [s, e) its content, [s, n) with its ending.
type lineSpan struct{ s, e, n int }

// splitLines cuts b at "\n"; a "\r" just before it belongs to the ending.
// A lone "\r" is content (it is never live: Line.Trail).
func splitLines(b []byte) []lineSpan {
	var out []lineSpan
	for s := 0; s < len(b); {
		i := bytes.IndexByte(b[s:], '\n')
		if i < 0 {
			out = append(out, lineSpan{s, len(b), len(b)})
			break
		}
		e := s + i
		if e > s && b[e-1] == '\r' {
			e--
		}
		out = append(out, lineSpan{s, e, s + i + 1})
		s += i + 1
	}
	return out
}

// BlankOnly reports whether a line hunk changes blanks alone: its old and
// new bytes are the same once every space, tab and line ending is taken
// out (an added line of only an indent, trailing spaces, tabs for spaces).
// A change of a line's ending alone is not one (its own reason).
func (p Part) BlankOnly() bool {
	return p.Lines && bytes.Equal(dropBlanks(p.Old), dropBlanks(p.New)) && p.EndsKept()
}

// dropBlanks is b's line contents without their spaces and tabs, joined.
func dropBlanks(b []byte) []byte {
	out := make([]byte, 0, len(b))
	for _, l := range splitLines(b) {
		out = appendSolid(out, b[l.s:l.e])
	}
	return out
}

func appendSolid(out, b []byte) []byte {
	for _, c := range b {
		if !isBlank(c) {
			out = append(out, c)
		}
	}
	return out
}

// EndsKept reports whether no line ending changes in a line hunk: every
// terminated line of both sides ends alike ("\n" throughout or "\r\n"
// throughout, no lone "\r"), and the last line of each side that has one
// is terminated on both or on neither. A one-sided part's endings are
// compared with the file around it by the drawer (the pane: SameEnding).
func (p Part) EndsKept() bool { return p.Lines && p.EndsCause() == ShownAsIs }

// EndsCause says, for a line hunk, which line ending changes: LoneCR,
// EndingsChanged (CR LF and LF mixed) or FinalNewline; ShownAsIs when
// EndsKept. It scans the bytes once and allocates nothing.
func (p Part) EndsCause() Cause {
	if loneCR(p.Old) || loneCR(p.New) {
		return LoneCR
	}
	kind := 0 // 1: "\n", 2: "\r\n"
	for _, side := range [][]byte{p.Old, p.New} {
		for i := 0; ; i++ {
			j := bytes.IndexByte(side[i:], '\n')
			if j < 0 {
				break // the last line, unterminated
			}
			i += j
			k := 1
			if i > 0 && side[i-1] == '\r' {
				k = 2
			}
			if kind != 0 && k != kind {
				return EndingsChanged
			}
			kind = k
		}
	}
	if len(p.Old) > 0 && len(p.New) > 0 && (p.Old[len(p.Old)-1] == '\n') != (p.New[len(p.New)-1] == '\n') {
		return FinalNewline
	}
	return ShownAsIs
}

// loneCR reports whether b holds a "\r" that does not end a line: each side
// is looked at alone, so an old side ending "\r" and a new side starting
// "\n" never pair into a "\r\n" (zz_neon_endskept).
func loneCR(b []byte) bool {
	for i := 0; ; i++ {
		j := bytes.IndexByte(b[i:], '\r')
		if j < 0 {
			return false
		}
		if i += j; i+1 >= len(b) || b[i+1] != '\n' {
			return true
		}
	}
}

// Ending is the terminator of the lines of b: "\r\n", "\n", or "" for none
// terminated.
func Ending(b []byte) string {
	i := bytes.IndexByte(b, '\n') // the first line's: splitLines' first line with a terminator
	switch {
	case i < 0:
		return ""
	case i > 0 && b[i-1] == '\r':
		return "\r\n"
	}
	return "\n"
}

// isBlank is a space or a tab.
func isBlank(c byte) bool { return c == ' ' || c == '\t' }

// TrailStart is where the trailing run of spaces and tabs of a line (no
// terminator) begins: len(line) when it has none, 0 when it is all blanks.
func TrailStart(line []byte) int {
	i := len(line)
	for i > 0 && isBlank(line[i-1]) {
		i--
	}
	return i
}

// TrailBlanks is the trailing run of spaces and tabs of every line of b
// (its ending taken off), as byte ranges of b.
func TrailBlanks(b []byte) [][2]int {
	var out [][2]int
	for _, l := range splitLines(b) {
		if ts := TrailStart(b[l.s:l.e]); l.s+ts < l.e {
			out = append(out, [2]int{l.s + ts, l.e})
		}
	}
	return out
}

// maxPairs bounds the lines of a part compared pairwise (old × new).
const maxPairs = 1 << 18

// ShownBlanks is what a drawer draws visibly of the blanks of a line hunk
// whose sides are old and new, as byte ranges of each holding spaces and
// tabs only, sorted, not overlapping:
//   - every line's trailing run;
//   - in a part that changes blanks alone, each run of blanks that differs
//     between the sides (between two of its other bytes, or before the
//     first, after the last), wherever lines split or join;
//   - otherwise, of each old line paired with a new line of the same
//     content once blanks are taken out (in order: their longest common
//     run), the runs of blanks that differ between the two.
//
// Blanks the change did not touch are drawn as they always are. A drawer
// calls it with the text it shows (the buffer's, unsaved edits and all),
// so the marks follow the text and not the path that reached it.
func ShownBlanks(old, new []byte) (o, n [][2]int) {
	o, n = TrailBlanks(old), TrailBlanks(new)
	if bytes.Equal(dropBlanks(old), dropBlanks(new)) {
		o, n = gaps(o, n, old, new, splitLines(old), splitLines(new))
		return mergeRanges(o), mergeRanges(n)
	}
	ol, nl := splitLines(old), splitLines(new)
	if len(ol)*len(nl) <= maxPairs {
		for _, pr := range pairLines(old, new, ol, nl) {
			a, b := ol[pr[0]], nl[pr[1]]
			if !bytes.Equal(old[a.s:a.e], new[b.s:b.e]) {
				o, n = gaps(o, n, old, new, []lineSpan{a}, []lineSpan{b})
			}
		}
	}
	return mergeRanges(o), mergeRanges(n)
}

// ShownBlanks of a part: of its own two sides.
func (p Part) ShownBlanks() (old, new [][2]int) {
	if !p.Lines {
		return nil, nil
	}
	return ShownBlanks(p.Old, p.New)
}

// gaps appends the blank runs that differ between the lines ol of old and
// nl of new, whose contents hold the same other bytes in order: the text
// between two such bytes, line endings taken off, compared side by side.
func gaps(o, n [][2]int, old, new []byte, ol, nl []lineSpan) ([][2]int, [][2]int) {
	ob, oi := solidRuns(old, ol)
	nb, ni := solidRuns(new, nl)
	for k := range len(ob) {
		if k >= len(nb) {
			break
		}
		if !bytes.Equal(ob[k], nb[k]) {
			o = append(o, oi[k]...)
			n = append(n, ni[k]...)
		}
	}
	return o, n
}

// solidRuns cuts the contents of lines ls of b at each byte that is no
// blank: per gap (before the first such byte, between two, after the
// last), its blanks with each line's ending replaced by "\n" (to compare)
// and the blank runs it holds (ranges of b).
func solidRuns(b []byte, ls []lineSpan) (gap [][]byte, runs [][][2]int) {
	gap, runs = [][]byte{nil}, [][][2]int{nil}
	for li, l := range ls {
		if li > 0 {
			gap[len(gap)-1] = append(gap[len(gap)-1], '\n')
		}
		for i := l.s; i < l.e; {
			if !isBlank(b[i]) {
				gap, runs = append(gap, nil), append(runs, nil)
				i++
				continue
			}
			j := i
			for j < l.e && isBlank(b[j]) {
				j++
			}
			gap[len(gap)-1] = append(gap[len(gap)-1], b[i:j]...)
			runs[len(runs)-1] = append(runs[len(runs)-1], [2]int{i, j})
			i = j
		}
	}
	return gap, runs
}

// pairLines pairs lines of old and new whose contents, blanks taken out,
// are the same and not empty: a longest common subsequence, in order.
func pairLines(old, new []byte, ol, nl []lineSpan) [][2]int {
	key := func(b []byte, l lineSpan) string { return string(appendSolid(nil, b[l.s:l.e])) }
	ok, nk := make([]string, len(ol)), make([]string, len(nl))
	for i, l := range ol {
		ok[i] = key(old, l)
	}
	for j, l := range nl {
		nk[j] = key(new, l)
	}
	// lcs[i][j]: of ok[i:] and nk[j:]
	w := len(nk) + 1
	lcs := make([]int32, (len(ok)+1)*w)
	for i := len(ok) - 1; i >= 0; i-- {
		for j := len(nk) - 1; j >= 0; j-- {
			switch {
			case ok[i] == nk[j] && ok[i] != "":
				lcs[i*w+j] = lcs[(i+1)*w+j+1] + 1
			default:
				lcs[i*w+j] = max(lcs[(i+1)*w+j], lcs[i*w+j+1])
			}
		}
	}
	var out [][2]int
	for i, j := 0, 0; i < len(ok) && j < len(nk); {
		switch {
		case ok[i] == nk[j] && ok[i] != "" && lcs[i*w+j] == lcs[(i+1)*w+j+1]+1:
			out = append(out, [2]int{i, j})
			i, j = i+1, j+1
		case lcs[(i+1)*w+j] >= lcs[i*w+j+1]:
			i++
		default:
			j++
		}
	}
	return out
}

func mergeRanges(rs [][2]int) [][2]int {
	slices.SortFunc(rs, func(a, b [2]int) int { return a[0] - b[0] })
	var out [][2]int
	for _, r := range rs {
		if n := len(out); n > 0 && r[0] <= out[n-1][1] {
			out[n-1][1] = max(out[n-1][1], r[1])
			continue
		}
		out = append(out, r)
	}
	return out
}

// blankOnlyItem reports whether every excerpt of an item is a hunk (no
// mode, rename or other fact) whose every part changes blanks alone.
func blankOnlyItem(ex []Excerpt) bool {
	n := 0
	for _, e := range ex {
		if e.Kind != changeset.KindHunk || e.OldMode != e.NewMode {
			return false
		}
		for _, pt := range e.Parts {
			if !pt.BlankOnly() {
				return false
			}
			n++
		}
	}
	return n > 0
}

// The marks of a line's ending in a pane's copy (CopyLine): drawn after
// the line, quiet, never the review text's escapes. A line with none ends
// in "\n", or has no ending at all where its part says so (CopyPlace).
const (
	EndCRLF = "␍␊"
	EndCR   = "␍"
)

// CopyLine is line l of a part's side (side: its Old or New) as a pane's
// read-only copy draws it: its sign, its content with every blank as the
// file's byte (marks is ShownBlanks of the side: they are drawn visibly
// there) and every other character as the review text escapes it, then
// EndCRLF or EndCR. blanks is the ranges of the returned text to draw
// visibly. A hex line is its text.
func CopyLine(l Line, side []byte, marks [][2]int) (text string, blanks [][2]int) {
	if l.Hex || l.Kind != LineOld && l.Kind != LineNew || l.Off < 0 || l.Off+l.Len > len(side) {
		return l.Text, nil
	}
	line := side[l.Off : l.Off+l.Len]
	body := bytetext.TrimEOL(line)
	ts := TrailStart(body)
	head := encode(body[:ts], false)
	head = strings.NewReplacer(EndCR, `\u{240D}`, "␊", `\u{240A}`).Replace(head)
	sign := "-"
	if l.Kind == LineNew {
		sign = "+"
	}
	text = sign + head + string(body[ts:])
	switch bytetext.LineEOL(line) {
	case bytetext.CRLF:
		text += EndCRLF
	case bytetext.CR:
		text += EndCR
	}
	plain := head == string(body[:ts])
	col := func(x int) int { // a byte of body as a byte of text
		if plain {
			return len(sign) + x
		}
		return len(sign) + len(head) + x - ts
	}
	for _, m := range marks {
		a, z := max(m[0]-l.Off, 0), min(m[1]-l.Off, len(body))
		if !plain { // past an escape, the trailing run alone keeps its bytes
			a = max(a, ts)
		}
		if a < z {
			blanks = append(blanks, [2]int{col(a), col(z)})
		}
	}
	return text, blanks
}

// CopyPlace is a part's place in a pane's copy, in plain words: PartPlace,
// and which of its sides ends without a newline, if any. A side of whole
// content counts when it is drawn as lines (valid UTF-8; not a hex dump).
func CopyPlace(pt Part) string {
	s := PartPlace(pt)
	no := func(b []byte) bool { return len(b) > 0 && b[len(b)-1] != '\n' && (pt.Lines || showAsText(b)) }
	switch {
	case no(pt.Old) && no(pt.New):
		s += ", no newline at the end before or after"
	case no(pt.Old):
		s += NoNewlineOld
	case no(pt.New):
		s += NoNewlineNew
	}
	return s
}

// The words CopyPlace adds for one side without a final newline.
const (
	NoNewlineOld = ", no newline at the end before"
	NoNewlineNew = ", no newline at the end now"
)
