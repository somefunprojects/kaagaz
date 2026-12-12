package ui

// rev-calib promises 3 and 4, attacked: bytes that are not the buffer's.

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/somefunprojects/kaagaz/ui/mbuf"
	"github.com/somefunprojects/kaagaz/wire"
)

func utf16LE(s string) string {
	b := []byte{0xff, 0xfe}
	for _, u := range utf16.Encode([]rune(s)) {
		b = append(b, byte(u), byte(u>>8))
	}
	return string(b)
}

func TestColumnsOfTheDiskAndOfTheBuffer(t *testing.T) {
	const line = "var /*é🙂*/\tab, Helper int"
	bom := "\ufeff"
	col := strings.Index(line, "Helper") + 1
	for _, c := range []struct {
		name, disk, layer string
		typed             bool // unsaved: gopls is fed the buffer
		col               int
		unconverted       bool
		why, sel          string
	}{
		{"index, a mark", bom + line + "\n", wire.LayerIndex, false, col + 3, false, "", "Helper"},
		{"gopls, a mark, saved", bom + line + "\n", wire.LayerGopls, false, col + 3, false, "", "Helper"},
		{"gopls, a mark, the buffer fed", bom + line + "\n", wire.LayerGopls, true, col, false, "", "Helper"},
		{"gopls, tabs and non-ASCII, the buffer fed", line + "\n", wire.LayerGopls, true, col, false, "", "Helper"},
		{"gopls, a bad byte before", "/*\xe9*/" + line + "\n", wire.LayerGopls, false, col + 5, false, "not shown: not UTF-8", ""},
		{"index, a bad byte before", "/*\xe9*/" + line + "\n", wire.LayerIndex, false, col + 5, false, "not shown: not UTF-8", ""},
		{"index, UTF-16", utf16LE(line + "\n"), wire.LayerIndex, false, 2*col + 1, false, "not shown: not UTF-8", ""},
		{"gopls, a mark, a bad byte before", bom + "/*\xe9*/" + line + "\n", wire.LayerGopls, false, col + 8, false, "not shown: not UTF-8", ""},
		{"gopls, a real replacement character before", "/*\ufffd*/" + line + "\n", wire.LayerGopls, false, col + 7, false, "", "Helper"},
		{"index, a bad byte on a line above", "// caf\xe9 " + line + "\n", wire.LayerIndex, false, 0, false, "", "line"},
		{"gopls, a bad byte, no column to read", "/*\xe9*/" + line + "\n", wire.LayerGopls, false, 4, true, "", "line"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newDefRigOf(t, map[string]string{"a.go": defSrc, "b.go": c.disk})
			hit := wire.LookupHit{Path: "b.go", Line: 1, Col: c.col, ColsUnconverted: c.unconverted, Disk: sha256.Sum256([]byte(c.disk))}
			if c.typed {
				r.openTab("b.go")
				r.put("b.go", "", "// typed\n")
				hit.Stale, hit.Fed = true, int64(r.w.tabs["b.go"].doc.Buf.Snapshot().Rev())
			}
			a := r.click("Helper")
			a.answer <- wire.LookupResult{Layer: c.layer, Groups: []wire.HitGroup{{Hits: []wire.LookupHit{hit}}}}
			r.settle()
			r.frame()
			msg := r.w.Message()
			switch {
			case c.why != "":
				if msg != c.why || r.w.cur.path != "a.go" || !r.painted(msg) {
					t.Fatalf("%q selected in %s, said %q", r.selected(), r.w.cur.path, msg)
				}
			case c.sel == "line":
				if r.w.cur.path != "b.go" || !strings.Contains(r.selected(), "ab, Helper") {
					t.Fatalf("%q selected, said %q", r.selected(), msg)
				}
			case r.selected() != c.sel:
				t.Fatalf("%q selected, said %q", r.selected(), msg)
			}
		})
	}
}

// A copy past the cap is decoded as the file opens, and is checked by the
// bytes it was read as.
func TestCopiesOfAnyBytes(t *testing.T) {
	const line = "func Helper() {}"
	bom := "\ufeff"
	for name, last := range map[string]string{
		"a mark":            bom + "package a\n\n" + line + "\n",
		"Latin-1":           "package a // caf\xe9\n\n" + line + "\n",
		"Latin-1 after":     "package a\n\n" + line + "\n// caf\xe9\n",
		"a cut sequence":    "package a\n\n" + line + "\n// \xe2\x80",
		"a lone surrogate":  "package a // \xed\xa0\x80\n\n" + line + "\n",
		"a NUL":             "package a // \x00\n\n" + line + "\n",
		"UTF-16":            utf16LE("package a\n\n" + line + "\n"),
		"an odd UTF-16 one": utf16LE("package a\n\n"+line+"\n") + "\x41",
		"empty but a break": "\n\n" + line,
		"UTF-8":             "package a // é—🙂\n\n" + line + "\n",
	} {
		for _, route := range []string{"definitions", "changed to it after the answer", "dt show"} {
			t.Run(name+"/"+route, func(t *testing.T) {
				files := map[string]string{"a.go": defSrc}
				var hits []wire.LookupHit
				var refs []string
				const src = "package a\n\n" + line + "\n"
				for i := range mbuf.DefaultMaxFiles {
					p := fmt.Sprintf("f%02d.go", i)
					files[p] = src
					hits = append(hits, lineHit(p, 3, src))
					refs = append(refs, p+":3-3")
				}
				files["z.go"] = last
				z := lineHit("z.go", 3, last)
				z.ColsUnconverted = true // the line is what is asked here
				if route == "changed to it after the answer" {
					files["z.go"] = src
					z = lineHit("z.go", 3, src)
				}
				r := newDefRigOf(t, files)
				r.w.cfg.Strict = false // counted, as the live editor counts them
				if route == "dt show" {
					r.openMb(append(refs, "z.go:3-3")...)
				} else {
					a := r.click("Helper")
					if route == "changed to it after the answer" {
						r.diskWrite("z.go", last)
					}
					a.answer <- wire.LookupResult{Layer: wire.LayerGopls, Groups: []wire.HitGroup{{Hits: append(hits, z)}}}
					r.settle()
				}
				if n, why := r.w.Panics(); n > 0 {
					t.Fatalf("a copy panicked %d times: %s", n, why)
				}
				st := r.w.listResults().m.States()
				want := "copy"
				if route == "changed to it after the answer" && last != files["z.go"] {
					want = "gone"
				}
				if got := st[len(st)-1].String(); got != want {
					t.Fatalf("the copy is %q, want %q", got, want)
				}
				if want != "copy" {
					return
				}
				snap := r.w.listResults().m.Snapshot()
				it := snap.Item(snap.Len() - 1)
				for i := snap.Len() - 1; i >= 0 && it.Text == nil; i-- {
					it = snap.Item(i)
				}
				bs := it.Text.Doc.Buf.Snapshot()
				if got := strings.TrimRight(bs.Text().Line(2).String(), "\r"); got != line {
					t.Fatalf("the copy's line 3 is %q", got)
				}
			})
		}
	}
}
