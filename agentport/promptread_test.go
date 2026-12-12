package agentport_test

// readPrompt reads a rendered prompt back, using only the text: it is the
// format of DECISIONS 10 and 13 written as a parser, so that the fidelity
// tests can show that nothing an agent needs is ambiguous.

import (
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
)

type readBlock struct {
	Head, Tail string
	Len        int // bytes of the whole text
	Cut        bool
}

// Text is the whole text, if it was not cut.
func (b readBlock) Text() string { return b.Head }

type readComment struct {
	ID, File, Status       string
	Lines, WasLines        string
	Attrs                  map[string]string
	Point                  bool
	Quote                  readBlock
	Now                    *readBlock
	NowLines               string
	Notes                  []string
	Body                   string
	Lost, NotChecked, Gone bool
	// Removed: the comment is on removed lines (side="removed"), and the
	// note saying so stood before its quote.
	Removed bool
}

type readReview struct {
	ID, Note  string
	Count     int
	Comments  []readComment
	AnswerIDs []string
	EditDiff  *readBlock
	Root      string
	// Edited: the compact form's note that the human edited files too
	// (DECISIONS 16; it carries no diff).
	Edited bool
}

var (
	attrRE            = regexp.MustCompile(`([a-z_]+)="([^"]*)"`)
	fenceOpen         = regexp.MustCompile("^(`{3,})([A-Za-z0-9_+-]*)$")
	cutRE             = regexp.MustCompile(`^\[(\d+) bytes not shown\]$`)
	unOwnTags         = regexp.MustCompile(`(?i)<\\(\\*/?)(ask|comment|review|thread|now|code_as_commented|my_edits_since_last_turn|how_to_answer)\b`)
	rootRE            = regexp.MustCompile(`(?s)^Paths are relative to (.*)\.$`)
	markNoEOL         = "[no line break at the end]"
	markCRLF          = "[line breaks in the file are CR LF; shown here as plain line breaks]"
	markGo            = "[written as Go string literals, one per line, to be joined: it holds characters not shown as is]"
	markBase          = "[on lines the change removed: quote and lines are of the file as in the base named above]"
	markBaseUnchecked = "[the base was not open in the editor; position not checked]"
	markBaseNow       = "[on removed lines: quote and was_lines are of base_id; lines are of now_base_id]"
	markBaseLostRE    = regexp.MustCompile(`^\[not found \((text-deleted|quote-not-found|quote-ambiguous|unknown)\) in the base the review shows now; quote and was_lines are of base_id\]$`)
	markLostRE        = regexp.MustCompile(`^\[anchor lost \((text-deleted|quote-not-found|quote-ambiguous|unknown)\): find the code by the quote if it is still relevant\]$`)
)

// unattr reads an attribute value as HTML does (Go's html package, the
// standard reader): no rule of the renderer's own (DECISIONS 15).
func unattr(s string) string { return html.UnescapeString(s) }

// attrs reads a tag's attributes. A name_go attribute gives name's exact
// bytes as the inside of a Go string literal, and wins over name.
func attrs(line string) map[string]string {
	m := map[string]string{}
	var exact [][2]string
	for _, a := range attrRE.FindAllStringSubmatch(line, -1) {
		if base, ok := strings.CutSuffix(a[1], "_go"); ok {
			exact = append(exact, [2]string{base, a[2]})
			continue
		}
		m[a[1]] = unattr(a[2])
	}
	for _, e := range exact {
		v, err := strconv.Unquote(`"` + unattr(e[1]) + `"`)
		if err != nil {
			v = "unreadable _go attribute: " + err.Error()
		}
		m[e[0]] = v
	}
	return m
}

// codeSpanText reads a CommonMark code span that is the whole of s: the
// backtick runs at both ends, and one space inside each end if both have
// one and the content is not all spaces.
func codeSpanText(s string) (string, bool) {
	n := len(s) - len(strings.TrimLeft(s, "`"))
	if n == 0 || len(s) < 2*n || !strings.HasSuffix(s, s[:n]) {
		return "", false
	}
	c := s[n : len(s)-n]
	if len(c) >= 2 && c[0] == ' ' && c[len(c)-1] == ' ' && strings.Trim(c, " ") != "" {
		c = c[1 : len(c)-1]
	}
	return c, true
}

// readRoot reads the root from the preamble's sentence after "Paths are
// relative to ": a code span, or a Go string literal in one.
func readRoot(s string) string {
	if lit, ok := strings.CutPrefix(s, "the directory written as this Go string literal: "); ok {
		c, _ := codeSpanText(lit)
		v, err := strconv.Unquote(c)
		if err != nil {
			return "unreadable root: " + err.Error()
		}
		return v
	}
	c, _ := codeSpanText(s)
	return c
}

