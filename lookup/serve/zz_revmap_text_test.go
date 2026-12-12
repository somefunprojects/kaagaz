package serve

// ffeced7 takes an equal line for the same definition. What a Go line
// declares is decided by the lines above it, so an equal line can be a
// comment, a string, a call or another type's field.

import (
	"strings"
	"testing"
)

type revmapCase struct {
	name, src string
	edits     [][2]string // typed, in order: the only old, replaced by new
	use       string      // asked at the Helper in it
	def       string      // the true definition in the buffer, "": none
}

func revmapRun(t *testing.T, cases []revmapCase) {
	for _, c := range cases {
		entries := []string{"key"}
		if !strings.ContainsAny(c.use, "\t\r\n") {
			entries = append(entries, "click")
		}
		for _, entry := range entries {
			t.Run(c.name+"/"+entry, func(t *testing.T) {
				r := revmapWindow(t, "a.go", map[string]string{"a.go": c.src})
				for _, e := range c.edits {
					r.edit(e[0], e[1])
				}
				if entry == "click" {
					r.click(c.use)
				} else {
					r.ask(c.use)
				}
				r.landed(r.land(), "a.go", c.def)
			})
		}
	}
}

// BIG, older than ffeced7 (the clean row). Two definitions on one line
// are one hit at the first's column: A's field is shown for B's.
func TestZZRevmapSameNameTwiceOnOneLine(t *testing.T) {
	const src = "package p\n\ntype A struct{ Helper int }; type B struct{ Helper int }\n\nvar u = B{}.Helper\n"
	revmapRun(t, []revmapCase{
		{"unsaved", src, [][2]string{{"package p", "// typed\npackage p"}}, "}.Helper", "type B struct{ Helper"},
		{"clean", src, nil, "}.Helper", "type B struct{ Helper"},
	})
}
