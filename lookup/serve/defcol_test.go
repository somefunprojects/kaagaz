package serve

// Promise 4 through the real index (gopls off), on the reviewer's rig: an
// answer that names two on one line is said, whatever the bytes before
// them, and one on a line of its own lands at its column.

import (
	"strings"
	"testing"
)

func TestSameNameOnOneLineThroughTheIndex(t *testing.T) {
	const two = "type A struct{ Helper int }; type B struct{ Helper int }"
	for _, c := range []struct{ name, src string }{
		{"plain", "package p\n\n" + two + "\n\nvar u = B{}.Helper\n"},
		{"tabs", "package p\n\n\t" + two + "\n\nvar u = B{}.Helper\n"},
		{"non-ASCII", "package p\n\n/* é—🙂 */ " + two + "\n\nvar u = B{}.Helper\n"},
		{"crlf", "package p\r\n\r\n" + two + "\r\n\r\nvar u = B{}.Helper\r\n"},
		{"a byte order mark", "\ufeffpackage p; " + two + "\n\nvar u = B{}.Helper\n"},
	} {
		for _, entry := range []string{"key", "click"} {
			for _, cols := range []int{100, 120, 200} { // an 800 px split, and the two widths of R74
				t.Run(c.name+"/"+entry, func(t *testing.T) {
					r := revmapWindow(t, "a.go", map[string]string{"a.go": c.src})
					r.sf.Resize(cols, 30)
					if entry == "click" {
						r.click("}.Helper")
					} else {
						r.ask("}.Helper")
					}
					m := r.land()
					if m != "not shown: 2 on one line" || r.l.W.SelectedText() != "" {
						t.Fatalf("%q selected, said %q", r.l.W.SelectedText(), m)
					}
					if !strings.Contains(r.screen(), m) {
						t.Fatalf("%q is not on the screen at %d columns", m, cols)
					}
				})
			}
		}
	}
	t.Run("one, after the mark", func(t *testing.T) {
		r := revmapWindow(t, "a.go", map[string]string{
			"a.go": "package p\n\nvar u = Helper\n",
			"b.go": "\ufeffpackage p; func Helper() {}\n",
		})
		r.ask("= Helper")
		if m := r.land(); r.l.W.SelectedText() != "Helper" {
			t.Fatalf("%q selected, said %q", r.l.W.SelectedText(), m)
		}
	})
}
