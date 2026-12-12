package wire

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// w is n words of "w" joined by sep.
func w(n int, sep string) string { return strings.TrimSuffix(strings.Repeat("w"+sep, n), sep) }

// wordProblems is the problems of ps that are about words or bytes.
func wordProblems(ps TourProblems) []string {
	var out []string
	for _, p := range ps {
		if strings.Contains(p, " words (limit ") || strings.Contains(p, " bytes") {
			out = append(out, p)
		}
	}
	return out
}

// The three limits of words in a tour, at their edges, each refusal naming
// the part, its place, its count and its own limit.
func TestTourWordLimitsAtEdges(t *testing.T) {
	stop := func(text, path string, from, to int) TourPart {
		return TourPart{Text: text, Stop: &Ref{Path: path, Lines: &LineRange{From: from, To: to}}}
	}
	for _, c := range []struct {
		name  string
		title string
		parts []TourPart
		want  string // "" passes
	}{
		{"sentence 80", "T", []TourPart{stop(w(80, " "), "a.go", 1, 2)}, ""},
		{"sentence 81", "T", []TourPart{stop(w(81, " "), "a.go", 1, 2)}, "stop 1 (a.go:1-2)'s sentence has 81 words (limit 80)"},
		{"stop 3 at 91", "T", []TourPart{stop("a", "a.go", 1, 2), stop("b", "b.go", 1, 2), stop(w(91, " "), "pkg/c.go", 2, 9)},
			"stop 3 (pkg/c.go:2-9)'s sentence has 91 words (limit 80)"},
		{"paragraph 60", "T", []TourPart{{Lines: []string{w(30, " "), w(30, " ")}}, stop("why", "a.go", 1, 2)}, ""},
		{"paragraph 61", "T", []TourPart{{Lines: []string{w(30, " "), w(31, " ")}, Line: 3}, stop("why", "a.go", 1, 2)},
			"paragraph 1 (line 3) has 61 words (limit 60)"},
		{"paragraph 2 at 64", "T", []TourPart{{Lines: []string{"x"}, Line: 3}, {Lines: []string{w(64, " ")}, Line: 7}, stop("why", "a.go", 1, 2)},
			"paragraph 2 (line 7) has 64 words (limit 60)"},
		{"title 40", w(40, " "), []TourPart{stop("why", "a.go", 1, 2)}, ""},
		{"title 41", w(41, " "), []TourPart{stop("why", "a.go", 1, 2)}, "the title has 41 words (limit 40)"},
		{"tabs", "T", []TourPart{stop(w(81, "\t"), "a.go", 1, 2)}, "stop 1 (a.go:1-2)'s sentence has 81 words (limit 80)"},
		{"many spaces", "T", []TourPart{stop(w(80, "    "), "a.go", 1, 2)}, ""},
		{"nbsp splits", "T", []TourPart{stop(w(81, " "), "a.go", 1, 2)}, "stop 1 (a.go:1-2)'s sentence has 81 words (limit 80)"},
		{"nbsp 80", "T", []TourPart{stop(w(80, " "), "a.go", 1, 2)}, ""},
		{"cjk one word", "T", []TourPart{stop(strings.Repeat("語", 633), "a.go", 1, 2)}, ""}, // 1,899 bytes
		{"cjk past bytes", "T", []TourPart{stop(strings.Repeat("語", 667), "a.go", 1, 2)}, "stop 1 (a.go:1-2)'s sentence has 2001 bytes (limit 2000)"},
	} {
		got := wordProblems(CheckTour(c.title, c.parts))
		switch {
		case c.want == "" && len(got) > 0:
			t.Errorf("%s: refused: %q", c.name, got)
		case c.want != "" && (len(got) != 1 || got[0] != c.want):
			t.Errorf("%s: got %q, want exactly %q", c.name, got, c.want)
		}
	}
}

