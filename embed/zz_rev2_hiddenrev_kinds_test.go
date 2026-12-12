package embed

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// The untabbed send on a remote store, and on a file that is a link to a
// file outside the workspace (the person opened and commented it): the
// draft goes, no tab is opened, nothing stays open after.
func TestRev2HiddenRevSendUntabbedKinds(t *testing.T) {
	for _, kind := range []string{"remote store", "link outside", "huge"} {
		t.Run(kind, func(t *testing.T) {
			var o Options
			switch kind {
			case "remote store":
				o = Options{Root: "/mem/ws", Store: newMemStore(map[string]string{"/mem/ws/a.go": sample, "/mem/ws/b.go": "package a\n\nvar B = 2\n"})}
			case "link outside":
				root := localRoot(t)
				out := filepath.Join(t.TempDir(), "real.go")
				if err := os.WriteFile(out, []byte("package a\n\nvar B = 2\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				os.Remove(filepath.Join(root, "b.go"))
				if err := os.Symlink(out, filepath.Join(root, "b.go")); err != nil {
					t.Fatal(err)
				}
				o = Options{Root: root}
			case "huge":
				root := localRoot(t)
				var b strings.Builder
				b.WriteString("package a\n\nvar B = 2\n")
				for b.Len() < 8<<20 {
					b.WriteString("// filler filler filler filler filler filler filler filler\n")
				}
				if err := os.WriteFile(filepath.Join(root, "b.go"), []byte(b.String()), 0o644); err != nil {
					t.Fatal(err)
				}
				o = Options{Root: root}
			}
			r := newRig(t, o)
			r.open("a.go", Lines{})
			r.comment("b.go", Lines{From: 3, To: 3}, "about B")
			revHiddenCloseB(t, r)
			before := tabPaths(r.tabs())
			if err := r.ed.Run(CmdSend); err != nil {
				t.Fatal(err)
			}
			st := r.state("the send's end", func(s State) bool { return s.Batches == 1 || strings.Contains(s.Note, "not sent") })
			if st.Batches != 1 {
				t.Fatalf("refused: %q", st.Note)
			}
			waitFor(t, "the delivery", func() bool { return len(r.h.delivered()) == 1 })
			if it := r.h.delivered()[0].Items[0]; it.Lines.From != 3 || it.Quote != "var B = 2" {
				t.Fatalf("delivered %+v", it)
			}
			waitFor(t, "the send's file let go", func() bool {
				r.settle()
				var open bool
				r.sf.on(func(port.Client, port.Host) { open = r.ed.cl.ws.Load().DocumentOf("b.go") != nil })
				return !open
			})
			if after := tabPaths(r.tabs()); !slices.Equal(before, after) {
				t.Fatalf("tabs moved: %v → %v", before, after)
			}
		})
	}
}
