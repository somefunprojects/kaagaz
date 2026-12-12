package main

import (
	"fmt"
	"strings"
	"time"

	"fyne.io/fyne/v2"

	"github.com/somefunprojects/kaagaz/cmd/miniharness/internal/synth"
	"github.com/somefunprojects/kaagaz/embed"
)

// hostShortcuts presses every host shortcut with each pane holding the
// keyboard first (by a click, as a person gives it), and checks who has
// the keyboard after it twice: by the flags (the view's focus, Fyne's
// focused object) and by a key typed then, which must land in that pane
// and only there. Flags alone can agree while the keys go elsewhere (the
// view's first-responder or X focus is what decides).
//
// The unit tests prove the wiring (shortcuts_test.go: Fyne gives a
// shortcut typed in the terminal to the terminal alone) and the pane's
// focus rules (embed/fyne); this proves the keys, which need the real
// window's routing (AppKit first responder, X focus).
func (s *selfTest) hostShortcuts() {
	type pane struct {
		name  string
		obj   fyne.CanvasObject
		focus fyne.Focusable
	}
	editor := pane{"editor", s.pane, s.pane}
	term := pane{"terminal", s.term, s.term}
	shortcuts := []struct {
		label string
		chars string
		code  uint16
		to    pane
	}{
		{"Cmd-1", "1", 18, term}, // Ctrl-1 on Linux (synth presses Command as Ctrl)
		{"Cmd-2", "2", 19, editor},
	}
	probe := []rune("qwerty")
	for _, from := range []pane{editor, term} {
		for _, sc := range shortcuts {
			name := fmt.Sprintf("%s from %s", sc.label, from.name)
			s.clickOn(from.obj)
			if ok, detail := s.keysTo(from.name == "editor", from.focus, &probe); !ok {
				s.check(name, false, "precondition: a click on the %s did not give it the keyboard: %s", from.name, detail)
				continue
			}
			s.key(sc.chars, sc.code, synth.Command)
			ok, detail := s.keysTo(sc.to.name == "editor", sc.to.focus, &probe)
			s.check(name, ok, "-> %s: %s", sc.to.name, detail)
		}
	}
}

// keysTo checks that the keyboard is with want (the editor's view if
// editor, else Fyne's focusable want): the flags say so, and a key typed
// lands there and not in the other pane. It takes the next probe letter.
func (s *selfTest) keysTo(editor bool, want fyne.Focusable, probe *[]rune) (bool, string) {
	var view bool
	var fy fyne.Focusable
	flags := waitFor(2*time.Second, func() bool {
		view, fy = s.focus()
		return view == editor && fy == want
	})
	r := (*probe)[0]
	*probe = append((*probe)[1:], r)
	ed := s.pane.Editor()
	s.cleanEditor()
	typed0, _, _ := s.rec.seen()
	before := ed.State()
	s.key(string(r), keyCodes[r], 0)
	inTerm := func() bool { t, _, _ := s.rec.seen(); return strings.ContainsRune(t[len(typed0):], r) }
	inEditor := func() bool { st := ed.State(); return st.Dirty && !before.Dirty }
	var landed bool
	if editor {
		landed = waitFor(2*time.Second, inEditor)
	} else {
		landed = waitFor(2*time.Second, inTerm)
	}
	time.Sleep(200 * time.Millisecond) // a copy going to the other pane too
	stray := (editor && inTerm()) || (!editor && inEditor())
	if ed.State().Dirty && !before.Dirty {
		s.key("s", keyCodes['s'], synth.Command) // save the probe away: the next one needs a clean editor
		waitFor(2*time.Second, func() bool { return !ed.State().Dirty })
	}
	return flags && landed && !stray, fmt.Sprintf("view %v fyne %T; key %q landed %v, also in the other pane %v; editor pane %q dirty before %v",
		view, fy, r, landed, stray, before.Pane, before.Dirty)
}

// cleanEditor saves the file by the API if it is dirty. A probe lands in
// the editor when it makes a clean file dirty, so an edit an earlier check
// left behind (a comment key that failed types its text into the file)
// would hide every probe after it: each starts from a saved file. The API,
// not the keys: the keys are what the checks prove.
func (s *selfTest) cleanEditor() {
	ed := s.pane.Editor()
	if ed.State().Dirty {
		_ = ed.Run(embed.CmdSave)
		waitFor(2*time.Second, func() bool { return !ed.State().Dirty })
	}
}

// reservedKeys: Cmd-K typed in the editor is the host's (its palette), not
// a comment, and the editor's comment key is another (Commands names it);
// with capture on Cmd-K is the editor's and comments; off, the host's
// again.
func (s *selfTest) reservedKeys() {
	ed := s.pane.Editor()
	s.clickOn(s.pane)
	if !waitFor(2*time.Second, func() bool { view, _ := s.focus(); return view }) {
		s.check("reserved keys", false, "precondition: a click did not give the editor the keyboard")
		return
	}
	cmdK := func(want bool, name string) {
		n := s.palette.Load()
		s.key("k", keyCodes['k'], synth.Command)
		host := waitFor(2*time.Second, func() bool { return s.palette.Load() > n })
		var st embed.State
		comment := false
		if want {
			st, comment = s.state(2*time.Second, func(st embed.State) bool { return st.Pane == "comment" })
		} else {
			time.Sleep(300 * time.Millisecond) // a comment box would open by now
			st = ed.State()
			comment = st.Pane == "comment"
		}
		s.check(name, host != want && comment == want, "host's palette ran %v, comment box %v (pane %q)", host, comment, st.Pane)
		if comment {
			s.key("\x1b", 53, 0) // esc: the box goes
			s.state(2*time.Second, func(st embed.State) bool { return st.Pane != "comment" })
		}
	}
	cmdK(false, "Cmd-K to the host")
	keys := commandKeys(ed, embed.CmdComment)
	s.check("comment key is not Cmd-K", len(keys) > 0 && keys[0] == "ctrl-alt-C", "comment.add on %v; unbound %v", keys, ed.Unbound())
	s.check("host keeps none of the text's keys", len(ed.Lost()) == 0, "lost %v", ed.Lost())
	ed.SetCapture(true)
	cmdK(true, "capture: Cmd-K comments")
	ed.SetCapture(false)
	cmdK(false, "capture off: Cmd-K host")
}

// commandKeys is the keys of command id live now.
func commandKeys(ed *embed.Editor, id string) []string {
	for _, c := range ed.Commands() {
		if c.ID == id {
			return c.Keys
		}
	}
	return nil
}
