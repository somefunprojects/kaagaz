package ui

import (
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// oldDT is dt's command keys as Workspace.key matched them before the
// command table (0edb3b6): the command a stroke ran, "" for none (the
// demo keys and esc are not commands). cmd-S went to the text view's
// file.save then; it is the save command now, on the same key.
func oldDT(s port.Stroke) string {
	cmd := s.Mods&port.ModCmd != 0
	shift := s.Mods&port.ModShift != 0
	alt := s.Mods&port.ModAlt != 0
	r := s.Key == port.KeyRune
	const all = port.ModCmd | port.ModAlt | port.ModShift | port.ModCtrl
	switch {
	case r && s.Mods&all == port.ModCmd|port.ModAlt && s.Rune == 'Y':
		return CmdAllow
	case r && s.Mods&all == port.ModCmd|port.ModAlt && s.Rune == 'N':
		return CmdDeny
	case r && s.Mods&all == port.ModCmd && s.Rune == 'S':
		return CmdSave
	case cmd && alt && !shift && r && s.Rune == 'O':
		return CmdShowBackground
	case cmd && s.Key == port.KeyEnter && shift:
		return CmdRetry
	case cmd && alt && s.Key == port.KeyBackspace:
		return CmdAbandon
	case cmd && s.Key == port.KeyEnter:
		return CmdSend
	case cmd && shift && s.Key == port.KeyBackspace:
		return CmdCommentDelete
	case s.Key == port.KeyF2, cmd && shift && r && s.Rune == 'R':
		return "" // the demo's poke
	case cmd && alt && !shift && r && s.Rune == 'K':
		return CmdCommentEdit
	case r && s.Mods&all == port.ModCmd|port.ModShift && s.Rune == 'T':
		return CmdTabReopen // added with keys-nav (not one of dt's old keys)
	case s.Key == port.KeyLeft && s.Mods&all == port.ModCmd|port.ModAlt:
		return CmdNavBack // added with FASTLANE 3 (the mirror of cmd-alt-right; not one of dt's old keys)
	case s.Key == port.KeyLeft && s.Mods&all == port.ModCmd|port.ModCtrl:
		return CmdTabToFirst // added with tabs-d (VS Code's move-to-the-other-group key; not one of dt's old keys)
	case r && s.Mods&all == port.ModCmd && s.Rune == 'B':
		return CmdDefinition // added with b-click (not one of dt's old keys)
	case r && s.Mods&all == port.ModCmd|port.ModAlt && s.Rune == 'B':
		return CmdImplementations // added with nav-impl (not one of dt's old keys)
	case r && s.Mods&all == port.ModCmd && s.Rune == 'F':
		return CmdFind // added with find in file (not one of dt's old keys)
	case r && s.Mods&all == port.ModCmd && s.Rune == 'G':
		return CmdFindNext // added with find in file
	case r && s.Mods&all == port.ModCmd|port.ModShift && s.Rune == 'G':
		return CmdFindPrevious // added with find in file
	case r && s.Mods&all == port.ModCmd|port.ModShift && s.Rune == 'F':
		return CmdSearch // added with search across files
	case r && s.Mods&all == port.ModCmd && s.Rune == 'P':
		return CmdQuickOpen // added with quick open (not one of dt's old keys)
	case r && s.Mods&all == port.ModCtrl && s.Rune == 'G':
		return CmdGoToLine // added with go to line
	case r && s.Mods&all == port.ModCmd|port.ModAlt && s.Rune == 'F',
		r && s.Mods&all == port.ModCmd|port.ModAlt|port.ModShift && s.Rune == 'F':
		return "" // R69's fold toggles, not dt's old keys; given up for replace (keys-replace, the tabs manager's yes)
	case r && s.Mods&all == port.ModCmd|port.ModAlt && s.Rune == 'G':
		return CmdItemToFile // added with rev-textpane (the text pane's enter, not one of dt's old keys)
	case r && s.Mods&all == port.ModCmd|port.ModAlt && s.Rune == 'R':
		return CmdReviewPane // tabs-a: the review's key (cmd-2 retired)
	case r && s.Mods&all == port.ModCmd|port.ModAlt && s.Rune == 'J':
		return CmdItemNext // added with rev-textpane (the text pane's n)
	case r && s.Mods&all == port.ModCmd|port.ModAlt|port.ModShift && s.Rune == 'J':
		return CmdItemPrevious // added with rev-textpane (the text pane's p)
	case cmd && !alt && r:
		switch s.Rune {
		case 'K':
			if shift {
				return CmdCommentBox
			}
			return CmdComment
		case 'E':
			return CmdMarkReviewed
		case 'J':
			if shift {
				return CmdCommentPrevious
			}
			return CmdCommentNext
		case '1', '2': // retired with tabs-a: the harness's keys
			return ""
		case 'R':
			return CmdReviewReload
		case 'W': // R82, new since dt's old keys
			if s.Mods&(port.ModAlt|port.ModShift|port.ModCtrl) == 0 {
				return CmdTabClose
			}
		}
	case s.Key == port.KeyEnter && s.Mods&(port.ModAlt|port.ModCmd|port.ModCtrl) == port.ModAlt:
		if shift {
			return CmdFollowElsewhere
		}
		return CmdFollow
	}
	return ""
}

// dt's keys are the VS Code table now (R86, the front's ruling B of
// 2026-11-24), matched exactly (dt's loose matching ended: cmd-ctrl-K,
// cmd-alt-enter, cmd-shift-1 are nothing). Every key dt had, under every
// set of modifiers, runs what it ran before or nothing: an old key that
// moved never does something else (R86 for dt's own users).
func TestStandaloneOldDtKeysSameOrNothing(t *testing.T) {
	st := StandaloneKeymap()
	keys := []port.Stroke{
		{Key: port.KeyEnter}, {Key: port.KeyBackspace}, {Key: port.KeyDelete}, {Key: port.KeyEscape},
		{Key: port.KeyTab}, {Key: port.KeyF2}, {Key: port.KeyF3}, {Key: port.KeyF4}, {Key: port.KeyLeft},
	}
	for r := 'A'; r <= 'Z'; r++ {
		keys = append(keys, port.Stroke{Key: port.KeyRune, Rune: r})
	}
	for r := '0'; r <= '9'; r++ {
		keys = append(keys, port.Stroke{Key: port.KeyRune, Rune: r})
	}
	kept, moved := 0, 0
	for _, k := range keys {
		for m := port.Mods(0); m < 16; m++ {
			s := k
			for i, bit := range []port.Mods{port.ModCmd, port.ModAlt, port.ModShift, port.ModCtrl} {
				if m&(1<<i) != 0 {
					s.Mods |= bit
				}
			}
			got, old := st.Command(s), oldDT(s)
			// two of dt's keys reached their command only through its
			// loose match (alt ignored on cmd-shift-enter, shift on
			// cmd-alt-backspace): nobody pressed them for it, and the table
			// gives both keys a command of their own
			loose := map[string]bool{"cmd-alt-shift-enter": true, "cmd-alt-shift-backspace": true}
			switch {
			case old == "", loose[KeyString(s)]:
			case got == old:
				kept++
			case got == "":
				moved++
			default:
				t.Errorf("%s: standalone runs %q, dt ran %q", KeyString(s), got, old)
			}
		}
	}
	if kept == 0 || moved == 0 {
		t.Errorf("the sweep cannot tell: %d kept, %d moved", kept, moved)
	}
	for _, spec := range []string{"cmd-ctrl-K", "cmd-alt-enter", "cmd-shift-1", "cmd-ctrl-S"} {
		if got := st.Command(key(t, spec)); got != "" {
			t.Errorf("standalone %s (dt's loose match): %q", spec, got)
		}
	}
	// the presets match exactly
	if got := PresetKeymap(PresetVSCode).Command(key(t, "cmd-alt-enter")); got != "" {
		t.Errorf("VS Code cmd-alt-enter: %q", got)
	}
}

// Bind refuses every essential of the text view, not only the review's
// seven; a key that is no essential binds. Since R86 (keys-text) each
// preset has its own text table: JetBrains' cmd-], cmd-alt-R and
// cmd-shift-down are nothing there and bind (cmd-D is duplicate: refused); shift-enter is the comment
// box's new line in every table and is refused; VS Code's cmd-alt-shift-R
// is file.reload's, a text command, so a workspace command on it is
// refused (one press, one meaning) and the error names it, and its
// cmd-alt-R (Reveal in Finder there) is free.
func TestBindRefusesTextEssentials(t *testing.T) {
	for _, spec := range []string{"cmd-X", "cmd-shift-Z", "delete", "left", "cmd-shift-end", "pageup",
		"shift-A", "alt-E", "space", "minus", "esc", "tab", "enter", "shift-enter", "cmd-home"} {
		_, err := HostKeymap(PresetJetBrains, map[string][]port.Stroke{CmdSend: {key(t, spec)}}, nil)
		if err == nil || !strings.Contains(err.Error(), "the text view's own key") {
			t.Errorf("Bind %s: %v", spec, err)
		}
	}
	for _, spec := range []string{"ctrl-A", "cmd-shift-M", "F3", "cmd-alt-R"} {
		if _, err := HostKeymap(PresetVSCode, map[string][]port.Stroke{CmdSend: {key(t, spec)}}, nil); err != nil {
			t.Errorf("Bind %s: %v", spec, err)
		}
	}
	if _, err := HostKeymap(PresetJetBrains, map[string][]port.Stroke{CmdSend: {key(t, "cmd-D")}}, nil); err == nil || !strings.Contains(err.Error(), "edit.duplicate") {
		t.Errorf("JetBrains Bind cmd-D (duplicate, keys-lines): %v", err)
	}
	for _, spec := range []string{"cmd-]", "cmd-alt-R", "cmd-shift-down", "cmd-up"} {
		if _, err := HostKeymap(PresetJetBrains, map[string][]port.Stroke{CmdSend: {key(t, spec)}}, nil); err != nil {
			t.Errorf("JetBrains Bind %s (nothing there): %v", spec, err)
		}
	}
	if _, err := HostKeymap(PresetVSCode, map[string][]port.Stroke{CmdSend: {key(t, "cmd-alt-shift-R")}}, nil); err == nil || !strings.Contains(err.Error(), "file.reload") {
		t.Errorf("VS Code Bind cmd-alt-shift-R: %v", err)
	}
}

// Lost lists the essentials the host keeps, and nothing else.
func TestLostListsTheTextKeysTheHostKeeps(t *testing.T) {
	var res []port.Stroke
	for _, r := range []string{"cmd-K", "cmd-Z", "cmd-V", "cmd-1", "enter", "Q"} {
		res = append(res, key(t, r))
	}
	km, err := HostKeymap(PresetVSCode, nil, res)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"cmd-Z (edit.undo)", "cmd-V (clipboard.paste)", "enter (edit.newline)", "Q (typing)"}
	if got := km.Lost(); !slices.Equal(got, want) {
		t.Errorf("Lost = %q, want %q", got, want)
	}
	if km, _ := HostKeymap(PresetVSCode, nil, res[:1]); km.Lost() != nil {
		t.Errorf("cmd-K only: Lost = %q", km.Lost())
	}
}

