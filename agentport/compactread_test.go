package agentport_test

// readCompact reads the compact form (DECISIONS 16) back, from the text
// alone: the format written as a parser, as readPrompt is for the rich form.
// It recovers per comment the path, the lines, the exact quote, the state
// notes, the thread, the comment's text and the ids ParseReplies expects.

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

const (
	cMarkCRLF     = "[line breaks in the file are CR LF]"
	cMarkGo       = "[as Go string literals, one per line, to be joined]"
	cMarkBodyGo   = "[comment as Go string literals, one per line, to be joined]"
	cMarkEdits    = "[I also edited the files since your last turn; keep my edits]"
	cMarkByAgent  = "[a comment the agent made]"
	cRootSentence = " Paths are relative to "
	cAnswerMany   = "End with one line per comment: <id>: done|reply|declined | note. Questions get a reply, not an edit."
)

var (
	cAnswerOneRE = regexp.MustCompile(`^End with one line: ([A-Za-z0-9_.-]+): done\|reply\|declined \| note\. Questions get a reply, not an edit\.$`)
	cHeadManyRE  = regexp.MustCompile(`^(.*):(\d+(?:-\d+)?|\?) \(([A-Za-z0-9_.-]+)\)$`)
	cHeadOneRE   = regexp.MustCompile(`^(.*):(\d+(?:-\d+)?|\?)$`)
	cRange       = `(\d+(?:-\d+)?)`
	cCutLinesRE  = regexp.MustCompile(`^\[lines? ` + cRange + ` of ` + cRange + ` not shown\]$`)
	cPointRE     = regexp.MustCompile(`^\[at the point between (".*") and (".*")\]$`)
	cMovedRE     = regexp.MustCompile(`^\[moved; it was on ` + cRange + `\]$`)
	cChangedRE   = regexp.MustCompile(`^\[edited since the comment; it was on ` + cRange + `\]$`)
	cLostRE      = regexp.MustCompile(`^\[anchor lost \((its text was deleted|quote not found|quote found more than once|unknown)\)(: find the code by the (quote|text around the point)|; nothing was kept to find it by)\]$`)
	cBaseLostRE  = regexp.MustCompile(`^\[not found in the base shown now \((its text was deleted|quote not found|quote found more than once|unknown)\)\]$`)
	cThreadRE    = regexp.MustCompile(`^\[earlier, (me|agent): (.*)\]$`)
)

// uninline reads a value written by the renderer's inline: a Go literal if
// it starts with a double quote, otherwise itself.
func uninline(s string) (string, error) {
	if strings.HasPrefix(s, `"`) {
		return strconv.Unquote(s)
	}
	return s, nil
}

func readCompact(text string) (readReview, error) {
	var rv readReview
	if !strings.HasSuffix(text, "\n") {
		return rv, fmt.Errorf("does not end with a line break")
	}
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	last := lines[len(lines)-1]
	lines = lines[:len(lines)-1]
	// The answer line ends with the root, if known.
	if k := strings.Index(last, cRootSentence); k >= 0 && strings.HasSuffix(last, ".") {
		r, err := uninline(last[k+len(cRootSentence) : len(last)-1])
		if err != nil {
			return rv, err
		}
		rv.Root, last = r, last[:k]
	}
	many := last == cAnswerMany
	var oneID string
	if !many {
		m := cAnswerOneRE.FindStringSubmatch(last)
		if m == nil {
			return rv, fmt.Errorf("last line is not how to answer: %q", last)
		}
		oneID = m[1]
	}
	i := 0
	for i < len(lines) {
		switch l := lines[i]; {
		case strings.HasPrefix(l, "[note: ") && strings.HasSuffix(l, "]"):
			n, err := uninline(l[len("[note: ") : len(l)-1])
			if err != nil {
				return rv, err
			}
			rv.Note = n
		case l == cMarkEdits:
			rv.Edited = true
		default:
			goto blocks
		}
		i++
	}
blocks:
	// Blocks are separated by one empty line; no block holds one (every
	// line of a comment starts with "|", of a quote with "> ").
	start := i
	for j := i; j <= len(lines); j++ {
		if j < len(lines) && lines[j] != "" {
			continue
		}
		c, err := readCompactBlock(lines[start:j], many, oneID)
		if err != nil {
			return rv, fmt.Errorf("comment %d: %v", len(rv.Comments)+1, err)
		}
		rv.Comments = append(rv.Comments, c)
		rv.AnswerIDs = append(rv.AnswerIDs, c.ID)
		start = j + 1
	}
	if !many && len(rv.Comments) != 1 {
		return rv, fmt.Errorf("%d blocks with the answer line of one comment", len(rv.Comments))
	}
	rv.Count = len(rv.Comments)
	return rv, nil
}

