package wire

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/internal/display"
)

// A tour (kgz tour, notes/design/22-tours.md §3) is an agent's answer laid
// out as code: a title, paragraphs of its words, and stops, each a place in
// code under the sentence that says why to look there. The file an agent
// writes is plain text; ParseTour reads it where it is (the client), and
// the editor checks the parts it is sent again (CheckTour): what crosses
// the channel is untrusted.

// ShowTour is a tour, shown as one results tab (ShowRequest.Tour).
const ShowTour ShowKind = "tour"

// TourPart is one part of a tour, in the order written: a paragraph shown
// as written (Stop nil; Lines its lines), or a stop whose Text is its
// sentence (the paragraph just above the stop's line, its lines joined by a
// space).
type TourPart struct {
	Text  string   `json:"text,omitempty"`  // a stop's sentence
	Lines []string `json:"lines,omitempty"` // a paragraph's lines
	Stop  *Ref     `json:"stop,omitempty"`
	// Side is the side of the change a stop is on: "" the files as they
	// are, SideBase the review's base (review orders only).
	Side string `json:"side,omitempty"`
	// Line is where the part starts in the file (from 1), for messages; 0
	// when not known.
	Line int `json:"line,omitempty"`
}

// The limits of a tour (design 22 §3; every number a guess). A tour over
// any is refused whole, each reason with its numbers, never shown cut.
const (
	TourMaxStops      = 12       // stops
	TourMaxParagraphs = 24       // paragraphs that are not a stop's sentence
	TourMaxWords      = 40       // words in the title (and a review order's title and notes)
	TourMaxSentence   = 80       // words in a stop's sentence
	TourMaxParagraph  = 60       // words in a paragraph that is not a stop's sentence
	TourMaxBytes      = 2000     // bytes in a paragraph, a sentence or the title
	TourMaxStopLines  = 60       // lines a stop names
	TourMaxFile       = 4 << 20  // bytes of the file kgz tour reads
	TourMaxRows       = 200      // rows of words in all: the title, every paragraph line, every sentence
	TourMaxTotal      = 64 << 10 // bytes of words in all
)

// maxTourProblems bounds the reasons one refusal lists one by one.
const maxTourProblems = 20

// TourProblems is a refusal of a tour: every reason found, one per line.
type TourProblems []string

// Error says the reasons, at most maxTourProblems of them, then how many
// more there were.
func (ps TourProblems) Error() string { return problemsText("the tour was not shown", ps) }

// ParseTour reads a tour as an agent writes it. One rule: a line that is
// only PATH:FIRST-LAST (or PATH:LINE) is a stop, and the paragraph just
// above it, with no blank line between, is its sentence; every other
// paragraph is shown as written. The first line that is not blank is the
// title, "# TITLE"; no other line may start with "# ". CRLF reads as LF. A
// reference inside a sentence or a paragraph is part of its words, not a
// stop. The tour is also checked against the limits (CheckTour); problems
// lists every reason it would be refused, with line numbers.
func ParseTour(text string) (title string, parts []TourPart, problems TourProblems) {
	title, parts, parsePs := parseTourParts(text)
	problems = combineTourProblems(parsePs, CheckTour(title, parts))
	return title, parts, problems
}

// parseTourParts reads a tour as an agent writes it, returning the title,
// parts, and syntax problems from parsing lines without running CheckTour's
// limit checks.
func parseTourParts(text string) (title string, parts []TourPart, problems TourProblems) {
	title, parts, ps := parseParts(text, false)
	return title, parts, TourProblems(ps)
}

// combineTourProblems merges parse-time problems and CheckTour limit problems
// without repeating missing-title or missing-sentence errors when parsePs
// already reported them.
func combineTourProblems(parsePs, checkPs []string) TourProblems {
	hasTitleProblem := false
	noSentenceLines := map[string]bool{}
	for _, p := range parsePs {
		if strings.Contains(p, "no title") || strings.Contains(p, "the title is empty") || strings.Contains(p, "the title must be the first line") {
			hasTitleProblem = true
		}
		if strings.Contains(p, "has no sentence just above it") {
			if rest, ok := strings.CutPrefix(p, "line "); ok {
				if lineNum, _, ok := strings.Cut(rest, ":"); ok {
					noSentenceLines["(line "+lineNum+")"] = true
				}
			}
		}
	}
	out := make(TourProblems, 0, len(parsePs)+len(checkPs))
	out = append(out, parsePs...)
	for _, p := range checkPs {
		if hasTitleProblem && p == "no title" {
			continue
		}
		if strings.HasSuffix(p, " has no sentence") {
			dup := false
			for tag := range noSentenceLines {
				if strings.Contains(p, tag+" has no sentence") {
					dup = true
					break
				}
			}
			if dup {
				continue
			}
		}
		out = append(out, p)
	}
	return out
}

