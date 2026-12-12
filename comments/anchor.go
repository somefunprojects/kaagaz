package comments

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/text/rope"
)

const (
	contextBytes  = 200 // prefix and suffix kept on either side of a quote
	headBytes     = 256 // head kept in a Fingerprint
	maxCandidates = 64  // occurrences collected before giving up as ambiguous

	defaultMaxQuote = 64 << 10 // Options.MaxQuote when not set
)

func hashString(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func hashRope(r rope.Rope, start, end int) string {
	h := sha256.New()
	for chunk := range r.Chunks(start, end) {
		h.Write([]byte(chunk))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// cutHead returns the longest prefix of s of at most n bytes that ends on a
// rune boundary.
func cutHead(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// cutTail returns the longest suffix of s of at most n bytes that starts on
// a rune boundary.
func cutTail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	i := len(s) - n
	for i < len(s) && !utf8.RuneStart(s[i]) {
		i++
	}
	return s[i:]
}

// cutQuote splits a long text into a head and a tail of about max/2 bytes
// each; a text of at most max bytes is returned whole.
func cutQuote(s string, max int) (head, tail string) {
	if len(s) <= max {
		return s, ""
	}
	return cutHead(s, max/2), cutTail(s, max/2)
}

func fingerprintOf(s string) *Fingerprint {
	return &Fingerprint{Len: len(s), Hash: hashString(s), Head: cutHead(s, headBytes)}
}

// linesOf returns the 1-based lines of [start, end) in text. A range ending
// just after a line break does not include the next line.
func linesOf(text rope.Rope, start, end int) Lines {
	first := text.OffsetToPoint(start).Line + 1
	last := first
	if end > start {
		p := text.OffsetToPoint(end)
		last = p.Line + 1
		if p.Col == 0 {
			last = p.Line
		}
		if last < first {
			last = first
		}
	}
	return Lines{First: first, Last: last}
}

// MakeAnchor describes [start, end) of text as the package stamps a
// comment's anchor: the quote (cut into head and tail if longer than
// maxQuote bytes; maxQuote <= 0 means the Book's default, 64 KiB), up to
// 200 bytes of Prefix and Suffix around it, and its 1-based lines. Hand
// the result to Place to find the same text again in a later text. Like
// Book.Add, it returns ErrRange unless 0 <= start <= end <= text.Len() and
// both ends fall between characters (not inside a rune, nor between \r
// and \n).
func MakeAnchor(text rope.Rope, start, end, maxQuote int) (Anchor, error) {
	if start < 0 || start > end || end > text.Len() ||
		text.ClipOffset(start, rope.Left) != start || text.ClipOffset(end, rope.Left) != end {
		return Anchor{}, ErrRange
	}
	if maxQuote <= 0 {
		maxQuote = defaultMaxQuote
	}
	return makeAnchor(text, start, end, maxQuote), nil
}

// makeAnchor describes [start, end) of text.
func makeAnchor(text rope.Rope, start, end, maxQuote int) Anchor {
	quote := text.Slice(start, end).String()
	head, tail := cutQuote(quote, maxQuote)
	ps := max(0, start-contextBytes)
	se := min(text.Len(), end+contextBytes)
	return Anchor{
		Quote:     head,
		QuoteTail: tail,
		QuoteLen:  len(quote),
		QuoteHash: hashString(quote),
		Prefix:    cutTail(text.Slice(text.ClipOffset(ps, rope.Right), start).String(), contextBytes),
		Suffix:    cutHead(text.Slice(end, text.ClipOffset(se, rope.Left)).String(), contextBytes),
		Lines:     linesOf(text, start, end),
	}
}

// holdsQuote reports whether [start, end) of text is exactly a's quote.
func holdsQuote(text rope.Rope, start, end int, a Anchor) bool {
	if end-start != a.QuoteLen {
		return false
	}
	if a.Truncated() {
		return hashRope(text, start, end) == a.QuoteHash
	}
	rest := a.Quote
	for chunk := range text.Chunks(start, end) {
		if !strings.HasPrefix(rest, chunk) {
			return false
		}
		rest = rest[len(chunk):]
	}
	return rest == ""
}

// findAll returns the offsets in text of every exact occurrence of the text
// with the given head, length and hash, overlapping ones included. It stops
// after maxCandidates+1 of them.
func findAll(text, head string, length int, hash string) []int {
	if head == "" || length < len(head) {
		return nil
	}
	var out []int
	for from := 0; from <= len(text)-length; {
		i := strings.Index(text[from:], head)
		if i < 0 {
			break
		}
		p := from + i
		if p+length > len(text) {
			break
		}
		if len(head) == length || hashString(text[p:p+length]) == hash {
			out = append(out, p)
			if len(out) > maxCandidates {
				break
			}
		}
		from = p + 1
	}
	return out
}

// placement is where Attach puts a comment, or why it does not.
type placement struct {
	ok         bool
	start, end int
	reason     OrphanReason
	candidates []Range
}

// beside reports whether [s, e) has a side of what stood around the quote:
// a whole stored side (contextBytes), or a short one (the file's edge was
// near) that still runs to the file's edge. A few bytes such as "\n}\n" are
// no evidence: every function ends alike (R84, never wrong).
func beside(text string, s, e int, a Anchor) bool {
	full := func(side string) bool { return len(side) > contextBytes-utf8.UTFMax }
	return full(a.Prefix) && strings.HasSuffix(text[:s], a.Prefix) || text[:s] == a.Prefix ||
		full(a.Suffix) && strings.HasPrefix(text[e:], a.Suffix) || text[e:] == a.Suffix
}

func onBoundary(text string, off int) bool {
	return off == len(text) || utf8.RuneStart(text[off])
}

// Place finds anchor a in text by the rule comments are re-anchored with
// (package documentation, promise 4; DECISIONS 4), so a caller holding an
// anchor from MakeAnchor can rebind it to new text. saved, if not nil, is
// a last known position: if its FileHash is the SHA-256 of text (Place
// hashes text itself, so a stale or missing hash is never trusted) its
// offsets are taken as they are, and if it is Orphaned the anchor stays
// orphaned (ReasonTextDeleted). ok is false when the quote is not found or
// is ambiguous (several exact occurrences that Prefix and Suffix do not
// single out); reason then says which. No fuzzy matching: the text at the
// returned range is exactly the quote, saved.Cur's text, or the saved
// range of the very text saved was made in.
func Place(text string, a Anchor, saved *SavedPos) (start, end int, reason OrphanReason, ok bool) {
	var hash string
	if saved != nil && !saved.Orphaned {
		hash = hashString(text) // never "", so an empty FileHash never matches
	}
	pl := placeAnchor(text, hash, a, saved)
	return pl.start, pl.end, pl.reason, pl.ok
}

// PlaceLines is Place for an anchor whose quote is whole lines (an
// excerpt's span: MakeAnchor from a line start to the next line start or
// the end): an occurrence counts only if it starts at a line start and
// ends at a line end (after its own final newline, or before a newline,
// a CRLF or the end of text when the quote has none: the buffer keeps CRLF
// raw). A quote found only inside a
// longer line ("x = 1" in "max = 1") is not found; one whole-line
// occurrence among substring hits is unique. Prefix and Suffix choose
// between several whole-line occurrences, as in Place. No saved position.
func PlaceLines(text string, a Anchor) (start, end int, reason OrphanReason, ok bool) {
	if a.QuoteLen == 0 || a.Quote == "" || a.QuoteLen < len(a.Quote) {
		return 0, 0, ReasonQuoteNotFound, false
	}
	n := a.QuoteLen
	var found []int
	for from := 0; from <= len(text)-n; {
		i := strings.Index(text[from:], a.Quote)
		if i < 0 {
			break
		}
		p := from + i
		from = p + 1
		if p+n > len(text) {
			break
		}
		if !(p == 0 || text[p-1] == '\n') {
			continue
		}
		if e := p + n; !(text[e-1] == '\n' || strings.HasPrefix(text[e:], "\n") || strings.HasPrefix(text[e:], "\r\n") || e == len(text)) {
			continue
		}
		if len(a.Quote) != n && hashString(text[p:p+n]) != a.QuoteHash {
			continue
		}
		found = append(found, p)
		if len(found) > maxCandidates {
			break
		}
	}
	if len(found) > 1 && len(found) <= maxCandidates {
		var ctx []int
		for _, p := range found {
			if strings.HasSuffix(text[:p], a.Prefix) && strings.HasPrefix(text[p+n:], a.Suffix) {
				ctx = append(ctx, p)
			}
		}
		if len(ctx) == 1 {
			found = ctx
		}
	}
	switch len(found) {
	case 0:
		return 0, 0, ReasonQuoteNotFound, false
	case 1:
		return found[0], found[0] + n, ReasonNone, true
	}
	return 0, 0, ReasonQuoteAmbiguous, false
}

// place decides where c is in text, by the rules promised in the package
// documentation (4). It never returns a position whose text was not checked
// exactly, except the checkpoint's own offsets in the checkpoint's own text.
func place(text, textHash string, c *Comment) placement {
	return placeAnchor(text, textHash, c.Anchor, c.Saved)
}

func placeAnchor(text, textHash string, a Anchor, saved *SavedPos) placement {
	if s := saved; s != nil {
		if s.Orphaned {
			return placement{reason: ReasonTextDeleted}
		}
		if s.FileHash == textHash && 0 <= s.Start && s.Start <= s.End && s.End <= len(text) &&
			onBoundary(text, s.Start) && onBoundary(text, s.End) {
			return placement{ok: true, start: s.Start, end: s.End}
		}
	}
	var found []int
	length := a.QuoteLen
	if a.QuoteLen == 0 {
		// A point: it sits between its prefix and its suffix.
		needle := a.Prefix + a.Suffix
		switch {
		case needle == "" && text == "":
			return placement{ok: true}
		case needle == "":
			return placement{reason: ReasonQuoteNotFound}
		}
		for _, p := range findAll(text, needle, len(needle), "") {
			found = append(found, p+len(a.Prefix))
		}
	} else {
		found = findAll(text, a.Quote, a.QuoteLen, a.QuoteHash)
		if len(found) > 1 && len(found) <= maxCandidates {
			var ctx []int
			for _, p := range found {
				if strings.HasSuffix(text[:p], a.Prefix) && strings.HasPrefix(text[p+length:], a.Suffix) {
					ctx = append(ctx, p)
				}
			}
			if len(ctx) == 1 {
				found = ctx
			}
		}
	}
	switch {
	case len(found) == 1:
		return placement{ok: true, start: found[0], end: found[0] + length}
	case len(found) > 1:
		pl := placement{reason: ReasonQuoteAmbiguous}
		for _, p := range found {
			pl.candidates = append(pl.candidates, Range{p, p + length})
		}
		return pl
	}
	if s := saved; s != nil && s.Cur != nil && s.Cur.Len > 0 {
		if at := findAll(text, s.Cur.Head, s.Cur.Len, s.Cur.Hash); len(at) == 1 {
			return placement{ok: true, start: at[0], end: at[0] + s.Cur.Len}
		}
	}
	return placement{reason: ReasonQuoteNotFound}
}
