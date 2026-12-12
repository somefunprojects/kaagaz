package serve

// Promise 2 through the real index (gopls off): the snapshot's bytes come
// with each hit, and a file that is not those bytes at the landing is said.

import (
	"crypto/sha256"
	"encoding/json"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

func TestChangedOnDiskThroughTheIndex(t *testing.T) {
	const b = "package p\n\nfunc Helper() {}\n\n// tail\n"
	commented := "package p\n/*\nfunc Helper() {}\n*/\n// tail\n"
	for _, c := range []struct {
		name         string
		open, merged bool
		disk         string
		why          string // "": lands
	}{
		{"as it was, not open", false, false, "", ""},
		{"as it was, open", true, false, "", ""},
		{"changed, not open", false, false, commented, "changed"},
		{"changed, open, not seen yet", true, false, commented, ""}, // the buffer is still the very text the index read
		{"changed, open, merged", true, true, commented, "changed"},
		{"changed below, open, merged", true, true, b + "// more\n", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := revmapWindow(t, "a.go", map[string]string{"a.go": revmapUse, "b.go": b})
			var doc interface {
				CheckDisk()
				Busy() bool
			}
			var text func() string
			if c.open {
				r.open("b.go")
				d := r.l.W.Document()
				doc, text = d, func() string { return d.Buf.Snapshot().Text().String() }
				r.open("a.go")
			}
			r.hold()
			r.ask("= Helper")
			if c.disk != "" {
				r.disk("b.go", c.disk)
			}
			if c.merged {
				doc.CheckDisk()
				r.until("merge", func() bool { return text() == c.disk && !doc.Busy() })
			}
			m := r.land()
			if c.why != "" {
				if m != "not shown: "+c.why || r.l.W.Summary().File != "a.go" {
					t.Fatalf("%q in %s", m, r.l.W.Summary().File)
				}
				return
			}
			r.landed(m, "b.go", "func Helper")
			if strings.Contains(m, "not shown") {
				t.Fatalf("refused: %q", m)
			}
		})
	}
}

func TestTheSnapshotsHashStaysInProcess(t *testing.T) {
	b, err := json.Marshal(wire.LookupHit{Path: "a.go", Disk: sha256.Sum256([]byte("x")), Fed: 7})
	if err != nil || strings.Contains(strings.ToLower(string(b)), "disk") || strings.Contains(strings.ToLower(string(b)), "fed") {
		t.Fatalf("%s, %v", b, err)
	}
}
