package ui

// Promise 2, attacked: a definition's line, one or several, is read in the
// text it was counted in (gopls: the buffer it is fed; the index: the
// disk), and where that is not known it is said, never another line shown
// as right. Nothing maps a line from one text to another (R74).

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

const lineSrc = "package a\n\nfunc Helper() {}\n\n// — 🙂 tail\n"

func lineFiles() map[string]string {
	return map[string]string{
		"a.go": defSrc, "b.go": lineSrc, "c.go": lineSrc,
		"crlf.go": "package a\r\n\r\nfunc Helper() {} // héllo\r\n",
		"bom.go":  "\ufefffunc Helper() {}\n",
		"asm.s":   "// asm\n\nfunc Helper() {}\n",
	}
}

// diskWrite is another writer's change of the file, seen by no watcher.
func (r *defRig) diskWrite(name, text string) {
	r.t.Helper()
	p := filepath.Join(r.w.cfg.Root, name)
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		r.t.Fatal(err)
	}
	r.g.Store.(*memStore).set(p, text)
}

// merged is diskWrite seen: the open buffer has it.
func (r *defRig) merged(name, text, has string) {
	r.t.Helper()
	r.diskWrite(name, text)
	d := r.w.tabs[name].doc
	d.CheckDisk()
	r.until("the merge", func() bool {
		r.frame()
		return strings.Contains(d.Buf.Snapshot().Text().String(), has) && !d.Busy()
	})
}

func (r *defRig) openTab(name string) {
	r.t.Helper()
	back := r.w.cur
	if err := r.w.Open(r.h, name, nil); err != nil {
		r.t.Fatal(err)
	}
	r.until(name, func() bool { r.frame(); return r.w.cur.path == name })
	r.w.show(back)
	r.w.setFocus(r.h, paneLeft)
	r.frame()
}

func (r *defRig) edit(name, text string) {
	ed := r.w.tabs[name].ed
	ed.ReplaceText(0, ed.Len(), text)
	r.frame()
}

// put is an agent's edit of the buffer: the first old replaced by new.
func (r *defRig) put(name, old, new string) {
	r.t.Helper()
	b := r.w.tabs[name].doc.Buf
	s := b.Snapshot()
	at := strings.Index(s.Text().String(), old)
	if old == "" {
		at = s.Text().Len()
	}
	cs, err := change.New(s.Text().Len(), change.Replace{Start: at, End: at + len(old), Text: new})
	if err != nil {
		r.t.Fatal(err)
	}
	if _, err := b.Apply(buffer.Tx{Actor: view.Agent, Base: s.Rev(), Changes: cs}); err != nil {
		r.t.Fatal(err)
	}
	r.frame()
}

func (r *defRig) save(name string) {
	d := r.w.tabs[name].doc
	d.Save(false)
	d.WaitSave()
	r.until("the save", func() bool { r.frame(); return !d.Busy() && !d.Modified() })
}

// openTabKeep opens name without showing it (no newer file shown: the
// definition stays pending) and edits it.
func (r *defRig) openTabKeep(name, text string) {
	r.t.Helper()
	f, err := r.w.fetch(name, true)
	if err != nil || f == nil {
		r.t.Fatal(err)
	}
	r.until(name, func() bool { r.frame(); return r.w.tabs[name] != nil })
	r.edit(name, text)
}

// lineHit is a hit counted in the file whose bytes are counted (the
// snapshot's, as lookup marks it).
func lineHit(path string, line int, counted string) wire.LookupHit {
	col := 6
	if strings.HasPrefix(counted, "\ufeff") && line == 1 {
		col += 3 // gopls and the index count the mark on the disk
	}
	return wire.LookupHit{Path: path, Line: line, Col: col, Disk: sha256.Sum256([]byte(counted))}
}

func lineUnder(r *defRig) string {
	text := r.w.cur.doc.Buf.Snapshot().Text()
	ln := text.OffsetToPoint(r.w.cur.ed.Selections().Main().Head).Line
	return text.Line(ln).String()
}

