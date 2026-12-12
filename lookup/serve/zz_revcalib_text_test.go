package serve

// rev-calib, promise 2, through the real index (gopls off): the same bytes
// are not the same columns when the buffer holds another decoding of them.

import (
	"crypto/sha256"
	"strings"
	"testing"
)

// BIG, new for a dropped mark (that case passes on editor b641004; an added
// one fails there too): inBuffer asks the buffer's Format, which stays as
// opened over a merge or reload (ui/definition.go, inBuffer).
func TestZZRevcalibColumnAfterTheByteOrderMarkChanged(t *testing.T) {
	const line = "package p; var b, Helper int\n"
	for _, c := range []struct{ name, opened, now string }{
		{"control, the mark kept", "\ufeff" + line, "\ufeff" + line + "// agent\n"},
		{"control, no mark", line, line + "// agent\n"},
		{"the agent dropped the mark", "\ufeff" + line, line + "// agent\n"},
		{"the agent added a mark", line, "\ufeff" + line + "// agent\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := revmapWindow(t, "a.go", map[string]string{"a.go": "package p\n\nvar u = Helper\n", "b.go": c.opened})
			r.open("b.go")
			r.disk("b.go", c.now)
			d := r.l.W.Document()
			d.CheckDisk()
			r.until("the merge", func() bool {
				h, ok := d.SeenHash()
				return ok && h == sha256.Sum256([]byte(c.now)) && !d.Busy()
			})
			if d.Modified() {
				t.Fatal("setup: not clean")
			}
			r.open("a.go")
			r.ask("= Helper")
			msg := r.land()
			if got := r.l.W.SelectedText(); !strings.Contains(msg, "not shown") && got != "Helper" {
				t.Fatalf("%q selected as the definition of Helper (%q)", got, msg)
			}
		})
	}
}

// BIG, older: sameText takes equal bytes for equal text, but each bad byte
// is three in the buffer (ui/definition.go, sameText, inBuffer).
func TestZZRevcalibColumnAfterInvalidUTF8(t *testing.T) {
	for _, c := range []struct{ name, comment string }{
		{"control, UTF-8", "résumé"},
		{"Latin-1", "r\xe9sum\xe9"}, // each byte is three in the buffer
	} {
		t.Run(c.name, func(t *testing.T) {
			r := revmapWindow(t, "a.go", map[string]string{
				"a.go": "package p\n\nvar u = Helper\n",
				"b.go": "package p\n\nvar /* " + c.comment + " */ ab, Helper = 1, 2\n",
			})
			r.ask("= Helper")
			msg := r.land()
			if got := r.l.W.SelectedText(); !strings.Contains(msg, "not shown") && got != "Helper" {
				t.Fatalf("%q selected as the definition of Helper (%q)", got, msg)
			}
		})
	}
}