func untag(s string) string { return unOwnTags.ReplaceAllString(s, "<$1$2") }

type lineReader struct {
	lines []string
	i     int
}

func (r *lineReader) more() bool   { return r.i < len(r.lines) }
func (r *lineReader) peek() string { return r.lines[r.i] }
func (r *lineReader) next() string { r.i++; return r.lines[r.i-1] }

func (r *lineReader) expect(want string) error {
	if !r.more() || r.peek() != want {
		got := "end of text"
		if r.more() {
			got = strconv.Quote(r.peek())
		}
		return fmt.Errorf("line %d: want %q, got %s", r.i+1, want, got)
	}
	r.i++
	return nil
}

// fence reads one fenced block and the no-line-break marker after it, and
// returns its text as written (before the form is undone).
func (r *lineReader) fence() (string, error) {
	if !r.more() {
		return "", fmt.Errorf("line %d: want a fence, got end of text", r.i+1)
	}
	m := fenceOpen.FindStringSubmatch(r.next())
	if m == nil {
		return "", fmt.Errorf("line %d: want a fence, got %q", r.i, r.lines[r.i-1])
	}
	var body []string
	for {
		if !r.more() {
			return "", fmt.Errorf("fence %q not closed", m[1])
		}
		l := r.next()
		if l == m[1] {
			break
		}
		body = append(body, l)
	}
	text := strings.Join(body, "\n") + "\n"
	if r.more() && r.peek() == markNoEOL {
		r.i++
		text = strings.TrimSuffix(text, "\n")
	}
	return text, nil
}

func unGo(s string) (string, error) {
	var b strings.Builder
	for _, l := range strings.Split(strings.TrimSuffix(s, "\n"), "\n") {
		if l == "" {
			continue
		}
		u, err := strconv.Unquote(l)
		if err != nil {
			return "", fmt.Errorf("go literal %q: %v", l, err)
		}
		b.WriteString(u)
	}
	return b.String(), nil
}

// block reads a value written by the renderer's block: an optional form
// marker, a fence, and for a cut text a count line and a second fence.
func (r *lineReader) block() (readBlock, error) {
	var b readBlock
	undo := func(s string) (string, error) { return untag(s), nil }
	switch {
	case r.more() && r.peek() == markCRLF:
		r.i++
		undo = func(s string) (string, error) { return strings.ReplaceAll(untag(s), "\n", "\r\n"), nil }
	case r.more() && r.peek() == markGo:
		r.i++
		undo = unGo
	}
	raw, err := r.fence()
	if err != nil {
		return b, err
	}
	if b.Head, err = undo(raw); err != nil {
		return b, err
	}
	b.Len = len(b.Head)
	if r.more() {
		if m := cutRE.FindStringSubmatch(r.peek()); m != nil {
			r.i++
			n, _ := strconv.Atoi(m[1])
			raw, err := r.fence()
			if err != nil {
				return b, err
			}
			if b.Tail, err = undo(raw); err != nil {
				return b, err
			}
			b.Cut = true
			b.Len = len(b.Head) + n + len(b.Tail)
		}
	}
	return b, nil
}

// readPrompt parses text as Render writes it. It fails on anything it does
// not expect, so a format change that the parser does not know is caught.
func readPrompt(text string) (readReview, error) {
	var rv readReview
	r := &lineReader{lines: strings.Split(strings.TrimSuffix(text, "\n"), "\n")}
	// Preamble: up to the blank line before <review.
	var pre []string
	for r.more() && r.peek() != "" {
		pre = append(pre, r.next())
	}
	joined := strings.Join(pre, " ")
	for _, sentence := range []string{"Paths are relative to "} {
		i := strings.Index(joined, sentence)
		if i < 0 {
			return rv, fmt.Errorf("preamble has no %q", sentence)
		}
		rest := joined[i:]
		if j := strings.Index(rest, " Line numbers are"); j >= 0 {
			rest = rest[:j]
		}
		if m := rootRE.FindStringSubmatch(rest); m != nil {
			rv.Root = readRoot(m[1])
		}
	}
	if err := r.expect(""); err != nil {
		return rv, err
	}
	if !r.more() || !strings.HasPrefix(r.peek(), "<review ") {
		return rv, fmt.Errorf("line %d: no <review>", r.i+1)
	}
	a := attrs(r.next())
	rv.ID, rv.Note = a["id"], a["note"]
	rv.Count, _ = strconv.Atoi(a["comments"])
	for {
		if err := r.expect(""); err != nil {
			return rv, err
		}
		if !r.more() || !strings.HasPrefix(r.peek(), "<comment ") {
			break
		}
		c, err := r.comment()
		if err != nil {
			return rv, err
		}
		rv.Comments = append(rv.Comments, c)
	}
	if r.more() && r.peek() == "<my_edits_since_last_turn>" {
		r.i++
		b, err := r.block()
		if err != nil {
			return rv, err
		}
		rv.EditDiff = &b
		if err := r.expect("</my_edits_since_last_turn>"); err != nil {
			return rv, err
		}
		if err := r.expect(""); err != nil {
			return rv, err
		}
	}
	if err := r.expect("<how_to_answer>"); err != nil {
		return rv, err
	}
	var how []string
	for r.more() && r.peek() != "</how_to_answer>" {
		how = append(how, r.next())
	}
	all := strings.Join(how, " ")
	i := strings.Index(all, "The comment ids are: ")
	if i < 0 {
		return rv, fmt.Errorf("how_to_answer lists no ids")
	}
	list, _, _ := strings.Cut(all[i+len("The comment ids are: "):], ".")
	for _, id := range strings.Split(list, ", ") {
		rv.AnswerIDs = append(rv.AnswerIDs, id)
	}
	if err := r.expect("</how_to_answer>"); err != nil {
		return rv, err
	}
	if err := r.expect("</review>"); err != nil {
		return rv, err
	}
	if r.more() {
		return rv, fmt.Errorf("line %d: text after </review>", r.i+1)
	}
	return rv, nil
}