// parseParts reads the file of a tour, or of a review order (order; see
// ParseOrder for how its rules differ): the title, the parts in the order
// written, and every reason found on the way, with line numbers.
func parseParts(text string, order bool) (title string, parts []TourPart, problems []string) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(text, "\n")
	var cur []string // the paragraph being read
	curAt := 0
	flush := func() {
		if len(cur) > 0 {
			parts = append(parts, TourPart{Lines: cur, Line: curAt})
		}
		cur = nil
	}
	titled := false
	for i, raw := range lines {
		n := i + 1
		line := strings.TrimSpace(raw)
		switch {
		case line == "":
			flush()
		case strings.HasPrefix(line, "# ") || line == "#":
			if titled || len(parts) > 0 || len(cur) > 0 {
				if titled {
					problems = append(problems, fmt.Sprintf("line %d: a second title (a %s has one \"# \" line, the first)", n, kindWord(order)))
				} else {
					problems = append(problems, fmt.Sprintf("line %d: the title must be the first line", n))
					titled = true
				}
				continue
			}
			titled = true
			title = strings.TrimSpace(strings.TrimPrefix(line, "#"))
			if title == "" {
				problems = append(problems, fmt.Sprintf("line %d: the title is empty", n))
			}
		case order && answerLine(line):
			// a line of the order's own answer, pasted back with its
			// places: read as nothing, not even as a note
			continue
		case isStopShaped(line):
			// shaped like a stop: a stop, or a refusal; never prose
			r, side, why := parseStop(line)
			if why != "" {
				problems = append(problems, fmt.Sprintf("line %d: stop %s: %s", n, line, why))
				cur = nil
				continue
			}
			if len(cur) == 0 {
				if !order {
					problems = append(problems, fmt.Sprintf("line %d: stop %s has no sentence just above it", n, r.String()))
				}
				curAt = n // an order's stop needs no note; a tour keeps the stop so limits and per-stop checks still run
			}
			parts = append(parts, TourPart{Text: strings.Join(cur, " "), Stop: &r, Side: side, Line: curAt})
			cur = nil
		default:
			if !order && !titled && len(parts) == 0 && len(cur) == 0 {
				problems = append(problems, fmt.Sprintf("line %d: no title: the first line must be \"# TITLE\"", n))
				titled = true // said once
			}
			if len(cur) == 0 {
				curAt = n
			}
			cur = append(cur, line)
		}
	}
	flush()
	if !order && !titled {
		problems = append(problems, "no title: the first line must be \"# TITLE\"")
	}
	return title, parts, problems
}

func kindWord(order bool) string {
	if order {
		return "review order"
	}
	return "tour"
}

// stopShape is the one test of stop-ness: a line with no space whose end
// is :DIGITS or :DIGITS-DIGITS. Every such line is a stop or a refusal
// (parseStop), so no rule that reads it as prose can swallow a stop.
var stopShape = regexp.MustCompile(`^(\S+):([0-9]+)(?:-([0-9]+))?$`)

func isStopShaped(line string) bool { return stopShape.MatchString(line) }

// SideBase is TourPart.Side for a stop on the review's base side: lines
// a change removed, numbered as in the base file. Written "base:PATH:LINES";
// review orders only (kgz review order).
const SideBase = "base"

// parseStop reads a stop-shaped line, or says why it is not a stop. A
// "base:" before the path puts the stop on the base side (SideBase).
func parseStop(line string) (Ref, string, string) {
	m := stopShape.FindStringSubmatch(line)
	if m == nil {
		return Ref{}, "", "not PATH:FIRST-LAST"
	}
	path, side := m[1], ""
	if p, ok := strings.CutPrefix(path, SideBase+":"); ok {
		path, side = p, SideBase
	}
	if path == "" {
		return Ref{}, "", "no path"
	}
	if strings.HasPrefix(path, "/") || filepath.IsAbs(path) {
		return Ref{}, "", "use a path relative to the worktree"
	}
	from, err := strconv.Atoi(m[2])
	if err != nil {
		return Ref{}, "", "the first line is not a number that fits"
	}
	to := from
	if m[3] != "" {
		if to, err = strconv.Atoi(m[3]); err != nil {
			return Ref{}, "", "the last line is not a number that fits"
		}
	}
	switch {
	case from < 1:
		return Ref{}, "", "lines are 1-based"
	case to < from:
		return Ref{}, "", "the range must not run backwards"
	}
	return Ref{Path: path, Lines: &LineRange{From: from, To: to}}, side, ""
}

