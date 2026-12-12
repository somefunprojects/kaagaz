package reviewcomp

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// r117blDeletedReload is the best of three reloads (a new document of the
// same change) of a review of n deleted files of lines lines each, every line
// ending in tail, with a base reader as the app has (Options.Base), so a
// reload keeps every tint.
func r117blDeletedReload(t *testing.T, n, lines int, tail string) time.Duration {
	t.Helper()
	old, now := map[string]string{}, map[string]string{}
	for i := range n {
		var b strings.Builder
		for j := range lines {
			fmt.Fprintf(&b, "gone %d line %d %s\n", i, j, tail)
		}
		name := fmt.Sprintf("d/f%04d.txt", i)
		old[name], now[name] = b.String(), "\x00gone"
	}
	old["keep.txt"], now["keep.txt"] = "k\n", "k\n"
	doc1 := buildReviewDocWithDeletes(t, old, now)
	doc2 := buildReviewDocWithDeletes(t, old, now)
	src := New(&memBuffers{docs: map[string]*view.Document{}})
	t.Cleanup(src.Close)
	o := tintOpts(tintTheme())
	o.Base = &BaseText{Key: "pinned", Read: func(context.Context, string, int64) ([]byte, error) {
		return nil, fmt.Errorf("not read: the change set holds every base")
	}}
	src.Update(doc1, o)
	for deadline := time.Now().Add(10 * time.Second); src.TintsBusy() && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
	best := time.Duration(1 << 62)
	for _, d := range []*reviewdoc.Doc{doc2, doc1, doc2, doc1} {
		t0 := time.Now()
		src.Update(d, o)
		best = min(best, time.Since(t0))
	}
	return best
}

// BIG (cost, the front's bar "reload cost is flat in deleted copies").
// bindCopy runs canTintCopy on every deleted file at every build: a scan of
// all its bytes (hasNonASCIIOrCtrl), and, when any byte is not ASCII (an
// "é" or "—" in a comment), causesOf(it, it.Lines()): every line of the
// deleted file made again, on the UI goroutine, at every reload, though the
// copy's document and tint are kept. On editor a deleted file's copy was
// kept by key and content (s.copies). The same deleted files, one non-ASCII
// byte per line, should reload in about the time of the ASCII ones.
func TestZZR117BLReloadCostFlatInDeletedNonASCII(t *testing.T) {
	ascii := r117blDeletedReload(t, 60, 2000, "-")
	utf := r117blDeletedReload(t, 60, 2000, "é")
	ratio := float64(utf) / float64(ascii)
	t.Logf("reload of 60 deleted 2,000-line files: ASCII %v, one é per line %v (%.1fx)", ascii, utf, ratio)
	if ratio > 3 {
		t.Fatalf("a non-ASCII byte in deleted files makes the reload %.1fx slower (ASCII %v, é %v): every deleted file's lines are made again at every reload", ratio, ascii, utf)
	}
}

// SMALL (cost, Q6). In a patch (builder.patch), fileChangeKey walks every
// file of the change set at every call: no map, nothing kept. It is called
// once per bound item (tintFor, before makeTint looks for the tint it has,
// so a file's 2,500 items walk 2,500 times) and per badgeTint and bindCopy.
// On editor a patch built the map once (O(files) once). A patch of K items
// of one file is now O(K × files): the R102 open of a folded file of 2,500
// items in a change set of thousands of files. 2,000 asks of one patch
// should cost about the same in a change set of 30 files as of 3,000.
func TestZZR117BLPatchFileChangeWalksEveryFilePerAsk(t *testing.T) {
	ask := func(n int) time.Duration {
		old, now := map[string]string{}, map[string]string{}
		for i := range n {
			name := fmt.Sprintf("f/f%05d.txt", i)
			old[name], now[name] = "a\n", "b\n"
		}
		doc := buildReviewDocWithDeletes(t, old, now)
		src := New(&memBuffers{docs: map[string]*view.Document{}})
		t.Cleanup(src.Close)
		last := fmt.Sprintf("f/f%05d.txt", n-1)
		best := time.Duration(1 << 62)
		for range 3 {
			b := src.patcher(doc, Options{})
			t0 := time.Now()
			for range 2000 {
				if b.fileChange(last) == nil {
					t.Fatalf("premise: no change of %s", last)
				}
			}
			best = min(best, time.Since(t0))
		}
		return best
	}
	small, big := ask(30), ask(3000)
	ratio := float64(big) / float64(small)
	t.Logf("2,000 fileChange asks in one patch: 30 files %v, 3,000 files %v (%.0fx)", small, big, ratio)
	if ratio > 10 {
		t.Fatalf("a patch's fileChange walks the change set per ask: 30 files %v, 3,000 files %v (%.0fx)", small, big, ratio)
	}
}
