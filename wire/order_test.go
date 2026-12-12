package wire

import (
	"encoding/json"
	"strings"
	"testing"
)

// A review order is read as a tour is, with its own rules: title and notes
// optional, base-side stops, no free paragraphs, blank text clears.
func TestParseOrder(t *testing.T) {
	title, parts, ps := ParseOrder("# flow\nWhy here.\nsrv/a.go:3-9\nbase:srv/b.go:4\n\nc.go:1-2\n")
	if len(ps) > 0 {
		t.Fatal(ps)
	}
	if title != "flow" || len(parts) != 3 {
		t.Fatalf("%q %+v", title, parts)
	}
	want := []string{"srv/a.go:3-9 Why here.", "base:srv/b.go:4 ", "c.go:1-2 "}
	for i, p := range parts {
		if got := OrderStop(p) + " " + p.Text; got != want[i] {
			t.Errorf("stop %d: %q, want %q", i+1, got, want[i])
		}
	}
	if parts[1].Side != SideBase || parts[0].Side != "" {
		t.Fatalf("sides: %+v", parts)
	}
	if _, parts, ps := ParseOrder("a.go:1\n"); len(ps) > 0 || len(parts) != 1 {
		t.Fatalf("no title: %v %v", parts, ps)
	}
	if _, parts, ps := ParseOrder(" \n\n"); len(ps) > 0 || parts != nil {
		t.Fatalf("blank: %v %v", parts, ps)
	}
	for _, c := range []struct{ text, want string }{
		{"# t\nA paragraph alone.\n\na.go:1\n", "line 2: a paragraph with no stop under it"},
		{"a.go:0\n", "line 1: stop a.go:0: lines are 1-based"},
		{"base::3\n", "no path"},
		{"/abs/a.go:3\n", "use a path relative to the worktree"},
		{strings.Repeat("w ", 41) + "\na.go:1\n", "line 1: stop 1 (a.go:1)'s note has 41 words (limit 40)"},
		{strings.Repeat("a.go:1\n", OrderMaxStops+1), "501 stops (limit 500)"},
	} {
		_, _, ps := ParseOrder(c.text)
		if len(ps) == 0 || !strings.Contains(ps.Error(), c.want) || !strings.HasPrefix(ps.Error(), "the order was not set") {
			t.Errorf("%q: %v, want %q", c.text, ps, c.want)
		}
	}
	// the side crosses the channel
	b, _ := json.Marshal(parts[1])
	var p TourPart
	if err := json.Unmarshal(b, &p); err != nil || p.Side != SideBase {
		t.Fatalf("%s %+v %v", b, p, err)
	}
}

// A tour shows the files as they are: a base-side stop is refused there.
func TestTourRefusesBaseSide(t *testing.T) {
	_, _, ps := ParseTour("# T\nwhy\nbase:a.go:1-2\n")
	if len(ps) != 1 || !strings.Contains(ps.Error(), `"base:" is for kgz review order`) {
		t.Fatalf("%v", ps)
	}
}
