package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/selection"
	"github.com/somefunprojects/kaagaz/view"
)

// press sends the stroke spec names to the workspace.
func press(t *testing.T, w *Workspace, h port.Host, spec string) {
	t.Helper()
	s := key(t, spec)
	w.Event(h, port.KeyEvent{Key: s.Key, Rune: s.Rune, Mods: s.Mods})
}

// edState is what a key may change in ed: its text and its selections.
func edState(ed *view.Editor) string { return ed.Text() + "\x00" + fmt.Sprint(ed.Selections()) }

// jbDead is the keys JetBrains gives another meaning, which its preset
// leaves doing nothing to the text (R86).
var jbDead = []string{"cmd-[", "cmd-]", "cmd-delete", "cmd-alt-up", "cmd-alt-down"} // cmd-D, cmd-backspace, shift-enter: the line commands (keys-lines)

// The VS Code preset's text table is today's MacKeymap, but for cmd-K
// cmd-S (the harness's cmd-K) and the keys table's two moves: reload on
// cmd-alt-shift-R, overwrite in place on ctrl-alt-S (VS Code's cmd-alt-R
// is Reveal in Finder, cmd-alt-S Save All). The standalone table is the
// VS Code preset's (R86, ruling B of 2026-11-24).
func TestVSCodeTextTableIsMacKeymap(t *testing.T) {
	norm := func(src view.Source) []string {
		var out []string
		for _, b := range src.Bindings {
			out = append(out, fmt.Sprintf("%s|%s|%s|%v", strings.ToLower(b.Keys), b.Command, b.When, b.Args))
		}
		slices.Sort(out)
		return out
	}
	var want []string
	for _, b := range norm(view.MacKeymap) {
		if !strings.HasPrefix(b, "cmd-k cmd-s|") && !strings.HasPrefix(b, "cmd-alt-r|") && !strings.HasPrefix(b, "cmd-alt-s|") && !strings.HasPrefix(b, "cmd-shift-s|") {
			want = append(want, b)
		}
	}
	want = append(want, "cmd-alt-shift-r|file.reload||{0  map[]}", "ctrl-alt-s|file.overwriteInPlace||{0  map[]}", "ctrl-alt-shift-s|file.saveOverwrite||{0  map[]}")
	want = append(want, "alt-shift-down|edit.copyLineDown||{0  map[]}", "alt-shift-up|edit.copyLineUp||{0  map[]}", // keys-lines
		"alt-up|edit.moveLineUp||{0  map[]}", "alt-down|edit.moveLineDown||{0  map[]}", "cmd-shift-k|edit.deleteLine||{0  map[]}",
		"cmd-enter|edit.insertLineBelow||{0  map[]}", "cmd-shift-enter|edit.insertLineAbove||{0  map[]}")
	slices.Sort(want)
	if got := norm(PresetKeymap(PresetVSCode).Text()); !slices.Equal(got, want) {
		t.Errorf("vscode text table:\n got %v\nwant %v", got, want)
	}
	if got := norm(StandaloneKeymap().Text()); !slices.Equal(got, want) {
		t.Errorf("standalone text table is not VS Code's: %v", got)
	}
	km, _ := WindowKeymap(PresetVSCode)
	if got := norm(km.Text()); !slices.Equal(got, want) {
		t.Errorf("dt -keys vscode text table: %v", got)
	}
}

