package agentport

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/display"
)

// The compact form (DECISIONS 16) is what the text route types into a
// terminal agent by default: per comment its place, the commented code, any
// state worth a word, and the comment; then the root and one line on how to
// answer, which ends by naming the root. No preamble, no tags. For one
// comment on one whole line it is four lines:
//
//	comments/anchor.go:13
//	> 	contextBytes  = 200 // prefix and suffix kept on either side of a quote
//	| Why 200 bytes of context?
//	End with one line: c_9e3779b1: done|reply|declined | note. Questions get a reply, not an edit. Paths are relative to /home/dev/doctalk.
//
// One structural rule makes every boundary unambiguous whatever the values
// hold: every line of a comment's text starts with "|", every line of a
// quote with "> ", every note is one line in brackets, and a value written
// on a line of the form's own (a path, a note, a label) is one line, as a
// Go literal when it could read otherwise. So a block is: a header
// "path:lines" (with " (id)" when there are several comments); bracketed
// notes; the quote's "> " lines with their notes; the thread; the comment's
// "|" lines. Blocks are separated by one empty line, which no block holds.
// Like the rich form, it holds no control character but line break and tab,
// and every value that must map back to its bytes does (DECISIONS 13): a
// form other than as is is used only when the bytes require it, and
// announced.

// Compact markers. Each stands only where no value can.
const (
	cMarkCRLF    = "[line breaks in the file are CR LF]"
	cMarkGo      = "[as Go string literals, one per line, to be joined]"
	cMarkBodyGo  = "[comment as Go string literals, one per line, to be joined]"
	cMarkEdits   = "[I also edited the files since your last turn; keep my edits]"
	cMarkByAgent = "[a comment the agent made]"
	cQuote       = "> "
	cBody        = "|" // every line of a comment's text starts with it
	cRootForm    = " Paths are relative to %s."
	cPointForm   = "[at the point between %s and %s]"
	cCutForm     = "[%s %s of %s not shown]"
	cCutSome     = "[part of the quote not shown]"
	// compactMaxQuoteLines: a longer quote is shown as its first
	// compactHeadLines and last compactTailLines lines, and the lines between
	// are named (cCutForm).
	compactMaxQuoteLines = 40
	compactHeadLines     = 20
	compactTailLines     = 10
	// compactPointBytes: at most this much of the text on either side of a
	// point is shown, from the point's own line.
	compactPointBytes = 40
	compactAnswerOne  = "End with one line: %s: done|reply|declined | note. Questions get a reply, not an edit."
	compactAnswerMany = "End with one line per comment: <id>: done|reply|declined | note. Questions get a reply, not an edit."
)

// inline writes a value that must stay on one line and map back to its
// bytes: as is when every rune shows as itself and it does not start with
// a character the compact form gives a meaning to at the start of a line
// (`"` a literal, ">" a quote, "[" a note, "|" a comment); otherwise as a Go
// string literal.
func inline(s string) string {
	plain := s != "" && utf8.ValidString(s) && !strings.ContainsAny(s[:1], `">[|`)
	for _, c := range s {
		plain = plain && !display.Unsafe(c)
	}
	if plain {
		return s
	}
	return goLiteral(s)
}

// inlinePath writes a path as inline does, and as a Go literal when it
// holds a colon: "notes/v:2" on line 3 written as is would read, by the
// usual path:line:col, as notes/v line 2 column 3.
func inlinePath(s string) string {
	if strings.Contains(s, ":") {
		return goLiteral(s)
	}
	return inline(s)
}

// quoteLines writes text as quote lines, each after cQuote, then
// markNoEOL if end (the text ends where the quote does) and it does not end
// with a line break, in form f.
func quoteLines(lines []string, text string, f form, end bool) []string {
	if text == "" {
		return lines
	}
	switch f {
	case asGoStrs:
		for _, l := range strings.SplitAfter(text, "\n") {
			if l != "" {
				lines = append(lines, cQuote+goLiteral(l))
			}
		}
		return lines
	case asLF:
		text = strings.ReplaceAll(text, "\r\n", "\n")
	}
	eol := strings.HasSuffix(text, "\n")
	for _, l := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		lines = append(lines, cQuote+l)
	}
	if end && !eol {
		lines = append(lines, markNoEOL)
	}
	return lines
}

// headLines returns the first n lines of s (with their line breaks).
func headLines(s string, n int) string {
	i := 0
	for ; n > 0; n-- {
		j := strings.IndexByte(s[i:], '\n')
		if j < 0 {
			return s
		}
		i += j + 1
	}
	return s[:i]
}

