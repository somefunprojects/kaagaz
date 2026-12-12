package embed

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view"
)

// h10 review. Promise: no window state changes which bytes go to which file
// at Close; what the person discarded (R85b: "click discard to close
// without saving") is not saved.
//
// a.go is open in a tab and listed in the review, whose tab is then closed
// (its buffers go on holding a.go's document: ui/tabs.go closeReviewNow
// drops the tab only). The person types in a.go, closes its tab and clicks
// discard in the prompt while a change an agent made on disk is being
// brought into the buffer. For a document a hidden holder keeps, discard is
// Document.Reload (ui/buffers.go:251-253), which starts nothing while a
// save, reload or merge is in flight (view/document.go:819) and whose answer
// release ignores: the tab is gone, the typing stays in a document no tab
// shows, and Close (or Sleep's refusal, the next save-all, a Send) writes it
// to a.go.
func TestFableH10DiscardedTextIsNotSavedAtClose(t *testing.T) {
	root := baseRepo(t)
	agent := func(n int) string { return sample + strings.Repeat("\n// agent\n", n) }
	baseWrite(t, root, "a.go", agent(1)) // the review lists a.go
	r := newRig(t, Options{Root: root})
	r.open("b.go", Lines{From: 1, To: 1})
	r.open("a.go", Lines{From: 1, To: 1})
	if err := r.ed.Run(CmdReviewPane); err != nil {
		t.Fatal(err)
	}
	if s := r.reviewText(); !strings.Contains(s, "a.go") {
		t.Skipf("the review does not list a.go:\n%s", s)
	}
	r.settle()
	fileState := func() (st string, holds int) {
		r.onWS(func(ws *ui.Workspace, _ port.Host) { st, holds = ws.FileState("a.go") })
		return
	}
	if st, holds := fileState(); st != "tab" || holds == 0 {
		t.Skipf("a.go is %q with %d holds: the review does not hold it", st, holds)
	}
	if err := r.ed.Run(CmdTabClose); err != nil { // the review's tab has the keys
		t.Fatal(err)
	}
	r.settle()
	if st, holds := fileState(); st != "tab" || holds == 0 {
		t.Skipf("after closing the review's tab a.go is %q with %d holds", st, holds)
	}
	r.open("a.go", Lines{From: 1, To: 1})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// thrown away\n")
	r.state("a.go dirty", func(s State) bool { return s.Path == "a.go" && s.Dirty })
	var doc *view.Document
	r.onWS(func(ws *ui.Workspace, _ port.Host) { doc = ws.DocumentOf("a.go") })

	clicked := false
	for try := 2; try < 40 && !clicked; try++ {
		prompt := ""
		r.onWS(func(ws *ui.Workspace, _ port.Host) { prompt = ws.ModalText() })
		if prompt == "" {
			r.sf.spec("cmd-W")
			waitFor(t, "the close prompt", func() bool {
				r.onWS(func(ws *ui.Workspace, _ port.Host) { prompt = ws.ModalText() })
				return prompt != ""
			})
			r.settle() // a frame paints "discard"
		}
		// The agent writes a.go; the editor is told and brings it in (two
		// reads 50 ms apart): discard is clicked meanwhile.
		baseWrite(t, root, "a.go", agent(try))
		if err := r.ed.FileChanged("a.go"); err != nil {
			t.Fatal(err)
		}
		end := time.Now().Add(2 * time.Second)
		for !doc.Busy() && time.Now().Before(end) {
			time.Sleep(200 * time.Microsecond)
		}
		r.sf.on(func(c port.Client, h port.Host) {
			ws := r.ed.cl.ws.Load()
			pt, ok := ws.ModalButton(1)
			if !ok || !doc.Busy() {
				return // too late this time: the next write
			}
			c.Event(h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: pt, Clicks: 1})
			c.Event(h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonPrimary, Pos: pt})
			clicked = true
		})
		doc.WaitSave()
		r.settle()
	}
	if !clicked {
		t.Skip("discard was never clicked while the change was being brought in")
	}
	st, _ := fileState()
	var dirty []string
	prompt, note := "", ""
	r.onWS(func(ws *ui.Workspace, _ port.Host) { dirty, prompt, note = ws.Dirty(), ws.ModalText(), ws.Message() })
	t.Logf("after discard: a.go is %q, Dirty %v, prompt %q, note %q", st, dirty, prompt, note)
	if st == "tab" {
		return // not closed: the person still sees the text and what it is
	}
	rep := r.saveAllClose() // R95: SaveAll, then Close
	got, err := os.ReadFile(filepath.Join(root, "a.go"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), "// thrown away") {
		t.Fatalf("the text the person discarded was written to a.go at Close (its tab was closed by discard; Dirty before Close %v, Unsaved after %v, Err %v):\n%s",
			dirty, rep.unsaved, rep.err, got)
	}
	if slices.Contains(dirty, "a.go") {
		t.Logf("a.go stayed dirty after discard but Close did not write the text")
	}
}
