package agentport

import (
	"fmt"
	"strings"

	"github.com/somefunprojects/kaagaz/comments"
)

// TourNote is a comment the person made on a tour (ui/tourcomment.go): on
// the tour titled Title, and, when the caret was in one, on its stop Stop
// (from 1) of Stops, whose sentence is Sentence and whose excerpt is Path
// (workspace-relative) at Lines. It is in no Book: it is handed over as
// text (RenderTourNote), never journaled.
type TourNote struct {
	Title          string
	Stop, Stops    int // 0: on no stop
	Path           string
	Lines          comments.Lines
	Sentence, Body string
}

// RenderTourNote writes n in the compact form's rules (DECISIONS 16): its
// place as bracketed notes, one line each, every value as is or as a Go
// literal (inline: no control or bidi character is written raw), then the
// comment's "|" lines.
//
//	[on the tour: How c reaches d]
//	[stop 1 of 3, pkg/c.go:2-3: Here c starts.]
//	| Why only once?
func RenderTourNote(n TourNote) string {
	lines := []string{"[on the tour: " + inline(n.Title) + "]"}
	if n.Stop > 0 {
		at := ""
		if n.Path != "" {
			at = ", " + inlinePath(n.Path)
			if r := lineRange(n.Lines); r != "" {
				at += ":" + r
			}
		}
		lines = append(lines, fmt.Sprintf("[stop %d of %d%s: %s]", n.Stop, n.Stops, at, inline(n.Sentence)))
	}
	return strings.Join(compactBody(lines, n.Body), "\n") + "\n"
}
