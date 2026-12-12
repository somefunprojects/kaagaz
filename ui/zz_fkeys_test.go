package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// F1..F12 (keys-f): every F-key and modifier set is written, read and
// shown; a preset's F-key reaches its command wherever a letter key with
// cmd would; an F-key nothing binds does nothing.

var fMods = []port.Mods{0, port.ModShift, port.ModCmd, port.ModAlt, port.ModCtrl,
	port.ModCmd | port.ModShift, port.ModCmd | port.ModAlt, port.ModAlt | port.ModShift,
	port.ModCtrl | port.ModCmd | port.ModAlt | port.ModShift}

func TestFKeysRoundTrip(t *testing.T) {
	for n := 1; n <= 12; n++ {
		k := port.FKeys[n-1]
		if k.FNumber() != n {
			t.Fatalf("FKeys[%d].FNumber() = %d", n-1, k.FNumber())
		}
		for _, m := range fMods {
			s := port.Stroke{Key: k, Mods: m}
			spec := KeyString(s)
			if !strings.HasSuffix(spec, fmt.Sprintf("F%d", n)) || strings.Contains(spec, "?") {
				t.Fatalf("KeyString(F%d, %v) = %q", n, m, spec)
			}
			back, ok := ParseKey(spec)
			if !ok || !SameKey(back, s) {
				t.Fatalf("ParseKey(%q) = %+v %v, want %+v", spec, back, ok, s)
			}
			low, ok := ParseKey(strings.ToLower(spec))
			if !ok || !SameKey(low, s) {
				t.Fatalf("lower case %q: %+v %v", strings.ToLower(spec), low, ok)
			}
		}
	}
	for spec, want := range map[string]port.Stroke{
		"F12":       {Key: port.KeyF12},
		"f12":       {Key: port.KeyF12},
		"F1":        {Key: port.KeyF1},
		"F10":       {Key: port.KeyF10},
		"shift-F12": {Key: port.KeyF12, Mods: port.ModShift},
		"cmd-F12":   {Key: port.KeyF12, Mods: port.ModCmd},
		"alt-F7":    {Key: port.KeyF7, Mods: port.ModAlt},
		"shift-F6":  {Key: port.KeyF6, Mods: port.ModShift},
		"alt-F5":    {Key: port.KeyF5, Mods: port.ModAlt},
	} {
		got, ok := ParseKey(spec)
		if !ok || !SameKey(got, want) {
			t.Errorf("ParseKey(%q) = %+v %v, want %+v", spec, got, ok, want)
		}
	}
	for _, bad := range []string{"F0", "F13", "F", "F1 0", "F01", "shift-F", "FF1"} {
		if s, ok := ParseKey(bad); ok && s.Key != port.KeyRune {
			t.Errorf("ParseKey(%q) read a named key: %+v", bad, s)
		}
	}
	if s, _ := ParseKey("F10"); s.Key == port.KeyF1 {
		t.Error("F10 read as F1")
	}
	for spec, want := range map[port.Stroke]string{
		{Key: port.KeyF12, Mods: port.ModShift}:                           "shift-F12",
		{Key: port.KeyF7, Mods: port.ModCmd | port.ModAlt}:                "cmd-alt-F7",
		{Key: port.KeyF10}:                                                "F10",
		{Key: port.KeyF1, Mods: port.ModCtrl | port.ModCmd | port.ModAlt}: "ctrl-cmd-alt-F1",
	} {
		if got := KeyString(spec); got != want {
			t.Errorf("KeyString(%+v) = %q, want %q", spec, got, want)
		}
	}
}

// presetFKeys is the F-keys next week's presets bind, and F2..F4.
var presetFKeys = []string{"F2", "F3", "F4", "F12", "shift-F12", "cmd-F12", "alt-F7", "alt-F5", "shift-F6", "F1", "F11"}

