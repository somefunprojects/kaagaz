package main

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
	terminal "github.com/fyne-io/terminal"
)

// typeShortcut delivers s as Fyne's desktop driver does (glfw
// triggersShortcut, after the main menu): to the focused widget alone if it
// is a fyne.Shortcutable, else to the canvas's handlers (keys: the test
// canvas has none of its own).
func typeShortcut(c fyne.Canvas, keys *fyne.ShortcutHandler, s fyne.Shortcut) {
	if f, ok := c.Focused().(fyne.Shortcutable); ok {
		f.TypedShortcut(s)
		return
	}
	keys.TypedShortcut(s)
}

// noKeys is a focusable without shortcuts of its own: the editor's pane,
// which gets a host shortcut when the view hands it back to Fyne.
type noKeys struct{ widget.Label }

func newNoKeys() *noKeys                { n := &noKeys{}; n.ExtendBaseWidget(n); return n }
func (*noKeys) FocusGained()            {}
func (*noKeys) FocusLost()              {}
func (*noKeys) TypedRune(rune)          {}
func (*noKeys) TypedKey(*fyne.KeyEvent) {}

// Every host shortcut works from every pane, as main wires them.
func TestHostShortcutsFromEveryPane(t *testing.T) {
	test.NewTempApp(t)
	w := test.NewTempWindow(t, nil)
	term, pane := terminal.New(), newNoKeys()
	w.SetContent(container.NewHSplit(term, pane))
	w.Resize(fyne.NewSize(600, 400))
	c := w.Canvas()
	toTerm := &desktop.CustomShortcut{KeyName: fyne.Key1, Modifier: fyne.KeyModifierShortcutDefault}
	toEditor := &desktop.CustomShortcut{KeyName: fyne.Key2, Modifier: fyne.KeyModifierShortcutDefault}
	keys := new(fyne.ShortcutHandler) // the canvas's handlers
	addHostShortcut(toTerm, func() { c.Focus(term) }, keys, term)
	addHostShortcut(toEditor, func() { c.Focus(pane) }, keys, term)

	for _, from := range []fyne.Focusable{term, pane} {
		for _, k := range []struct {
			s    fyne.Shortcut
			want fyne.Focusable
		}{{toTerm, term}, {toEditor, pane}} {
			c.Focus(from)
			typeShortcut(c, keys, k.s)
			if c.Focused() != k.want {
				t.Errorf("%s from %T: focus %T, want %T", k.s.ShortcutName(), from, c.Focused(), k.want)
			}
		}
	}
}

// The harness keeps exactly Piyush's set: Cmd-K, Cmd-1..9, Cmd-Option-1..9
// (KeyModifierShortcutDefault: Ctrl off macOS), each once.
func TestReservedShortcutsAreTheHarnessSet(t *testing.T) {
	toTerm, toEditor, palette, others := reservedShortcuts()
	all := append([]fyne.KeyboardShortcut{toTerm, toEditor, palette}, others...)
	want := map[string]bool{"K": false}
	for d := '1'; d <= '9'; d++ {
		want[string(d)], want["alt-"+string(d)] = false, false
	}
	mod := fyne.KeyModifierShortcutDefault
	for _, s := range all {
		k := string(s.Key())
		switch s.Mod() {
		case mod:
		case mod | fyne.KeyModifierAlt:
			k = "alt-" + k
		default:
			t.Errorf("%s: modifiers %v", s.ShortcutName(), s.Mod())
		}
		seen, ok := want[k]
		if !ok || seen {
			t.Errorf("%s: not in the set, or twice", s.ShortcutName())
		}
		want[k] = true
	}
	for k, seen := range want {
		if !seen {
			t.Errorf("missing %s", k)
		}
	}
	if toTerm.KeyName != fyne.Key1 || toEditor.KeyName != fyne.Key2 || palette.KeyName != fyne.KeyK {
		t.Error("Cmd-1 terminal, Cmd-2 editor, Cmd-K palette")
	}
}
