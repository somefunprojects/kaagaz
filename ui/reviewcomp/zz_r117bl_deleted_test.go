package reviewcomp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/view"
)

// BIG (the front's bar: "a deleted file is ONE item ... its removed text under
// the one cut rule (the first 10 rows, then "⋯ N more removed lines",
// openable)"; "an agent-order stop on base lines inside a deleted file lands").
// canTintCopy (project.go) sends a deleted file to the uncached fallbackCopy
// when its last line has no newline, or its lines end in CR LF, and on any
// part whose causes are not "" (a form feed, an escape). fallbackCopy has no
// Window: the whole file is one flat read-only text with no cut (all 300
// rows, no "⋯ N more" control), no Removed rows to open, and landPlace skips
// a text item with no Window, so an agent-order base: stop in it never lands.
// It is also made again (a new Document, never closed) at every build.
func TestZZR117BLDeletedFileCutRuleWhateverItsEndings(t *testing.T) {
	lines := func(eol string, last bool, extra string) string {
		var b strings.Builder
		for i := range 300 {
			fmt.Fprintf(&b, "gone line %03d%s", i, extra)
			if i < 299 || last {
				b.WriteString(eol)
			}
		}
		return b.String()
	}
	for _, c := range []struct{ name, body string }{
		{"plain", lines("\n", true, "")}, // the control: passes
		{"no final newline", lines("\n", false, "")},
		{"crlf", lines("\r\n", true, "")},
		{"form feed", lines("\n", true, "\f")},
	} {
		t.Run(c.name, func(t *testing.T) {
			doc := buildReviewDocWithDeletes(t,
				map[string]string{"gone.txt": c.body, "keep.txt": "k\n"},
				map[string]string{"gone.txt": "\x00gone", "keep.txt": "k\n"},
			)
			src := New(&memBuffers{docs: map[string]*view.Document{}})
			t.Cleanup(src.Close)
			src.Update(doc, tintOpts(tintTheme()))
			items := findFileTextItems(src.Current(), "gone.txt")
			if len(items) != 1 {
				t.Fatalf("want one text item for the deleted file, got %d", len(items))
			}
			ti := items[0].Text
			if ti.Doc == nil && ti.EnsureDoc != nil {
				ti.EnsureDoc()
			}
			if ti.Window == nil || ti.Doc == nil {
				t.Fatalf("deleted file shown with no Window (the uncached fallback copy: no cut rule, no base: stop lands); EstLines=%d", items[0].EstLines)
			}
			win, ok := ti.Window(ti.Doc.Buf.Snapshot())
			if !ok || len(win.Blocks) != 2 || !win.Blocks[1].Note || len(win.Blocks[0].Lines) != tintRemovedShown {
				t.Fatalf("deleted 300-line file not cut to %d rows + a note: ok=%v blocks=%d", tintRemovedShown, ok, len(win.Blocks))
			}
		})
	}
}