// The JetBrains table: the brief's changes and nothing else.
func TestJetBrainsTextTable(t *testing.T) {
	jb := PresetKeymap(PresetJetBrains).Text()
	for _, spec := range append(slices.Clone(jbDead), "cmd-alt-R", "cmd-shift-S") {
		if what, ok := textBound(jb, key(t, spec)); ok {
			t.Errorf("jetbrains: %s is %s", spec, what)
		}
	}
	for spec, want := range map[string]string{"cmd-D": "edit.duplicate", "cmd-backspace": "edit.deleteLine", "shift-enter": "edit.insertLineBelow",
		"alt-shift-up": "edit.moveLineUp", "alt-shift-down": "edit.moveLineDown", "cmd-alt-enter": "edit.insertLineAbove"} { // keys-lines
		if what, _ := textBound(jb, key(t, spec)); what != want {
			t.Errorf("jetbrains %s: %q, want %q", spec, what, want)
		}
	}
	for spec, want := range map[string]string{"ctrl-G": "select.addNextOccurrence", "cmd-alt-Y": "file.reload", "enter": "edit.newline", "cmd-/": "edit.toggleComment", "cmd-S": "file.save", "cmd-Z": "edit.undo"} {
		if what, _ := textBound(jb, key(t, spec)); what != want {
			t.Errorf("jetbrains %s: %q, want %q", spec, what, want)
		}
	}
	for _, src := range []view.Source{jb, PresetKeymap(PresetVSCode).Text()} {
		for _, b := range src.Bindings {
			if len(strings.Fields(b.Keys)) > 1 {
				t.Errorf("%s: a sequence %q in a preset (cmd-K is the harness's)", src.Name, b.Keys)
			}
		}
	}
	// one press, one meaning: no preset's command sits on a key of its text table
	for _, p := range []Preset{PresetVSCode, PresetJetBrains} {
		k := PresetKeymap(p)
		for _, c := range Commands() {
			for _, s := range k.Keys(c.ID) {
				if what, ok := textBound(k.Text(), s); ok && !(c.ID == CmdSave && what == "file.save") {
					t.Errorf("%v: %s is %s and the text's %s", p, KeyString(s), c.ID, what)
				}
			}
		}
		if _, err := view.NewKeymapLayer(fileExtras, k.Text()); err != nil {
			t.Errorf("%v: %v", p, err)
		}
	}
}

// deadKeysRig types in the file pane, a multibuffer's excerpt, the
// comment box and the find box under preset p, and reports, per key of
// jbDead, whether it changed the text or the selections there.
func deadKeysRig(t *testing.T, km Keymap) map[string][]string {
	w := keymapWorkspace(t, &km)
	s := newSurface(t, w)
	s.settle()
	d := s.driver()
	changed := map[string][]string{}
	try := func(where string, ed func() *view.Editor) {
		for _, spec := range jbDead {
			if km.Command(key(t, spec)) != "" {
				continue // a workspace command's key (JetBrains' cmd-[ is Back: mb.back), not the text's: it leaves a box as every command does
			}
			before := edState(ed())
			press(t, w, s.h, spec)
			s.settle()
			if edState(ed()) != before {
				changed[where] = append(changed[where], spec)
				w.Event(s.h, port.KeyEvent{Key: port.KeyRune, Rune: 'Z', Mods: port.ModCmd}) // undo what it did
				s.settle()
				if e := ed(); edState(e) != before {
					at := strings.Index(e.Text(), "ab ab")
					e.SelectRange(nopHost{}, at, at+2) // a cursor added: back to the one selection
				}
			}
		}
	}
	// the file pane: a word selected that occurs again
	d.Type("ab ab\n\tab\n")
	if err := d.Select("ab"); err != nil {
		t.Fatal(err)
	}
	try("file", func() *view.Editor { return w.cur.ed })
	// the comment box
	w.Run(s.h, CmdComment)
	s.settle()
	if w.comp == nil {
		t.Fatal("no comment box")
	}
	d.Type("ab ab")
	w.comp.ed.SelectRange(nopHost{}, 0, 2)
	try("comment", func() *view.Editor { return w.comp.ed })
	press(t, w, s.h, "esc")
	s.settle()
	// the find box
	w.Run(s.h, CmdFind)
	s.settle()
	if w.inp == nil {
		t.Fatal("no find box")
	}
	d.Type("ab ab")
	w.inp.ed.SelectRange(nopHost{}, 0, 2)
	try("find", func() *view.Editor { return w.inp.ed })
	press(t, w, s.h, "esc")
	s.settle()
	// a multibuffer's excerpt
	if err := w.OpenMultibuffer(s.h, []string{Sample + ":1-3"}); err != nil {
		t.Fatal(err)
	}
	s.until("excerpt", func() bool { s.frame(); return w.Multibuffer() != nil && w.Focus() == "results" })
	if err := w.MultibufferGoTo(s.h, "package"); err != nil {
		t.Fatal(err)
	}
	s.settle()
	focused := func() *view.Editor { _, ed := w.listResults().list.Focused(); return ed }
	if focused() == nil {
		t.Fatal("no excerpt has the caret")
	}
	d.Type("ab ab\n\tab\n")
	s.settle()
	at := strings.Index(focused().Text(), "ab ab")
	if at < 0 {
		t.Fatalf("typing in the excerpt: %q", focused().Text())
	}
	focused().SelectRange(nopHost{}, at, at+2)
	try("excerpt", focused)
	return changed
}

