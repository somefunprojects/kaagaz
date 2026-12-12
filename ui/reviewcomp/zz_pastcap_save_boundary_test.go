package reviewcomp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// The save boundary (front, 2026-12-07, the narrow form): a file read with
// unsaved edits is live and not counted; once saved, a rebuild counts it.
// Around the cap (files counted after the saves = MaxFiles-1, MaxFiles,
// MaxFiles+1), with and without a file past the cap at the build (extra
// files, out of the review again in the save's reload), after one
// save and after two (in one reload or two), then a new file the agent
// writes (first in the order or last; its clean tab current or lagging):
// after every reload the patched review answers IsPastCap / IsPastCapCopy,
// and guards each clean tab, as the same history rebuilt whole does.

type sbRig struct {
	t         *testing.T
	old, now  map[string]string
	bufs      *memBuffers
	doc       *reviewdoc.Doc
	patched   *Source
	opts      Options
	taken     int
	refused   int
	refusedAt []string
}

func sbBody(p string, changed bool) string {
	name := strings.NewReplacer(".", "_").Replace(p)
	if changed {
		return fmt.Sprintf("package p\n\nfunc F_%s(x int) int { return 1 }\n", name)
	}
	return fmt.Sprintf("package p\n\nfunc F_%s() int { return 0 }\n", name)
}

// newSBRig: files c00.. changed (in the review), typed ones with unsaved
// edits at the build; pre other files not in the review yet.
func newSBRig(t *testing.T, max, inReview int, typed, pre, extra []string) *sbRig {
	r := &sbRig{t: t, old: map[string]string{}, now: map[string]string{}, opts: Options{MaxFiles: max}}
	r.bufs = &memBuffers{docs: map[string]*view.Document{}}
	for i := range inReview {
		p := fmt.Sprintf("c%02d.go", i)
		r.old[p], r.now[p] = sbBody(p, false), sbBody(p, true)
		r.bufs.docs[p] = view.NewDocument(r.now[p], buffer.Options{})
	}
	for _, p := range extra {
		r.old[p], r.now[p] = sbBody(p, false), sbBody(p, true)
		r.bufs.docs[p] = view.NewDocument(r.now[p], buffer.Options{})
	}
	for _, p := range pre {
		r.old[p], r.now[p] = sbBody(p, false), sbBody(p, false)
		r.bufs.docs[p] = view.NewDocument(r.now[p], buffer.Options{})
	}
	for _, p := range typed {
		d := r.bufs.docs[p]
		s := d.Buf.Snapshot()
		n := s.Text().Len()
		cs, err := change.New(n, change.Replace{Start: n, End: n, Text: "// typing\n"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
	}
	r.doc = buildReviewDocWithDeletes(t, r.old, r.now)
	r.patched = New(r.bufs)
	t.Cleanup(r.patched.Close)
	r.patched.Update(r.doc, r.opts)
	r.check("build")
	return r
}

// revert: p leaves the review (its text the base's again).
func (r *sbRig) revert(p string) {
	r.now[p] = r.old[p]
	r.bufs.docs[p] = view.NewDocument(r.now[p], buffer.Options{})
}

func (r *sbRig) save(p string) {
	r.now[p] = r.bufs.docs[p].Buf.Snapshot().Text().String()
	r.bufs.docs[p] = view.NewDocument(r.now[p], buffer.Options{})
}

// write: the agent writes p on disk; lag: its clean tab still shows the old text.
func (r *sbRig) write(p string, lag bool) {
	r.now[p] = sbBody(p, true)
	if !lag {
		r.bufs.docs[p] = view.NewDocument(r.now[p], buffer.Options{})
	}
}

func (r *sbRig) reload(what string) {
	next := buildReviewDocWithDeletes(r.t, r.old, r.now)
	if _, ok := r.patched.PatchReload(r.opts, PlanReload(r.doc, next)); ok {
		r.taken++
	} else {
		r.refused++
		r.refusedAt = append(r.refusedAt, what+": "+r.patched.Refusal())
		r.patched.Update(next, r.opts)
	}
	r.doc = next
	r.check(what)
}

func (r *sbRig) rows(s *Snapshot) string {
	var b strings.Builder
	for _, it := range r.doc.Items {
		if it.NewPath == "" {
			continue
		}
		d := r.bufs.docs[it.NewPath]
		guarded := !(s.NeedsTabGuard(it.Content) && !d.Modified() && !s.IsPastCap(it.Content))
		fmt.Fprintf(&b, "%s past=%v copy=%v guarded=%v\n", it.NewPath, s.IsPastCap(it.Content), s.IsPastCapCopy(it.Content), guarded)
	}
	return b.String()
}

func (r *sbRig) check(what string) {
	r.t.Helper()
	whole := New(r.bufs)
	defer whole.Close()
	want := r.rows(whole.Update(r.doc, r.opts))
	if got := r.rows(r.patched.Current()); got != want {
		r.t.Fatalf("after %s: patched answers differ from a rebuild\npatched:\n%srebuilt:\n%s", what, got, want)
	}
}

func TestZZPastCapSaveBoundary(t *testing.T) {
	const max = 4
	taken, refused := 0, 0
	for _, counted := range []int{max - 1, max, max + 1} {
		for _, pastAtBuild := range []bool{false, true} {
			for _, saves := range []string{"one", "two-together", "two-apart"} {
				for _, newFirst := range []bool{false, true} {
					for _, lag := range []bool{false, true} {
						typed := []string{"c00.go"}
						if saves != "one" {
							typed = append(typed, "c01.go")
						}
						// at the build the typed files are not counted;
						// with pastAtBuild, extra files put one past the cap
						// then, and leave the review with the first save
						var extra []string
						if pastAtBuild {
							for i := 0; counted-len(typed)+i <= max; i++ {
								extra = append(extra, fmt.Sprintf("y%02d.go", i))
							}
						}
						name := fmt.Sprintf("counted=%d/pastAtBuild=%v/saves=%s/newFirst=%v/lag=%v", counted, pastAtBuild, saves, newFirst, lag)
						t.Run(name, func(t *testing.T) {
							nw := "z_new.go"
							if newFirst {
								nw = "a_new.go"
							}
							r := newSBRig(t, max, counted, typed, []string{nw}, extra)
							if pastAtBuild && !strings.Contains(r.rows(r.patched.Current()), "past=true") {
								t.Fatal("premise: no file past the cap at the build")
							}
							for _, p := range extra {
								r.revert(p)
							}
							switch saves {
							case "one":
								r.save("c00.go")
								r.reload("save c00")
							case "two-together":
								r.save("c00.go")
								r.save("c01.go")
								r.reload("save c00 and c01")
							case "two-apart":
								r.save("c00.go")
								r.reload("save c00")
								r.save("c01.go")
								r.reload("save c01")
							}
							r.write(nw, lag)
							r.reload("write " + nw)
							taken += r.taken
							refused += r.refused
						})
					}
				}
			}
		}
	}
	t.Logf("reloads taken %d, refused %d", taken, refused)
}
