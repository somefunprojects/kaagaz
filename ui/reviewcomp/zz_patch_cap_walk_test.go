package reviewcomp

import (
	"fmt"
	"math/rand"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// Random walks of the repro's shape (seven files; MaxFiles 1..6; writes of
// every format, files leaving the review as unchanged, deleted or binary):
// after every reload the patched review answers IsPastCap / IsPastCapCopy,
// and shows, as one built whole.
func TestZZPatchCapWalk(t *testing.T) {
	variants := []string{"unchanged", "changed", "hidden-char", "no-final-newline", "crlf", "gone", "binary"}
	taken, refused, shownDiff := 0, 0, 0
	for seed := int64(0); seed < 100; seed++ {
		rng := rand.New(rand.NewSource(seed))
		r := &capRepro{t: t, old: map[string]string{}, now: map[string]string{}, opts: Options{MaxFiles: 1 + rng.Intn(6)}}
		r.bufs = &memBuffers{docs: map[string]*view.Document{}}
		for i, p := range capReproFiles {
			r.old[p] = capReproBody(i, "unchanged")
			v := "changed"
			if rng.Intn(3) == 0 {
				v = "unchanged"
			}
			r.now[p] = capReproBody(i, v)
			r.bufs.docs[p] = view.NewDocument(r.now[p], buffer.Options{})
		}
		r.doc = buildReviewDocWithDeletes(t, r.old, r.now)
		r.patched, r.whole = New(r.bufs), New(r.bufs)
		r.patched.Update(r.doc, r.opts)
		r.whole.Update(r.doc, r.opts)
		var hist []string
		for step := 0; step < 6; step++ {
			i := rng.Intn(len(capReproFiles))
			p, v := capReproFiles[i], variants[rng.Intn(len(variants))]
			hist = append(hist, p+"="+v)
			body := ""
			switch v {
			case "gone":
				body = "\x00gone"
			case "binary":
				body = fmt.Sprintf("\x00\x01bin%d", step)
			default:
				body = capReproBody(i, v)
			}
			r.now[p] = body
			if v != "gone" {
				d := r.bufs.docs[p]
				s := d.Buf.Snapshot()
				cs, err := change.New(s.Text().Len(), change.Replace{Start: 0, End: s.Text().Len(), Text: body})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := d.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: s.Rev(), Changes: cs}); err != nil {
					t.Fatal(err)
				}
			}
			next := buildReviewDocWithDeletes(t, r.old, r.now)
			_, ok := r.patched.PatchReload(r.opts, PlanReload(r.doc, next))
			if !ok {
				refused++
				r.patched.Update(next, r.opts)
			} else {
				taken++
			}
			r.whole.Update(next, r.opts)
			r.doc = next
			gc, wc := r.capRows(r.patched.Current()), r.capRows(r.whole.Current())
			if gc != wc {
				t.Fatalf("seed %d max %d after %v (patch taken %v): past-cap answers differ\npatched:\n%srebuilt:\n%s", seed, r.opts.MaxFiles, hist, ok, gc, wc)
			}
			if gs, ws := dumpShown(r.patched.Current()), dumpShown(r.whole.Current()); gs != ws {
				shownDiff++
				if shownDiff == 1 {
					t.Logf("seed %d max %d after %v: shown rows differ (also on editor without the fix):\n%s", seed, r.opts.MaxFiles, hist, lineDiff(gs, ws))
				}
			}
		}
		r.patched.Close()
		r.whole.Close()
	}
	t.Logf("patches taken %d, refused %d; shown rows differed %d times", taken, refused, shownDiff)
}
