package serve

// rev-calib promise 3, attacked through the real index: a column is read in
// the bytes it was counted in, or the definition is not shown.

import (
	"crypto/sha256"
	"strings"
	"testing"
)

func TestColumnInTheBytesItWasCountedIn(t *testing.T) {
	const notUTF8 = "not shown: not UTF-8"
	lines := []struct {
		name, src string
		why       string // "": lands on Helper
	}{
		{"plain", "package p\n\nvar ab, Helper = 1, 2\n", ""},
		{"tabs before", "package p\n\nvar (\n\t\tab,\tHelper = 1, 2\n)\n", ""},
		{"non-ASCII before", "package p\n\nvar /* é—🙂 */ ab, Helper = 1, 2\n", ""},
		{"a real replacement character before", "package p\n\nvar /* \ufffd */ ab, Helper = 1, 2\n", ""},
		{"a bad byte after the name", "package p\n\nvar ab, Helper = 1, 2 // caf\xe9\n", ""},
		{"a bad byte on another line", "package p\n\nvar ab, Helper = 1, 2\n\n// caf\xe9\n", ""},
		{"a bad byte before", "package p\n\nvar /* \xe9 */ ab, Helper = 1, 2\n", notUTF8},
		{"a cut sequence before", "package p\n\nvar /* \xe2\x80 */ ab, Helper = 1, 2\n", notUTF8},
		{"no mark, the name on line 1", "package p; var ab, Helper = 1, 2\n", ""},
		{"a mark", "\ufeffpackage p; var ab, Helper = 1, 2\n", ""},
		{"a mark, tabs and non-ASCII", "\ufeffpackage p; /*é🙂*/\tvar ab, Helper = 1, 2\n", ""},
		{"a mark, a bad byte after", "\ufeffpackage p; var ab, Helper = 1, 2 // \xe9\n", ""},
		{"a mark, the name on line 3", "\ufeffpackage p\n\nvar ab, Helper = 1, 2\n", ""},
	}
	bom := "\ufeff"
	for _, ln := range lines {
		for _, how := range []string{"not open", "open", "merged, the mark toggled", "reloaded, the mark toggled", "toggled after the answer"} {
			toggles := strings.Contains(how, "toggled")
			if toggles && strings.Contains(ln.name, "bad byte") || toggles && strings.Contains(ln.name, "cut sequence") {
				continue // a file that is no text is never merged or reloaded
			}
			t.Run(ln.name+"/"+how, func(t *testing.T) {
				r := revmapWindow(t, "a.go", map[string]string{"a.go": "package p\n\nvar u = Helper\n", "b.go": ln.src})
				now := bom + ln.src + "// agent\n"
				if rest, had := strings.CutPrefix(ln.src, bom); had {
					now = rest + "// agent\n"
				}
				change := func() {}
				if how != "not open" {
					r.open("b.go")
					d := r.l.W.Document()
					change = func() {
						r.disk("b.go", now)
						if how == "reloaded, the mark toggled" {
							d.Reload()
						} else {
							d.CheckDisk()
						}
						r.until("the disk's bytes seen", func() bool {
							h, ok := d.SeenHash()
							return ok && h == sha256.Sum256([]byte(now)) && !d.Busy()
						})
					}
					if toggles && how != "toggled after the answer" {
						change()
					}
					r.open("a.go")
				}
				if how == "toggled after the answer" {
					r.hold() // the index answers in the old bytes; the buffer is then of the new
				}
				r.ask("= Helper")
				if how == "toggled after the answer" {
					change()
				}
				msg := r.land()
				got := r.l.W.SelectedText()
				if ln.why != "" {
					if msg != ln.why || r.l.W.Summary().File != "a.go" {
						t.Fatalf("%q selected, said %q: want %q", got, msg, ln.why)
					}
					return
				}
				if got != "Helper" || strings.Contains(msg, "not shown") {
					t.Fatalf("%q selected, said %q: want Helper", got, msg)
				}
			})
		}
	}
}