// JetBrains: cmd-[, cmd-], cmd-delete (cmd-D, cmd-backspace, shift-enter are line commands now),
// cmd-alt-up and cmd-alt-down do nothing to the text or the cursors in the
// file pane, the multibuffer, the comment box and the find box (the box's
// shift-enter, its own new line, aside). Under VS Code the same keys act,
// so the rig can tell.
func TestJetBrainsDeadKeysEverywhere(t *testing.T) {
	jb := deadKeysRig(t, PresetKeymap(PresetJetBrains))
	for where, keys := range jb {
		if where == "comment" && slices.Equal(keys, []string{"shift-enter"}) {
			continue
		}
		t.Errorf("jetbrains %s: %v changed the text or the cursors", where, keys)
	}
	vs := deadKeysRig(t, PresetKeymap(PresetVSCode))
	for _, where := range []string{"file", "excerpt"} {
		if len(vs[where]) < 3 { // of jbDead's five (keys-lines took three keys out)
			t.Errorf("vscode %s: only %v acted (the rig cannot tell)", where, vs[where])
		}
	}
}

// JetBrains' ctrl-G adds the next occurrence (VS Code's cmd-D), cmd-D
// does not; ctrl-G is not go to line there (cmd-L is).
func TestJetBrainsCtrlGAddsNextOccurrence(t *testing.T) {
	for _, tc := range []struct {
		p          Preset
		add, other string
	}{{PresetJetBrains, "ctrl-G", "cmd-D"}, {PresetVSCode, "cmd-D", "ctrl-G"}} {
		km := PresetKeymap(tc.p)
		w := keymapWorkspace(t, &km)
		s := newSurface(t, w)
		s.settle()
		d := s.driver()
		d.Type("zq zq zq\n")
		if err := d.Select("zq"); err != nil {
			t.Fatal(err)
		}
		if tc.p == PresetVSCode {
			tc.other = "cmd-alt-Y" // its ctrl-G is go to line: nothing to try
		}
		press(t, w, s.h, tc.other)
		s.settle()
		if n := len(w.cur.ed.Selections().Ranges()); n != 1 || w.inp != nil {
			t.Errorf("%v %s: %d cursors, input slot %v", tc.p, tc.other, n, w.inp != nil)
		}
		press(t, w, s.h, tc.add)
		s.settle()
		if n := len(w.cur.ed.Selections().Ranges()); n != 2 {
			t.Errorf("%v %s: %d cursors, want 2", tc.p, tc.add, n)
		}
	}
}