func TestDefinitionLinesInTheTextTheyWereCountedIn(t *testing.T) {
	const gopls, index = wire.LayerGopls, wire.LayerIndex
	files := lineFiles()
	above := "// new\n// new\n" + lineSrc
	below := lineSrc + "// more\n"
	renamed := strings.Replace(lineSrc, "Helper", "Other", 1)
	sameNumber := "package a\n/*\nfunc Helper() {}\n" // the comment opened above: the same line, number and name
	far := strings.Repeat("// n\n", 20) + lineSrc
	none := func(*defRig) {}
	open := func(r *defRig) { r.openTab("c.go") }
	dirty := func(text string) func(*defRig) {
		return func(r *defRig) { r.openTab("c.go"); r.edit("c.go", text) }
	}
	for _, c := range []struct {
		name, layer string
		before      func(r *defRig) // before the lookup is asked
		pending     func(r *defRig) // while it is
		hit         wire.LookupHit
		stale       bool   // as lookup marks an index hit in a dirty file
		why         string // "": shown
	}{
		{"gopls, clean, not open", gopls, none, none, lineHit("c.go", 3, lineSrc), false, ""},
		{"gopls, clean, open", gopls, open, none, lineHit("c.go", 3, lineSrc), false, ""},
		{"gopls, unsaved, a buffer line", gopls, dirty(above), none, lineHit("c.go", 5, lineSrc), true, ""},
		{"gopls, unsaved, past the disk's end", gopls, dirty(far), none, lineHit("c.go", 23, lineSrc), true, ""},
		{"gopls, unsaved, saved while pending", gopls, dirty(above), func(r *defRig) { r.save("c.go") }, lineHit("c.go", 5, lineSrc), true, ""},
		{"gopls, unsaved, edited below while pending", gopls, dirty(above), func(r *defRig) { r.put("c.go", "", "// agent\n") }, lineHit("c.go", 5, lineSrc), true, ""},
		{"gopls, unsaved, a line above changed, none moved", gopls, dirty(above), func(r *defRig) { r.put("c.go", "package a", "package ab") }, lineHit("c.go", 5, lineSrc), true, "changed"},
		{"gopls, unsaved, commented out from above", gopls, dirty(below), func(r *defRig) { r.put("c.go", "package a\n\n", "package a\n/*\n") }, lineHit("c.go", 3, lineSrc), true, "changed"},
		{"gopls, unsaved, lines added above, its twin at that number", gopls, dirty(lineSrc + "func Helper() {}\n"), func(r *defRig) { r.put("c.go", "package a\n", "package a\n// agent\n// agent\n// agent\n") }, lineHit("c.go", 6, lineSrc), true, "changed"},
		{"index, a line above changed while pending, none moved", index, open, func(r *defRig) {
			r.merged("c.go", strings.Replace(lineSrc, "package a\n\n", "package a\n/*\n", 1), "/*")
		}, lineHit("c.go", 3, lineSrc), false, "changed"},
		{"gopls, clean, reloaded below while pending", gopls, open, func(r *defRig) { r.merged("c.go", below, "more") }, lineHit("c.go", 3, lineSrc), false, ""},
		{"gopls, unsaved, an agent's edit above while pending", gopls, dirty(above), func(r *defRig) { r.edit("c.go", "// agent\n"+above) }, lineHit("c.go", 5, lineSrc), true, "changed"},
		{"gopls, unsaved, undone while pending", gopls, dirty(above), func(r *defRig) { r.edit("c.go", lineSrc) }, lineHit("c.go", 5, lineSrc), true, "changed"},
		{"gopls, unsaved, the same number under a comment now", gopls, dirty(below), func(r *defRig) { r.edit("c.go", sameNumber) }, lineHit("c.go", 3, lineSrc), true, "changed"},
		{"gopls, unsaved above, undone to the disk's bytes while pending", gopls, func(r *defRig) {
			r.openTab("c.go")
			ed := r.w.tabs["c.go"].ed
			ed.SelectRange(r.h, 0, 0)
			ed.ReplaceText(0, 0, "x")
			r.frame()
		}, func(r *defRig) {
			d := r.w.tabs["c.go"]
			// out of sight (another tab is shown): no key reaches it, and a
			// press would only show it (R52); the undo is the history's
			if _, err := d.doc.Hist.Undo(view.Human); err != nil {
				r.t.Fatal(err)
			}
			r.frame()
			if d.doc.Modified() {
				r.t.Fatal("setup: the undo left it unsaved")
			}
		}, lineHit("c.go", 3, lineSrc), true, "changed"},
		{"gopls, clean, edited above while pending", gopls, open, func(r *defRig) { r.edit("c.go", above) }, lineHit("c.go", 3, lineSrc), false, "changed"},
		{"gopls, opened and edited while pending", gopls, none, func(r *defRig) { r.openTabKeep("c.go", sameNumber) }, lineHit("c.go", 3, lineSrc), false, "changed"},
		{"gopls, past the buffer's end", gopls, dirty(above), none, lineHit("c.go", 99, lineSrc), true, "changed"},
		{"gopls, past the file's end", gopls, none, none, lineHit("c.go", 99, lineSrc), false, "changed"},
		{"gopls, changed on disk while pending, not open", gopls, none, func(r *defRig) { r.diskWrite("c.go", above) }, lineHit("c.go", 3, lineSrc), false, "changed"},
		{"gopls, the same number under a comment on disk", gopls, none, func(r *defRig) { r.diskWrite("c.go", sameNumber) }, lineHit("c.go", 3, lineSrc), false, "changed"},
		{"gopls, reloaded under a comment while pending", gopls, open, func(r *defRig) { r.merged("c.go", sameNumber, "/*") }, lineHit("c.go", 3, lineSrc), false, "changed"},
		{"gopls, open, behind the disk", gopls, func(r *defRig) { r.openTab("c.go"); r.diskWrite("c.go", above) }, none, lineHit("c.go", 5, above), false, "changed"},
		{"gopls, a file it is not fed, unsaved", gopls, func(r *defRig) { r.openTab("asm.s"); r.edit("asm.s", "// x\n\nfunc Helper() {}\n") }, none, lineHit("asm.s", 3, files["asm.s"]), true, "unsaved"},
		{"index, clean, not open", index, none, none, lineHit("c.go", 3, lineSrc), false, ""},
		{"index, clean, open", index, open, none, lineHit("c.go", 3, lineSrc), false, ""},
		{"index, crlf", index, none, none, lineHit("crlf.go", 3, files["crlf.go"]), false, ""},
		{"index, a byte order mark", index, none, none, lineHit("bom.go", 1, files["bom.go"]), false, ""},
		{"index, reloaded below while pending", index, open, func(r *defRig) { r.merged("c.go", below, "more") }, lineHit("c.go", 3, lineSrc), false, ""},
		{"index, reloaded above while pending", index, open, func(r *defRig) { r.merged("c.go", above, "// new") }, lineHit("c.go", 3, lineSrc), false, "changed"},
		{"index, changed on disk while pending, not open", index, none, func(r *defRig) { r.diskWrite("c.go", sameNumber) }, lineHit("c.go", 3, lineSrc), false, "changed"},
		{"index, older than the buffer", index, open, none, lineHit("c.go", 3, renamed), false, "changed"},
		{"index, open, behind the disk", index, func(r *defRig) { r.openTab("c.go"); r.diskWrite("c.go", above) }, none, lineHit("c.go", 5, above), false, "changed"},
		{"index, unsaved below", index, dirty(below), none, lineHit("c.go", 3, lineSrc), true, "unsaved"},
		{"index, unsaved above", index, dirty(above), none, lineHit("c.go", 3, lineSrc), true, "unsaved"},
		{"index, unsaved, saved while pending", index, dirty(below), func(r *defRig) { r.save("c.go") }, lineHit("c.go", 3, lineSrc), false, "unsaved"},
		{"a layer not known, unsaved", "other", dirty(above), none, lineHit("c.go", 3, lineSrc), false, "unsaved"},
	} {
		for _, several := range []bool{false, true} {
			kind := "one"
			if several {
				kind = "mixed several"
			}
			t.Run(c.name+"/"+kind, func(t *testing.T) {
				r := newDefRigOf(t, lineFiles())
				c.before(r)
				hit := c.hit
				hit.Stale = c.stale
				if t := r.w.tabs[hit.Path]; t != nil && t.doc.Modified() {
					hit.Fed = int64(t.doc.Buf.Snapshot().Rev()) // as the feed names it
				}
				a := r.click("Helper")
				c.pending(r)
				hits := []wire.LookupHit{hit}
				if several {
					hits = []wire.LookupHit{lineHit("b.go", 3, lineSrc), hit} // a clean one beside it
				}
				a.answer <- wire.LookupResult{Layer: c.layer, Groups: []wire.HitGroup{{Hits: hits}}}
				r.settle()
				r.frame()
				msg := r.w.Message()
				switch {
				case !several && c.why == "":
					if r.w.cur.path != hit.Path || !strings.Contains(lineUnder(r), "func Helper") || r.selected() != "Helper" {
						t.Fatalf("shown %s, %q, %q", r.w.cur.path, lineUnder(r), msg)
					}
				case !several:
					if r.w.cur.path != "a.go" || msg != "not shown: "+c.why || len(r.w.nav.back) != r.navBefore {
						t.Fatalf("shown %s, %q, %q: want it said and not shown", r.w.cur.path, lineUnder(r), msg)
					}
				default:
					if r.w.Multibuffer() == nil {
						t.Fatalf("nothing shown: %q", msg)
					}
					dump := r.w.MultibufferDump()
					n := strings.Count(dump, "func Helper() {}")
					if c.why == "" && (n != 2 || strings.Contains(msg, "not shown") || strings.Contains(dump, "not shown")) {
						t.Fatalf("%d of 2 shown, %q:\n%s", n, msg, dump)
					}
					if c.why != "" && (n != 1 || msg != "1 not shown: "+c.why || !r.painted(msg)) {
						t.Fatalf("want the clean one, and the other said: %d shown, %q:\n%s", n, msg, dump)
					}
					for _, wrong := range []string{"// new", "Other", "/*", "// agent", "// asm"} {
						if strings.Contains(dump, wrong) {
							t.Fatalf("a wrong line shown as a definition:\n%s", dump)
						}
					}
				}
			})
		}
	}
}

