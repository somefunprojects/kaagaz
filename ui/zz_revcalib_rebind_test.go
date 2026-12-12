package ui

// rev-calib, promise 2 and "dt show and the multibuffer rebind": lines
// counted in a buffer and lines counted on the disk are not one excerpt.

import (
	"context"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// BIG, new (passes on editor b641004): a definition's entry, bound to a
// buffer line by Code.Check, has the key and Ranges of dt show's disk line,
// which reuses it (ui/mbuf/mb.go, code; ui/definition.go, defExcerpts).
func TestZZRevcalibShowAfterDefinitionsReadsDiskLines(t *testing.T) {
	const disk = "package a\n\nfunc Helper() {}\n\n// four\n// five\n// six\n"
	for _, defs := range []bool{false, true} {
		name := map[bool]string{false: "control, dt show alone", true: "dt show over gopls's definitions"}[defs]
		t.Run(name, func(t *testing.T) {
			r := newDefRigOf(t, map[string]string{"a.go": defSrc, "b.go": disk, "c.go": "package a\n\nfunc Helper() {}\n"})
			r.openTab("b.go")
			r.edit("b.go", "// 1\n// 2\n// 3\n"+disk) // unsaved: buffer line 6 is the definition, disk line 6 is "// five"
			if defs {
				a := r.click("Helper")
				h := lineHit("b.go", 6, disk)
				h.Fed = int64(r.w.tabs["b.go"].doc.Buf.Snapshot().Rev())
				a.answer <- wire.LookupResult{Layer: wire.LayerGopls, Groups: []wire.HitGroup{{Hits: []wire.LookupHit{h, lineHit("c.go", 3, "package a\n\nfunc Helper() {}\n")}}}}
				r.settle()
				if r.w.Message() != "2 definitions of Helper" {
					t.Fatalf("setup: %q", r.w.Message())
				}
			}
			ctl := NewControl(r.w, wire.NewHub(nil))
			line := func(p string, n int) wire.Ref {
				return wire.Ref{Path: p, Lines: &wire.LineRange{From: n, To: n}}
			}
			done := make(chan error, 1)
			go func() {
				_, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowRefs, Refs: []wire.Ref{line("b.go", 6), line("c.go", 1)}})
				done <- err
			}()
			if err := r.pumpUntil(done); err != nil {
				t.Fatal(err)
			}
			r.settle()
			if d := r.w.MultibufferDump(); !strings.Contains(d, "// five") {
				t.Fatalf("dt show b.go:6 is the disk's %q; said %q and shows:\n%s", "// five", r.w.Message(), d)
			}
		})
	}
}
