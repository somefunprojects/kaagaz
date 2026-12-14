package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

func key(t *testing.T, spec string) port.Stroke {
	t.Helper()
	s, ok := ParseKey(spec)
	if !ok {
		t.Fatalf("ParseKey(%q) failed", spec)
	}
	return s
}

// harnessKeys is the set a harness keeps (Piyush's: the palette and quick
// switching): cmd-K, cmd-1..9, cmd-alt-1..9 ("cmd" is Ctrl off macOS).
func harnessKeys() []string {
	ks := []string{"cmd-K"}
	for d := '1'; d <= '9'; d++ {
		ks = append(ks, "cmd-"+string(d), "cmd-alt-"+string(d))
	}
	return ks
}

// Every preset leaves the harness keys alone, takes no key from its text
// view (its own table, and the file pane's wrap toggle), binds every
// command the table gives a key (TestKeyTableIsR86), and gives no key to
// two commands but the definition's, which follow tries first.
func TestPresetsAvoidHarnessAndViewKeys(t *testing.T) {
	var taken []port.Stroke
	for _, k := range harnessKeys() {
		taken = append(taken, key(t, k))
	}
	for _, p := range []Preset{PresetVSCode, PresetJetBrains} {
		km := PresetKeymap(p)
		viewKeys := map[string]string{"cmd-alt-z": "view.toggleWrap"} // first stroke -> command
		for _, b := range km.Text().Bindings {
			viewKeys[strings.Fields(b.Keys)[0]] = b.Command
		}
		// changed (job B, R86): a command a preset gives no key on purpose
		// (its list empty, not nil) is the one unbound
		var meant []string
		for _, c := range commandTable {
			if l := map[Preset][]string{PresetVSCode: c.vscode, PresetJetBrains: c.jetbrains}[p]; l != nil && len(l) == 0 {
				meant = append(meant, c.id)
			}
		}
		if u := km.Unbound(); !slices.Equal(u, meant) {
			t.Errorf("%v: unbound %v, want %v", p, u, meant)
		}
		seen := map[string]string{}
		for _, c := range Commands() {
			for _, s := range km.Keys(c.ID) {
				name := KeyString(s)
				if slices.ContainsFunc(taken, func(r port.Stroke) bool { return SameKey(r, s) }) {
					t.Errorf("%v: %s on %s, a harness key", p, c.ID, name)
				}
				for v, vc := range viewKeys {
					if vs, ok := ParseKey(strings.ReplaceAll(v, "escape", "esc")); ok && SameKey(vs, s) && vc != c.ID && vc != "file.save" && !(c.ID == CmdReviewPane && vc == "file.reload") { // R86: the review's key wins over reload
						t.Errorf("%v: %s on %s, the text view's %s", p, c.ID, name, v)
					}
				}
				if o, ok := seen[name]; ok && !(o == CmdFollow && c.ID == CmdDefinition) {
					t.Errorf("%v: %s on both %s and %s", p, name, o, c.ID)
				}
				seen[name] = c.ID
				if got, ok := ParseKey(name); !ok || !SameKey(got, s) {
					t.Errorf("KeyString(%+v) = %q does not read back", s, name)
				}
			}
		}
	}
	if PresetKeymap(PresetVSCode).Command(key(t, "cmd-B")) != "" || PresetKeymap(PresetJetBrains).Command(key(t, "cmd-B")) != CmdFollow {
		t.Error("cmd-B: JetBrains' go to declaration only (follow first)")
	}
	// the standalone keymap is dt's: cmd-K comments; cmd-1 and cmd-2 retired (tabs-a): cmd-alt-R is the review, cmd-alt-\ the other side
	st := StandaloneKeymap()
	for spec, id := range map[string]string{"cmd-K": CmdComment, "cmd-1": "", "cmd-2": "", "cmd-alt-R": CmdReviewPane, "cmd-alt-\\": CmdOtherSide, "cmd-shift-]": CmdTabNext, "cmd-shift-[": CmdTabPrevious, "cmd-S": CmdSave, "alt-enter": CmdFollow} {
		if got := st.Command(key(t, spec)); got != id {
			t.Errorf("standalone %s runs %q, want %q", spec, got, id)
		}
	}
}

