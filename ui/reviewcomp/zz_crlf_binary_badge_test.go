package reviewcomp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// Shrunk from a random walk (seed 108 of the patch-cap walk): MaxFiles 3,
// seven files, a0-a3 changed; agent writes reloaded as the ui does
// (PatchReload, Update where the patch refuses): a2.go to crlf, a3.go to
// crlf, then a3.go to binary. A rebuild shows a3.go's head with "line
// endings changed"; the patched review must show the same rows.

var badgeFiles = []string{"a0.go", "a1.go", "a2.go", "a3.go", "a4.go", "a5.go", "z_end_test.go"}

func badgeBody(i int, v string) string {
	switch v {
	case "unchanged":
		return fmt.Sprintf("package p\n\nfunc F%d() int { return 0 }\n", i)
	case "changed":
		return fmt.Sprintf("package p\n\nfunc F%[1]d(x int) int { return %[1]d }\n", i)
	case "hidden-char":
		return fmt.Sprintf("package p\n\nfunc F%d() int { return 1 } // ​\n", i)
	case "crlf":
		return fmt.Sprintf("package p\r\n\r\nfunc F%d() int { return 0 }\r\n", i)
	case "binary":
		return "\x00\x01bin5"
	}
	panic(v)
}

func TestZZCrlfBinaryBadgePatchedEqualsRebuilt(t *testing.T) {
	old, now := map[string]string{}, map[string]string{}
	bufs := &memBuffers{docs: map[string]*view.Document{}}
	for i, p := range badgeFiles {
		old[p] = badgeBody(i, "unchanged")
		v := "unchanged"
		if i < 4 {
			v = "changed"
		}
		now[p] = badgeBody(i, v)
		bufs.docs[p] = view.NewDocument(now[p], buffer.Options{})
	}
	opts := Options{MaxFiles: 3}
	doc := buildReviewDocWithDeletes(t, old, now)
	patched, whole := New(bufs), New(bufs)
	t.Cleanup(patched.Close)
	t.Cleanup(whole.Close)
	patched.Update(doc, opts)
	whole.Update(doc, opts)

	var taken []bool
	for _, w := range [][2]string{
		{"a2.go", "crlf"}, {"a3.go", "crlf"}, {"a3.go", "binary"},
	} {
		i := 0
		for j, q := range badgeFiles {
			if q == w[0] {
				i = j
			}
		}
		body := badgeBody(i, w[1])
		now[w[0]] = body
		d := bufs.docs[w[0]]
		s := d.Buf.Snapshot()
		cs, err := change.New(s.Text().Len(), change.Replace{Start: 0, End: s.Text().Len(), Text: body})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: s.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
		next := buildReviewDocWithDeletes(t, old, now)
		_, ok := patched.PatchReload(opts, PlanReload(doc, next))
		if !ok {
			patched.Update(next, opts)
		}
		taken = append(taken, ok)
		whole.Update(next, opts)
		doc = next
	}
	t.Logf("patch taken per step: %v", taken)

	gs, ws := dumpShown(patched.Current()), dumpShown(whole.Current())
	if gs == ws {
		return
	}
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
	a3Badge := func(dump string) bool {
		for _, l := range strings.Split(dump, "\n") {
			if strings.Contains(l, `"a3.go" 0 "openFile"`) {
				return strings.Contains(l, `"line endings changed"`)
			}
		}
		return false
	}
	t.Errorf("after a3.go went crlf -> binary, shown rows differ; a3.go head says \"line endings changed\": rebuilt %v, patched %v\n%s",
		a3Badge(ws), a3Badge(gs), diff.String())
}
