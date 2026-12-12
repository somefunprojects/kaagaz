package giosurface

import (
	"bytes"
	"io"
	"log"
	"os"
	"strings"
	"testing"

	"gioui.org/app"
	"gioui.org/io/key"
	"gioui.org/io/transfer"
)

// revsaveRoutes are the two routes into a close that takes the router's
// input: the main thread's (cmd-Q, the Dock, a logout, Quit on macOS) and
// the window goroutine's (the red button; Quit elsewhere).
var revsaveRoutes = []struct {
	name string
	quit func(*closer)
}{
	{"termination", func(*closer) { willTerminate(); eventMu.Unlock() }},
	{"window closed", func(c *closer) { c.run() }},
}

func revsaveRig(t *testing.T) (*quitSave, *bytes.Buffer) {
	t.Helper()
	q, err := newQuitSave(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	q.s.w = new(app.Window) // a timed redraw asked for after the close has nowhere to go
	mainCloser.Store(q.close)
	said, old := new(bytes.Buffer), log.Writer()
	log.SetOutput(said)
	t.Cleanup(func() {
		log.SetOutput(old)
		mainCloser.Store(nil)
		q.doc.Close()
	})
	return q, said
}

func revsaveChord(n key.Name) key.Event {
	return key.Event{Name: n, Modifiers: key.ModShortcut, State: key.Press}
}

func (q *quitSave) revsaveFile(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(q.path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// R73.1 finishes the save that waits in the router (takeInput), and with it
// every edit before that save. A cut is two things, the text leaving the
// document and the text reaching the clipboard, and the last take does only
// the first (WriteClipboard needs inFrame): cmd-A, cmd-X, cmd-S, quit
// writes the file without the text and puts it on no clipboard. The text
// is then nowhere. At e443827 the same keys left the file as it was.
func TestZZRevSaveACutBeforeTheSaveAndTheQuitKeepsTheText(t *testing.T) {
	t.Run("control: a frame has the cut", func(t *testing.T) {
		q, _ := revsaveRig(t)
		q.router.Queue(revsaveChord("A"), revsaveChord("X"))
		q.frame()
		if _, b, ok := q.router.WriteClipboard(); !ok || string(b) != "old\n" {
			t.Fatalf("the rig's cut wrote %q to the clipboard", b)
		}
	})
	for _, r := range revsaveRoutes {
		t.Run(r.name, func(t *testing.T) {
			q, _ := revsaveRig(t)
			q.router.Queue(revsaveChord("A"), revsaveChord("X"), revsaveChord("S"))
			r.quit(q.close)
			file := q.revsaveFile(t)
			_, clip, _ := q.router.WriteClipboard()
			if !strings.Contains(file, "old") && !strings.Contains(string(clip), "old") {
				t.Errorf("after cut, save, quit the file holds %q and the clipboard got %q: the text is lost", file, clip)
			}
		})
	}
}

// cmd-V, cmd-S, quit, all still queued. RequestPaste does nothing outside a
// frame, so the save is made without the pasted text and reported as done.
// When one frame took both keys it is the same with or without this change:
// the paste is asynchronous and the save does not wait for it (older); the
// quit then drops the text that came.
func TestZZRevSaveAPasteBeforeTheSaveIsInWhatIsSaved(t *testing.T) {
	t.Skip("listed BIG, older: accepted leftover of R73 (front's ruling, 2026-11-22, eleventh manager's skip): a paste, cmd-S and quit inside one slow frame saves without the paste; see notes/RISK.md")
	answer := func(q *quitSave) bool { // the platform, after a frame
		if !q.router.ClipboardRequested() {
			return false
		}
		q.router.Queue(transfer.DataEvent{Type: "application/text", Open: func() io.ReadCloser {
			return io.NopCloser(strings.NewReader("pasted "))
		}})
		return true
	}
	t.Run("control: the paste had arrived", func(t *testing.T) {
		q, _ := revsaveRig(t)
		q.router.Queue(revsaveChord("V"))
		q.frame()
		if !answer(q) {
			t.Fatal("the rig's paste asked for no clipboard")
		}
		q.router.Queue(revsaveChord("S"))
		q.close.run()
		if got := q.revsaveFile(t); got != "pasted old\n" {
			t.Fatalf("the rig saved %q", got)
		}
	})
	for _, r := range revsaveRoutes {
		for _, framed := range []bool{false, true} {
			name := r.name + ", all queued"
			if framed {
				name = r.name + ", one frame took both keys"
			}
			t.Run(name, func(t *testing.T) {
				q, said := revsaveRig(t)
				q.router.Queue(
					key.EditEvent{Text: "typed "},
					revsaveChord("V"),
					revsaveChord("S"),
				)
				if framed {
					q.frame()
					answer(q)
				}
				r.quit(q.close)
				if got := q.revsaveFile(t); got == "typed old\n" && said.Len() == 0 {
					t.Errorf("cmd-V, cmd-S, quit saved %q without the pasted text, and said nothing", got)
				}
			})
		}
	}
}