func TestHostKeymapRebindUnbindAndErrors(t *testing.T) {
	reserved := []port.Stroke{key(t, "cmd-K"), key(t, "ctrl-alt-Y")}
	km, err := HostKeymap(PresetVSCode, map[string][]port.Stroke{
		CmdComment: {key(t, "cmd-shift-M")},
		CmdSend:    nil,                    // unbound by the host
		CmdSave:    {key(t, "ctrl-alt-C")}, // takes the preset's comment key
		CmdDeny:    {key(t, "cmd-alt-N"), key(t, "cmd-shift-N")},
	}, reserved)
	if err != nil {
		t.Fatal(err)
	}
	for spec, id := range map[string]string{"cmd-shift-M": CmdComment, "ctrl-alt-C": CmdSave, "cmd-S": "", "cmd-K": "", "ctrl-alt-enter": "", "cmd-shift-N": CmdDeny} {
		if got := km.Command(key(t, spec)); got != id {
			t.Errorf("%s runs %q, want %q", spec, got, id)
		}
	}
	// changed (job B, R86): the fold toggles have no key in a preset; (tabs-d) nor has "Turn the split"
	if u := km.Unbound(); !slices.Equal(u, []string{CmdSend, CmdFilePane, CmdSplitTurn, CmdFoldItem, CmdFoldReviewed, CmdFoldFile, CmdUnfoldFile, CmdShowGenerated, CmdHideGenerated, CmdShowTests, CmdHideTests, CmdShowBinary, CmdHideBinary, CmdOrderByCalls, CmdOrderDefault, CmdReviewOrder, CmdOpenOld, CmdOldFollow, CmdAllow, CmdToggleRemoved, CmdToggleTabMarks}) {
		t.Errorf("unbound %v, want batch.send (unbound), the fold toggles (none in a preset), split.turn, agent.allow and pane.file (no key since tabs-a) (its key kept by the host)", u)
	}
	for name, bind := range map[string]map[string][]port.Stroke{
		"unknown command": {"comment.nope": {key(t, "cmd-shift-M")}},
		"a host key":      {CmdComment: {key(t, "cmd-K")}},
		"one key twice":   {CmdComment: {key(t, "cmd-shift-M")}, CmdSend: {key(t, "cmd-shift-M")}},
	} {
		if _, err := HostKeymap(PresetVSCode, bind, reserved); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if _, err := HostKeymap(Preset(9), nil, nil); err == nil {
		t.Error("unknown preset: no error")
	}
}

// commentOpen reports whether the comment box is open.
func commentOpen(w *Workspace) bool { return w.comp != nil }

// The class, in a workspace: a host keeps cmd-K (its palette), the comment
// is rebound; the strip shows the live key, the key comments, cmd-K does
// not; capture on makes the standalone keymap live (cmd-K comments, the
// strip says cmd-K and that the editor has every key); capture off brings
// the host's back. A direct Run comments with no key at all.
func TestWorkspaceFollowsHostKeymapAndCapture(t *testing.T) {
	reserved := []string{"cmd-K", "cmd-1", "cmd-2", "cmd-alt-1"}
	var res []port.Stroke
	for _, r := range reserved {
		res = append(res, key(t, r))
	}
	km, err := HostKeymap(PresetVSCode, map[string][]port.Stroke{CmdComment: {key(t, "cmd-shift-M")}}, res)
	if err != nil {
		t.Fatal(err)
	}
	w := keymapWorkspace(t, &km, reserved...)
	s := newSurface(t, w)
	s.settle()
	d := s.driver()
	hints := func() string { return strings.Join(w.Hints(), "|") }

	if h := hints(); !strings.Contains(h, "cmd-shift-M comment on this line") || strings.Contains(h, "cmd-K") ||
		!strings.Contains(h, "cmd-alt-R review") || strings.Contains(h, "cmd-2") {
		t.Fatalf("embedded strip: %s", h)
	}
	// cmd-K, were it to reach the workspace (the host keeps it), is no comment
	d.Chord('K', 0)
	if commentOpen(w) {
		t.Fatal("cmd-K opened a comment in the host's keymap")
	}
	d.Chord('M', port.ModShift)
	if !commentOpen(w) {
		t.Fatal("the rebound key did not open a comment")
	}
	d.Key(port.KeyEscape, 0)

	w.SetCapture(true)
	if h := hints(); !strings.Contains(h, "cmd-K comment on this line") || !strings.Contains(h, "cmd-alt-R review") ||
		!strings.Contains(h, "keys editor captures all keys") {
		t.Fatalf("capture strip: %s", h)
	}
	d.Chord('K', 0)
	if !commentOpen(w) {
		t.Fatal("capture: cmd-K did not comment")
	}
	d.Key(port.KeyEscape, 0)
	d.Chord('R', port.ModAlt)
	if w.keysRole() != paneRight {
		t.Fatal("capture: cmd-2 did not go to the review")
	}
	d.Chord('\\', port.ModAlt)

	w.SetCapture(false)
	if h := hints(); strings.Contains(h, "cmd-K") || strings.Contains(h, "keys all") {
		t.Fatalf("capture off, strip: %s", h)
	}
	d.Chord('K', 0)
	if commentOpen(w) {
		t.Fatal("capture off: cmd-K commented")
	}

	if !w.Run(&testHost{}, CmdComment) || !commentOpen(w) {
		t.Fatal("Run(comment.add) did not open the comment box")
	}
	// no modal box: another command closes it (nothing typed: cancelled)
	// and runs
	if !w.Run(&testHost{}, CmdReviewPane) || w.keysRole() != paneRight || commentOpen(w) {
		t.Error("Run(pane.review) with the comment box open did not close it and go to the review")
	}
	if w.Run(&testHost{}, "no.such") {
		t.Error("Run of an unknown command reported done")
	}
}

// A host that moves save to another key: that key saves, cmd-S (the text
// view's own binding) no longer does.
func TestReboundSaveLeavesTheViewKey(t *testing.T) {
	km, err := HostKeymap(PresetJetBrains, map[string][]port.Stroke{CmdSave: {key(t, "cmd-shift-M")}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	w := keymapWorkspace(t, &km)
	s := newSurface(t, w)
	s.settle()
	d := s.driver()
	d.Type("x")
	if len(w.Dirty()) == 0 {
		t.Fatal("typing left the file clean")
	}
	d.Chord('S', 0)
	s.settle()
	if len(w.Dirty()) == 0 {
		t.Fatal("cmd-S saved though the host moved save away")
	}
	d.Chord('M', port.ModShift)
	s.until("saved", func() bool { s.frame(); return len(w.Dirty()) == 0 })
	if h := strings.Join(w.Hints(), "|"); !strings.Contains(h, "cmd-shift-M save") {
		t.Errorf("strip: %s", h)
	}
	if got := fmt.Sprint(km.Command(key(t, "cmd-B"))); got != CmdFollow {
		t.Errorf("JetBrains cmd-B: %q", got)
	}
}
