package reviewcomp

import (
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// Review of the narrow past-cap form (reviewer, 2026-12-07): random walks
// that really save. Files typed into (unsaved edits), saved, written by the
// agent with the clean tab current or lagging, reverted out of the review,
// deleted, made binary, new files written; one to three of these per
// reload, MaxFiles 1..5. After every reload the patched review answers
// IsPastCap / IsPastCapCopy and guards each clean tab as a rebuild of the
// same state does (sbRig.check).

var pcnFiles = []string{"a.go", "b.go", "c.go", "d.go", "e.go", "f.go", "g.go"}

func (r *sbRig) typeInto(p string) {
	d := r.bufs.docs[p]
	s := d.Buf.Snapshot()
	n := s.Text().Len()
	cs, err := change.New(n, change.Replace{Start: n, End: n, Text: "// typing\n"})
	if err != nil {
		r.t.Fatal(err)
	}
	if _, err := d.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s.Rev(), Changes: cs}); err != nil {
		r.t.Fatal(err)
	}
}

func pcnWalk(t *testing.T, seed int64, steps int) (hist []string) {
	rng := rand.New(rand.NewSource(seed))
	max := 1 + rng.Intn(5)
	r := &sbRig{t: t, old: map[string]string{}, now: map[string]string{}, opts: Options{MaxFiles: max}}
	r.bufs = &memBuffers{docs: map[string]*view.Document{}}
	for _, p := range pcnFiles {
		changed := rng.Intn(3) != 0
		r.old[p], r.now[p] = sbBody(p, false), sbBody(p, changed)
		r.bufs.docs[p] = view.NewDocument(r.now[p], buffer.Options{})
		if changed && rng.Intn(3) == 0 {
			r.typeInto(p)
			hist = append(hist, "typed "+p)
		}
	}
	r.doc = buildReviewDocWithDeletes(t, r.old, r.now)
	r.patched = New(r.bufs)
	t.Cleanup(r.patched.Close)
	r.patched.Update(r.doc, r.opts)
	hist = append([]string{fmt.Sprintf("max=%d", max)}, hist...)
	defer func() {
		if t.Failed() {
			t.Logf("seed %d history: %s", seed, strings.Join(hist, "; "))
		}
	}()
	r.check("build")
	gen := 0
	for step := 0; step < steps; step++ {
		k := 1 + rng.Intn(3)
		var did []string
		for range k {
			p := pcnFiles[rng.Intn(len(pcnFiles))]
			d := r.bufs.docs[p]
			gen++
			switch op := rng.Intn(8); op {
			case 0, 1:
				r.typeInto(p)
				did = append(did, "type "+p)
			case 2, 3:
				if r.now[p] == "\x00gone" {
					continue
				}
				r.now[p] = d.Buf.Snapshot().Text().String()
				r.bufs.docs[p] = view.NewDocument(r.now[p], buffer.Options{})
				did = append(did, "save "+p)
			case 4:
				lag := rng.Intn(2) == 0 || d.Modified()
				r.now[p] = sbBody(p, true) + fmt.Sprintf("// w%d\n", gen)
				if !lag {
					r.bufs.docs[p] = view.NewDocument(r.now[p], buffer.Options{})
				}
				did = append(did, fmt.Sprintf("write %s lag=%v", p, lag))
			case 5:
				if d.Modified() {
					continue
				}
				r.now[p] = r.old[p]
				r.bufs.docs[p] = view.NewDocument(r.now[p], buffer.Options{})
				did = append(did, "revert "+p)
			case 6:
				r.now[p] = "\x00gone"
				did = append(did, "delete "+p)
			case 7:
				r.now[p] = fmt.Sprintf("\x00\x01bin%d", gen)
				if !d.Modified() && rng.Intn(2) == 0 {
					r.bufs.docs[p] = view.NewDocument(r.now[p], buffer.Options{})
				}
				did = append(did, "binary "+p)
			}
		}
		h := strings.Join(did, ", ")
		hist = append(hist, "["+h+"]")
		r.reloadClass(h)
	}
	return hist
}

func TestZZPastCapNarrowWalk(t *testing.T) {
	for seed := int64(0); seed < 300; seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) { pcnWalk(t, seed, 6) })
	}
}

// pcnClass, when set, gets one line per file whose answers differ: the
// direction and whether its tab is clean; the walk goes on (the rig's
// patched review is rebuilt so the next step starts equal).
var pcnClass func(line string)

func (r *sbRig) reloadClass(what string) {
	if pcnClass == nil {
		r.reload(what)
		return
	}
	next := buildReviewDocWithDeletes(r.t, r.old, r.now)
	_, ok := r.patched.PatchReload(r.opts, PlanReload(r.doc, next))
	if !ok {
		r.patched.Update(next, r.opts)
	}
	r.doc = next
	whole := New(r.bufs)
	defer whole.Close()
	ws := whole.Update(r.doc, r.opts)
	gs := r.patched.Current()
	differs := false
	for _, it := range r.doc.Items {
		if it.NewPath == "" {
			continue
		}
		d := r.bufs.docs[it.NewPath]
		gp, wp := gs.IsPastCap(it.Content), ws.IsPastCap(it.Content)
		gc, wc := gs.IsPastCapCopy(it.Content), ws.IsPastCapCopy(it.Content)
		if gp != wp || gc != wc {
			differs = true
			pcnClass(fmt.Sprintf("patched past=%v copy=%v rebuilt past=%v copy=%v modified=%v taken=%v", gp, gc, wp, wc, d.Modified(), ok))
		}
	}
	if differs && os.Getenv("PCN_NOSYNC") == "" {
		r.patched.Update(r.doc, r.opts)
	}
}

func TestZZPastCapNarrowWalkClasses(t *testing.T) {
	if testing.Short() && pcnSeeds == 0 {
		t.Skip("survey: PCN_SEEDS")
	}
	counts := map[string]int{}
	first := map[string]int64{}
	var seed int64
	pcnClass = func(l string) {
		if counts[l] == 0 {
			first[l] = seed
		}
		counts[l]++
	}
	defer func() { pcnClass = nil }()
	for seed = 0; seed < pcnSeeds; seed++ {
		pcnWalk(t, seed, 8)
	}
	for l, n := range counts {
		t.Logf("%5d %s (first seed %d)", n, l, first[l])
	}
}

var pcnSeeds, _ = strconv.ParseInt(os.Getenv("PCN_SEEDS"), 10, 64)
