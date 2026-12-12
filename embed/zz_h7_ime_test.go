package embed

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// h7 attack: a composition open when the host calls Sleep or Close. Sleep
// refuses (the marked text is an unsaved edit) and the composition goes
// on; Close ends the view, and what the input method sends afterwards
// reaches no text and no disk.
func TestH7CompositionAtSleepAndClose(t *testing.T) {
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.open("b.go", Lines{From: 1, To: 1})
	disk := func() string {
		b, _ := os.ReadFile(filepath.Join(root, "b.go"))
		return string(b)
	}
	before := disk()
	var s int
	compose := func(text string) {
		r.sf.on(func(c port.Client, _ port.Host) {
			ti := c.TextInput()
			a, b := ti.Selection()
			s = min(a, b)
			ti.ReplaceText(s, max(a, b), text)
			ti.SetMarkedRange(s, s+len([]rune(text)))
			ti.SetSelection(s+len([]rune(text)), s+len([]rune(text)))
		})
	}
	compose("k")
	waitFor(t, "the marked text", func() bool { return strings.Contains(r.text(), "k") })
	err := r.ed.Sleep()
	if !errors.Is(err, ErrNotAsleep) {
		t.Fatalf("Sleep with a composition open: %v, want ErrNotAsleep", err)
	}
	if disk() != before {
		t.Fatal("a refused Sleep saved the marked text")
	}
	// the composition goes on after the refused Sleep, and commits where it began
	r.sf.on(func(c port.Client, _ port.Host) {
		ti := c.TextInput()
		ti.ReplaceText(s, s+1, "漢")
		ti.SetMarkedRange(-1, -1)
		ti.SetSelection(s+1, s+1)
	})
	waitFor(t, "the commit", func() bool { return strings.Count(r.text(), "漢") == 1 && !strings.Contains(r.text(), "k") })
	// another composition, then Close: nothing reaches the disk
	compose("x")
	r.ed.CloseDiscard()
	<-r.ed.Done()
	r.sf.on(func(c port.Client, _ port.Host) {
		ti := c.TextInput()
		ti.ReplaceText(s, s+1, "字")
		ti.SetMarkedRange(-1, -1)
	})
	if got := disk(); got != before {
		t.Fatalf("after Close the disk is %q, want %q", got, before)
	}
}