// Through the parser, as kgz tour reads a file: the line of each part.
func TestTourWordLimitsParsed(t *testing.T) {
	text := "# T\n\n" + w(60, " ") + "\n\n" + w(61, " ") + "\n\n" + w(80, " ") + "\na.go:1-2\n\n" + w(81, " ") + "\nb.go:3\n"
	_, _, ps := ParseTour(text)
	want := []string{"paragraph 2 (line 5) has 61 words (limit 60)", "stop 2 (b.go:3) (line 10)'s sentence has 81 words (limit 80)"}
	if got := wordProblems(ps); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q, want %q (all: %v)", got, want, ps)
	}
}

// A review order keeps 40 words for its notes and title.
func TestTourWordsOrderKeeps40(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{w(40, " ") + "\na.go:1\n", ""},
		{w(41, " ") + "\na.go:1\n", "stop 1 (a.go:1)'s note has 41 words (limit 40)"},
		{"# " + w(41, " ") + "\n\na.go:1\n", "the title has 41 words (limit 40)"},
	} {
		_, _, ps := ParseOrder(c.text)
		got := strings.Join(ps, "|")
		if c.want == "" && got != "" || c.want != "" && !strings.Contains(got, c.want) {
			t.Errorf("%q: got %q, want %q", c.text[:12], got, c.want)
		}
	}
}

// Every part at its own word limit, every count at its limit: within the
// totals (rows, bytes), so the per-part limits are reachable together with
// plain words. (Every part at its byte limit is not: 37 parts of 2000 bytes
// are past the 64 KiB total, as they were at 40 words.)
func TestTourWordsAllAtLimits(t *testing.T) {
	var b strings.Builder
	b.WriteString("# " + strings.Repeat("title ", TourMaxWords) + "\n\n")
	for i := range TourMaxParagraphs {
		b.WriteString(strings.Repeat("words ", TourMaxParagraph) + "\n\n")
		if i < TourMaxStops {
			b.WriteString(strings.Repeat("sentence ", TourMaxSentence) + "\na.go:" + strconv.Itoa(i+1) + "\n\n")
		}
	}
	_, parts, ps := ParseTour(b.String())
	if len(ps) > 0 || len(parts) != TourMaxParagraphs+TourMaxStops {
		t.Fatalf("%d parts, refused: %v", len(parts), ps)
	}
}

// The example in notes/write-a-tour.md parses, its answer and sentences say
// 30 to 50 words, and its stops name lines that exist.
func TestTourWordsGuideExample(t *testing.T) {
	root := ".."
	doc, err := os.ReadFile(filepath.Join(root, "notes", "write-a-tour.md"))
	if err != nil {
		t.Fatal(err)
	}
	// the example: the lines indented four spaces (or blank) under "An
	// example, without the indent", the indent taken off; no fence, so a
	// model copying it copies none
	_, rest, ok := strings.Cut(string(doc), "\nAn example, without the indent")
	var lines []string
	for _, l := range strings.Split(rest, "\n")[1:] {
		if l != "" && !strings.HasPrefix(l, "    ") {
			break
		}
		lines = append(lines, strings.TrimPrefix(l, "    "))
	}
	ex := strings.Join(lines, "\n")
	if !ok || !strings.Contains(ex, "# ") || strings.Contains(string(doc), "```") {
		t.Fatalf("no unfenced example in notes/write-a-tour.md: %q", ex)
	}
	_, parts, ps := ParseTour(ex)
	if len(ps) > 0 {
		t.Fatalf("the guide's example is refused: %v", ps)
	}
	stops := 0
	for _, p := range parts {
		text := p.Text
		if p.Stop == nil {
			text = strings.Join(p.Lines, " ")
		} else {
			stops++
			src, err := os.ReadFile(filepath.Join(root, p.Stop.Path))
			if err != nil {
				t.Fatal(err)
			}
			if n := strings.Count(string(src), "\n"); p.Stop.Lines.To > n {
				t.Errorf("%s: the file has %d lines", p.Stop, n)
			}
		}
		if n := len(strings.Fields(text)); n < 30 || n > 50 {
			t.Errorf("%q: %d words, want 30 to 50", text, n)
		}
	}
	if stops != 2 || len(parts) != 3 {
		t.Fatalf("%d parts, %d stops: want an answer and two stops", len(parts), stops)
	}
}
