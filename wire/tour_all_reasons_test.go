package wire

import (
	"strings"
	"testing"
)

func TestParseTourPartsAndCombineNoTitleOnce(t *testing.T) {
	for _, c := range []struct {
		name string
		text string
		want string
	}{
		{"missing_title", "words\n\nwhy\na.go:1-2\n", "line 1: no title"},
		{"empty_title", "#\n\nwhy\na.go:1-2\n", "line 1: the title is empty"},
		{"empty_text", "", "no title"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, _, ps := ParseTour(c.text)
			msg := ps.Error()
			if !strings.Contains(msg, c.want) {
				t.Fatalf("missing %q in:\n%s", c.want, msg)
			}
			// "no title" must not be repeated by CheckTour on top of parseParts's title error.
			titleLines := 0
			for _, p := range ps {
				if strings.Contains(p, "no title") || strings.Contains(p, "the title is empty") {
					titleLines++
				}
			}
			if titleLines != 1 {
				t.Fatalf("expected 1 title problem, got %d: %v", titleLines, ps)
			}
		})
	}

	title, parts, parsePs := parseTourParts("# T\n\nbad\na.go:5-3\n\ngood\na.go:1-500\n")
	if title != "T" || len(parts) != 1 || len(parsePs) != 1 {
		t.Fatalf("unexpected parseTourParts: title=%q parts=%+v parsePs=%v", title, parts, parsePs)
	}
	all := combineTourProblems(parsePs, CheckTour(title, parts))
	if len(all) != 2 || !strings.Contains(all[0], "must not run backwards") || !strings.Contains(all[1], "names 500 lines (limit 60)") {
		t.Fatalf("unexpected combineTourProblems: %v", all)
	}

	// No-sentence stop is kept in parts, counts toward limits, avoids false "no stops",
	// and reports "has no sentence" only once.
	_, nsParts, nsPs := ParseTour("# T\n\nmissing.go:1-500\n")
	if len(nsParts) != 1 || nsParts[0].Stop == nil {
		t.Fatalf("no-sentence stop dropped: %+v", nsParts)
	}
	nsMsg := nsPs.Error()
	if strings.Contains(nsMsg, "no stops:") || !strings.Contains(nsMsg, "names 500 lines (limit 60)") {
		t.Fatalf("unexpected no-sentence refusal:\n%s", nsMsg)
	}
	sentCount := 0
	for _, p := range nsPs {
		if strings.Contains(p, "has no sentence") {
			sentCount++
		}
	}
	if sentCount != 1 {
		t.Fatalf("expected 1 no-sentence problem, got %d: %v", sentCount, nsPs)
	}
}
