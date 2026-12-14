package ui

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"strings"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/wire"
)

// The review text in pages, streamed (host round 5): the text is never made
// whole. A source gives it as groups of chunks (a group is a document row:
// the blank line before it and its lines, each with its newline); one pass
// over them finds where each page begins (cutPages, the cuts PageText
// would make of the whole text: as many whole lines as fit the room, a line
// longer than a page cut where nothing is split) and keeps only those
// places; a page is made from its place when it is asked for (pageText).
// What stays in memory is the input, a place per page and the last group
// made, whatever the size of the text. The text is the pane's text
// (reviewTextIn.build: docview's flatten, the claim spliced in) byte for
// byte, except that a binary side of an item is one line
// (reviewdoc.RowLinesShortBinary).

// textPos is a place in a source: chunk c of group g, at byte off.
type textPos struct{ g, c, off int }

// textSrc is a review text as groups of chunks.
type textSrc struct {
	whole  []string        // the chunks of a text not streamed from rows (no document, or no items), one group
	rows   []reviewdoc.Row // the document's rows
	claim  []string        // the claim's lines, in place of the first base row, or on top when there is none
	baseAt int             // the first base row's index; -1: none, the claim is group 0
}

// newTextSrc is the source of in's text. O(rows) without reading any row's
// text (it finds the first base row), except for a document of no items,
// whose text is small and made whole as the pane makes it.
func newTextSrc(in reviewTextIn) *textSrc {
	in = in.now()
	if in.git != nil {
		text, _ := gitText(in.git, nil)
		return &textSrc{whole: lineChunks(text)}
	}
	if in.doc == nil {
		return &textSrc{whole: lineChunks(in.fixed)}
	}
	if len(in.doc.Items) == 0 {
		out, _ := in.build(nil, false)
		return &textSrc{whole: lineChunks(out.text)}
	}
	s := &textSrc{rows: in.doc.Rows, claim: in.claim, baseAt: -1}
	for i, r := range s.rows {
		if _, ok := r.(*reviewdoc.BaseRow); ok {
			s.baseAt = i
			break
		}
	}
	return s
}

// lineChunks is text cut after each newline.
func lineChunks(text string) []string {
	var out []string
	for text != "" {
		i := strings.IndexByte(text, '\n') + 1
		if i == 0 {
			i = len(text)
		}
		out = append(out, text[:i])
		text = text[i:]
	}
	return out
}

func (s *textSrc) groups() int {
	switch {
	case s.rows == nil:
		return 1
	case s.baseAt < 0:
		return len(s.rows) + 1
	}
	return len(s.rows)
}

// group is group g's chunks, as spliceClaim lays out the flat text: the
// claim on top (and a blank line) when there is no base row; else row r is
// a blank line when r > 0, then its lines, the first base row's being the
// claim's and any other base row's none.
func (s *textSrc) group(g int) []string {
	if s.rows == nil {
		return s.whole
	}
	r := g
	if s.baseAt < 0 {
		if g == 0 {
			out := make([]string, 0, len(s.claim)+1)
			for _, l := range s.claim {
				out = append(out, l+"\n")
			}
			return append(out, "\n")
		}
		r = g - 1
	}
	var out []string
	if r > 0 {
		out = append(out, "\n")
	}
	row := s.rows[r]
	if _, ok := row.(*reviewdoc.BaseRow); ok {
		if r == s.baseAt {
			for _, l := range s.claim {
				out = append(out, l+"\n")
			}
		}
		return out
	}
	for _, l := range reviewdoc.RowLinesShortBinary(row) {
		out = append(out, l.Text+"\n")
	}
	return out
}

// jsonLen is what s takes JSON-encoded (wire.JSONCost), without quotes.
func jsonLen(s string) int {
	n := 0
	for i := 0; i < len(s); {
		c, w := wire.JSONCost(s, i)
		n, i = n+c, i+w
	}
	return n
}

// cutStopEvery is how many groups cutPages makes between two asks of stop.
const cutStopEvery = 64

// cutPages is where each page of src begins, for pages of at most room bytes
// JSON-encoded (wire.PageRoom), and the end last: the cuts wire.PageText
// makes of the whole text. One pass; it keeps one place per page. stop, if
// not nil, is asked every few groups; when it says true it ends (nil,
// false). The text's version (wire.TextVersion: its SHA-256) is hashed in
// the same pass.
func cutPages(src *textSrc, room int, stop func() bool) ([]textPos, string, bool) {
	cuts := []textPos{{}}
	cost := 0
	h := sha256.New()
	n := src.groups()
	for g := 0; g < n; g++ {
		if stop != nil && g%cutStopEvery == 0 && stop() {
			return nil, "", false
		}
		for c, s := range src.group(g) {
			_, _ = io.WriteString(h, s)
			off := 0
			for {
				if cc := jsonLen(s[off:]); cost+cc <= room {
					cost += cc
					break
				}
				if cost > 0 {
					// the page so far ends after a newline (every chunk
					// but a text's last ends with one): this chunk begins
					// the next page
					cuts = append(cuts, textPos{g, c, off})
					cost = 0
					continue
				}
				// the rest of this line alone is longer than a page
				i, k := off, 0
				for i < len(s) {
					c1, w := wire.JSONCost(s, i)
					if k+c1 > room {
						break
					}
					k, i = k+c1, i+w
				}
				off = wire.ClusterCut(s, off, i)
				cuts = append(cuts, textPos{g, c, off})
			}
		}
	}
	return append(cuts, textPos{g: n}), hex.EncodeToString(h.Sum(nil))[:wire.TextVersionLen], true
}

// pages is how many pages b's text has.
func (b *reviewTextBuild) pages() int { return len(b.cuts) - 1 }

// group is b's source's group g, the last one made kept for the next page.
func (b *reviewTextBuild) group(g int) []string {
	b.gmu.Lock()
	defer b.gmu.Unlock()
	if g != b.lastG {
		b.lastG, b.lastCs = g, b.src.group(g)
	}
	return b.lastCs
}

// pageText is page k (from 1) of b's text, made from its place. Any
// goroutine; O(the page and the groups it touches).
func (b *reviewTextBuild) pageText(k int) string {
	from, to := b.cuts[k-1], b.cuts[k]
	var sb strings.Builder
	n := b.src.groups()
	for g := from.g; g <= to.g && g < n; g++ {
		chunks := b.group(g)
		c0 := 0
		if g == from.g {
			c0 = from.c
		}
		for c := c0; c < len(chunks); c++ {
			s := chunks[c]
			a := 0
			if g == from.g && c == from.c {
				a = from.off
			}
			if g == to.g && c == to.c {
				sb.WriteString(s[a:to.off])
				return sb.String()
			}
			sb.WriteString(s[a:])
		}
	}
	return sb.String()
}
