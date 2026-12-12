package view

import (
	"strings"
	"unicode"

	"github.com/somefunprojects/kaagaz/port"
)

// The text view's key table of each preset a host picks (R86: in a preset,
// a key that editor's users know either does what it does there, or does
// nothing here). MacKeymap stays the standalone table; the presets are
// derived from it, so a key the presets do not mention is the same in all.

// VSCodeKeymap is MacKeymap as VS Code's macOS defaults allow: no cmd-K
// cmd-S (the harness keeps cmd-K; VS Code's own is its keyboard
// shortcuts), reload from disk on cmd-alt-shift-R (cmd-alt-R is Reveal in
// Finder there) and overwrite in place on ctrl-alt-S (cmd-alt-S is Save
// All there; cmd-shift-S, Save As in both editors, which we do not have,
// does nothing: overwrite on ctrl-alt-shift-S).
var VSCodeKeymap = derive("vscode", MacKeymap, []string{"cmd-k cmd-s", "cmd-alt-r", "cmd-alt-s", "cmd-shift-s"},
	append([]Binding{
		{Keys: "ctrl-alt-shift-s", Command: "file.saveOverwrite"},
		{Keys: "cmd-alt-shift-r", Command: "file.reload"},
		{Keys: "ctrl-alt-s", Command: "file.overwriteInPlace"},
		// the line commands (keys-lines): VS Code's keys
		{Keys: "alt-shift-down", Command: "edit.copyLineDown"},
		{Keys: "alt-shift-up", Command: "edit.copyLineUp"},
	}, VSCodeLineKeysAfterRekey...))

// VSCodeLineKeysAfterRekey is VS Code's keys of the line commands that the
// workspace's commands held before keys-fix moved them (alt-up / alt-down:
// excerpt expand, cmd-shift-K: the comment box, cmd-enter /
// cmd-shift-enter: send / retry). Part of VSCodeKeymap since that merge.
var VSCodeLineKeysAfterRekey = []Binding{
	{Keys: "alt-up", Command: "edit.moveLineUp"},
	{Keys: "alt-down", Command: "edit.moveLineDown"},
	{Keys: "cmd-shift-k", Command: "edit.deleteLine"},
	{Keys: "cmd-enter", Command: "edit.insertLineBelow"},
	{Keys: "cmd-shift-enter", Command: "edit.insertLineAbove"},
}

// JetBrainsKeymap is MacKeymap as JetBrains' macOS defaults allow: add the
// next occurrence on ctrl-G (cmd-D duplicates a line there), reload the
// file from disk on cmd-alt-Y (Synchronize), and nothing on the keys whose
// JetBrains meaning is another command (cmd-D duplicate, cmd-alt-up/down
// next/previous occurrence, cmd-[ / cmd-] back/forward, cmd-backspace
// delete line, cmd-delete safe delete, shift-enter insert line below,
// cmd-alt-R resume program, cmd-up navigation bar, cmd-down jump to
// source, cmd-shift-up / down move statement; the document's start and end
// stay on cmd-home / cmd-end, with shift selecting). Enter still indents
// and cmd-/ still toggles.
var JetBrainsKeymap = derive("jetbrains", MacKeymap,
	[]string{"cmd-d", "cmd-alt-up", "cmd-alt-down", "cmd-[", "cmd-]", "cmd-backspace", "cmd-delete", "shift-enter", "cmd-alt-r", "cmd-k cmd-s",
		"cmd-up", "cmd-down", "cmd-shift-up", "cmd-shift-down", "cmd-shift-s",
		"cmd-shift-l", "ctrl-cmd-shift-right", "ctrl-cmd-shift-left", "cmd-shift-\\"},
	[]Binding{
		{Keys: "ctrl-alt-shift-s", Command: "file.saveOverwrite"},
		{Keys: "ctrl-g", Command: "select.addNextOccurrence"},
		{Keys: "cmd-alt-y", Command: "file.reload"},
		{Keys: "alt-up", Command: "select.expand"},
		{Keys: "alt-down", Command: "select.shrink"},
		{Keys: "ctrl-cmd-g", Command: "select.allOccurrences"},
		{Keys: "ctrl-m", Command: "cursor.matchingBracket"},
		// the line commands (keys-lines): JetBrains' keys
		{Keys: "alt-shift-up", Command: "edit.moveLineUp"},
		{Keys: "alt-shift-down", Command: "edit.moveLineDown"},
		{Keys: "cmd-d", Command: "edit.duplicate"},
		{Keys: "cmd-backspace", Command: "edit.deleteLine"},
		{Keys: "shift-enter", Command: "edit.insertLineBelow"},
		{Keys: "cmd-alt-enter", Command: "edit.insertLineAbove"},
	})