// Key names spell minus, space and the motion keys, and read back.
func TestKeyNamesMinusSpaceMotion(t *testing.T) {
	for spec, want := range map[string]string{
		"cmd--": "cmd-minus", "-": "minus", "cmd-minus": "cmd-minus", "space": "space", "ctrl-Space": "ctrl-space",
		"alt-pageup": "alt-pageup", "Left": "left", "shift-end": "shift-end", "cmd-/": "cmd-/",
	} {
		s, ok := ParseKey(spec)
		if !ok {
			t.Errorf("ParseKey(%q) failed", spec)
			continue
		}
		if got := KeyString(s); got != want {
			t.Errorf("KeyString(ParseKey(%q)) = %q, want %q", spec, got, want)
		}
		if back, ok := ParseKey(KeyString(s)); !ok || !SameKey(back, s) {
			t.Errorf("%q does not read back", KeyString(s))
		}
	}
	for _, bad := range []string{"", "cmd-", "cmd- ", "hyper-K", "KK"} {
		if _, ok := ParseKey(bad); ok {
			t.Errorf("ParseKey(%q) read", bad)
		}
	}
}

// A host that keeps cmd-K but lets it by (its HostKey declined it): the
// text view's cmd-K cmd-S sequence does not start, so the next key types.
// Since R86 (keys-text) no preset binds cmd-K cmd-S (the harness key): a
// host that does not keep cmd-K has no sequence either, and the next key
// types too. Standalone (capture) keeps it, where cmd-K comments first.
func TestReservedCmdKStartsNoSequence(t *testing.T) {
	for _, reserve := range []bool{true, false} {
		var res []string
		if reserve {
			res = []string{"cmd-K"}
		}
		var rs []port.Stroke
		for _, r := range res {
			rs = append(rs, key(t, r))
		}
		km, err := HostKeymap(PresetVSCode, nil, rs)
		if err != nil {
			t.Fatal(err)
		}
		w := keymapWorkspace(t, &km, res...)
		s := newSurface(t, w)
		s.settle()
		d := s.driver()
		d.Chord('K', 0)
		d.Type("x")
		s.settle()
		if typed := len(w.Dirty()) > 0; !typed {
			t.Errorf("cmd-K reserved %v: the next key typed %v", reserve, typed)
		}
	}
}