// tailLines returns the last n lines of s.
func tailLines(s string, n int) string {
	i := len(strings.TrimSuffix(s, "\n"))
	for ; n > 0; n-- {
		j := strings.LastIndexByte(s[:i], '\n')
		if j < 0 {
			return s
		}
		i = j
	}
	return s[i+1:]
}

// lineCount is the number of lines s spans: its line breaks, plus one for a
// last line without one.
func lineCount(s string) int {
	n := strings.Count(s, "\n")
	if s != "" && !strings.HasSuffix(s, "\n") {
		n++
	}
	return n
}

// compactQuote writes a quote of total bytes on lines at, of which head
// (and, if cut, tail) are known. A cut quote, or one over
// compactMaxQuoteLines, is shown as whole lines only: the head up to its
// last line break, the tail from its first (a cut by bytes may fall
// inside a line, and what the line holds beyond the cut is not known), and
// a note naming the lines between. A note about the end of the quote
// (markNoEOL) is written only after its true end.
func compactQuote(lines []string, head, tail string, total int, at comments.Lines) []string {
	cut := total > len(head)
	switch {
	case cut:
		head = head[:strings.LastIndexByte(head, '\n')+1]
		if i := strings.IndexByte(tail, '\n'); i >= 0 {
			tail = tail[i+1:]
		} else {
			tail = ""
		}
		head, tail = headLines(head, compactHeadLines), tailLines(tail, compactTailLines)
	case lineCount(head) > compactMaxQuoteLines:
		head, tail, cut = headLines(head, compactHeadLines), tailLines(head, compactTailLines), true
	}
	parts := []string{head}
	if cut {
		parts = append(parts, tail)
	}
	f := formOf(parts...)
	if head != "" || tail != "" {
		switch f {
		case asLF:
			lines = append(lines, cMarkCRLF)
		case asGoStrs:
			lines = append(lines, cMarkGo)
		}
	}
	lines = quoteLines(lines, head, f, !cut)
	if cut {
		lines = append(lines, cutNote(at, lineCount(head), lineCount(tail)))
		lines = quoteLines(lines, tail, f, true)
	}
	return lines
}

// cutNote names the lines of a quote on at that are not shown when its
// first nh and last nt lines are.
func cutNote(at comments.Lines, nh, nt int) string {
	first, last := at.First+nh, at.Last-nt
	if at.First == 0 || last < first {
		return cCutSome
	}
	word := "lines"
	if first == last {
		word = "line"
	}
	return fmt.Sprintf(cCutForm, word, lineRange(comments.Lines{First: first, Last: last}), lineRange(at))
}

// pointNote shows where in its line a point comment (no selection) is: the
// text just before and after it on that line, at most compactPointBytes
// each, as Go literals. "" when the anchor kept no text around it.
func pointNote(a comments.Anchor) string {
	before, after := a.Prefix, a.Suffix
	if before == "" && after == "" {
		return ""
	}
	before = before[strings.LastIndexByte(before, '\n')+1:]
	if i := strings.IndexByte(after, '\n'); i >= 0 {
		after = after[:i]
	}
	if len(before) > compactPointBytes {
		i := len(before) - compactPointBytes
		for i < len(before) && !utf8.RuneStart(before[i]) {
			i++
		}
		before = before[i:]
	}
	if len(after) > compactPointBytes {
		i := compactPointBytes
		for i > 0 && !utf8.RuneStart(after[i]) {
			i--
		}
		after = after[:i]
	}
	return fmt.Sprintf(cPointForm, goLiteral(before), goLiteral(after))
}

// compactBody writes a comment's text, every line after cBody (a space
// between, unless the line is empty): as is when every rune shows as
// itself (formOf), otherwise as Go literals after cMarkBodyGo.
func compactBody(lines []string, body string) []string {
	var parts []string
	if formOf(body) == asIs {
		parts = strings.Split(body, "\n")
	} else {
		lines = append(lines, cMarkBodyGo)
		for _, l := range strings.SplitAfter(body, "\n") {
			if l != "" {
				parts = append(parts, goLiteral(l))
			}
		}
	}
	for _, l := range parts {
		if l == "" {
			lines = append(lines, cBody)
		} else {
			lines = append(lines, cBody+" "+l)
		}
	}
	return lines
}

// reasonWords says an orphan reason in a few words.
func reasonWords(r comments.OrphanReason) string {
	switch r {
	case comments.ReasonTextDeleted:
		return "its text was deleted"
	case comments.ReasonQuoteNotFound:
		return "quote not found"
	case comments.ReasonQuoteAmbiguous:
		return "quote found more than once"
	}
	return "unknown"
}

