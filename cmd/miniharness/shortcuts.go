package main

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
)

// shortcutTarget is what takes a shortcut handler: the canvas, and any
// widget with its own fyne.ShortcutHandler (the terminal).
type shortcutTarget interface {
	AddShortcut(fyne.Shortcut, func(fyne.Shortcut))
}

// addHostShortcut makes s run fn whichever pane has the keyboard. Fyne
// gives a typed shortcut to the focused widget alone when that widget is a
// fyne.Shortcutable (glfw driver, triggersShortcut), never to the canvas's
// handlers: the terminal is one, so a shortcut added only to the canvas
// does nothing while the terminal has the keyboard (Cmd-2 there did not
// reach the editor). The editor's view hands the shortcuts it is told
// about (fyneembed.Options.Shortcuts) to Fyne with the pane focused, which
// is not Shortcutable, so the canvas's handler runs. Each target in on
// gets the handler: the canvas, and every Shortcutable pane.
func addHostShortcut(s fyne.Shortcut, fn func(), on ...shortcutTarget) {
	for _, t := range on {
		t.AddShortcut(s, func(fyne.Shortcut) { fn() })
	}
}

// reservedShortcuts is the set a real harness keeps (Piyush's: Cmd-K its
// command palette, Cmd-1..9 and Cmd-Option-1..9 quick switching; Ctrl for
// Cmd off macOS, which KeyModifierShortcutDefault gives): Cmd-1 and Cmd-2
// (this harness's pane switches), Cmd-K, and the others.
func reservedShortcuts() (toTerm, toEditor, palette *desktop.CustomShortcut, others []fyne.KeyboardShortcut) {
	mod := fyne.KeyModifierShortcutDefault
	sc := func(k fyne.KeyName, m fyne.KeyModifier) *desktop.CustomShortcut {
		return &desktop.CustomShortcut{KeyName: k, Modifier: m}
	}
	digits := []fyne.KeyName{fyne.Key1, fyne.Key2, fyne.Key3, fyne.Key4, fyne.Key5, fyne.Key6, fyne.Key7, fyne.Key8, fyne.Key9}
	for _, d := range digits[2:] {
		others = append(others, sc(d, mod))
	}
	for _, d := range digits {
		others = append(others, sc(d, mod|fyne.KeyModifierAlt))
	}
	return sc(fyne.Key1, mod), sc(fyne.Key2, mod), sc(fyne.KeyK, mod), others
}