func readCompactBlock(lines []string, many bool, oneID string) (readComment, error) {
	c := readComment{Attrs: map[string]string{}, Status: "current"}
	if len(lines) == 0 {
		return c, fmt.Errorf("empty block")
	}
	var m []string
	if many {
		m = cHeadManyRE.FindStringSubmatch(lines[0])
	} else {
		m = cHeadOneRE.FindStringSubmatch(lines[0])
	}
	if m == nil {
		return c, fmt.Errorf("header %q", lines[0])
	}
	path, err := uninline(m[1])
	if err != nil {
		return c, fmt.Errorf("path %q: %v", m[1], err)
	}
	c.File = path
	rng := m[2]
	if rng == "?" {
		rng = ""
	}
	c.ID = oneID
	if many {
		c.ID = m[3]
	}
	i := 1
	// State notes.
notes:
	for ; i < len(lines); i++ {
		l := lines[i]
		if !strings.HasPrefix(l, "[") || l == cMarkCRLF || l == cMarkGo || l == cMarkBodyGo || cThreadRE.MatchString(l) {
			break
		}
		switch {
		case strings.HasPrefix(l, "[on removed lines, as in base "):
			label := strings.TrimSuffix(strings.TrimSuffix(l[len("[on removed lines, as in base "):], "]"), "; lines are of the base shown now")
			v, err := uninline(label)
			if err != nil {
				return c, err
			}
			c.Removed, c.Attrs["base"] = true, v
		case cMovedRE.MatchString(l):
			c.Status, c.WasLines = "moved", cMovedRE.FindStringSubmatch(l)[1]
		case cChangedRE.MatchString(l):
			c.Status, c.WasLines = "changed", cChangedRE.FindStringSubmatch(l)[1]
		case cLostRE.MatchString(l), cBaseLostRE.MatchString(l):
			c.Status, c.Lost = "orphaned", true
		case l == "[file not open in the editor; position not checked]", l == "[base not open in the editor; position not checked]":
			c.Status, c.NotChecked = "unchecked", true
		case l == "[discarded after sending; position not checked]":
			c.Status, c.NotChecked, c.Gone = "unchecked", true, true
		case strings.HasPrefix(l, "[changed while waiting to send; when sent it was "):
			c.Attrs["sealed"] = l
		case l == cMarkByAgent:
			c.Attrs["author"] = "agent"
		default:
			break notes
		}
	}
	switch c.Status {
	case "current", "moved", "changed":
		c.Lines = rng
	default:
		c.WasLines = rng
	}
	// The quote.
	goForm, crlf := false, false
	if i < len(lines) && (lines[i] == cMarkGo || lines[i] == cMarkCRLF) {
		goForm, crlf = lines[i] == cMarkGo, lines[i] == cMarkCRLF
		i++
		if i >= len(lines) || !strings.HasPrefix(lines[i], "> ") {
			return c, fmt.Errorf("form marker without a quote")
		}
	}
	part := func() (string, error) {
		var b strings.Builder
		n := 0
		for ; i < len(lines) && strings.HasPrefix(lines[i], "> "); i++ {
			l := lines[i][2:]
			if goForm {
				s, err := strconv.Unquote(l)
				if err != nil {
					return "", fmt.Errorf("quote literal %q: %v", l, err)
				}
				b.WriteString(s)
			} else {
				b.WriteString(l + "\n")
			}
			n++
		}
		s := b.String()
		if !goForm && n > 0 && i < len(lines) && lines[i] == markNoEOL {
			s = strings.TrimSuffix(s, "\n")
			i++
		}
		if crlf {
			s = strings.ReplaceAll(s, "\n", "\r\n")
		}
		return s, nil
	}
	head, err := part()
	if err != nil {
		return c, err
	}
	c.Quote = readBlock{Head: head, Len: len(head)}
	c.Point = head == ""
	if i < len(lines) && (cCutLinesRE.MatchString(lines[i]) || lines[i] == "[part of the quote not shown]") {
		// Cut: the lines between head and tail are named, not counted in
		// bytes, so the quote's length is not known (Len -1).
		if cm := cCutLinesRE.FindStringSubmatch(lines[i]); cm != nil {
			c.Attrs["gap"], c.Attrs["gap_of"] = cm[1], cm[2]
		}
		i++
		tail, err := part()
		if err != nil {
			return c, err
		}
		c.Quote = readBlock{Head: head, Tail: tail, Len: -1, Cut: true}
		c.Point = false
	}
	if c.Point && i < len(lines) {
		if pm := cPointRE.FindStringSubmatch(lines[i]); pm != nil {
			before, err1 := strconv.Unquote(pm[1])
			after, err2 := strconv.Unquote(pm[2])
			if err1 != nil || err2 != nil {
				return c, fmt.Errorf("point note %q", lines[i])
			}
			c.Attrs["before"], c.Attrs["after"] = before, after
			i++
		}
	}
	// The thread.
	for ; i < len(lines) && cThreadRE.MatchString(lines[i]); i++ {
		tm := cThreadRE.FindStringSubmatch(lines[i])
		c.Notes = append(c.Notes, tm[1]+": "+tm[2])
	}
	// The comment: every line after "|" (and a space, unless empty).
	goBody := i < len(lines) && lines[i] == cMarkBodyGo
	if goBody {
		i++
	}
	if i >= len(lines) {
		return c, fmt.Errorf("no comment text")
	}
	var body []string
	for _, l := range lines[i:] {
		switch {
		case l == "|":
			body = append(body, "")
		case strings.HasPrefix(l, "| "):
			body = append(body, l[2:])
		default:
			return c, fmt.Errorf("unexpected line %q", l)
		}
	}
	if goBody {
		var b strings.Builder
		for _, l := range body {
			s, err := strconv.Unquote(l)
			if err != nil {
				return c, fmt.Errorf("body literal %q: %v", l, err)
			}
			b.WriteString(s)
		}
		c.Body = b.String()
	} else {
		c.Body = strings.Join(body, "\n")
	}
	return c, nil
}
