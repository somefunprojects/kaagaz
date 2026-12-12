package embed

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// R77 in the embedded editor: one line, plain reasons, the rest behind More.
func TestR77EmbeddedDefaultView(t *testing.T) {
	root := baseRepo(t)
	head := baseGit(t, root, "rev-parse", "HEAD")
	baseWrite(t, root, "a.go", strings.Replace(sample, "return 1", "return 11", 1))
	r := newRig(t, Options{Root: root})
	r.open("a.go", Lines{})
	r.reviewText()
	var dump string
	waitFor(t, "the pane", func() bool {
		r.sf.on(func(port.Client, port.Host) {
			dump = ""
			snap := r.ed.cl.ws.Load().ReviewComposite()
			for i := range snap.Len() {
				if h := snap.Item(i).Head; h != nil {
					for _, c := range h.Cells {
						dump += c.Text + " "
					}
					dump += "\n"
				}
			}
		})
		return strings.Contains(dump, "a.go")
	})
	if !strings.Contains(dump, "Changes since commit "+head[:12]) {
		t.Errorf("what is compared is not said:\n%s", dump)
	}
	for _, never := range []string{"why:", "demoted", "token stream", "base: ", "workspace:", "not committed"} {
		if strings.Contains(dump, never) {
			t.Errorf("%q in the default view:\n%s", never, dump)
		}
	}
}