func fKeymap(t *testing.T, cmd, spec string) *Keymap {
	t.Helper()
	s, ok := ParseKey(spec)
	if !ok {
		t.Fatalf("ParseKey(%q)", spec)
	}
	km, err := HostKeymap(PresetJetBrains, map[string][]port.Stroke{cmd: {s}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return &km
}

func pressSpec(t *testing.T, s *surface, spec string) {
	t.Helper()
	st, ok := ParseKey(spec)
	if !ok {
		t.Fatalf("ParseKey(%q)", spec)
	}
	s.press(st.Key, st.Mods)
}

// A preset's F-key opens quick open from the file pane, from the comment
// box (the words kept as a draft) and from find's box.
func TestFKeyPresetReachesItsCommand(t *testing.T) {
	for _, spec := range presetFKeys {
		t.Run(spec, func(t *testing.T) {
			km := fKeymap(t, CmdQuickOpen, spec)
			w, _, s := newMemWorkspace(t, map[string]string{"a.go": abc}, "a.go", func(c *Config) { c.Keys = km })
			s.settle()
			opened := func(where string) {
				t.Helper()
				if w.inp == nil || w.inp.kind != inputOpen {
					t.Fatalf("%s: %s did not open quick open", where, spec)
				}
				s.press(port.KeyEscape, 0)
			}
			pressSpec(t, s, spec)
			opened("file pane")

			w.cur.ed.SelectRange(s.h, 0, 0)
			s.frame()
			w.commentHere(s.h, w.cur, w.cur.ed.TextView(), 0, 5, 0)
			if !w.Composing() {
				t.Fatal("no comment box")
			}
			s.typ("words")
			pressSpec(t, s, spec)
			if w.Composing() || w.Summary().Drafts != 1 {
				t.Fatalf("comment box: composing %v drafts %d", w.Composing(), w.Summary().Drafts)
			}
			opened("comment box")

			s.chord('f', 0) // jetbrains' find is cmd-F too
			if w.inp == nil || w.inp.kind != inputFind {
				t.Fatal("no find")
			}
			s.typ("beta")
			pressSpec(t, s, spec)
			opened("find's box")
		})
	}
}

// From the review pane too: an F-key bound to the file pane goes there.
func TestFKeyPresetInTheReviewPane(t *testing.T) {
	for _, spec := range []string{"F2", "F4", "F12", "shift-F12", "alt-F7"} {
		km := fKeymap(t, CmdFilePane, spec)
		w := keymapWorkspace(t, km)
		s := newSurface(t, w)
		s.settle()
		s.driver().Chord('R', port.ModAlt) // the review: cmd-alt-R in every keymap (R86, tabs-a)
		s.settle()
		if w.keysRole() != paneRight {
			t.Fatalf("%s: not in the review", spec)
		}
		pressSpec(t, s, spec)
		if w.keysRole() != paneLeft {
			t.Errorf("%s from the review pane: focus %v", spec, w.keysRole())
		}
	}
}

// The jetbrains preset's own F4 (mb.enterFile, its jump to source; F2 was
// next comment before keys-fix) leaves the comment box as every command's
// key does: the box's demo-key swallow is for unbound keys only.
func TestJetBrainsF2LeavesTheCommentBox(t *testing.T) {
	km := PresetKeymap(PresetJetBrains)
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": abc}, "a.go", func(c *Config) { c.Keys = &km })
	s.settle()
	w.cur.ed.SelectRange(s.h, 0, 0)
	s.frame()
	w.commentHere(s.h, w.cur, w.cur.ed.TextView(), 0, 5, 0)
	s.typ("words")
	s.press(port.KeyF4, 0)
	if w.Composing() || w.Summary().Drafts != 1 {
		t.Fatalf("F4 in the box: composing %v drafts %d", w.Composing(), w.Summary().Drafts)
	}
}

// An F-key nothing binds does nothing anywhere: no typing, no box, no
// focus change. An unbound F2 in the panes pokes the stand-in agent, as
// it always has (TestStandaloneDemoFKeysUnchanged).
func TestUnboundFKeysDoNothing(t *testing.T) {
	for _, preset := range []bool{false, true} {
		var edit func(*Config)
		if preset {
			km := PresetKeymap(PresetVSCode) // binds shift-F3 only
			edit = func(c *Config) { c.Keys = &km }
		}
		w, _, s := newMemWorkspace(t, map[string]string{"a.go": abc}, "a.go", edit)
		s.settle()
		pokes := 0
		w.cfg.Poke = func([]string) error { pokes++; return nil }
		each := func(where string, check func() string) {
			t.Helper()
			for n := 1; n <= 12; n++ {
				for _, m := range fMods {
					k := port.Stroke{Key: port.FKeys[n-1], Mods: m}
					if w.keymap().Command(k) != "" || (n == 2 && where == "file pane") { // F2: the demo poke, any modifiers, as before
						continue
					}
					before := check()
					s.press(k.Key, k.Mods)
					if after := check(); after != before {
						t.Fatalf("preset %v, %s: %s changed %q -> %q", preset, where, KeyString(k), before, after)
					}
				}
			}
		}
		each("file pane", func() string {
			return fmt.Sprint(w.cur.ed.Text(), w.inp != nil, w.Composing(), w.keysRole(), pokes)
		})
		w.cur.ed.SelectRange(s.h, 0, 0)
		s.frame()
		w.commentHere(s.h, w.cur, w.cur.ed.TextView(), 0, 5, 0)
		s.typ("words")
		each("comment box", func() string {
			return fmt.Sprint(w.comp != nil && w.comp.ed.Text() == "words", w.Composing(), pokes, w.cur.ed.Text())
		})
		s.press(port.KeyEscape, 0)
		s.chord('f', 0)
		s.typ("beta")
		each("find", func() string {
			return fmt.Sprint(w.inp != nil && w.inp.ed.Text() == "beta", w.cur.ed.Text(), pokes)
		})
	}
}

// dt's demo keys stay: F2 pokes the stand-in agent, F3 and F4 do nothing,
// in the file pane; in the comment box all three do nothing.
func TestStandaloneDemoFKeysUnchanged(t *testing.T) {
	w := keymapWorkspace(t, nil)
	pokes := 0
	w.cfg.Poke = func([]string) error { pokes++; return nil }
	s := newSurface(t, w)
	s.settle()
	text := w.cur.ed.Text()
	s.press(port.KeyF2, 0)
	if pokes != 1 {
		t.Fatalf("F2: %d pokes", pokes)
	}
	s.press(port.KeyF3, 0)
	s.press(port.KeyF4, 0)
	if pokes != 1 || w.cur.ed.Text() != text || w.inp != nil {
		t.Fatalf("F3/F4: pokes %d, text changed %v", pokes, w.cur.ed.Text() != text)
	}
	w.commentHere(s.h, w.cur, w.cur.ed.TextView(), 0, 5, 0)
	s.driver().Type("x")
	for _, k := range []port.Key{port.KeyF2, port.KeyF3, port.KeyF4, port.KeyF11} { // F12 is the definition's in dt's keys since keys-fix
		s.press(k, 0)
	}
	if !w.Composing() || w.comp.ed.Text() != "x" || pokes != 1 {
		t.Fatalf("comment box: composing %v pokes %d", w.Composing(), pokes)
	}
}

// The key strip spells a preset's F-key as KeyString does.
func TestFKeysShownSpelled(t *testing.T) {
	for _, spec := range []string{"shift-F12", "cmd-alt-F7", "F10", "F1"} {
		w := keymapWorkspace(t, fKeymap(t, CmdComment, spec))
		s := newSurface(t, w)
		s.settle()
		if h := strings.Join(w.Hints(), "|"); !strings.Contains(h, spec+" comment") {
			t.Errorf("strip %s, want %q", h, spec+" comment")
		}
	}
}

// The demo keys act only where the stand-in agent is (Config.Poke): in a
// host, vscode or jetbrains, capture on or off, F2..F4 and cmd-shift-R say
// nothing and change nothing unless a command binds them.
func TestDemoKeysOnlyWithTheStandInAgent(t *testing.T) {
	vs, jb := PresetKeymap(PresetVSCode), PresetKeymap(PresetJetBrains)
	keys := []port.Stroke{{Key: port.KeyF2}, {Key: port.KeyF2, Mods: port.ModCmd | port.ModShift},
		{Key: port.KeyF3}, {Key: port.KeyF4}, {Key: port.KeyRune, Rune: 'R', Mods: port.ModCmd | port.ModShift}}
	for _, c := range []struct {
		name    string
		km      *Keymap
		capture bool
	}{{"vscode", &vs, false}, {"vscode capture", &vs, true}, {"jetbrains", &jb, false}, {"jetbrains capture", &jb, true}, {"no poke standalone", nil, false}} {
		w := keymapWorkspace(t, c.km)
		w.SetCapture(c.capture)
		s := newSurface(t, w)
		s.settle()
		text := w.cur.ed.Text()
		for _, k := range keys {
			if w.keymap().Command(k) != "" {
				continue
			}
			w.msg = ""
			w.Event(s.h, port.KeyEvent{Key: k.Key, Rune: k.Rune, Mods: k.Mods})
			if w.msg != "" || w.cur.ed.Text() != text || w.inp != nil || w.Composing() {
				t.Errorf("%s %s: says %q, text changed %v", c.name, KeyString(k), w.msg, w.cur.ed.Text() != text)
			}
		}
		if h := strings.Join(w.Hints(), "|"); strings.Contains(h, "(demo)") {
			t.Errorf("%s: strip offers the demo: %s", c.name, h)
		}
	}
}
