package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// boxKeymaps is every keymap the comment box lives under.
func boxKeymaps(t *testing.T) []struct {
	name string
	km   *Keymap
} {
	// a host's VS Code keymap with a text command on cmd-enter: the line
	// commands (insert line below) are not built yet, so this stands in for
	// "the preset's text binds cmd-enter"
	bound, err := HostKeymap(PresetVSCode, map[string][]port.Stroke{"edit.indent": {key(t, "cmd-enter")}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return []struct {
		name string
		km   *Keymap
	}{
		{"standalone", nil},
		{"vscode", ptr(PresetKeymap(PresetVSCode))},
		{"jetbrains", ptr(PresetKeymap(PresetJetBrains))},
		{"vscode, cmd-enter a text command", &bound},
	}
}

// The front's ruling (2026-11-24, overturning the keys-fix review's): in
// the comment box cmd-enter adds the comment and sends, in every keymap,
// as the IDEs' comment and commit boxes submit on it; ctrl-alt-enter does
// too; the box's hint line names cmd-enter.
func TestBoxCmdEnterAddsAndSends(t *testing.T) {
	for _, tc := range boxKeymaps(t) {
		for _, spec := range []string{"cmd-enter", "ctrl-alt-enter"} {
			t.Run(tc.name+"/"+spec, func(t *testing.T) {
				w := keymapWorkspace(t, tc.km)
				s := newSurface(t, w)
				s.settle()
				if err := s.driver().GoTo("Point"); err != nil {
					t.Fatal(err)
				}
				text := w.cur.ed.Text()
				w.Run(s.h, CmdComment)
				s.settle()
				if w.comp == nil {
					t.Fatal("no comment box")
				}
				if h := strings.Join(w.Hints(), "|"); !strings.Contains(h, "cmd-enter add and send") {
					t.Errorf("the box's hints: %s", h)
				}
				s.driver().Type("say why")
				press(t, w, s.h, spec)
				s.until("sent", func() bool { s.frame(); return w.Summary().Sent == 1 })
				if w.comp != nil || w.cur.ed.Text() != text {
					t.Errorf("box open %v, file changed %v", w.comp != nil, w.cur.ed.Text() != text)
				}
			})
		}
	}
}

// An empty box: cmd-enter adds nothing and sends nothing (as enter does
// with nothing typed), and never edits the file.
func TestBoxCmdEnterEmpty(t *testing.T) {
	for _, tc := range boxKeymaps(t) {
		t.Run(tc.name, func(t *testing.T) {
			w := keymapWorkspace(t, tc.km)
			s := newSurface(t, w)
			s.settle()
			text := w.cur.ed.Text()
			w.Run(s.h, CmdComment)
			s.settle()
			press(t, w, s.h, "cmd-enter")
			s.settle()
			if sum := w.Summary(); sum.Sent != 0 || sum.Drafts != 0 || w.cur.ed.Text() != text {
				t.Errorf("empty box: %+v, file changed %v", sum, w.cur.ed.Text() != text)
			}
		})
	}
}

// cmd-shift-enter in the box does nothing (outside it is the text's insert
// line above): no send, no retry, no new line in the comment, the box stays.
func TestBoxCmdShiftEnterNothing(t *testing.T) {
	for _, tc := range boxKeymaps(t) {
		t.Run(tc.name, func(t *testing.T) {
			w := keymapWorkspace(t, tc.km)
			s := newSurface(t, w)
			s.settle()
			w.Run(s.h, CmdComment)
			s.settle()
			s.driver().Type("words")
			press(t, w, s.h, "cmd-shift-enter")
			s.settle()
			if w.comp == nil {
				t.Fatalf("cmd-shift-enter left the box: %+v", w.Summary())
			}
			if got := w.comp.ed.Text(); got != "words" || w.Summary().Sent != 0 {
				t.Errorf("box text %q, %+v", got, w.Summary())
			}
		})
	}
}

// Outside the box nothing changes: cmd-enter is the text's, never send.
func TestCmdEnterOutsideTheBoxIsNotSend(t *testing.T) {
	for _, tc := range boxKeymaps(t) {
		t.Run(tc.name, func(t *testing.T) {
			w := keymapWorkspace(t, tc.km)
			s := newSurface(t, w)
			s.settle()
			if err := s.driver().GoTo("Point"); err != nil {
				t.Fatal(err)
			}
			w.Run(s.h, CmdComment)
			s.settle()
			s.driver().Type("a draft")
			press(t, w, s.h, "enter")
			s.settle()
			press(t, w, s.h, "cmd-enter")
			press(t, w, s.h, "cmd-shift-enter")
			s.settle()
			if sum := w.Summary(); sum.Sent != 0 || sum.Drafts != 1 {
				t.Errorf("cmd-enter outside the box: %+v", sum)
			}
		})
	}
}
