package embed

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

// R80.1, embedded: a press on the review's head, then the host's Comment
// button (Run, then the focus back) or the editor's own key, opens no box.
func TestR801HostButtonAfterAPressOnAHead(t *testing.T) {
	for _, how := range []string{"Run, then focus", "focus, then Run", "the key"} {
		t.Run(how, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "ws")
			base, err := ui.NewScratchWorkspace(root, map[string]string{"a.go": sample})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(strings.Replace(sample, "return 1", "return 11", 1)), 0o644); err != nil {
				t.Fatal(err)
			}
			r := newRig(t, Options{Root: root, Base: base, Layout: LayoutSplit})
			r.open("a.go", Lines{})
			r.ed.Focus()
			var head port.Point
			waitFor(t, "the review's code and its item head", func() bool {
				found := false
				r.sf.on(func(_ port.Client, h port.Host) {
					w := r.ed.cl.ws.Load()
					if w.Busy() || !w.CodeView() {
						return
					}
					if w.CodeGoTo(h, "return 11") != nil {
						w.Run(h, ui.CmdReviewPane)
						return
					}
					if p, ok := w.CodeMarkPoint(1); ok {
						head, found = port.Point{X: p.X + 40, Y: p.Y}, true
					}
				})
				return found
			})
			r.sf.event(port.PointerEvent{Kind: port.PointerPress, Pos: head, Clicks: 1})
			r.sf.event(port.PointerEvent{Kind: port.PointerRelease, Pos: head})
			r.sf.Blur() // the host's button has the keys
			waitFor(t, "the view without the keys", func() bool { return !r.ed.Focused() })
			switch how {
			case "Run, then focus":
				if err := r.ed.Run(CmdComment); err != nil {
					t.Fatal(err)
				}
				r.ed.Focus()
			case "focus, then Run":
				r.ed.Focus()
				if err := r.ed.Run(CmdComment); err != nil {
					t.Fatal(err)
				}
			default:
				r.ed.Focus()
				r.sf.spec("ctrl-alt-C")
			}
			s := r.state("the sentence", func(s State) bool { return strings.Contains(s.Note, "click a code line first") })
			if s.Pane == "comment" || s.CaretIn == "comment" {
				t.Fatalf("a box opened: %+v", s)
			}
			was := r.text()
			r.typeOK("why this?") // the words meant for the box
			r.state("the typed words refused", func(s State) bool {
				return s.Note == "Click a code line first" || strings.Contains(s.Note, "Input ignored")
			})
			if got := r.text(); got != was {
				t.Fatalf("the words are in the code: %q", got)
			}
		})
	}
}