// derive is base without the bindings on drop's keys (spelt as base spells
// them), with add after them, under name.
func derive(name string, base Source, drop []string, add []Binding) Source {
	out := Source{Name: name}
	for _, b := range base.Bindings {
		gone := false
		for _, d := range drop {
			gone = gone || strings.EqualFold(b.Keys, d)
		}
		if !gone {
			out.Bindings = append(out.Bindings, b)
		}
	}
	out.Bindings = append(out.Bindings, add...)
	return out
}

// Clone returns a layer with l's bindings and nothing pending: compiling
// once and handing each editor its own copy (the bindings are shared, never
// changed).
func (l *KeymapLayer) Clone() *KeymapLayer {
	return &KeymapLayer{binds: l.binds, shadowed: l.shadowed}
}

// TakePending moves from's key sequence under way (cmd-K of cmd-K cmd-S)
// into l: a layer rebuilt from another table keeps what was half typed,
// and its next key is resolved against l's bindings.
func (l *KeymapLayer) TakePending(from *KeymapLayer) {
	l.pending, from.pending = from.pending, nil
}

// KeyNamer is an input layer that can name the key of a command.
type KeyNamer interface {
	// KeyFor is the first single key bound to command, spelt as the key
	// strip spells keys ("cmd-alt-R", "ctrl-G", "F5"), "" for none.
	KeyFor(command string) string
}

// KeyFor implements KeyNamer: the highest binding of command that a single
// key runs and nothing above unbinds.
func (l *KeymapLayer) KeyFor(command string) string {
	for i := range l.binds {
		b := &l.binds[i]
		if b.inv.Command != command || len(b.seq) != 1 {
			continue
		}
		full, _ := l.resolve(b.seq, nil)
		if len(full) > 0 && full[0] == b {
			return KeyName(port.Stroke{Key: b.seq[0].key, Rune: b.seq[0].r, Mods: b.seq[0].mods})
		}
	}
	return ""
}

// keyFor is the key e's notes name for command: KeyName's, else the input
// layer's.
func (e *Editor) keyFor(command string) string {
	if e.KeyName != nil {
		return e.KeyName(command)
	}
	if n, ok := e.Input.(KeyNamer); ok {
		return n.KeyFor(command)
	}
	return ""
}

// KeyName spells s as the key strip does: modifiers ctrl, cmd, alt, shift
// in that order, then the key: a letter in capitals, "minus", "space",
// "esc", "F5", "enter".
func KeyName(s port.Stroke) string {
	var b strings.Builder
	for _, m := range [...]struct {
		m port.Mods
		n string
	}{{port.ModCtrl, "ctrl-"}, {port.ModCmd, "cmd-"}, {port.ModAlt, "alt-"}, {port.ModShift, "shift-"}} {
		if s.Mods&m.m != 0 {
			b.WriteString(m.n)
		}
	}
	switch {
	case s.Key == port.KeyRune && s.Rune == ' ':
		b.WriteString("space")
	case s.Key == port.KeyRune && s.Rune == '-':
		b.WriteString("minus")
	case s.Key == port.KeyRune:
		b.WriteRune(unicode.ToUpper(s.Rune))
	case s.Key == port.KeyEscape:
		b.WriteString("esc")
	default:
		for n, k := range keyNames {
			if k == s.Key {
				if strings.HasPrefix(n, "f") {
					n = strings.ToUpper(n)
				}
				b.WriteString(n)
				break
			}
		}
	}
	return b.String()
}
