package embed

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Front's ruling (2026-11-26): a draft the person wrote is never refused
// because of the editor's own loading state. A draft on a file with no tab
// (and no view holding it: the review not shown reads nothing) is sent: the
// send reads the file itself, off the UI goroutine, opens no tab and moves
// none. If the file is truly gone, the send says so and keeps the draft.
func TestSendDraftOnFileWithNoTab(t *testing.T) {
	for _, gone := range []bool{false, true} {
		name := "open nowhere"
		if gone {
			name = "deleted on disk"
		}
		t.Run(name, func(t *testing.T) {
			root := localRoot(t)
			r := newRig(t, Options{Root: root})
			r.open("a.go", Lines{})
			r.comment("b.go", Lines{From: 3, To: 3}, "about B")
			if err := r.ed.Run(CmdTabClose); err != nil { // b.go, the tab with the keys
				t.Fatal(err)
			}
			waitFor(t, "b.go closed, its document let go", func() bool {
				open := true
				r.sf.on(func(port.Client, port.Host) { open = r.ed.cl.ws.Load().DocumentOf("b.go") != nil })
				return !open && slices.Equal(tabPaths(r.tabs()), []string{"a.go"})
			})
			if gone {
				if err := os.Remove(filepath.Join(root, "b.go")); err != nil {
					t.Fatal(err)
				}
			}
			before := tabPaths(r.tabs())
			if err := r.ed.Run(CmdSend); err != nil {
				t.Fatal(err)
			}
			if gone {
				st := r.state("the refusal", func(s State) bool { return strings.Contains(s.Note, "not sent") })
				if !strings.Contains(st.Note, "file deleted or renamed") || st.Drafts != 1 || len(r.h.delivered()) != 0 {
					t.Fatalf("a gone file's draft: note %q, drafts %d, delivered %d", st.Note, st.Drafts, len(r.h.delivered()))
				}
			} else {
				st := r.state("the batch", func(s State) bool { return s.Batches == 1 && s.Drafts == 0 })
				if strings.Contains(st.Note, "not sent") {
					t.Fatalf("refused: %q", st.Note)
				}
				waitFor(t, "the delivery", func() bool { return len(r.h.delivered()) == 1 })
				b := r.h.delivered()[0]
				if len(b.Items) != 1 || b.Items[0].Path != "b.go" || b.Items[0].Body != "about B" {
					t.Fatalf("delivered %+v", b.Items)
				}
			}
			r.settle()
			if after := tabPaths(r.tabs()); !slices.Equal(before, after) {
				t.Fatalf("the send moved the tabs: %v → %v", before, after)
			}
			var open bool
			r.sf.on(func(port.Client, port.Host) { open = r.ed.cl.ws.Load().DocumentOf("b.go") != nil })
			if open {
				t.Fatal("the file read for the send stays open after it")
			}
		})
	}
}