func TestNoneOfSeveralCanBeShown(t *testing.T) {
	r := newDefRigOf(t, lineFiles())
	r.openTab("c.go")
	r.edit("c.go", "// new\n"+lineSrc)
	a := r.click("Helper")
	a.answer <- wire.LookupResult{Layer: wire.LayerIndex, Groups: []wire.HitGroup{{Hits: []wire.LookupHit{
		lineHit("c.go", 3, lineSrc), lineHit("c.go", 1, lineSrc),
	}}}}
	r.settle()
	if msg := r.w.Message(); r.w.Multibuffer() != nil || r.w.cur.path != "a.go" || msg != "not shown: unsaved" {
		t.Fatalf("nothing could be shown, yet: mb %v, %q", r.w.Multibuffer() != nil, msg)
	}
}

// None of them a line of its file, none of the files open: said at the
// landing, not in rows.
func TestNoneOfSeveralIsInItsFile(t *testing.T) {
	r := newDefRigOf(t, lineFiles())
	a := r.click("Helper")
	a.answer <- wire.LookupResult{Layer: wire.LayerGopls, Groups: []wire.HitGroup{{Hits: []wire.LookupHit{
		lineHit("b.go", 90, lineSrc), lineHit("c.go", 91, lineSrc),
	}}}}
	r.settle()
	if msg := r.w.Message(); r.w.Multibuffer() != nil || msg != "not shown: changed" {
		t.Fatalf("mb %v, %q", r.w.Multibuffer() != nil, msg)
	}
}