// JetBrains: cmd-alt-Y takes the file on disk (Synchronize) and the strip
// says so; cmd-alt-R does nothing.
func TestJetBrainsReloadKey(t *testing.T) {
	km := PresetKeymap(PresetJetBrains)
	w := keymapWorkspace(t, &km)
	s := newSurface(t, w)
	s.settle()
	d := s.driver()
	d.Type("mine ")
	const disk = "\x7fELF\x00\x01\x02\xff\xfe\x00rest\n" // not text: a conflict, not a merge
	if err := os.WriteFile(filepath.Join(w.cfg.Root, Sample), []byte(disk), 0o644); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(10 * time.Second); !w.cur.doc.DiskConflict(); {
		if time.Now().After(end) {
			t.Fatal("no conflict")
		}
		w.CheckDisk(Sample)
		s.frame()
		time.Sleep(10 * time.Millisecond)
	}
	if h := strings.Join(w.Hints(), "|"); !strings.Contains(h, "cmd-alt-Y load from disk") {
		t.Errorf("strip: %s", h)
	}
	// text on disk again, unchecked: what a reload reads
	if err := os.WriteFile(filepath.Join(w.cfg.Root, Sample), []byte("from disk\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	press(t, w, s.h, "cmd-alt-R") // the review pane in both presets (keys-fix): never a reload
	s.settle()
	if !strings.HasPrefix(w.Text(), "mine ") || w.keysRole() != paneRight {
		t.Fatalf("cmd-alt-R under JetBrains: reloaded %v, focus %v", !strings.HasPrefix(w.Text(), "mine "), w.keysRole())
	}
	w.Run(s.h, CmdFilePane) // cmd-alt-R is the review in every keymap (R86, tabs-a): back to the file
	press(t, w, s.h, "cmd-alt-Y")
	s.until("reloaded", func() bool { s.frame(); return w.Text() == "from disk\n" })
}

// A host's Bind takes text command ids: a rebound key acts, an unbound
// key does nothing, the old key is free; the errors are the workspace
// commands' errors.
func TestHostBindsTextCommands(t *testing.T) {
	km, err := HostKeymap(PresetVSCode, map[string][]port.Stroke{
		"select.addNextOccurrence": {key(t, "cmd-alt-shift-D")},
		"edit.indent":              {},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	w := keymapWorkspace(t, &km)
	s := newSurface(t, w)
	s.settle()
	d := s.driver()
	d.Type("zq zq\n")
	if err := d.Select("zq"); err != nil {
		t.Fatal(err)
	}
	before := edState(w.cur.ed)
	for _, spec := range []string{"cmd-D", "cmd-]"} {
		press(t, w, s.h, spec)
		s.settle()
		if edState(w.cur.ed) != before {
			t.Errorf("%s acted after the host moved or unbound it", spec)
		}
	}
	press(t, w, s.h, "cmd-alt-shift-D")
	s.settle()
	if n := len(w.cur.ed.Selections().Ranges()); n != 2 {
		t.Errorf("cmd-alt-shift-D: %d cursors", n)
	}
	if slices.ContainsFunc(w.KeyList(), func(l string) bool { return strings.Contains(l, "edit.indent") }) {
		t.Error("the keys list shows the unbound edit.indent")
	}

	res := []port.Stroke{key(t, "cmd-K"), key(t, "cmd-shift-P")}
	for name, tc := range map[string]struct {
		p    Preset
		bind map[string][]port.Stroke
	}{
		"text onto a reserved key":           {PresetVSCode, map[string][]port.Stroke{"edit.indent": {key(t, "cmd-shift-P")}}},
		"text onto a workspace key":          {PresetVSCode, map[string][]port.Stroke{"edit.indent": {key(t, "cmd-F")}}},
		"text onto a key a Bind gives":       {PresetVSCode, map[string][]port.Stroke{"edit.indent": {key(t, "cmd-shift-M")}, CmdComment: {key(t, "cmd-shift-M")}}},
		"text onto an essential key":         {PresetVSCode, map[string][]port.Stroke{"edit.indent": {key(t, "cmd-Z")}}},
		"an essential text command":          {PresetVSCode, map[string][]port.Stroke{"edit.undo": {key(t, "cmd-shift-U")}}},
		"workspace onto the text's cmd-D":    {PresetVSCode, map[string][]port.Stroke{CmdComment: {key(t, "cmd-D")}}},
		"workspace onto jetbrains ctrl-G":    {PresetJetBrains, map[string][]port.Stroke{CmdComment: {key(t, "ctrl-G")}}},
		"workspace onto jetbrains cmd-alt-Y": {PresetJetBrains, map[string][]port.Stroke{CmdAllow: {key(t, "cmd-alt-Y")}}},
		"two text commands, one key":         {PresetVSCode, map[string][]port.Stroke{"edit.indent": {key(t, "cmd-shift-U")}, "delete.lineEnd": {key(t, "cmd-shift-U")}}},
		"text onto space":                    {PresetVSCode, map[string][]port.Stroke{"edit.indent": {key(t, "ctrl-space")}}},
	} {
		if _, err := HostKeymap(tc.p, tc.bind, res); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	// the key is free once the same Bind moves its text command away
	if _, err := HostKeymap(PresetJetBrains, map[string][]port.Stroke{CmdComment: {key(t, "ctrl-G")}, "select.addNextOccurrence": {key(t, "cmd-alt-shift-D")}}, nil); err != nil {
		t.Errorf("ctrl-G freed by the same Bind: %v", err)
	}
	// a text key the host keeps is dropped from the table; an essential
	// one it keeps is Lost (the live preset's essentials)
	k, err := HostKeymap(PresetJetBrains, nil, []port.Stroke{key(t, "ctrl-G"), key(t, "cmd-Z"), key(t, "cmd-D")})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := textBound(k.Text(), key(t, "ctrl-G")); ok {
		t.Error("a reserved ctrl-G still adds the next occurrence")
	}
	if got := k.Lost(); !slices.Equal(got, []string{"cmd-Z (edit.undo)"}) {
		t.Errorf("Lost %v (cmd-D is nothing in JetBrains)", got)
	}
	if k, _ := HostKeymap(PresetVSCode, nil, []port.Stroke{key(t, "cmd-D")}); k.Lost() != nil {
		t.Errorf("cmd-D is not essential: Lost %v", k.Lost())
	}
}

// Capture switches the text table with the commands' (JetBrains host to
// the standalone MacKeymap and back) in every editor, without losing the
// cursors, the selection, a composition or a key sequence under way.
func TestCaptureSwitchesTheTextTable(t *testing.T) {
	km := PresetKeymap(PresetJetBrains)
	w := keymapWorkspace(t, &km, "cmd-K")
	s := newSurface(t, w)
	s.settle()
	d := s.driver()
	d.Type("zq zq zq zq\n")
	if err := d.Select("zq"); err != nil {
		t.Fatal(err)
	}
	press(t, w, s.h, "ctrl-G")
	s.settle()
	if len(w.cur.ed.Selections().Ranges()) != 2 {
		t.Fatal("ctrl-G")
	}
	// no table has a key sequence since keys-fix (standalone is VS Code's,
	// without cmd-K cmd-S): cmd-K starts none under capture either, and the
	// switch keeps the cursors
	w.SetCapture(true)
	sel := fmt.Sprint(w.cur.ed.Selections())
	in := w.cur.ed.Input
	if c := in.Claims(key(t, "cmd-K"), view.Context{}); c == view.ClaimPrefix {
		t.Fatalf("standalone cmd-K starts a sequence")
	}
	w.SetCapture(false)
	if got := fmt.Sprint(w.cur.ed.Selections()); got != sel {
		t.Errorf("capture lost the cursors: %s, was %s", got, sel)
	}
	// capture on: MacKeymap's cmd-D adds, ctrl-G is go to line
	w.SetCapture(true)
	press(t, w, s.h, "cmd-D")
	s.settle()
	if n := len(w.cur.ed.Selections().Ranges()); n != 3 {
		t.Errorf("capture: cmd-D gave %d cursors", n)
	}
	w.SetCapture(false)
	press(t, w, s.h, "cmd-D")
	s.settle()
	if n := len(w.cur.ed.Selections().Ranges()); n != 3 {
		t.Errorf("capture off: cmd-D acted (%d cursors)", n)
	}
	press(t, w, s.h, "ctrl-G")
	s.settle()
	if n := len(w.cur.ed.Selections().Ranges()); n != 4 {
		t.Errorf("capture off: ctrl-G gave %d cursors", n)
	}
	// a composition under way survives the switch
	ti := w.TextInput()
	a, b := ti.Selection()
	ti.ReplaceText(min(a, b), max(a, b), "ｋ") // typed at its selection, as an input method types
	ti.SetMarkedRange(min(a, b), min(a, b)+1) // the one rune it typed (its offsets are runes)
	w.SetCapture(true)
	press(t, w, s.h, "cmd-alt-up") // a key of the other table, with the composition held
	w.SetCapture(false)
	if _, _, ok := w.cur.ed.MarkedRange(); !ok {
		t.Error("capture lost the composition")
	}
	// the find box opened under capture takes the host's table after it
	w.SetCapture(true)
	w.Run(s.h, CmdFind)
	s.settle()
	w.SetCapture(false)
	d.Type("zq zq")
	w.inp.ed.SelectRange(nopHost{}, 0, 2)
	press(t, w, s.h, "cmd-D")
	s.settle()
	if n := len(w.inp.ed.Selections().Ranges()); n != 1 {
		t.Errorf("find box opened under capture: cmd-D after it gave %d cursors", n)
	}
}

// nopLayerHost lets a layer act on nothing.
type nopLayerHost struct{}

func (nopLayerHost) Exec(string, view.Args) view.Result { return view.NotApplicable }
func (nopLayerHost) Context() view.Context              { return view.Context{} }
func (nopLayerHost) Snapshot() view.TextView            { return view.TextView{} }
func (nopLayerHost) SetSelections(selection.Set)        {}
func (nopLayerHost) Motion(string) (view.Motion, bool)  { return view.Motion{}, false }
func (nopLayerHost) MotionCtx(int) *view.MotionCtx      { return nil }
func (nopLayerHost) BeginEdit(string) view.EditSession  { return nil }
func (nopLayerHost) Message(string)                     {}

// dt -keys: the keys list shows the preset's keys, the window's extras
// and its size keys; without -keys it is the standalone keymap exactly.
func TestWindowKeymapList(t *testing.T) {
	jb, err := WindowKeymap(PresetJetBrains)
	if err != nil {
		t.Fatal(err)
	}
	l := strings.Join(jb.List(), "\n")
	for _, want := range []string{"ctrl-G  select.addNextOccurrence", "cmd-K | ctrl-alt-C | alt-F8  Comment on selection", "ctrl-alt-= | ctrl-alt-minus | ctrl-alt-0  Text size", "cmd-B  Go to reference", "cmd-B  Go to definition", "cmd-minus  Fold", "cmd-alt-Y  file.reload", "ctrl-alt-Y  Allow"} {
		if !strings.Contains(l, want) {
			t.Errorf("jetbrains list lacks %q:\n%s", want, l)
		}
	}
	if !strings.Contains(l, "cmd-alt-R  Focus review pane") { // R86, tabs-a: the review in every keymap
		t.Errorf("jetbrains list lacks the review's cmd-alt-R:\n%s", l)
	}
	if !strings.Contains(l, "cmd-D  edit.duplicate") {
		t.Errorf("jetbrains list lacks cmd-D (duplicate):\n%s", l)
	}
	for _, bad := range []string{"cmd-alt-R  file", "cmd-K cmd-S", "cmd-= | cmd-minus | cmd-0  Text size"} {
		if strings.Contains(l, bad+" ") || strings.Contains(l, bad+"  ") || strings.Contains(l, bad+"\n") {
			t.Errorf("jetbrains list has %s:\n%s", bad, l)
		}
	}
	// changed (job B, R86): cmd-= is JetBrains' open-the-fold key, never the size's
	if !strings.Contains(l, "cmd-=  Unfold") || strings.Contains(l, "cmd-= | ") {
		t.Errorf("jetbrains list: cmd-= is not only the fold's:\n%s", l)
	}
	vs, _ := WindowKeymap(PresetVSCode)
	if l := strings.Join(vs.List(), "\n"); !strings.Contains(l, "cmd-D  select.addNextOccurrence") || !strings.Contains(l, "cmd-= | cmd-minus | cmd-0  Text size") {
		t.Errorf("vscode list:\n%s", l)
	}
	if _, err := WindowKeymap(Preset(7)); err == nil {
		t.Error("an unknown preset")
	}
	// no -keys: the workspace's standalone keymap is StandaloneKeymap
	w := keymapWorkspace(t, nil)
	if got, want := w.KeyList(), StandaloneKeymap().List(); !slices.Equal(got, want) {
		t.Errorf("standalone list differs")
	}
	golden, err := os.ReadFile(filepath.Join("testdata", "keys-standalone.golden"))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(w.KeyList(), "\n") + "\n"; got != string(golden) {
		t.Errorf("standalone keys list changed:\n%s", got)
	}
}

// A window under -keys jetbrains: the comment key and the size keys are
// its own; cmd-= and cmd-minus (JetBrains' fold) change no size.
func TestWindowJetBrainsKeysAct(t *testing.T) {
	jb, _ := WindowKeymap(PresetJetBrains)
	w := keymapWorkspace(t, nil)
	w.standalone, w.cfg.Window = jb, &jb // as New does with Config.Window
	s := newSurface(t, w)
	s.settle()
	size := w.codeSize
	press(t, w, s.h, "cmd-=")
	if w.codeSize != size {
		t.Error("cmd-= changed the size under -keys jetbrains")
	}
	press(t, w, s.h, "ctrl-alt-=") // JetBrains' own zoom in (ctrl-alt-shift-= is its excerpts' zoom here)
	if w.codeSize != size+1 {
		t.Errorf("ctrl-alt-=: size %v from %v", w.codeSize, size)
	}
	press(t, w, s.h, "ctrl-alt-0")
	if w.codeSize != size {
		t.Error("ctrl-alt-0")
	}
	press(t, w, s.h, "ctrl-alt-shift-=")
	if w.codeSize != size {
		t.Error("ctrl-alt-shift-= changed the size: it is the excerpt's zoom")
	}
	if h := strings.Join(w.Hints(), "|"); !strings.Contains(h, "cmd-K comment on") {
		t.Errorf("strip %s", h)
	}
	press(t, w, s.h, "cmd-K")
	s.settle()
	if w.comp == nil {
		t.Fatal("cmd-K did not comment")
	}
	// dt's own cmd-J (next comment) is nothing in JetBrains: it leaves the box alone
	press(t, w, s.h, "cmd-J")
	s.settle()
	if w.comp == nil {
		t.Error("cmd-J left the comment box under -keys jetbrains")
	}
}

// R85b under JetBrains: the close prompt's save key (cmd-S) saves and
// closes; esc keeps editing.
func TestClosePromptJetBrainsSaves(t *testing.T) {
	km := PresetKeymap(PresetJetBrains)
	w := keymapWorkspace(t, &km)
	quit := false
	w.cfg.Quit = func() { quit = true }
	s := newSurface(t, w)
	s.settle()
	s.driver().Type("x")
	if w.MayClose() {
		t.Fatal("closed with unsaved text")
	}
	s.settle()
	press(t, w, s.h, "cmd-S")
	s.until("saved and closed", func() bool { s.frame(); return quit && len(w.Dirty()) == 0 })
}

// A JetBrains host that keeps shift-enter: the comment box has no new-line
// key and the strip does not offer one; Lost says so. Without the reserve
// the strip offers it and it types a new line in the box.
func TestBoxShiftEnterStripTrue(t *testing.T) {
	for _, keep := range []bool{false, true} {
		var res []string
		if keep {
			res = []string{"shift-enter"}
		}
		var rs []port.Stroke
		for _, r := range res {
			rs = append(rs, key(t, r))
		}
		km, err := HostKeymap(PresetJetBrains, nil, rs)
		if err != nil {
			t.Fatal(err)
		}
		w := keymapWorkspace(t, &km, res...)
		s := newSurface(t, w)
		s.settle()
		w.Run(s.h, CmdComment)
		s.settle()
		s.driver().Type("ab")
		says := slices.ContainsFunc(w.Hints(), func(h string) bool { return strings.HasPrefix(h, "shift-enter") })
		if says == keep {
			t.Errorf("host keeps shift-enter %v: strip offers it %v", keep, says)
		}
		lost := slices.ContainsFunc(km.Lost(), func(l string) bool { return strings.HasPrefix(l, "shift-enter") })
		if lost != keep {
			t.Errorf("host keeps shift-enter %v: Lost %v", keep, km.Lost())
		}
		if !keep {
			press(t, w, s.h, "shift-enter")
			s.settle()
			if w.comp == nil || w.comp.ed.Text() != "ab\n" {
				t.Error("shift-enter is no new line in the box")
			}
		}
	}
}

// The wrap toggle is a demo key: cmd-alt-Z toggles wrap where the stand-in
// agent is (Config.Poke), and nothing anywhere else.
func TestWrapToggleOnlyWithTheDemo(t *testing.T) {
	for _, demo := range []bool{false, true} {
		w := keymapWorkspace(t, nil)
		if demo {
			w.cfg.Poke = func([]string) error { return nil }
		}
		s := newSurface(t, w)
		s.settle()
		before := w.cur.ed.Wrap
		press(t, w, s.h, "cmd-alt-Z")
		s.settle()
		if toggled := w.cur.ed.Wrap != before; toggled != demo {
			t.Errorf("demo %v: cmd-alt-Z toggled wrap %v", demo, toggled)
		}
	}
}

// cmd-shift-S is Save As in both editors, which we do not have: nothing in
// both presets; overwrite is on ctrl-alt-shift-S. Standalone keeps it.
func TestCmdShiftSNothingInPresets(t *testing.T) {
	for _, p := range []Preset{PresetVSCode, PresetJetBrains} {
		src := PresetKeymap(p).Text()
		if what, ok := textBound(src, key(t, "cmd-shift-S")); ok {
			t.Errorf("%v cmd-shift-S: %s", p, what)
		}
		if what, _ := textBound(src, key(t, "ctrl-alt-shift-S")); what != "file.saveOverwrite" {
			t.Errorf("%v ctrl-alt-shift-S: %q", p, what)
		}
	}
	// standalone is VS Code's table since keys-fix: the same
	if what, ok := textBound(StandaloneKeymap().Text(), key(t, "cmd-shift-S")); ok {
		t.Errorf("standalone cmd-shift-S: %q", what)
	}
}

// Where the demo (Config.Poke) and a host's Bind meet on cmd-alt-Z, the
// Bind acts as bound and wrap does not toggle; without the Bind the demo's
// toggle stays.
func TestDemoWrapYieldsToBind(t *testing.T) {
	km, err := HostKeymap(PresetVSCode, map[string][]port.Stroke{"select.addNextOccurrence": {key(t, "cmd-alt-Z")}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	w := keymapWorkspace(t, &km)
	w.cfg.Poke = func([]string) error { return nil }
	s := newSurface(t, w)
	s.settle()
	d := s.driver()
	d.Type("zq zq\n")
	if err := d.Select("zq"); err != nil {
		t.Fatal(err)
	}
	wrap := w.cur.ed.Wrap
	press(t, w, s.h, "cmd-alt-Z")
	s.settle()
	if n := len(w.cur.ed.Selections().Ranges()); n != 2 || w.cur.ed.Wrap != wrap {
		t.Errorf("demo + Bind on cmd-alt-Z: %d cursors, wrap %v -> %v", n, wrap, w.cur.ed.Wrap)
	}
}
