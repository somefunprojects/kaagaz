package ui

// Promise 4, attacked: the definition the answer names is selected, at its
// column; the first match on the line never stands in for it.

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

func TestDefinitionAtTheAnswersColumn(t *testing.T) {
	const twice = "type A struct{ Helper int }; type B struct{ Helper int }"
	lines := []struct {
		name, disk string
		line       int
		mark       bool
	}{
		{"plain", "package a\n\n" + twice + "\n", 3, false},
		{"tabs", "package a\n\n\t\t" + twice + "\n", 3, false},
		{"non-ASCII", "package a\n\n/* é—🙂 */ " + twice + "\n", 3, false},
		{"non-ASCII between", "package a\n\ntype A struct{ Helper int }; /* é—🙂 */ type B struct{ Helper int }\n", 3, false},
		{"crlf", "package a\r\n\r\n" + twice + "\r\n", 3, false},
		{"a byte order mark", "\ufeff" + twice + "\n", 1, true},
		{"a long line", "package a\n\n/* " + strings.Repeat("—", 300) + " */ " + twice + " // " + strings.Repeat("é", 300) + "\n", 3, false},
	}
	for _, layer := range []string{wire.LayerIndex, wire.LayerGopls} {
		for _, unsaved := range []bool{false, true} {
			for _, ln := range lines {
				for _, which := range []string{"first", "second", "both", "the second twice", "both and another line", "unconverted", "clipped", "no column"} {
					for _, entry := range []string{"key", "click"} {
						t.Run(fmt.Sprintf("%s/unsaved=%v/%s/%s/%s", layer, unsaved, ln.name, which, entry), func(t *testing.T) {
							r := newDefRigOf(t, map[string]string{"a.go": defSrc, "b.go": ln.disk, "c.go": "package a\n\nfunc Helper() {}\n"})
							counted := ln.disk
							if unsaved {
								r.openTab("b.go")
								buf := strings.TrimPrefix(ln.disk, "\ufeff") + "// typed\n"
								r.edit("b.go", buf)
								if layer == wire.LayerGopls {
									counted = buf // gopls is fed the buffer
								}
							}
							raw := strings.Split(counted, "\n")[ln.line-1]
							col1 := strings.Index(raw, "Helper") + 1
							col2 := strings.LastIndex(raw, "Helper") + 1
							hit := func(col int) wire.LookupHit {
								var fed int64
								if unsaved {
									fed = int64(r.w.tabs["b.go"].doc.Buf.Snapshot().Rev())
								}
								return wire.LookupHit{Path: "b.go", Line: ln.line, Col: col, Disk: sha256.Sum256([]byte(ln.disk)), Fed: fed, Stale: unsaved}
							}
							var hits []wire.LookupHit
							switch which {
							case "first":
								hits = append(hits, hit(col1))
							case "second":
								hits = append(hits, hit(col2))
							case "both":
								hits = append(hits, hit(col1), hit(col2))
							case "the second twice":
								hits = append(hits, hit(col2), hit(col2))
							case "both and another line":
								hits = append(hits, hit(col1), hit(col2), wire.LookupHit{Path: "c.go", Line: 3, Col: 6})
							case "unconverted":
								h := hit(col2)
								h.ColsUnconverted = true
								hits = append(hits, h)
							case "clipped":
								hits = append(hits, hit(len(raw)+40))
							case "no column":
								hits = append(hits, hit(0))
							}
							r.navBefore = len(r.w.nav.back)
							var a *defAsked
							if entry == "click" {
								a = r.click("Helper")
							} else {
								at := strings.Index(defSrc, "Helper")
								r.w.cur.ed.SelectRange(r.h, at, at)
								if !r.w.Run(r.h, CmdDefinition) {
									t.Fatal("no key")
								}
								a = r.ask4()
							}
							a.answer <- wire.LookupResult{Layer: layer, Groups: []wire.HitGroup{{Hits: hits}}}
							r.settle()
							r.frame()
							msg := r.w.Message()
							refused := func(why string) {
								t.Helper()
								if r.w.cur.path != "a.go" || msg != "not shown: "+why || r.w.Multibuffer() != nil || len(r.w.nav.back) != r.navBefore || !r.painted(msg) {
									t.Fatalf("want not shown: %s, got %q in %s", why, msg, r.w.cur.path)
								}
							}
							another := which == "both and another line"
							if unsaved && layer == wire.LayerIndex { // R74
								if another {
									if msg != "2 not shown: unsaved" || r.w.Multibuffer() == nil || strings.Contains(r.w.MultibufferDump(), "type B") {
										t.Fatalf("%q", msg)
									}
									return
								}
								refused("unsaved")
								return
							}
							buf := func() (string, int, int) {
								tb := r.w.tabs["b.go"]
								m := tb.ed.Selections().Main()
								return tb.doc.Buf.Snapshot().Text().String(), m.From(), m.To()
							}
							switch which {
							case "first", "second", "the second twice":
								if r.w.cur.path != "b.go" {
									t.Fatalf("not landed: %q", msg)
								}
								text, from, to := buf()
								want := strings.LastIndex(text, "Helper")
								if which == "first" {
									want = strings.Index(text, "Helper")
								}
								if from != want || to != want+len("Helper") {
									t.Fatalf("selected %q at %d, want Helper at %d (%q)", text[from:to], from, want, msg)
								}
							case "both":
								refused("2 on one line")
							case "both and another line":
								d := r.w.MultibufferDump()
								if want := map[string]string{wire.LayerIndex: "3 by name: Helper", wire.LayerGopls: "3 definitions of Helper"}[layer]; msg != want || r.w.Multibuffer() == nil || strings.Count(d, "type B struct") != 1 || !strings.Contains(d, "c.go") {
									t.Fatalf("%q:\n%s", msg, d)
								}
							default: // no column to trust: the whole line, never a match on it
								if layer == wire.LayerGopls && (which != "unconverted" || unsaved) {
									why := "changed"
									if which == "unconverted" {
										why = "unsaved"
									}
									refused(why)
									return
								}
								if r.w.cur.path != "b.go" {
									t.Fatalf("not landed: %q", msg)
								}
								text, from, to := buf()
								if got := text[from:to]; got == "Helper" || !strings.Contains(got, "type A") || !strings.Contains(got, "type B") {
									t.Fatalf("selected %q: want the whole line", got)
								}
							}
						})
					}
				}
			}
		}
	}
}

func (r *defRig) ask4() *defAsked {
	r.t.Helper()
	var a *defAsked
	r.until("the lookup", func() bool {
		r.frame()
		select {
		case a = <-r.asked:
		default:
		}
		return a != nil
	})
	return a
}

// The mark is not in the buffer: a column counted with it never selects
// what stands three bytes on.
func TestDefinitionColumnBesideAByteOrderMark(t *testing.T) {
	disk := "\ufeffvar Helper, qq int\n"
	r := newDefRigOf(t, map[string]string{"a.go": defSrc, "b.go": disk})
	a := r.click("Helper")
	a.answer <- wire.LookupResult{Layer: wire.LayerIndex, Groups: []wire.HitGroup{{Hits: []wire.LookupHit{{
		Path: "b.go", Line: 1, Col: strings.Index(disk, "Helper") + 1, Disk: sha256.Sum256([]byte(disk)),
	}}}}}
	r.settle()
	if got := r.selected(); got != "Helper" {
		t.Fatalf("%q selected", got)
	}
}
