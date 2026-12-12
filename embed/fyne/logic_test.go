package fyneembed

import (
	"reflect"
	"runtime"
	"testing"

	"fyne.io/fyne/v2"

	"github.com/somefunprojects/kaagaz/embed"
)

func TestPlace(t *testing.T) {
	canvas := rect{0, 0, 800, 600}
	area := rect{400, 0, 400, 600}
	cases := []struct {
		name string
		l    layout
		want placement
	}{
		{"not in the tree", layout{area: area, clip: canvas, ptPerUnit: 1}, placement{}},
		{"plain, retina units", layout{found: true, area: area, clip: canvas, ptPerUnit: 1.5},
			placement{frame: rect{600, 0, 600, 900}, shown: true}},
		{"cut by a scroll", layout{found: true, area: rect{0, -100, 400, 1000}, clip: rect{0, 0, 400, 300}, ptPerUnit: 1},
			placement{frame: rect{0, 0, 400, 300}, shown: true}},
		{"scrolled out", layout{found: true, area: rect{0, 400, 400, 100}, clip: rect{0, 0, 400, 300}, ptPerUnit: 1}, placement{}},
		{"modal dialog anywhere", layout{found: true, area: area, clip: canvas, ptPerUnit: 1,
			covers: []cover{{modal: true, r: []rect{{10, 10, 20, 20}}}}},
			placement{frame: area, covered: true}},
		{"pop-up elsewhere", layout{found: true, area: area, clip: canvas, ptPerUnit: 1,
			covers: []cover{{r: []rect{{10, 10, 100, 100}}}}},
			placement{frame: area, shown: true}},
		{"pop-up over it", layout{found: true, area: area, clip: canvas, ptPerUnit: 1,
			covers: []cover{{r: []rect{{350, 10, 100, 100}}}}},
			placement{frame: area, covered: true}},
		{"submenu over it", layout{found: true, area: area, clip: canvas, ptPerUnit: 1,
			covers: []cover{{r: []rect{{10, 10, 100, 100}, {390, 50, 100, 100}}}}},
			placement{frame: area, covered: true}},
		{"touching is not over", layout{found: true, area: area, clip: canvas, ptPerUnit: 1,
			covers: []cover{{r: []rect{{300, 10, 100, 100}}}}},
			placement{frame: area, shown: true}},
	}
	for _, c := range cases {
		if got := place(c.l); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestFocusRules(t *testing.T) {
	key := focusEnv{windowKey: true, shown: true}
	with := func(f func(*focusEnv)) focusEnv { e := key; f(&e); return e }
	cases := []struct {
		name string
		got  []act
		want []act
	}{
		{"click into view while a Fyne entry has focus", onViewFocus(true, key), []act{actClaim}},
		{"view focused, Fyne already on the pane", onViewFocus(true, with(func(e *focusEnv) { e.paneFocus = true })), nil},
		{"view focus while hidden", onViewFocus(true, with(func(e *focusEnv) { e.shown = false })), []act{actBlurView}},
		{"click on Fyne outside any focusable", onViewFocus(false, with(func(e *focusEnv) { e.paneFocus = true })), []act{actRelease}},
		{"window resigned key", onViewFocus(false, with(func(e *focusEnv) { e.paneFocus, e.windowKey = true, false })), nil},
		{"view hidden by an overlay", onViewFocus(false, with(func(e *focusEnv) { e.paneFocus, e.shown = true, false })), nil},
		{"Fyne focus moved on, view lost it after", onViewFocus(false, key), nil},
		{"Tab into the pane", onPaneGained(key), []act{actFocusView}},
		{"Tab into the pane while hidden", onPaneGained(with(func(e *focusEnv) { e.shown = false })), nil},
		{"pane gained, view has it", onPaneGained(with(func(e *focusEnv) { e.viewHas = true })), nil},
		{"Fyne focus left the pane", onPaneLost(with(func(e *focusEnv) { e.viewHas = true }), false), []act{actBlurView}},
		{"window resigned key (Fyne's FocusLost, focus still the pane)", onPaneLost(with(func(e *focusEnv) { e.viewHas, e.windowKey, e.paneFocus = true, false, true }), false), nil},
		{"Fyne focus left the pane while the window is inactive", onPaneLost(with(func(e *focusEnv) { e.windowKey = false }), false), []act{actBlurView}},
		{"Fyne focus let go by the pane's release (the view lost the keyboard)", onPaneLost(key, true), nil},
		{"click into view while a pop-up holds Fyne's focus", onViewFocus(true, with(func(e *focusEnv) { e.overlay = true })), []act{actDismiss, actClaim}},
		{"a menu took Fyne's focus unannounced", onFyneFocusMoved(with(func(e *focusEnv) { e.viewHas, e.viewAsked, e.overlay = true, true, true })), []act{actBlurView}},
		{"the menu went, Fyne's focus back on the pane", onFyneFocusMoved(with(func(e *focusEnv) { e.paneFocus = true })), []act{actFocusView}},
		{"Fyne focus back on the pane, view already asked", onFyneFocusMoved(with(func(e *focusEnv) { e.paneFocus, e.viewAsked = true, true })), nil},
		{"Fyne focus back on the pane, window inactive", onFyneFocusMoved(with(func(e *focusEnv) { e.paneFocus, e.windowKey = true, false })), nil},
		{"Fyne focus moved between Fyne widgets", onFyneFocusMoved(key), nil},
		{"ctrl-tab", onFocusOut(false), []act{actNext}},
		{"ctrl-shift-tab", onFocusOut(true), []act{actPrev}},
		{"ctrl-tab, pane is the only focusable", afterFocusOut(with(func(e *focusEnv) { e.paneFocus = true })), []act{actFocusView}},
		{"ctrl-tab moved on", afterFocusOut(key), nil},
		{"overlay gone, Fyne focus still the pane", onShown(true, with(func(e *focusEnv) { e.paneFocus = true })), []act{actFocusView}},
		{"shown, focus elsewhere", onShown(true, key), nil},
		{"hidden", onShown(false, with(func(e *focusEnv) { e.paneFocus = true })), nil},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, c.got, c.want)
		}
	}
}