// An edit between the question and the feed, gone again by the landing:
// gopls counted in a text that is not the one compared.
func TestDefinitionFedAnotherText(t *testing.T) {
	const twins = "package a\n\nfunc Helper() {}\nfunc Helper() {}\n"
	for _, dirty := range []bool{false, true} {
		files := lineFiles()
		files["c.go"] = twins
		r := newDefRigOf(t, files)
		r.openTab("c.go")
		if dirty {
			r.put("c.go", "", "// typed\n")
		}
		a := r.click("Helper")
		r.put("c.go", "package a\n", "package a\n// agent\n") // before the feed
		hit := lineHit("c.go", 4, twins)                      // the first twin, in the text fed
		hit.Stale, hit.Fed = true, int64(r.w.tabs["c.go"].doc.Buf.Snapshot().Rev())
		r.put("c.go", "// agent\n", "") // gone again: line 4 is the second twin
		if !dirty {
			r.save("c.go") // the disk's very bytes again
		}
		a.answer <- wire.LookupResult{Layer: wire.LayerGopls, Groups: []wire.HitGroup{{Hits: []wire.LookupHit{hit}}}}
		r.settle()
		if m := r.w.Message(); r.w.cur.path != "a.go" || m != "not shown: changed" {
			t.Fatalf("unsaved at the question %v: %s, %q", dirty, r.w.cur.path, m)
		}
	}
}

