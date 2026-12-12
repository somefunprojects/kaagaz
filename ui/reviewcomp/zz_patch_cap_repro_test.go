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

// The shrunk case of TestProtoPatchSettlesToFresh (seed 1, TEST-GUARDS.md
// 2.4), fixed in place: seven files, MaxFiles 3, every file changed; four
// agent writes of odd-format files, each reloaded as the ui does
// (PatchReload, Update where the patch refuses). The patched review must
// answer IsPastCap / IsPastCapCopy, and show, what the same history
// rebuilt whole at every reload does.

var capReproFiles = []string{"a0.go", "a1.go", "a2.go", "a3.go", "a4.go", "a5.go", "z_end_test.go"}

func capReproBody(i int, v string) string {
	switch v {
	case "unchanged":
		return fmt.Sprintf("package p\n\nfunc F%d() int { return 0 }\n", i)
	case "changed":
		return fmt.Sprintf("package p\n\nfunc F%[1]d(x int) int { return %[1]d }\n", i)
	case "hidden-char":
		return fmt.Sprintf("package p\n\nfunc F%d() int { return 1 } // ​\n", i)
	case "no-final-newline":
		return fmt.Sprintf("package p\n\nfunc F%d() int { return 0 }", i)
	case "crlf":
		return fmt.Sprintf("package p\r\n\r\nfunc F%d() int { return 0 }\r\n", i)
	}
	panic(v)
}

type capRepro struct {
	t           *testing.T
	old, now    map[string]string
	bufs        *memBuffers
	doc         *reviewdoc.Doc
	patched     *Source
	whole       *Source
	opts        Options
	patchRefuse []bool
}

func newCapRepro(t *testing.T) *capRepro {
	r := &capRepro{t: t, old: map[string]string{}, now: map[string]string{}, opts: Options{MaxFiles: 3}}
	r.bufs = &memBuffers{docs: map[string]*view.Document{}}
	for i, p := range capReproFiles {
		r.old[p] = capReproBody(i, "unchanged")
		v := "changed"
		if i == len(capReproFiles)-1 {
			v = "unchanged"
		}
		r.now[p] = capReproBody(i, v)
		r.bufs.docs[p] = view.NewDocument(r.now[p], buffer.Options{})
	}
	r.doc = buildReviewDocWithDeletes(t, r.old, r.now)
	r.patched, r.whole = New(r.bufs), New(r.bufs)
	t.Cleanup(r.patched.Close)
	t.Cleanup(r.whole.Close)
	r.patched.Update(r.doc, r.opts)
	r.whole.Update(r.doc, r.opts)
	return r
}

func (r *capRepro) write(p, v string) {
	i := 0
	for j, q := range capReproFiles {
		if q == p {
			i = j
		}
	}
	body := capReproBody(i, v)
	r.now[p] = body
	d := r.bufs.docs[p]
	s := d.Buf.Snapshot()
	cs, err := change.New(s.Text().Len(), change.Replace{Start: 0, End: s.Text().Len(), Text: body})
	if err != nil {
		r.t.Fatal(err)
	}
	if _, err := d.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: s.Rev(), Changes: cs}); err != nil {
		r.t.Fatal(err)
	}
	next := buildReviewDocWithDeletes(r.t, r.old, r.now)
	_, ok := r.patched.PatchReload(r.opts, PlanReload(r.doc, next))
	if !ok {
		r.patched.Update(next, r.opts)
	}
	r.patchRefuse = append(r.patchRefuse, !ok)
	r.whole.Update(next, r.opts)
	r.doc = next
}

// capRows is, per file, what IsPastCap / IsPastCapCopy say of its items.
func (r *capRepro) capRows(s *Snapshot) string {
	var b strings.Builder
	for _, it := range r.doc.Items {
		if it.NewPath == "" {
			continue
		}
		fmt.Fprintf(&b, "%s past=%v copy=%v\n", it.NewPath, s.IsPastCap(it.Content), s.IsPastCapCopy(it.Content))
	}
	return b.String()
}

func TestZZPatchCapReproPatchedEqualsRebuilt(t *testing.T) {
	r := newCapRepro(t)
	r.write("a2.go", "no-final-newline")
	r.write("a1.go", "hidden-char")
	r.write("a3.go", "crlf")
	r.write("a5.go", "crlf")
	t.Logf("patch refused per step: %v", r.patchRefuse)

	got, want := r.patched.Current(), r.whole.Current()
	fresh := New(r.bufs)
	t.Cleanup(fresh.Close)
	brandNew := fresh.Update(r.doc, r.opts)

	gc, wc, nc := r.capRows(got), r.capRows(want), r.capRows(brandNew)
	if gc != wc || gc != nc {
		t.Errorf("past-cap answers differ\npatched:\n%srebuilt:\n%sbrand-new:\n%s", gc, wc, nc)
	}
	if gs, ws := dumpShown(got), dumpShown(want); gs != ws {
		t.Errorf("shown rows differ (patched vs rebuilt):\n%s", lineDiff(gs, ws))
	}
}

func lineDiff(a, b string) string {
	al, bl := strings.Split(a, "\n"), strings.Split(b, "\n")
	var out strings.Builder
	for i := range max(len(al), len(bl)) {
		var x, y string
		if i < len(al) {
			x = al[i]
		}
		if i < len(bl) {
			y = bl[i]
		}
		if x != y {
			fmt.Fprintf(&out, "- patched %s\n+ rebuilt %s\n", x, y)
		}
	}
	return out.String()
}
