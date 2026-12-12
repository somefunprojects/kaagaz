package reviewcomp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// Review of the past-cap carve-out's copy reason (reviewer, 2026-12-07,
// delta ed219fc8..1f8def97): around MaxFiles, after a reload, every item
// head (and IsPastCap / IsPastCapCopy) of the patched review equals a
// rebuild's, whatever the order, the kind of change (hidden characters,
// BOM, CRLF, binary), whether the file was in the review before, and with
// a save or a real Hist.Undo between reloads.

const prvZ = "z_test.go" // last in the order (the Tests section)

func prvHidden(p string) string {
	return strings.Replace(sbBody(p, false), "{ return 0 }", "{ return 0 } // \u200b", 1)
}
func prvBOM(p string) string  { return "\ufeff" + sbBody(p, false) }
func prvCRLF(p string) string { return strings.ReplaceAll(sbBody(p, false), "\n", "\r\n") }
func prvBin(p string) string  { return "\x00\x01bin " + p }

// newPrvRig: n changed files c00.., and z in z's state zNow (the base's
// text when zNow is "").
func newPrvRig(t *testing.T, max, n int, zNow string) *sbRig {
	r := &sbRig{t: t, old: map[string]string{}, now: map[string]string{}, opts: Options{MaxFiles: max}}
	r.bufs = &memBuffers{docs: map[string]*view.Document{}}
	for i := range n {
		p := fmt.Sprintf("c%02d.go", i)
		r.old[p], r.now[p] = sbBody(p, false), sbBody(p, true)
		r.bufs.docs[p] = view.NewDocument(r.now[p], buffer.Options{})
	}
	r.old[prvZ], r.now[prvZ] = sbBody(prvZ, false), sbBody(prvZ, false)
	if zNow != "" {
		r.now[prvZ] = zNow
	}
	r.bufs.docs[prvZ] = view.NewDocument(r.now[prvZ], buffer.Options{})
	r.doc = buildReviewDocWithDeletes(t, r.old, r.now)
	r.patched = New(r.bufs)
	t.Cleanup(r.patched.Close)
	r.patched.Update(r.doc, r.opts)
	return r
}

// set: the agent writes p (clean tab current).
func (r *sbRig) set(p, text string) {
	r.now[p] = text
	r.bufs.docs[p] = view.NewDocument(text, buffer.Options{})
}

// prvHeads is every item's head words and past-cap answers.
func (r *sbRig) prvHeads(s *Snapshot) string {
	var b strings.Builder
	for _, it := range r.doc.Items {
		id, ok := s.Head(it.Content)
		if !ok {
			fmt.Fprintf(&b, "%s: no head\n", it.NewPath)
			continue
		}
		i, ok := s.Index(id)
		if !ok {
			fmt.Fprintf(&b, "%s: head not indexed\n", it.NewPath)
			continue
		}
		var w []string
		for _, c := range s.Item(i).Head.Cells {
			w = append(w, c.Text)
		}
		fmt.Fprintf(&b, "%s past=%v copy=%v %s\n", it.NewPath, s.IsPastCap(it.Content), s.IsPastCapCopy(it.Content), strings.Join(w, "|"))
	}
	return b.String()
}

// prvReload reloads and compares every head with a rebuild's.
func (r *sbRig) prvReload(what string) {
	r.t.Helper()
	next := buildReviewDocWithDeletes(r.t, r.old, r.now)
	if _, ok := r.patched.PatchReload(r.opts, PlanReload(r.doc, next)); !ok {
		r.refused++
		r.patched.Update(next, r.opts)
	} else {
		r.taken++
	}
	r.doc = next
	whole := New(r.bufs)
	defer whole.Close()
	want := r.prvHeads(whole.Update(r.doc, r.opts))
	if got := r.prvHeads(r.patched.Current()); got != want {
		r.t.Errorf("after %s (patch taken=%d refused=%d): heads differ\npatched:\n%srebuilt:\n%s", what, r.taken, r.refused, got, want)
	}
}

var prvKinds = []struct {
	name string
	text func(string) string
}{
	{"hidden", prvHidden},
	{"bom", prvBOM},
	{"crlf", prvCRLF},
	{"binary", prvBin},
	{"hidden+crlf", func(p string) string { return strings.ReplaceAll(prvHidden(p), "\n", "\r\n") }},
	{"hidden+bom", func(p string) string { return "\ufeff" + prvHidden(p) }},
	{"lookalike", func(p string) string {
		return strings.Replace(sbBody(p, false), "{ return 0 }", "{ return 0 } // \u0430", 1)
	}},
	{"hidden+real", func(p string) string { return prvHidden(p) + "\nvar Tail = 1\n" }},
}

// (1) not at the cap, at it, past it: z new to the review, each kind.
func TestZZPrvNewFileEachKindAroundCap(t *testing.T) {
	for _, max := range []int{1, 2, 3} {
		for _, n := range []int{max - 1, max, max + 1, max + 2} {
			for _, k := range prvKinds {
				t.Run(fmt.Sprintf("max=%d/n=%d/%s", max, n, k.name), func(t *testing.T) {
					r := newPrvRig(t, max, n, "")
					r.set(prvZ, k.text(prvZ))
					r.prvReload("z written")
				})
			}
		}
	}
}

