package fyneembed

import (
	"testing"

	"fyne.io/fyne/v2"

	"github.com/somefunprojects/kaagaz/embed"
)

// R46: the pane decides a report of the view's keyboard by its cause and
// whether the person moved Fyne's focus to a host widget since the window
// last went away. One test per row of viewWins's table, through the pane.

func TestViewWinsTable(t *testing.T) {
	for _, c := range []struct {
		cause      embed.FocusCause
		hostTook   bool
		wins, ends bool
	}{
		{embed.FocusPress, false, true, true},
		{embed.FocusPress, true, true, true},
		{embed.FocusHost, false, true, true},
		{embed.FocusHost, true, true, true},
		{embed.FocusKeyboard, false, true, true},
		{embed.FocusKeyboard, true, true, true},
		{embed.FocusReactivate, false, true, false},
		{embed.FocusReactivate, true, false, false},
	} {
		if got := viewWins(c.cause, c.hostTook); got != c.wins {
			t.Errorf("viewWins(%v, hostTook %v) = %v, want %v", c.cause, c.hostTook, got, c.wins)
		}
		if got := endsHeldPress(c.cause); got != c.ends {
			t.Errorf("endsHeldPress(%v) = %v, want %v", c.cause, got, c.ends)
		}
	}
}

// causeRig: the view had the keyboard, the window went away and came back.
// If byPress, the person came back by pressing the entry (Fyne's focus and
// press moved to it, the pane told only later, as on X11); the view then
// reports the keyboard with cause.
func causeRig(t *testing.T, byPress bool, cause embed.FocusCause) (*rig, *zzHeldWin) {
	r, hw, q := refocusRig(t)
	r.nat.key = false
	r.p.FocusLost()
	r.ed.focused = false
	r.p.viewFocus(false, embed.FocusLost)
	settle(q)
	if byPress {
		r.p.hostPress() // the native layer reports the person's press first (OnHostPress, R46)
		hw.mousePressed, hw.mouseClickCount = r.left, 1
		r.win.Canvas().Focus(r.left) // FocusLost on the pane, decided later
	}
	r.nat.key = true
	r.ed.focused = true
	r.p.viewFocus(true, cause) // before the pane's queued FocusLost decision
	settle(q)
	r.deliver()
	return r, hw
}

func wantView(t *testing.T, r *rig, hw *zzHeldWin, label string, pressEnded bool) {
	t.Helper()
	if !r.ed.focused || r.win.Canvas().Focused() != fyne.Focusable(r.p) {
		t.Errorf("%s: view %v, Fyne's focus %T; want the view and the pane", label, r.ed.focused, r.win.Canvas().Focused())
	}
	// pressEnded false: the press Fyne held is still held. (With none held,
	// pass true.)
	if ended := hw.mousePressed == nil; ended != pressEnded {
		t.Errorf("%s: Fyne's held press ended %v, want %v", label, ended, pressEnded)
	}
}

func wantEntry(t *testing.T, r *rig, hw *zzHeldWin, label string) {
	t.Helper()
	if r.ed.focused || r.win.Canvas().Focused() != fyne.Focusable(r.left) {
		t.Errorf("%s: view %v, Fyne's focus %T; want the entry", label, r.ed.focused, r.win.Canvas().Focused())
	}
	if hw.mousePressed != fyne.CanvasObject(r.left) {
		t.Errorf("%s: the person's press on the entry was ended", label)
	}
}

func TestCausePressWinsOverHostPress(t *testing.T) {
	r, hw := causeRig(t, true, embed.FocusPress)
	wantView(t, r, hw, "press in the view after a press on the entry", true)
}

func TestCauseHostWinsOverHostPress(t *testing.T) {
	r, hw := causeRig(t, true, embed.FocusHost)
	wantView(t, r, hw, "Editor.Open after a press on the entry", true)
}

func TestCauseKeyboardWinsOverHostPress(t *testing.T) {
	r, hw := causeRig(t, true, embed.FocusKeyboard)
	wantView(t, r, hw, "a shortcut into the view after a press on the entry", true)
}

func TestCauseReactivateLosesToHostPress(t *testing.T) {
	r, hw := causeRig(t, true, embed.FocusReactivate)
	wantEntry(t, r, hw, "the view's retake when the window came back by a press on the entry")
}

func TestCauseReactivateWinsWithoutHostPress(t *testing.T) {
	r, hw := causeRig(t, false, embed.FocusReactivate)
	wantView(t, r, hw, "the view's retake when the window came back by alt-tab", true) // no press held
}

// Every cause other than a reactivation wins without a host press as well.
func TestCauseOthersWinWithoutHostPress(t *testing.T) {
	for _, c := range []embed.FocusCause{embed.FocusPress, embed.FocusHost, embed.FocusKeyboard} {
		r, hw := causeRig(t, false, c)
		wantView(t, r, hw, c.String()+" after alt-tab", true) // no press held
	}
}

// A press on a host widget in an earlier activation does not count: the
// window going away starts over (Open while away, back by alt-tab).
func TestCauseHostPressBeforeWindowLeftDoesNotCount(t *testing.T) {
	r, hw, q := zz5TerminalHasKeyboard(t)
	r.nat.key = false
	r.sync()
	r.nat.key = true
	r.sync()
	r.ed.focused = true
	r.p.viewFocus(true, embed.FocusReactivate)
	settle(q)
	wantView(t, r, hw, "retake after the window left and came back without a press", true) // no press held
}

// A win of the view's own makes it the newest act: a retake after it wins
// even if the person had pressed a host widget before it, the window never
// seen away in between (alt-tab faster than the pane's sync).
func TestCauseWinStartsOver(t *testing.T) {
	r, hw, q := zz5TerminalHasKeyboard(t)
	r.ed.focused = true
	r.p.viewFocus(true, embed.FocusHost) // Editor.Open
	settle(q)
	r.ed.focused = false
	r.p.viewFocus(false, embed.FocusLost) // the window went away, unseen by a sync
	settle(q)
	r.ed.focused = true
	r.p.viewFocus(true, embed.FocusReactivate)
	settle(q)
	wantView(t, r, hw, "retake after an Open", true) // no press held
}

// Start-up: the host's first Open, made before the window was up, reported
// as the window appears. The host never focused the pane. Whether the view
// took the keyboard when the window was mapped (a host call) or only when
// the window became active (a reactivation), it keeps it.
func TestCauseFirstOpenAtStart(t *testing.T) {
	for _, c := range []embed.FocusCause{embed.FocusHost, embed.FocusReactivate} {
		r := newRig(t, nil)
		r.nat.isX11 = true
		r.nat.key = false // not up yet
		r.sync()
		r.nat.key = true
		r.sync()
		r.ed.focused = true
		r.p.viewFocus(true, c)
		settle(r.q)
		if !r.ed.focused || r.win.Canvas().Focused() != fyne.Focusable(r.p) {
			t.Errorf("first Open at start-up (%v): view %v, Fyne's focus %T; want the view and the pane", c, r.ed.focused, r.win.Canvas().Focused())
		}
	}
}
