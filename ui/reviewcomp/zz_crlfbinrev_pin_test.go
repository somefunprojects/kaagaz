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

// cbrBadges is every badge word on the file heads of path in snap, one
// entry per head ("" for a head with none): line endings, byte order mark,
// "diff approximate", "diff failed".
func cbrBadges(snap *Snapshot, path string) []string {
	var out []string
	for i := range snap.Len() {
		it := snap.Item(i)
		if it.Kind != view.Header || it.Head == nil || it.Head.Kind != view.HeadFile {
			continue
		}
		ri := snap.ItemOf(it.ID)
		if ri == nil || (ri.NewPath != path && ri.OldPath != path) {
			continue
		}
		var b []string
		for _, c := range it.Head.Cells {
			if c.Role != view.CellDim {
				continue
			}
			if strings.Contains(c.Text, "line endings") || strings.Contains(c.Text, "byte order mark") || strings.HasPrefix(c.Text, "diff ") {
				b = append(b, c.Text)
			}
		}
		out = append(out, strings.Join(b, " | "))
	}
	return out
}

// cbrRig is a patched source and a rebuilt one over the same buffers,
// reloaded as the ui does (PatchReload, Update where the patch refuses;
// Update for the rebuild).
type cbrRig struct {
	t              *testing.T
	old, now       map[string]string
	bufs           *memBuffers
	opts           Options
	doc            *reviewdoc.Doc
	patched, whole *Source
	taken          []bool
}

func cbrNew(t *testing.T, old, now map[string]string, docBytes map[string][]byte, opts Options) *cbrRig {
	t.Helper()
	r := &cbrRig{t: t, old: old, now: now, bufs: &memBuffers{docs: map[string]*view.Document{}}, opts: opts}
	for p, body := range now {
		if body == "\x00gone" {
			continue
		}
		var d *view.Document
		if b, ok := docBytes[p]; ok {
			var err error
			d, err = view.NewDocumentBytes(b, buffer.Options{})
			if err != nil {
				t.Fatal(err)
			}
		} else {
			d = view.NewDocument(body, buffer.Options{})
		}
		t.Cleanup(d.Close)
		r.bufs.docs[p] = d
	}
	doc := buildReviewDocWithDeletes(t, old, now)
	r.patched, r.whole = New(r.bufs), New(r.bufs)
	t.Cleanup(r.patched.Close)
	t.Cleanup(r.whole.Close)
	r.patched.Update(doc, opts)
	r.whole.Update(doc, opts)
	r.doc = doc
	return r
}

// write puts text (the buffer's text, CRs and all) in path's buffer and
// disk bytes (the file as saved) on disk, then reloads both sources.
func (r *cbrRig) write(path, text, disk string) {
	t := r.t
	t.Helper()
	r.now[path] = disk
	d := r.bufs.docs[path]
	s := d.Buf.Snapshot()
	cs, err := change.New(s.Text().Len(), change.Replace{Start: 0, End: s.Text().Len(), Text: text})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: s.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	r.reload()
}

func (r *cbrRig) reload() {
	t := r.t
	t.Helper()
	prev := r.doc
	next := buildReviewDocWithDeletes(t, r.old, r.now)
	_, ok := r.patched.PatchReload(r.opts, PlanReload(prev, next))
	if !ok {
		r.patched.Update(next, r.opts)
	}
	r.taken = append(r.taken, ok)
	r.whole.Update(next, r.opts)
	r.doc = next
}

func (r *cbrRig) settle() {
	r.t.Helper()
	settle(r.t, r.patched, r.doc, r.opts)
	settle(r.t, r.whole, r.doc, r.opts)
}

// wantBadges checks path's heads say want on both sides.
func (r *cbrRig) wantBadges(when, path string, want []string) {
	r.t.Helper()
	for _, side := range []struct {
		name string
		s    *Source
	}{{"rebuilt", r.whole}, {"patched", r.patched}} {
		if got := cbrBadges(side.s.Current(), path); fmt.Sprint(got) != fmt.Sprint(want) {
			r.t.Errorf("%s: %s %s head badges = %q, want %q (patch taken %v)", when, side.name, path, got, want, r.taken)
		}
	}
}

// want checks path's heads say want on both sides, and that both sides
// show the same rows.
func (r *cbrRig) want(when, path string, want []string) {
	t := r.t
	t.Helper()
	for _, side := range []struct {
		name string
		s    *Source
	}{{"rebuilt", r.whole}, {"patched", r.patched}} {
		got := cbrBadges(side.s.Current(), path)
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s: %s %s head badges = %q, want %q (patch taken %v)", when, side.name, path, got, want, r.taken)
		}
	}
	if gs, ws := dumpShown(r.patched.Current()), dumpShown(r.whole.Current()); gs != ws {
		t.Errorf("%s: patched and rebuilt show different rows (patch taken %v)\n%s", when, r.taken, cbrDiff(gs, ws))
	}
}

func cbrDiff(gs, ws string) string {
	var diff strings.Builder
	gl, wl := strings.Split(gs, "\n"), strings.Split(ws, "\n")
	for i := range max(len(gl), len(wl)) {
		var g, w string
		if i < len(gl) {
			g = gl[i]
		}
		if i < len(wl) {
			w = wl[i]
		}
		if g != w {
			fmt.Fprintf(&diff, "- patched %s\n+ rebuilt %s\n", g, w)
		}
	}
	return diff.String()
}

// cbrSeven is the shrunk walk's review: seven files, a0-a3 changed.
func cbrSeven(t *testing.T) *cbrRig {
	old, now := map[string]string{}, map[string]string{}
	for i, p := range badgeFiles {
		old[p] = badgeBody(i, "unchanged")
		v := "unchanged"
		if i < 4 {
			v = "changed"
		}
		now[p] = badgeBody(i, v)
	}
	return cbrNew(t, old, now, nil, Options{MaxFiles: 3})
}

// TestZZCrlfBinRevPinBinaryHeadHasNoBadge pins R81a: after a3.go goes
// crlf -> binary, a3.go's head carries no badge, rebuilt and patched,
// before and after the tints settle.
func TestZZCrlfBinRevPinBinaryHeadHasNoBadge(t *testing.T) {
	r := cbrSeven(t)
	r.write("a2.go", badgeBody(2, "crlf"), badgeBody(2, "crlf"))
	r.write("a3.go", badgeBody(3, "crlf"), badgeBody(3, "crlf"))
	r.settle()
	r.want("premise, a3.go crlf, settled", "a3.go", []string{"line endings changed"})
	r.write("a3.go", badgeBody(3, "binary"), badgeBody(3, "binary"))
	r.want("a3.go binary", "a3.go", []string{""})
	r.settle()
	r.want("a3.go binary, settled", "a3.go", []string{""})
}