func (r *lineReader) comment() (readComment, error) {
	c := readComment{Attrs: attrs(r.next())}
	c.ID, c.File, c.Status = c.Attrs["id"], c.Attrs["file"], c.Attrs["status"]
	c.Lines, c.WasLines = c.Attrs["lines"], c.Attrs["was_lines"]
	if c.Attrs["side"] == "removed" {
		mark := markBase
		if _, other := c.Attrs["now_base_id"]; other {
			mark = markBaseNow
		}
		if err := r.expect(mark); err != nil {
			return c, err
		}
		c.Removed = true
	}
	switch {
	case r.more() && r.peek() == `<code_as_commented point="true"/>`:
		r.i++
		c.Point = true
	default:
		if err := r.expect("<code_as_commented>"); err != nil {
			return c, err
		}
		b, err := r.block()
		if err != nil {
			return c, err
		}
		c.Quote = b
		if err := r.expect("</code_as_commented>"); err != nil {
			return c, err
		}
	}
	if r.more() && strings.HasPrefix(r.peek(), "<now ") {
		c.NowLines = attrs(r.next())["lines"]
		b, err := r.block()
		if err != nil {
			return c, err
		}
		c.Now = &b
		if err := r.expect("</now>"); err != nil {
			return c, err
		}
	}
	switch {
	case !r.more():
	case !c.Removed && markLostRE.MatchString(r.peek()), c.Removed && markBaseLostRE.MatchString(r.peek()):
		r.i++
		c.Lost = true
	case r.peek() == "[file was not open in the editor; position not checked]",
		c.Removed && r.peek() == markBaseUnchecked:
		r.i++
		c.NotChecked = true
	case r.peek() == "[the human discarded this comment in the editor after sending the review; position not checked]":
		r.i++
		c.Gone = true
	}
	if r.more() && r.peek() == "<thread>" {
		r.i++
		for r.more() && r.peek() != "</thread>" {
			c.Notes = append(c.Notes, r.next())
		}
		if err := r.expect("</thread>"); err != nil {
			return c, err
		}
	}
	if r.more() && r.peek() == markGo {
		r.i++
		if err := r.expect("<ask>"); err != nil {
			return c, err
		}
		var lits []string
		for r.more() && r.peek() != "</ask>" {
			lits = append(lits, r.next())
		}
		if err := r.expect("</ask>"); err != nil {
			return c, err
		}
		body, err := unGo(strings.Join(lits, "\n"))
		if err != nil {
			return c, err
		}
		c.Body = body
	} else if r.more() && r.peek() == "<ask>" && r.i+1 < len(r.lines) && fenceOpen.MatchString(r.lines[r.i+1]) {
		// A body with a line that would open a Markdown block: fenced.
		r.i++
		raw, err := r.fence()
		if err != nil {
			return c, err
		}
		c.Body = untag(raw)
		if err := r.expect("</ask>"); err != nil {
			return c, err
		}
	} else {
		if !r.more() || !strings.HasPrefix(r.peek(), "<ask>") {
			return c, fmt.Errorf("line %d: no <ask>", r.i+1)
		}
		var body []string
		for {
			if !r.more() {
				return c, fmt.Errorf("<ask> not closed")
			}
			l := r.next()
			if s, ok := strings.CutSuffix(l, "</ask>"); ok && !strings.Contains(s, "</ask>") {
				body = append(body, s)
				break
			}
			body = append(body, l)
		}
		c.Body = untag(strings.TrimPrefix(strings.Join(body, "\n"), "<ask>"))
	}
	return c, r.expect("</comment>")
}
