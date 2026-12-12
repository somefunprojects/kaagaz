package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// BIG. In a wrapped view (Markdown files wrap by default, R83; multibuffers
// too), a match that wraps across more rows than fit in the pane's height
// can never be painted whole. Because view.Editor.seenRange returns false
// whenever e.wrapW > 0 and the match is not wholly inside one painted span,
// Enter in the replace line loops forever showing the match and never
// replaces it.
func TestZZNeonReplaceWrappedTallMatchLoops(t *testing.T) {
	q := strings.Repeat("abcdefghij", 80) // 800 chars; wraps to ~40 rows at 260 px width
	text := "intro\n" + q + "\nend\n"
	w, _, s := newMemWorkspace(t, map[string]string{"a.md": text}, "a.md", nil)
	s.settle()
	if !w.cur.ed.Wrap {
		t.Fatal("setup: expected .md file to wrap by default")
	}
	s.size = port.Point{X: 260, Y: 230}
	s.frame()
	s.openRepl(q, "short")
	s.frame()
	for range 5 {
		s.press(port.KeyEnter, 0)
		s.frame()
		s.frame()
	}
	if strings.Contains(w.Text(), q) {
		t.Fatalf("wrapped tall match in a.md still present after 5 enters with frames (count %q)", w.FindCount())
	}
}
