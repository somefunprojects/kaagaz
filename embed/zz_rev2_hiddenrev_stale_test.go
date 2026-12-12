package embed

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// rev2 hidden-review: a draft on a file with no tab, the file changed on
// disk after the draft was written and the tab closed. The send reads the
// file itself; what goes out must name where the commented text is now
// (or refuse with a reason and keep the draft), never the old line with
// new text, or a "current" comment on text the person never commented.
func revHiddenCloseB(t *testing.T, r *rig) {
	t.Helper()
	if err := r.ed.Run(CmdTabClose); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "b.go closed, its document let go", func() bool {
		open := true
		r.sf.on(func(port.Client, port.Host) { open = r.ed.cl.ws.Load().DocumentOf("b.go") != nil })
		return !open && slices.Equal(tabPaths(r.tabs()), []string{"a.go"})
	})
}

func TestRev2HiddenRevSendUntabbedFileChangedOnDisk(t *testing.T) {
	cases := []struct {
		name, disk string
		line       int    // where "var B = 2" is now (0: gone)
		quote      string // the commented text
	}{
		{"lines added above", "// one\n// two\npackage a\n\nvar B = 2\n", 5, "var B = 2"},
		{"commented line rewritten", "package a\n\nvar B = 3\n", 0, "var B = 2"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := localRoot(t)
			r := newRig(t, Options{Root: root})
			r.open("a.go", Lines{})
			r.comment("b.go", Lines{From: 3, To: 3}, "about B")
			revHiddenCloseB(t, r)
			if err := os.WriteFile(filepath.Join(root, "b.go"), []byte(c.disk), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := r.ed.Run(CmdSend); err != nil {
				t.Fatal(err)
			}
			st := r.state("the send's end", func(s State) bool {
				return s.Batches == 1 || strings.Contains(s.Note, "not sent")
			})
			if st.Batches == 0 {
				if st.Drafts != 1 {
					t.Fatalf("refused but the draft is gone: note %q drafts %d", st.Note, st.Drafts)
				}
				return // refused with the draft kept: honest
			}
			waitFor(t, "the delivery", func() bool { return len(r.h.delivered()) == 1 })
			it := r.h.delivered()[0].Items[0]
			t.Logf("delivered %+v", it)
			if c.line == 0 {
				if it.Status == "current" || strings.Contains(it.Quote, "var B = 3") {
					t.Fatalf("commented text rewritten on disk, sent as %q quote %q at %v", it.Status, it.Quote, it.Lines)
				}
				return
			}
			if it.Lines.From != c.line || !strings.Contains(it.Quote, c.quote) {
				t.Fatalf("sent at %v quote %q (status %q); the text is at line %d now", it.Lines, it.Quote, it.Status, c.line)
			}
		})
	}
}