// CheckTour is the limits of a tour, for parts however they came: each
// reason it must be refused, or none. The title is required.
func CheckTour(title string, parts []TourPart) TourProblems {
	var ps TourProblems
	where := func(p TourPart, what string) string {
		if p.Line > 0 {
			return fmt.Sprintf("%s (line %d)", what, p.Line)
		}
		return what
	}
	words := func(what, s string, limit int) {
		if n := len(strings.Fields(s)); n > limit {
			ps = append(ps, fmt.Sprintf("%s has %d words (limit %d)", what, n, limit))
		}
		if len(s) > TourMaxBytes {
			ps = append(ps, fmt.Sprintf("%s has %d bytes (limit %d)", what, len(s), TourMaxBytes))
		}
		if !utf8.ValidString(s) {
			ps = append(ps, what+" is not valid UTF-8")
		}
	}
	if strings.TrimSpace(title) == "" {
		ps = append(ps, "no title")
	} else {
		words("the title", title, TourMaxWords)
	}
	stops, paras := 0, 0
	rows, total := 1, len(title)
	for _, p := range parts {
		if p.Stop == nil {
			paras++
			what := where(p, fmt.Sprintf("paragraph %d", paras))
			rows += len(p.Lines)
			empty := 0
			for _, l := range p.Lines {
				total += len(l)
				if strings.TrimSpace(l) == "" {
					empty++
				}
			}
			switch {
			case len(p.Lines) == 0:
				ps = append(ps, what+" has no lines")
			case empty > 0:
				ps = append(ps, fmt.Sprintf("%s has %d empty line(s)", what, empty))
			}
			words(what, strings.Join(p.Lines, " "), TourMaxParagraph)
			continue
		}
		rows++
		total += len(p.Text)
		stops++
		what := where(p, fmt.Sprintf("stop %d (%s)", stops, display.SafeLine(p.Stop.String())))
		switch {
		case p.Stop.Lines == nil || p.Stop.Path == "":
			ps = append(ps, what+": a stop names a file and its lines")
		case p.Stop.Lines.From < 1 || p.Stop.Lines.To < p.Stop.Lines.From:
			ps = append(ps, what+": lines are 1-based and the range must not run backwards")
		case p.Stop.Lines.To-p.Stop.Lines.From+1 > TourMaxStopLines:
			ps = append(ps, fmt.Sprintf("%s names %d lines (limit %d)", what, p.Stop.Lines.To-p.Stop.Lines.From+1, TourMaxStopLines))
		}
		if p.Side != "" {
			ps = append(ps, what+": a tour shows the files as they are; \"base:\" is for kgz review order")
		}
		if strings.TrimSpace(p.Text) == "" {
			ps = append(ps, what+" has no sentence")
		} else {
			words(what+"'s sentence", p.Text, TourMaxSentence)
		}
	}
	if stops == 0 {
		ps = append(ps, "no stops: a stop is a line that is only PATH:FIRST-LAST, under its sentence")
	}
	if stops > TourMaxStops {
		ps = append(ps, fmt.Sprintf("%d stops (limit %d)", stops, TourMaxStops))
	}
	if rows > TourMaxRows {
		ps = append(ps, fmt.Sprintf("%d rows of words (limit %d)", rows, TourMaxRows))
	}
	if total > TourMaxTotal {
		ps = append(ps, fmt.Sprintf("%d bytes of words in all (limit %d)", total, TourMaxTotal))
	}
	if paras > TourMaxParagraphs {
		ps = append(ps, fmt.Sprintf("%d paragraphs besides the stops' sentences (limit %d)", paras, TourMaxParagraphs))
	}
	return ps
}

// TourStops is the stops of parts, in order.
func TourStops(parts []TourPart) []Ref {
	var rs []Ref
	for _, p := range parts {
		if p.Stop != nil {
			rs = append(rs, *p.Stop)
		}
	}
	return rs
}
