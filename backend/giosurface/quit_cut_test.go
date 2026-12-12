package giosurface

import (
	"os"
	"strings"
	"testing"

	"gioui.org/app"
	"gioui.org/io/key"
)

// rev-save 1. The last take has no frame to hand a cut to the platform, so
// it hands it over itself, before the save after it starts; where it cannot,
// it stops there, and the save that would have written the file without
// the text is not done, and said. The platform is a stand-in: the general
// pasteboard is the person's.
func TestACutInTheLastTakeReachesTheClipboardBeforeTheSave(t *testing.T) {
	for _, works := range []bool{true, false} {
		name := "the clipboard takes it"
		if !works {
			name = "no clipboard"
		}
		t.Run(name, func(t *testing.T) {
			q, err := newQuitSave(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			q.s.w = new(app.Window) // a redraw asked for after the close has nowhere to go
			var got, fileThen string
			defer func(f func(string) bool) { copyOut = f }(copyOut)
			copyOut = func(text string) bool {
				b, _ := os.ReadFile(q.path)
				got, fileThen = text, string(b)
				return works
			}
			mainCloser.Store(q.close)
			defer mainCloser.Store(nil)
			chord := func(n key.Name) key.Event {
				return key.Event{Name: n, Modifiers: key.ModShortcut, State: key.Press}
			}
			q.router.Queue(chord("A"), chord("X"), chord("S"))
			q.close.run()
			if got != "old\n" || fileThen != "old\n" {
				t.Errorf("the clipboard got %q while the file held %q; want the cut, before any save", got, fileThen)
			}
			b, err := os.ReadFile(q.path)
			if err != nil {
				t.Fatal(err)
			}
			if saved := !strings.Contains(string(b), "old"); saved != works {
				t.Errorf("the clipboard took it: %v, and the file holds %q", works, b)
			}
		})
	}
}