func TestShortcutMatch(t *testing.T) {
	newTab := &customShortcut{fyne.KeyT, fyne.KeyModifierSuper}
	shiftOne := &customShortcut{fyne.Key1, fyne.KeyModifierSuper | fyne.KeyModifierShift}
	esc := &customShortcut{fyne.KeyEscape, fyne.KeyModifierControl}
	s := shortcuts{newTab, shiftOne, esc, &fyne.ShortcutCopy{}}
	shortcutMod := embed.ModCmd
	if runtime.GOOS != "darwin" {
		shortcutMod = embed.ModCtrl
	}
	cases := []struct {
		k    embed.KeyPress
		want bool
	}{
		{embed.KeyPress{Code: 17, Chars: "t", Mods: embed.ModCmd}, true},
		{embed.KeyPress{Code: 17, Chars: "t", Mods: embed.ModCmd | embed.ModCapsLock}, true},
		{embed.KeyPress{Code: 17, Chars: "t", Mods: embed.ModCmd | embed.ModShift}, false},
		{embed.KeyPress{Code: 17, Chars: "t"}, false},
		// Dvorak: the key at US "T" types "y": no Cmd-T.
		{embed.KeyPress{Code: 17, Chars: "y", Mods: embed.ModCmd}, false},
		{embed.KeyPress{Code: 18, Chars: "!", Mods: embed.ModCmd | embed.ModShift}, true},
		{embed.KeyPress{Code: 53, Chars: "\x1b", Mods: embed.ModCtrl}, true},
		// fyne.ShortcutCopy: Cmd-C on macOS, Ctrl-C elsewhere (the view
		// reports the physical keys: Ctrl is ModCtrl on Linux too).
		{embed.KeyPress{Code: 8, Chars: "c", Mods: shortcutMod}, true},
		{embed.KeyPress{Code: 17, Chars: "t", Mods: embed.ModCmd, Composing: true}, false},
	}
	for _, c := range cases {
		if got := s.match(c.k); got != c.want {
			t.Errorf("%+v: got %v", c.k, got)
		}
	}
	if (shortcuts{}).match(embed.KeyPress{Code: 17, Chars: "t", Mods: embed.ModCmd}) {
		t.Error("an empty list matched")
	}
}

// customShortcut is desktop.CustomShortcut without importing the driver.
type customShortcut struct {
	k fyne.KeyName
	m fyne.KeyModifier
}

func (c *customShortcut) ShortcutName() string  { return "custom" }
func (c *customShortcut) Key() fyne.KeyName     { return c.k }
func (c *customShortcut) Mod() fyne.KeyModifier { return c.m }
