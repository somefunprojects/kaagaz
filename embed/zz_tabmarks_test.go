package embed

// R123: Options.TabMarks is the default of the one tab-marks setting; the
// zero value draws none; Toggle Tab Marks flips it for the session.

import (
	"slices"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

// tabMarksOn reads the setting the file view paints by, on the UI goroutine.
func (r *rig) tabMarksOn() bool {
	r.t.Helper()
	var on, set bool
	r.sf.on(func(port.Client, port.Host) {
		if p := r.ed.cl.ws.Load().FileEditor().TabMarks; p != nil {
			on, set = *p, true
		}
	})
	if !set {
		r.t.Fatal("the file view reads no tab-marks setting")
	}
	return on
}

func TestTabMarksOption(t *testing.T) {
	if !slices.Contains(ui.Commands(), ui.CommandInfo{ID: ui.CmdToggleTabMarks, Title: "Toggle Tab Marks"}) {
		t.Fatal("no Toggle Tab Marks command")
	}
	for _, want := range []bool{false, true} {
		r := newRig(t, Options{Root: localRoot(t), TabMarks: want})
		r.open("a.go", Lines{})
		if got := r.tabMarksOn(); got != want {
			t.Fatalf("Options.TabMarks %v: the view draws tab marks %v", want, got)
		}
		if err := r.ed.Run(ui.CmdToggleTabMarks); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "Toggle Tab Marks to flip it", func() bool { return r.tabMarksOn() != want }) // Run is queued to the UI goroutine
	}
}