// (1) the review drops below (or to) the cap on the same reload z is written.
func TestZZPrvNewFileCapDropsSameReload(t *testing.T) {
	for _, max := range []int{1, 2, 3} {
		for _, drop := range []int{1, 2} {
			for _, k := range prvKinds {
				t.Run(fmt.Sprintf("max=%d/drop=%d/%s", max, drop, k.name), func(t *testing.T) {
					r := newPrvRig(t, max, max+1, "")
					for i := range drop {
						p := fmt.Sprintf("c%02d.go", i)
						r.set(p, r.old[p])
					}
					r.set(prvZ, k.text(prvZ))
					r.prvReload("cap drops, z written")
				})
			}
		}
	}
}

// (3) z already in the review: built with kind k, then the cap moves
// (a file reverted, a file added) or z changes kind.
func TestZZPrvInReviewThenCapMoves(t *testing.T) {
	for _, max := range []int{1, 2, 3} {
		for _, n := range []int{max - 1, max, max + 1} {
			for _, k := range prvKinds {
				for _, move := range []string{"revert-c00", "add-c99", "z-real", "z-to-hidden", "c00-rewritten"} {
					t.Run(fmt.Sprintf("max=%d/n=%d/%s/%s", max, n, k.name, move), func(t *testing.T) {
						r := newPrvRig(t, max, n, k.text(prvZ))
						switch move {
						case "revert-c00":
							if n == 0 {
								t.Skip()
							}
							r.set("c00.go", r.old["c00.go"])
						case "add-c99":
							r.old["c99.go"] = sbBody("c99.go", false)
							r.set("c99.go", sbBody("c99.go", true))
						case "z-real":
							r.set(prvZ, sbBody(prvZ, true))
						case "z-to-hidden":
							r.set(prvZ, prvHidden(prvZ)+"// again \u200b\n")
						case "c00-rewritten":
							if n == 0 {
								t.Skip()
							}
							r.set("c00.go", sbBody("c00.go", true)+"// more\n")
						}
						r.prvReload(move)
					})
				}
			}
		}
	}
}

// (4) z written hidden-only at the cap, then typed into and saved, or
// typed into and undone with Hist.Undo, then reloaded; then the cap drops.
func TestZZPrvSaveOrUndoBetweenReloads(t *testing.T) {
	for _, max := range []int{1, 2, 3} {
		for _, n := range []int{max, max + 1} {
			for _, how := range []string{"save", "undo", "save-hidden"} {
				t.Run(fmt.Sprintf("max=%d/n=%d/%s", max, n, how), func(t *testing.T) {
					r := newPrvRig(t, max, n, "")
					r.set(prvZ, prvHidden(prvZ))
					r.prvReload("z written hidden")
					d := r.bufs.docs[prvZ]
					s := d.Buf.Snapshot()
					var rep change.Replace
					switch how {
					case "save-hidden":
						i := strings.Index(s.Text().String(), "// \u200b") + 3
						rep = change.Replace{Start: i, End: i, Text: "\u200b"}
					default:
						l := s.Text().Len()
						rep = change.Replace{Start: l, End: l, Text: "// typing\n"}
					}
					cs, err := change.New(s.Text().Len(), rep)
					if err != nil {
						t.Fatal(err)
					}
					if _, err := d.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s.Rev(), Changes: cs}); err != nil {
						t.Fatal(err)
					}
					r.prvReload("z typed into")
					switch how {
					case "undo":
						d.Hist.Undo(view.Human)
						if d.Buf.Snapshot().Text().String() != r.now[prvZ] {
							t.Fatal("premise: undo did not restore the read text")
						}
					default:
						r.now[prvZ] = d.Buf.Snapshot().Text().String()
						r.bufs.docs[prvZ] = view.NewDocument(r.now[prvZ], buffer.Options{})
					}
					r.prvReload(how)
					r.set("c00.go", r.old["c00.go"])
					r.prvReload("c00 reverted")
				})
			}
		}
	}
}

// (5) two hidden-only files new on one reload, and a hidden-only file
// first in the order (before the waiting file).
func TestZZPrvTwoHiddenNewAndOrder(t *testing.T) {
	for _, max := range []int{1, 2, 3} {
		for _, n := range []int{max - 1, max, max + 1} {
			for _, first := range []string{"a_first.go", "y_mid.go"} {
				t.Run(fmt.Sprintf("max=%d/n=%d/%s", max, n, first), func(t *testing.T) {
					r := newPrvRig(t, max, n, "")
					r.old[first] = sbBody(first, false)
					r.set(first, sbBody(first, false))
					// first in the review's doc only after it changes; built clean
					r.doc = buildReviewDocWithDeletes(t, r.old, r.now)
					r.patched.Update(r.doc, r.opts)
					r.set(first, prvHidden(first))
					r.set(prvZ, prvHidden(prvZ))
					r.prvReload("two hidden written")
					r.set(first, r.old[first])
					r.prvReload("first reverted")
				})
			}
		}
	}
}