// A file read after the landing that is not the text the lines were
// counted in says so in its row and in the strip: never bound by number.
func TestSeveralTargetChangedBeforeItsRead(t *testing.T) {
	for _, text := range []string{"// agent\n// agent\n" + lineSrc, "package a\n/*\nfunc Helper() {}\n"} {
		r := newDefRigOf(t, lineFiles())
		gate := r.g.gate(filepath.Join(r.w.cfg.Root, "c.go"))
		a := r.click("Helper")
		a.answer <- wire.LookupResult{Layer: wire.LayerGopls, Groups: []wire.HitGroup{{Hits: []wire.LookupHit{
			lineHit("b.go", 3, lineSrc), lineHit("c.go", 3, lineSrc),
		}}}}
		r.until("the landing", func() bool { r.frame(); return r.w.Multibuffer() != nil })
		r.diskWrite("c.go", text)
		close(gate)
		r.settle()
		r.frame()
		d, msg := r.w.MultibufferDump(), r.w.Message()
		if strings.Count(d, "func Helper() {}") != 1 || !strings.Contains(d, "not shown: changed") || msg != "1 not shown: changed" || !r.painted(msg) {
			t.Fatalf("bound by number in another text, %q:\n%s", msg, d)
		}
	}
}

// Past the multibuffer's cap an excerpt is a read-only copy of the disk:
// it is checked as a live one is.
func TestSeveralPastTheCapAreCheckedToo(t *testing.T) {
	files := lineFiles()
	var hits []wire.LookupHit
	var last string
	for i := range 66 {
		last = string(rune('a'+i/26)) + string(rune('a'+i%26)) + "_gen.go"
		files[last] = lineSrc
		hits = append(hits, lineHit(last, 3, lineSrc))
	}
	r := newDefRigOf(t, files)
	a := r.click("Helper")
	r.diskWrite(last, "package a\n/*\nfunc Helper() {}\n")
	a.answer <- wire.LookupResult{Layer: wire.LayerIndex, Groups: []wire.HitGroup{{Hits: hits}}}
	r.settle()
	st := r.w.listResults().m.States()
	if got := st[len(st)-1].String(); got != "gone" {
		t.Fatalf("the changed file past the cap is %q", got)
	}
	if got := st[0].String(); got != "live" {
		t.Fatalf("an unchanged one is %q", got)
	}
	if got := st[len(st)-2].String(); got != "copy" {
		t.Fatalf("an unchanged one past the cap is %q", got)
	}
}

// The definitions, back, and back's multibuffer, after edits: an excerpt
// bound in the buffer follows it, as any other.
func TestSeveralBoundInTheBufferFollowEdits(t *testing.T) {
	r := newDefRigOf(t, lineFiles())
	r.openTab("c.go")
	r.edit("c.go", "// new\n"+lineSrc)
	fed := lineHit("c.go", 4, lineSrc)
	fed.Stale, fed.Fed = true, int64(r.w.tabs["c.go"].doc.Buf.Snapshot().Rev())
	a := r.click("Helper")
	a.answer <- wire.LookupResult{Layer: wire.LayerGopls, Groups: []wire.HitGroup{{Hits: []wire.LookupHit{
		lineHit("b.go", 3, lineSrc), fed,
	}}}}
	r.settle()
	c := r.w.tabs["c.go"].ed
	c.ReplaceText(0, 0, "// agent\n")
	r.w.listResults().m.Rebuild()
	r.frame()
	if d := r.w.MultibufferDump(); strings.Count(d, "func Helper() {}") != 2 || strings.Contains(d, "// agent") {
		t.Fatalf("the excerpt did not follow the edit:\n%s", d)
	}
}

// The checks off the UI goroutine never escape the root.
func TestSeveralOutsideTheRootStillRefused(t *testing.T) {
	r := newDefRigOf(t, lineFiles())
	a := r.click("Helper")
	a.answer <- defAt("b.go", "../outside.go")
	r.settle()
	if r.w.Multibuffer() != nil || !strings.Contains(r.w.Message(), "Failed to show the definition") {
		t.Fatalf("%q", r.w.Message())
	}
}
