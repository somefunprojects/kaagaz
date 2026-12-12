package wire

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// A review order (kgz review order) is an agent's order of the places of
// the review's change: the review's call-order walk (alt-F6) follows it,
// stop by stop, then goes on through the changed lines no stop covers. It
// is written as a tour is (tour.go: one reader, one stop type) with these
// differences: the title is optional; a stop's note (the paragraph just
// above it) is optional; a stop may be on the base side ("base:PATH:LINES",
// TourPart.Side), for lines a change removed; a paragraph with no stop
// under it is refused (there is nowhere to show it); the limits are
// OrderMaxStops stops and a note of TourMaxWords (a tour's title), with no
// bound on a stop's lines but the whole must fit one frame (OrderMaxSent).
// An empty file (only blanks) is the empty order: it clears the one set; a
// title alone is refused.
// The lines of the answer to an order other than its places (answerLine)
// are read as nothing, so that an answer pastes back as it is.

const (
	// ShowReviewPlaces: the review's changes as places an agent can cite
	// in an order, one line per hunk, in pages as the review text
	// (ViewInfo.Text, Page, Pages, Version).
	ShowReviewPlaces ShowKind = "review-places"
	// ShowReviewOrder: set the review's order (ShowRequest.Title and Tour,
	// as ParseOrder reads them; no parts clears it). ViewInfo.Text says
	// what was set and what is left over.
	ShowReviewOrder ShowKind = "review-order"
)

// OrderMaxStops is the most stops an order may have.
const OrderMaxStops = MaxRefs

// OrderMaxSent bounds an order as it is sent (the request's JSON, paths as
// the client sends them): it must fit one frame, with room for the frame's
// envelope. 500 stops of 40-word notes can be larger; such an order is
// refused, saying its size, rather than cut or failed at the transport.
const OrderMaxSent = MaxFrame - 64<<10

// OrderProblems is a refusal of a review order: every reason found, one per
// line. Nothing was set.
type OrderProblems []string

// Error says the reasons, at most maxTourProblems of them, then how many
// more there were.
func (ps OrderProblems) Error() string {
	return problemsText("the order was not set", ps)
}

func problemsText(head string, ps []string) string {
	shown := ps
	if len(shown) > maxTourProblems {
		shown = shown[:maxTourProblems]
	}
	s := fmt.Sprintf("%s (%d problem(s)):\n  %s", head, len(ps), strings.Join(shown, "\n  "))
	if n := len(ps) - len(shown); n > 0 {
		s += fmt.Sprintf("\n  (and %d more)", n)
	}
	return s
}

// ParseOrder reads a review order as an agent writes it (see the top of
// this file): its title ("" for none) and parts, every one a stop, and
// every reason it would be refused, with line numbers. Blank text is the
// empty order: no parts and no problems.
func ParseOrder(text string) (title string, parts []TourPart, problems OrderProblems) {
	if strings.TrimSpace(text) == "" {
		return "", nil, nil
	}
	title, parts, ps := parseParts(text, true)
	problems = append(OrderProblems(ps), CheckOrder(title, parts)...)
	return title, parts, problems
}

// CheckOrder is the limits of a review order, for parts however they came:
// each reason it must be refused, or none. No parts is the empty order.
func CheckOrder(title string, parts []TourPart) OrderProblems {
	var ps OrderProblems
	words := func(what, s string) {
		if n := len(strings.Fields(s)); n > TourMaxWords {
			ps = append(ps, fmt.Sprintf("%s has %d words (limit %d)", what, n, TourMaxWords))
		}
		if len(s) > TourMaxBytes {
			ps = append(ps, fmt.Sprintf("%s has %d bytes (limit %d)", what, len(s), TourMaxBytes))
		}
		if !utf8.ValidString(s) {
			ps = append(ps, what+" is not valid UTF-8")
		}
	}
	if title != "" {
		words("the title", title)
	}
	stops := 0
	for _, p := range parts {
		if p.Stop == nil {
			what := "a paragraph"
			if p.Line > 0 {
				what = fmt.Sprintf("line %d: a paragraph", p.Line)
			}
			ps = append(ps, what+" with no stop under it (an order shows only each stop's note, the lines just above the stop)")
			continue
		}
		stops++
		what := fmt.Sprintf("stop %d (%s)", stops, OrderStop(p))
		if p.Line > 0 {
			what = fmt.Sprintf("line %d: %s", p.Line, what)
		}
		switch {
		case p.Stop.Lines == nil || p.Stop.Path == "":
			ps = append(ps, what+": a stop names a file and its lines")
		case p.Stop.Lines.From < 1 || p.Stop.Lines.To < p.Stop.Lines.From:
			ps = append(ps, what+": lines are 1-based and the range must not run backwards")
		}
		if p.Side != "" && p.Side != SideBase {
			ps = append(ps, fmt.Sprintf("%s: side %q is neither the files (\"\") nor %q", what, p.Side, SideBase))
		}
		if p.Text != "" {
			words(what+"'s note", p.Text)
		}
	}
	if stops > OrderMaxStops {
		ps = append(ps, fmt.Sprintf("%d stops (limit %d)", stops, OrderMaxStops))
	}
	if len(parts) == 0 && title != "" {
		ps = append(ps, "a title and no stops (an empty file clears the order)")
	}
	if len(ps) == 0 && len(parts) > 0 {
		if b, err := json.Marshal(ShowRequest{Kind: ShowReviewOrder, Title: title, Tour: parts}); err != nil || len(b) > OrderMaxSent {
			ps = append(ps, fmt.Sprintf("the order is %d bytes as sent (limit %d): shorter notes or fewer stops", len(b), OrderMaxSent))
		}
	}
	return ps
}

// answerLine says whether line (trimmed) is one of the lines the answer to
// an order (ui/agentorder.go, setText) says besides its places: its count
// lines, and a change with no lines to cite ("PATH (KIND)": a rename, a
// binary file, a deletion). An order file reads them as nothing, so the
// whole answer pastes back into it as it is: its places become stops.
func answerLine(line string) bool {
	for _, p := range []string{"order set: ", "order cleared", "not covered (", "every changed line is covered"} {
		if strings.HasPrefix(line, p) {
			return true
		}
	}
	return noLinesShape.MatchString(line)
}

// noLinesShape is a change with no lines to cite as the answer names it:
// PATH (KIND), KIND lower-case words.
var noLinesShape = regexp.MustCompile(`^\S+ \([a-z][a-z ]*\)$`)

// OrderStop is a stop as an order file writes it: PATH:FIRST-LAST, with
// "base:" before it on the base side.
func OrderStop(p TourPart) string {
	if p.Stop == nil {
		return ""
	}
	s := p.Stop.String()
	if p.Side == SideBase {
		s = SideBase + ":" + s
	}
	return s
}
