package ui

// rev-calib promise 1, attacked: whose lines an excerpt is counted in lives
// with its set of excerpts, by every route that replaces them, and back.

import (
	"context"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

const (
	countedDisk = "package a\n\nfunc Helper() {}\n\n// four\n// five\n// six\n"
	countedC    = "package a\n\nfunc Helper() {}\n"
)

func (r *defRig) showRefs(refs ...wire.Ref) {
	r.t.Helper()
	ctl := NewControl(r.w, wire.NewHub(nil))
	done := make(chan error, 1)
	go func() {
		_, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowRefs, Refs: refs})
		done <- err
	}()
	if err := r.pumpUntil(done); err != nil {
		r.t.Fatal(err)
	}
	r.settle()
}

func refLine(p string, n int) wire.Ref {
	return wire.Ref{Path: p, Lines: &wire.LineRange{From: n, To: n}}
}

func TestWhoseLinesLivesWithTheExcerpts(t *testing.T) {
	// b.go unsaved: buffer line 6 is the definition, disk line 6 is "// five"
	routes := []struct {
		name string
		do   func(r *defRig)
	}{
		{"dt show", func(r *defRig) { r.showRefs(refLine("b.go", 6), refLine("c.go", 3)) }},
		{"dt search --show", func(r *defRig) { r.showRefs(refLine("c.go", 3), refLine("b.go", 6), refLine("c.go", 1)) }},
		{"a multibuffer opened", func(r *defRig) { r.openMb("b.go:6-6", "c.go:3-3") }},
		{"the host's, the line alone", func(r *defRig) { r.openMb("b.go:6-6") }},
		{"shown twice", func(r *defRig) {
			r.showRefs(refLine("b.go", 6), refLine("c.go", 3))
			r.showRefs(refLine("b.go", 6), refLine("c.go", 3))
		}},
		{"another list, then it: rebind", func(r *defRig) {
			r.openMb("c.go:1-1")
			r.showRefs(refLine("b.go", 6), refLine("c.go", 3))
		}},
		{"from an entered definition", func(r *defRig) {
			r.mbPoint("func Helper")
			if !r.w.mbEnterHere(r.h, r.w.listResults(), 0) {
				r.t.Fatal("cannot enter")
			}
			r.settle()
			r.showRefs(refLine("b.go", 6), refLine("c.go", 3))
		}},
		{"a definition folded first", func(r *defRig) {
			id, _ := r.w.listResults().list.Focused()
			r.w.listResults().m.FoldItem(id)
			r.frame()
			r.showRefs(refLine("b.go", 6), refLine("c.go", 3))
		}},
		{"the definitions edited first", func(r *defRig) {
			b := r.w.tabs["b.go"].ed
			b.ReplaceText(0, 0, "// 0\n")
			r.frame()
			r.showRefs(refLine("b.go", 6), refLine("c.go", 3))
		}},
		{"the multibuffer closed first", func(r *defRig) {
			r.w.CloseMultibuffer(r.h)
			r.showRefs(refLine("b.go", 6), refLine("c.go", 3))
		}},
	}
	for _, before := range []bool{false, true} { // dt show's b.go:6 there before the definitions
		for _, route := range routes {
			name := route.name
			if before {
				name += ", over dt show's"
			}
			t.Run(name, func(t *testing.T) {
				r := newDefRigOf(t, map[string]string{"a.go": defSrc, "b.go": countedDisk, "c.go": countedC})
				var dtTab *vtab // dt show's tab, before the definitions
				r.openTab("b.go")
				r.edit("b.go", "// 1\n// 2\n// 3\n"+countedDisk)
				if before {
					r.showRefs(refLine("b.go", 6), refLine("c.go", 1))
					if d := r.w.MultibufferDump(); !strings.Contains(d, "// five") {
						t.Fatalf("setup: %s", d)
					}
					dtTab = r.w.resultsTab(r.w.listResults())
					r.w.setFocus(r.h, paneLeft)
					r.frame()
				}
				a := r.click("Helper")
				h := lineHit("b.go", 6, countedDisk)
				h.Fed = int64(r.w.tabs["b.go"].doc.Buf.Snapshot().Rev())
				a.answer <- wire.LookupResult{Layer: wire.LayerGopls, Groups: []wire.HitGroup{{Hits: []wire.LookupHit{h, lineHit("c.go", 3, countedC)}}}}
				r.settle()
				d := r.w.MultibufferDump()
				if strings.Count(d, "func Helper() {}") != 2 || strings.Contains(d, "// five") {
					t.Fatalf("the definitions read as disk lines:\n%s", d)
				}
				route.do(r)
				r.frame()
				d = r.w.MultibufferDump()
				if !strings.Contains(d, "// five") || strings.Contains(d, "unfold") {
					t.Fatalf("b.go:6 on the disk is // five; said %q, shows:\n%s", r.w.Message(), d)
				}
				for _, st := range r.w.listResults().m.States() {
					if st.String() != "live" {
						t.Fatalf("an excerpt is %v:\n%s", st, d)
					}
				}
				if route.name == "the multibuffer closed first" {
					return // back has none to show again
				}
				if !r.w.navStep(r.h, false) {
					if !before {
						return
					}
					t.Fatal("no back")
				}
				r.settle()
				r.frame()
				// keys-nav: a list shown by the route is a jump of its own
				// (back shows the definitions first): back on to dt show's
				for range 4 {
					if !before || r.w.listSide() != noSide && r.w.sides[r.w.listSide()].cur == dtTab {
						break
					}
					r.w.navStep(r.h, false)
					r.settle()
					r.frame()
				}
				if before {
					// tabs-a: back shows dt show's tab again, which the second dt show refreshed (same title)
					if d := r.w.MultibufferDump(); !strings.Contains(d, "// five") || r.w.listResults().title != resultsTitle {
						t.Fatalf("back is not the list before, in its own counting:\n%s", d)
					}
				}
			})
		}
	}
}

// An excerpt made again after it was let go follows its text, in the
// counting of its set.
func TestDefinitionsReboundKeepTheirCounting(t *testing.T) {
	r := newDefRigOf(t, map[string]string{"a.go": defSrc, "b.go": "package a\n\nfunc Helper() {} // b\n", "c.go": countedC})
	r.openTab("b.go")
	r.edit("b.go", "// 1\n// 2\npackage a\n\nfunc Helper() {} // b\n// five\n")
	a := r.click("Helper")
	h := lineHit("b.go", 5, "package a\n\nfunc Helper() {} // b\n")
	h.Fed = int64(r.w.tabs["b.go"].doc.Buf.Snapshot().Rev())
	a.answer <- wire.LookupResult{Layer: wire.LayerGopls, Groups: []wire.HitGroup{{Hits: []wire.LookupHit{h, lineHit("c.go", 3, countedC)}}}}
	r.settle()
	defs, title := r.w.listResults().xs, r.w.listResults().title
	cp, crs, _ := parseSpec("c.go:1-1")
	if err := r.w.openResults(r.h, r.w.listResults().by, title, []mbExcerpt{{spec: "c.go:1-1", path: cp, ranges: crs}}, false); err != nil { // b.go's is let go
		t.Fatal(err)
	}
	r.settle()
	ed := r.w.tabs["b.go"].ed
	ed.ReplaceText(0, 0, "// moved\n")
	r.frame()
	if err := r.w.openResults(r.h, r.w.listResults().by, title, defs, false); err != nil {
		t.Fatal(err)
	}
	r.settle()
	if d := r.w.MultibufferDump(); !strings.Contains(d, "func Helper() {} // b") {
		t.Fatalf("the rebind after edits is lost:\n%s", d)
	}
}