// No preset gives F2 a command now (R86 moved JetBrains' next comment to
// ctrl-alt-J): where the demo's keys act (the stand-in agent, no -keys)
// the strip names F2 and it pokes under either preset's commands.
func TestDemoHintYieldsF2ToJetBrains(t *testing.T) {
	for _, p := range []Preset{PresetJetBrains, PresetVSCode} {
		km := PresetKeymap(p)
		w := keymapWorkspace(t, &km)
		pokes := 0
		w.cfg.Poke = func([]string) error { pokes++; return nil }
		s := newSurface(t, w)
		s.settle()
		press(t, w, s.h, "cmd-alt-R")
		s.settle()
		if w.keysRole() != paneRight {
			t.Fatalf("%v: not in the review", p)
		}
		if h := strings.Join(w.Hints(), "|"); !strings.Contains(h, "F2 agent edits") {
			t.Errorf("%v: strip %s, want F2", p, h)
		}
		press(t, w, s.h, "F2")
		if pokes != 1 {
			t.Errorf("%v: F2 poked %d times", p, pokes)
		}
	}
}

// The multibuffer in the review pane's place (editor's mb-step2) has dt's
// keys as editor had them, through the command table: cmd-S saves the
// excerpt's file, cmd-alt-\ is the other side (the files; tabs-a, was
// cmd-1), cmd-E marks nothing (it has no marks), and the strip shows the
// live keymap's keys for the first two.
func TestMultibufferKeysGoThroughTheTable(t *testing.T) {
	for _, tc := range []struct {
		name       string
		km         *Keymap
		save, file string
	}{
		{"standalone", nil, "cmd-S", "cmd-alt-\\"},
		{"jetbrains", ptr(PresetKeymap(PresetJetBrains)), "cmd-S", "alt-tab"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := keymapWorkspace(t, tc.km)
			s := newSurface(t, w)
			s.settle()
			if err := w.OpenMultibuffer(s.h, []string{Sample + ":1-3"}); err != nil {
				t.Fatal(err)
			}
			s.until("excerpt", func() bool { s.frame(); return w.Multibuffer() != nil && w.Focus() == "results" })
			s.settle()
			h := strings.Join(w.Hints(), "|")
			for _, want := range []string{tc.save + " save", tc.file + " other side"} {
				if !strings.Contains(h, want) {
					t.Errorf("strip lacks %q: %s", want, h)
				}
			}
			for _, e := range strings.Split(h, "|") {
				if tc.file == "" && strings.HasSuffix(e, " file") && !strings.HasSuffix(e, "save this file") {
					t.Errorf("strip offers a file pane key: %s", h)
				}
			}
			if w.Run(s.h, CmdMarkReviewed) {
				t.Error("mark reviewed ran in a multibuffer")
			}
			if err := w.MultibufferGoTo(s.h, "package"); err != nil {
				t.Fatal(err)
			}
			s.settle()
			d := s.driver()
			d.Type("x")
			if len(w.Dirty()) == 0 {
				t.Fatal("typing in the excerpt left the file clean")
			}
			sv, _ := ParseKey(tc.save)
			w.Event(s.h, port.KeyEvent{Key: sv.Key, Rune: sv.Rune, Mods: sv.Mods})
			s.until("saved", func() bool { s.frame(); return len(w.Dirty()) == 0 })
			if tc.file == "" {
				return
			}
			fk, _ := ParseKey(tc.file)
			w.Event(s.h, port.KeyEvent{Key: fk.Key, Rune: fk.Rune, Mods: fk.Mods})
			if got := w.Focus(); got != "file" {
				t.Errorf("%s: focus %s", tc.file, got)
			}
		})
	}
}

func ptr[T any](v T) *T { return &v }