// RenderCompact is the compact form of a batch (DECISIONS 16), the text
// route's default, with paths relative to o.Root. Render sets it as
// Prompt.Compact.
func RenderCompact(b comments.Batch, o RenderOptions) string {
	var lines []string
	if b.Note != "" {
		lines = append(lines, "[note: "+inline(b.Note)+"]")
	}
	if b.EditDiff != "" {
		lines = append(lines, cMarkEdits)
	}
	many := len(b.Items) > 1
	for i, it := range b.Items {
		if i > 0 {
			lines = append(lines, "")
		}
		status := known(it.Status, comments.Unchecked, comments.Current, comments.Moved, comments.Changed, comments.Orphaned, comments.ChangedSince)
		at := it.Anchor.Lines
		if status == comments.Current || status == comments.Moved || status == comments.Changed {
			at = it.Now
		}
		rng := lineRange(at)
		if rng == "" {
			rng = "?"
		}
		head := inlinePath(it.Path) + ":" + rng
		if many {
			head += " (" + token(string(it.Comment)) + ")"
		}
		lines = append(lines, head)
		point := ""
		if it.Anchor.QuoteLen == 0 {
			point = pointNote(it.Anchor)
		}
		was := lineRange(it.Anchor.Lines)
		removed := it.Base != nil
		if removed {
			label := inline(it.Base.Label)
			if strings.Contains(label, ";") {
				label = goLiteral(it.Base.Label) // ";" ends the label in this note
			}
			note := "[on removed lines, as in base " + label
			if it.NowBase != "" && it.NowBase != it.Base.Base {
				note += "; lines are of the base shown now"
			}
			lines = append(lines, note+"]")
		}
		switch status {
		case comments.Moved:
			lines = append(lines, "[moved; it was on "+was+"]")
		case comments.Changed:
			lines = append(lines, "[edited since the comment; it was on "+was+"]")
		case comments.Orphaned:
			switch {
			case removed:
				lines = append(lines, "[not found in the base shown now ("+reasonWords(it.Reason)+")]")
			case it.Anchor.QuoteLen > 0:
				lines = append(lines, "[anchor lost ("+reasonWords(it.Reason)+"): find the code by the quote]")
			case point != "":
				lines = append(lines, "[anchor lost ("+reasonWords(it.Reason)+"): find the code by the text around the point]")
			default:
				lines = append(lines, "[anchor lost ("+reasonWords(it.Reason)+"); nothing was kept to find it by]")
			}
		case comments.ChangedSince:
			lines = append(lines, markSince)
		case comments.Unchecked:
			switch {
			case it.Since != nil && it.Since.Gone:
				lines = append(lines, "[discarded after sending; position not checked]")
			case removed:
				lines = append(lines, "[base not open in the editor; position not checked]")
			default:
				lines = append(lines, "[file not open in the editor; position not checked]")
			}
		}
		if s := it.Since; s != nil && !s.Gone {
			sealed := known(s.Status, comments.Unchecked, comments.Current, comments.Moved, comments.Changed, comments.Orphaned)
			note := "[changed while waiting to send; when sent it was " + string(sealed)
			if r := lineRange(s.Now); r != "" {
				note += " on " + r
			}
			if s.Path != it.Path {
				note += " in " + inlinePath(s.Path)
			}
			lines = append(lines, note+"]")
		}
		if it.Author != comments.Human {
			lines = append(lines, cMarkByAgent)
		}
		if it.Anchor.QuoteLen > 0 {
			// The quote is the text on the header's lines, except for a
			// changed comment, whose quote is the text as it was.
			qat := at
			if status == comments.Changed {
				qat = it.Anchor.Lines
			}
			lines = compactQuote(lines, it.Anchor.Quote, it.Anchor.QuoteTail, it.Anchor.QuoteLen, qat)
		} else if point != "" {
			lines = append(lines, point)
		}
		for _, n := range it.Notes {
			who := "me"
			if n.Author == comments.Agent {
				who = "agent"
			}
			text := display.SafeLine(strings.Join(strings.Fields(strings.ToValidUTF8(n.Text, "�")), " "))
			lines = append(lines, "[earlier, "+who+": "+text+"]")
		}
		lines = compactBody(lines, it.Body)
	}
	// The root ends the answer line (a line of its own would make one
	// comment on part of a line six lines).
	root := ""
	if o.Root != "" {
		root = fmt.Sprintf(cRootForm, inline(o.Root))
	}
	if many {
		lines = append(lines, compactAnswerMany+root)
	} else if len(b.Items) == 1 {
		lines = append(lines, fmt.Sprintf(compactAnswerOne, token(string(b.Items[0].Comment)))+root)
	}
	return strings.Join(lines, "\n") + "\n"
}
