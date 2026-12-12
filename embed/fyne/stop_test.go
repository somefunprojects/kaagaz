package fyneembed

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"

	"github.com/somefunprojects/kaagaz/embed"
)

// TestAppStopLogsUnsavedFiles: the app stops (app.Quit or a signal, past
// the editor) with files unsaved in a pane: Fyne's error log says how many
// and names them. A pane closed before the stop says nothing.
func TestAppStopLogsUnsavedFiles(t *testing.T) {
	a := test.NewTempApp(t)
	win := test.NewTempWindow(t, nil)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	live, err := New(win, embed.Options{Root: root}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer live.CloseDiscard()
	gone, err := New(win, embed.Options{Root: root}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	gone.CloseDiscard() // closed before the stop: not said
	was := unsavedAtStop
	unsavedAtStop = func(p *Pane) []string { // a headless pane has no view to type in
		switch p {
		case live:
			return []string{"b.go", "a.go"}
		case gone:
			return []string{"gone.go"}
		}
		return nil
	}
	defer func() { unsavedAtStop = was }()

	var out bytes.Buffer
	log.SetOutput(&out)
	defer log.SetOutput(os.Stderr)
	stopped, ok := a.Lifecycle().(interface{ OnStopped() func() })
	if !ok || stopped.OnStopped() == nil {
		t.Fatal("the pane set no OnStopped on the app's Lifecycle")
	}
	stopped.OnStopped()()

	got := out.String()
	if !strings.Contains(got, "fyneembed: 2 files had unsaved edits when the app stopped: a.go, b.go") {
		t.Errorf("the stop's log: %q", got)
	}
	if strings.Contains(got, "gone.go") {
		t.Errorf("a pane closed before the stop was named: %q", got)
	}
	var _ fyne.App = a
}
