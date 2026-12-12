package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// A single definition in an unsaved file (R74): the index counts lines in
// the file on disk, so its answer is never shown there, whatever the edit
// was; gopls counts them in the buffer, and lands.
func TestDefinitionLineInUnsavedFile(t *testing.T) {
	const b = "package a\n\nfunc Helper() {}\n"
	disk := wire.LookupHit{Line: 3, Col: 6, Text: "func Helper() {}"}
	for _, c := range []struct {
		name, layer, text string // text: b.go's buffer when asked
		hit               wire.LookupHit
		want              string // the name selected; "": refused
	}{
		{"index, line added above", wire.LayerIndex, "// new\n" + b, disk, ""},
		{"index, line added right above", wire.LayerIndex, "package a\n\n// doc\nfunc Helper() {}\n", disk, ""},
		{"index, lines removed above", wire.LayerIndex, "func Helper() {}\n", disk, ""},
		{"index, line added below", wire.LayerIndex, b + "// new\n", disk, ""},
		{"index, lines added both sides", wire.LayerIndex, "// new\n" + b + "// new\n", disk, ""},
		{"index, the line renamed", wire.LayerIndex, strings.Replace(b, "Helper", "Other", 1), disk, ""},
		{"index, the line commented out", wire.LayerIndex, strings.Replace(b, "func", "// func", 1), disk, ""},
		{"index, the line deleted", wire.LayerIndex, "package a\n\nvar x int\n", disk, ""},
		{"index, the line twice, one deleted", wire.LayerIndex, "package a\n// x\n", wire.LookupHit{Line: 2, Col: 1}, ""},
		{"index, another text on disk", wire.LayerIndex, "// new\n" + b, wire.LookupHit{Line: 3, Col: 6, Text: "func Helper(n int) {}"}, ""},
		{"index, past the file's end", wire.LayerIndex, "// new\n" + b, wire.LookupHit{Line: 40, Col: 6}, ""},
		{"gopls, a buffer line", wire.LayerGopls, "// new\n" + b, wire.LookupHit{Line: 4, Col: 6, Text: ""}, "Helper"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newDefRig(t)
			for _, name := range []string{"b.go", "a.go"} {
				if err := r.w.Open(r.h, name, nil); err != nil {
					t.Fatal(err)
				}
				r.until(name, func() bool { r.frame(); return r.w.cur.path == name })
				if name == "b.go" {
					r.w.cur.ed.ReplaceText(0, r.w.cur.ed.Len(), c.text)
					r.frame()
				}
			}
			a := r.click("Helper")
			c.hit.Path = "b.go"
			a.answer <- wire.LookupResult{Layer: c.layer, Groups: []wire.HitGroup{{Hits: []wire.LookupHit{c.hit}}}}
			r.settle()
			if c.want == "" {
				if r.w.cur.path != "a.go" || r.w.Message() != "not shown: unsaved" {
					t.Fatalf("shown %q, %q selected, said %q; want it said and not shown", r.w.cur.path, r.selected(), r.w.Message())
				}
			} else if r.w.cur.path != "b.go" || r.selected() != c.want {
				t.Fatalf("shown %q, %q selected, said %q; want %q", r.w.cur.path, r.selected(), r.w.Message(), c.want)
			}
		})
	}
}
