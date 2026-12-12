package wire

import (
	"strconv"
	"strings"
	"testing"
)

func TestParseTour(t *testing.T) {
	text := "# How a save reaches disk\r\n\r\nA save is one store call; see ui/x.go:3 in passing.\r\n" +
		"Second line of the answer.\r\n\r\nThe key lands here;\r\nit only asks.\r\n  ui/savekey.go:120-141  \r\n" +
		"The gate.\r\nembed/gate.go:60\r\n"
	title, parts, ps := ParseTour(text)
	if len(ps) > 0 {
		t.Fatal(ps)
	}
	if title != "How a save reaches disk" || len(parts) != 3 {
		t.Fatalf("%q %+v", title, parts)
	}
	if p := parts[0]; p.Stop != nil || len(p.Lines) != 2 || !strings.Contains(p.Lines[0], "ui/x.go:3") || p.Line != 3 {
		t.Fatalf("a reference inside a paragraph is part of it: %+v", p)
	}
	if p := parts[1]; p.Stop == nil || p.Stop.String() != "ui/savekey.go:120-141" || p.Text != "The key lands here; it only asks." {
		t.Fatalf("%+v", p)
	}
	if p := parts[2]; p.Stop == nil || p.Stop.String() != "embed/gate.go:60" || p.Text != "The gate." {
		t.Fatalf("%+v", p)
	}
	if got := TourStops(parts); len(got) != 2 {
		t.Fatal(got)
	}
}

func TestParseTourRefusals(t *testing.T) {
	long := strings.Repeat("word ", TourMaxWords+1)
	longSentence := strings.Repeat("word ", TourMaxSentence+1)
	longPara := strings.Repeat("word ", TourMaxParagraph+1)
	stops := ""
	for i := 1; i <= TourMaxStops+1; i++ {
		stops += "why\na.go:" + strconv.Itoa(i) + "\n"
	}
	for _, c := range []struct{ name, text, want string }{
		{"empty", "", "no title"},
		{"only a title", "# T\n", "no stops"},
		{"no stops", "# T\n\nsome words a.go:3 here\n", "no stops"},
		{"no title", "words\n\nwhy\na.go:1-2\n", "line 1: no title"},
		{"empty title", "#\n\nwhy\na.go:1-2\n", "the title is empty"},
		{"second title", "# T\n\nwhy\na.go:1-2\n\n# U\n", "line 6: a second title"},
		{"no sentence", "# T\n\na.go:1-2\n", "line 3: stop a.go:1-2 has no sentence just above it"},
		{"blank between", "# T\n\nwhy\n\na.go:1-2\n", "has no sentence just above it"},
		{"long sentence", "# T\n\n" + longSentence + "\na.go:1-2\n", "stop 1 (a.go:1-2) (line 3)'s sentence has 81 words (limit 80)"},
		{"long paragraph", "# T\n\n" + longPara + "\n\nwhy\na.go:1-2\n", "paragraph 1 (line 3) has 61 words (limit 60)"},
		{"long title", "# " + long + "\n\nwhy\na.go:1-2\n", "the title has 41 words"},
		{"long stop", "# T\n\nwhy\na.go:1-61\n", "names 61 lines (limit 60)"},
		{"many stops", "# T\n\n" + stops, "13 stops (limit 12)"},
		{"big words", "# T\n\n" + strings.Repeat("x", TourMaxBytes+1) + "\n\nwhy\na.go:1\n", "bytes (limit 2000)"},
	} {
		_, _, ps := ParseTour(c.text)
		if len(ps) == 0 || !strings.Contains(ps.Error(), c.want) {
			t.Errorf("%s: %v", c.name, ps)
		}
	}
	// many reasons are listed up to a bound, then counted
	var b strings.Builder
	b.WriteString("# T\n\nwhy\na.go:1\n")
	for range 30 {
		b.WriteString("\n" + longPara + "\n")
	}
	_, _, ps := ParseTour(b.String())
	if e := ps.Error(); !strings.Contains(e, "(and ") || strings.Count(e, "\n") > maxTourProblems+2 {
		t.Fatal(e)
	}
}

// Any line shaped like a stop is a stop or a refusal, never prose
// (manager ruling 2, 2026-11-28): one shape test decides.
func TestParseTourStopShapedLinesNeverProse(t *testing.T) {
	for _, c := range []struct{ line, want string }{
		{"a.go:5-3", "must not run backwards"},
		{"a.go:0", "1-based"},
		{"a.go:0-4", "1-based"},
		{"a.go:99999999999999999999", "not a number"},
		{"a.go:1-99999999999999999999", "not a number"},
		{"/abs/a.go:1-2", "use a path relative to the worktree"},
		{"/etc/hosts:1", "use a path relative to the worktree"},
		{"noext:3", "missing"}, // shaped like a stop: a stop (the editor then says it is missing)
	} {
		text := "# T\n\nfirst\nb.go:1-2\n\nsecond\n" + c.line + "\n"
		_, parts, ps := ParseTour(text)
		if c.want == "missing" {
			if len(ps) != 0 || len(TourStops(parts)) != 2 {
				t.Errorf("%s: %v %+v", c.line, ps, parts)
			}
			continue
		}
		if len(ps) == 0 || !strings.Contains(ps.Error(), c.want) || !strings.Contains(ps.Error(), "line 7") {
			t.Errorf("%s: %v", c.line, ps)
		}
	}
	// a stop-shaped line with no sentence above refuses too, even in a list
	if _, _, ps := ParseTour("# T\n\nwhy\nb.go:1\nc.go:2-3\n"); len(ps) == 0 {
		t.Error("a second stop under the first has no sentence: refused")
	}
}

func TestCheckTourTotals(t *testing.T) {
	stop := TourPart{Text: "why", Stop: &Ref{Path: "a.go", Lines: &LineRange{From: 1, To: 1}}}
	var parts []TourPart
	for range TourMaxParagraphs {
		parts = append(parts, TourPart{Lines: []string{"x", "y", "z", "w", "v", "u", "t", "s", "r"}})
	}
	parts = append(parts, stop)
	if ps := CheckTour("T", parts); len(ps) == 0 || !strings.Contains(ps.Error(), "rows of words (limit 200)") {
		t.Fatal(ps)
	}
	if ps := CheckTour("T", []TourPart{{Lines: []string{""}}, stop}); len(ps) == 0 || !strings.Contains(ps.Error(), "empty line") {
		t.Fatal(ps)
	}
	if ps := CheckTour("T", []TourPart{{}, stop}); len(ps) == 0 || !strings.Contains(ps.Error(), "no lines") {
		t.Fatal(ps)
	}
}
