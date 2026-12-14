package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/demoagent"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/wire"
)

// r86Table is the key table of 2026-11-24 (notes/experiments/
// keys-table-2026-11-24.md, the front's rulings): every command's keys,
// JetBrains then VS Code, written out here and not read from
// commandTable, so a change to either shows.
var r86Table = map[string][2][]string{
	CmdComment:         {{"ctrl-alt-C", "alt-F8"}, {"ctrl-alt-C", "alt-F8"}},
	CmdCommentBox:      {{"ctrl-alt-K"}, {"ctrl-alt-K"}},
	CmdCommentEdit:     {{"ctrl-alt-shift-K"}, {"ctrl-alt-shift-K"}},
	CmdCommentNext:     {{"ctrl-alt-J"}, {"ctrl-alt-J"}},
	CmdCommentPrevious: {{"ctrl-alt-shift-J"}, {"ctrl-alt-shift-J"}},
	CmdCommentDelete:   {{"cmd-alt-shift-backspace"}, {"cmd-alt-shift-backspace"}},
	CmdSend:            {{"ctrl-alt-enter"}, {"ctrl-alt-enter"}},
	CmdRetry:           {{"ctrl-alt-shift-enter"}, {"ctrl-alt-shift-enter"}},
	CmdAbandon:         {{"cmd-alt-backspace"}, {"ctrl-alt-shift-backspace"}},
	CmdFilePane:        {nil, nil}, // tabs-a: no key on purpose (the other side and the tabs)
	CmdReviewPane:      {{"cmd-alt-R"}, {"cmd-alt-R"}},
	CmdOtherSide:       {{"alt-tab"}, {"cmd-alt-\\"}},
	CmdTabNext:         {{"cmd-shift-]"}, {"cmd-shift-]"}},
	CmdTabPrevious:     {{"cmd-shift-["}, {"cmd-shift-["}},
	CmdTabToSecond:     {{"ctrl-cmd-right"}, {"ctrl-cmd-right"}}, // the tabs manager's rows (job D)
	CmdTabToFirst:      {{"ctrl-cmd-left"}, {"ctrl-cmd-left"}},
	CmdTabSplit:        {{"cmd-\\"}, {"cmd-\\"}},
	CmdSplitTurn:       {nil, nil},
	CmdReviewReload:    {{"ctrl-alt-L"}, {"ctrl-alt-L"}},
	CmdMarkReviewed:    {{"ctrl-alt-E"}, {"ctrl-alt-E"}},
	CmdFoldItem:        {nil, nil},
	CmdFoldReviewed:    {nil, nil},
	CmdFoldClose:       {{"cmd-minus"}, {"cmd-alt-["}},
	CmdFoldOpen:        {{"cmd-="}, {"cmd-alt-]"}},
	CmdFoldCloseAll:    {{"cmd-shift-minus"}, {"cmd-alt-shift-["}},
	CmdFoldOpenAll:     {{"cmd-shift-="}, {"cmd-alt-shift-]"}},
	CmdItemToFile:      {{"cmd-alt-G"}, {"cmd-alt-G"}},
	CmdItemNext:        {{"ctrl-alt-shift-down"}, {"alt-F5"}},
	CmdItemPrevious:    {{"ctrl-alt-shift-up"}, {"alt-shift-F5"}},
	CmdCallNext:        {{"alt-F6"}, {"alt-F6"}}, // call order (no such step in either IDE; free in both)
	CmdCallPrevious:    {{"alt-shift-F6"}, {"alt-shift-F6"}},
	CmdReviewOrder:     {{}, {}}, // agent order list: no key in either preset
	CmdOpenOld:         {{}, {}}, // old version of a review item's file: no key in either preset
	CmdOldFollow:       {{}, {}}, // the old version follows the review: no key in either preset
	CmdToggleTabMarks:  {{}, {}}, // R123: no key in either preset
	CmdShowBackground:  {{"ctrl-alt-shift-O"}, {"ctrl-alt-shift-O"}},
	CmdFollow:          {{"cmd-B"}, {"F12", "alt-enter"}},
	CmdFollowElsewhere: {{"alt-shift-enter"}, {"alt-shift-enter"}},
	CmdDefinition:      {{"cmd-B"}, {"F12"}},
	CmdReferences:      {{"alt-F7"}, {"shift-F12"}}, // the nav managers' rows
	CmdImplementations: {{"cmd-alt-B"}, {"cmd-F12"}},
	CmdAllow:           {{"ctrl-alt-Y"}, {"ctrl-alt-Y"}},
	CmdDeny:            {{"ctrl-alt-shift-N"}, {"ctrl-alt-shift-N"}},
	CmdSave:            {{"cmd-S"}, {"cmd-S"}},
	CmdTabClose:        {{"cmd-W"}, {"cmd-W"}},
	CmdFind:            {{"cmd-F"}, {"cmd-F"}},
	CmdFindNext:        {{"cmd-G"}, {"cmd-G"}},
	CmdSearch:          {{"cmd-shift-F"}, {"cmd-shift-F"}},
	CmdGoToLine:        {{"cmd-L"}, {"ctrl-G"}},
	CmdFindPrevious:    {{"cmd-shift-G"}, {"cmd-shift-G", "shift-F3"}},
	CmdQuickOpen:       {{"cmd-shift-O", "cmd-E"}, {"cmd-P"}},
	CmdNewFile:         {{"cmd-N"}, {"cmd-N"}},
	CmdOutline:         {nil, nil}, // the tabs manager's rows
	CmdSymbolFile:      {{"cmd-F12"}, {"cmd-shift-O"}},
	CmdSymbolWorkspace: {{"cmd-alt-O"}, {"cmd-T"}},
	CmdRename:          {{"shift-F6"}, {"F2"}},
	CmdKeysList:        {{"cmd-alt-shift-/"}, {"cmd-shift-/"}},
	CmdExcerptAbove:    {{"ctrl-alt-up"}, {"ctrl-alt-up"}},
	CmdExcerptBelow:    {{"ctrl-alt-down"}, {"ctrl-alt-down"}},
	CmdExcerptShrink:   {{"ctrl-alt-shift-minus"}, {"cmd-alt-minus"}},
	CmdExcerptZoom:     {{"ctrl-alt-shift-="}, {"cmd-alt-="}},
	CmdMbEnter:         {{"F4"}, {"cmd-alt-shift-enter"}},
	CmdMbBack:          {{"cmd-[", "cmd-alt-left"}, {"ctrl-minus"}},
	CmdNavForward:      {{"cmd-]", "cmd-alt-right"}, {"ctrl-shift-minus"}}, // keys-nav
	CmdTabReopen:       {{}, {"cmd-shift-T"}},                              // keys-nav: JetBrains none
	CmdReplace:         {{"cmd-R"}, {"cmd-alt-F"}},                         // keys-replace
	CmdReplaceInFiles:  {{"cmd-shift-R"}, {"cmd-shift-H"}},                 // daily-replace-files
	CmdMarkdownRaw:     {{"ctrl-alt-M"}, {"ctrl-alt-M"}},                   // markdown prose <-> raw source
	CmdChangeNext:      {{"alt-F3"}, {"alt-F3"}},                           // change marks (VS Code's own)
	CmdChangePrevious:  {{"alt-shift-F3"}, {"alt-shift-F3"}},
	CmdToggleRemoved:   {{}, {}},                         // removed lines toggle: host-owned keys
	CmdToggleBlame:     {{"ctrl-alt-B"}, {"ctrl-alt-B"}}, // inline git blame toggle
	CmdFoldFile:        {{"cmd-alt-minus"}, {}},          // R114: JetBrains' collapse recursively; VS Code's is on cmd-K
	CmdUnfoldFile:      {{"cmd-alt-="}, {}},              // R114: expand recursively
	CmdShowGenerated:   {{}, {}},                         // hide-sections: no key in either preset
	CmdHideGenerated:   {{}, {}},
	CmdShowTests:       {{}, {}},
	CmdHideTests:       {{}, {}},
	CmdShowBinary:      {{}, {}},
	CmdHideBinary:      {{}, {}},
	CmdOrderByCalls:    {{}, {}}, // review-call-order: no key in either preset
	CmdOrderDefault:    {{}, {}},
}

// standaloneOwn is where the standalone keys are not the VS Code table's:
// cmd-K comments (first), and the fold rows. (cmd-1 / cmd-2 were retired
// by tabs-a.)
var standaloneOwn = map[string][]string{
	CmdComment: {"cmd-K", "ctrl-alt-C"},
	// the tabs manager's fold rows, exactly: dt's toggles, no one-way pair
	CmdFoldItem: nil, CmdFoldReviewed: nil, // no toggle keys: cmd-alt-F is replace; folds as VS Code (keys-replace)
	CmdImplementations: {"cmd-alt-B"},        // the nav managers' row
	CmdSplitTurn:       {"cmd-alt-shift-\\"}, // the tabs manager's row (job D)
}

func spelt(ks []port.Stroke) []string {
	var out []string
	for _, k := range ks {
		out = append(out, KeyString(k))
	}
	return out
}

// Promise 1, 4, 7: every command's keys in every keymap are the table's,
// exactly, in order (the first is the strip's).
func TestKeyTableIsR86(t *testing.T) {
	for _, c := range Commands() {
		if _, ok := r86Table[c.ID]; !ok {
			t.Errorf("%s is not in the table", c.ID)
		}
	}
	if len(r86Table) != len(Commands()) {
		t.Errorf("the table has %d commands, the workspace %d", len(r86Table), len(Commands()))
	}
	jb, vs, sa := PresetKeymap(PresetJetBrains), PresetKeymap(PresetVSCode), StandaloneKeymap()
	wjb, _ := WindowKeymap(PresetJetBrains)
	wvs, _ := WindowKeymap(PresetVSCode)
	for id, want := range r86Table {
		if got := spelt(jb.Keys(id)); !slices.Equal(got, want[0]) {
			t.Errorf("jetbrains %s: %v, want %v", id, got, want[0])
		}
		if got := spelt(vs.Keys(id)); !slices.Equal(got, want[1]) {
			t.Errorf("vscode %s: %v, want %v", id, got, want[1])
		}
		wantSA := want[1]
		if own, ok := standaloneOwn[id]; ok {
			wantSA = own
		}
		if got := spelt(sa.Keys(id)); !slices.Equal(got, wantSA) {
			t.Errorf("standalone %s: %v, want %v", id, got, wantSA)
		}
		wantW := [2][]string{want[0], want[1]}
		if id == CmdComment {
			wantW = [2][]string{{"cmd-K", "ctrl-alt-C", "alt-F8"}, {"cmd-K", "ctrl-alt-C", "alt-F8"}}
		}
		if got := spelt(wjb.Keys(id)); !slices.Equal(got, wantW[0]) {
			t.Errorf("dt -keys jetbrains %s: %v, want %v", id, got, wantW[0])
		}
		if got := spelt(wvs.Keys(id)); !slices.Equal(got, wantW[1]) {
			t.Errorf("dt -keys vscode %s: %v, want %v", id, got, wantW[1])
		}
	}
	if got := spelt(wjb.zoom); !slices.Equal(got, []string{"ctrl-alt-=", "ctrl-alt-minus", "ctrl-alt-0"}) {
		t.Errorf("dt -keys jetbrains size keys %v", got)
	}
	if got := spelt(sa.zoom); !slices.Equal(got, []string{"cmd-=", "cmd-minus", "cmd-0"}) {
		t.Errorf("standalone size keys %v", got)
	}
}

// Promise 7: in every keymap one key is one command's (but follow's and
// the definition's shared key), never a size key, never a harness key in
// a preset, never a key the keymap's text view binds to anything but save.
func TestEveryKeymapOneKeyOneCommand(t *testing.T) {
	wjb, _ := WindowKeymap(PresetJetBrains)
	wvs, _ := WindowKeymap(PresetVSCode)
	for _, tc := range []struct {
		name    string
		k       Keymap
		harness bool // the harness's keys may be its own (standalone, dt -keys)
	}{
		{"jetbrains", PresetKeymap(PresetJetBrains), false},
		{"vscode", PresetKeymap(PresetVSCode), false},
		{"standalone", StandaloneKeymap(), true},
		{"dt -keys jetbrains", wjb, true},
		{"dt -keys vscode", wvs, true},
	} {
		owner := map[string]string{}
		for _, c := range Commands() {
			for _, s := range tc.k.Keys(c.ID) {
				n := KeyString(s)
				if o, ok := owner[n]; ok && !(o == sharedKey[0] && c.ID == sharedKey[1]) {
					t.Errorf("%s: %s is both %s and %s", tc.name, n, o, c.ID)
				}
				owner[n] = c.ID
				if what, ok := textBound(tc.k.Text(), s); ok && what != "file.save" {
					t.Errorf("%s: %s is %s's and the text view's %s", tc.name, n, c.ID, what)
				}
				if _, z := tc.k.zoomStep(s); z {
					t.Errorf("%s: %s is %s's and a size key", tc.name, n, c.ID)
				}
				if !tc.harness && slices.Contains(harnessKeys(), n) {
					t.Errorf("%s: %s on the harness key %s", tc.name, c.ID, n)
				}
			}
		}
		// the shared key is the definition's in full: follow's keys that
		// are not the definition's are follow's alone (VS Code's alt-enter)
		for _, s := range tc.k.Keys(CmdDefinition) {
			if tc.k.Command(s) != CmdFollow && tc.k.Command(s) != CmdDefinition {
				t.Errorf("%s: definition's %s runs %s", tc.name, KeyString(s), tc.k.Command(s))
			}
		}
	}
}

// Promise 4: dt's old keys that moved do nothing now; matching is exact
// (cmd-ctrl-K does not comment, cmd-alt-enter does not send).
func TestStandaloneOldKeysAreGone(t *testing.T) {
	sa := StandaloneKeymap()
	for _, old := range []string{"cmd-shift-K", "cmd-alt-K", "cmd-J", "cmd-shift-J", "cmd-shift-backspace", "cmd-enter",
		"cmd-shift-enter", "cmd-R", "cmd-E", "cmd-alt-J", "cmd-alt-shift-J", "cmd-alt-O", "cmd-B",
		"cmd-alt-Y", "cmd-alt-N", "alt-up", "alt-down", "cmd-alt-right", "cmd-alt-left",
		"cmd-ctrl-K", "cmd-alt-enter", "cmd-ctrl-enter", "cmd-shift-1", "cmd-ctrl-S"} {
		if id := sa.Command(key(t, old)); id != "" {
			t.Errorf("standalone %s still runs %s", old, id)
		}
	}
	for spec, want := range map[string]string{"cmd-alt-R": "", "cmd-alt-shift-R": "file.reload", "cmd-shift-S": "", "ctrl-alt-shift-S": "file.saveOverwrite", "ctrl-alt-S": "file.overwriteInPlace", "cmd-alt-S": ""} {
		if got, _ := textBound(sa.Text(), key(t, spec)); got != want {
			t.Errorf("standalone text %s: %q, want %q", spec, got, want)
		}
	}
}

// setKeys makes km the workspace's live keys (as a host's Config.Keys).
func setKeys(w *Workspace, km Keymap) {
	w.cfg.Keys = &km
	w.keysGen++
}

// defCalls is a lookup that records the names asked and answers nothing.
func defCalls(w *Workspace) *[]string {
	var asked []string
	w.SetDef(func(_ context.Context, q DefRequest) (wire.LookupResult, error) {
		asked = append(asked, q.Name)
		return wire.LookupResult{}, errors.New("test: no answer")
	})
	return &asked
}

// Promise 2: the definition key goes to the PATH:LINE under the caret
// first, else to the definition of the name there, else does nothing;
// VS Code's alt-enter follows only.
func TestDefinitionKeyFollowsFirst(t *testing.T) {
	for _, tc := range []struct {
		name string
		km   *Keymap
		key  string
	}{
		{"jetbrains", ptr(PresetKeymap(PresetJetBrains)), "cmd-B"},
		{"vscode", ptr(PresetKeymap(PresetVSCode)), "F12"},
		{"standalone", nil, "F12"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := keymapWorkspace(t, tc.km)
			s := newSurface(t, w)
			s.settle()
			asked := defCalls(w)
			d := s.driver()
			// a name: the definition
			if err := d.GoTo("Point"); err != nil {
				t.Fatal(err)
			}
			press(t, w, s.h, tc.key)
			s.until("the lookup", func() bool { s.frame(); return len(*asked) == 1 })
			if (*asked)[0] != "Point" {
				t.Fatalf("asked %v", *asked)
			}
			// nothing: an empty line does nothing (no follow, no lookup)
			d.Key(port.KeyEnd, port.ModCmd)
			d.Type("\n\n")
			press(t, w, s.h, tc.key)
			s.settle()
			if len(*asked) != 1 || w.Summary().File != Sample {
				t.Fatalf("on nothing: asked %v, file %s", *asked, w.Summary().File)
			}
			// a PATH:LINE: it is followed, no lookup
			d.Type(demoagent.Notes + ":1")
			d.Key(port.KeyLeft, 0)
			press(t, w, s.h, tc.key)
			s.until("followed", func() bool { s.frame(); return w.Summary().File == demoagent.Notes })
			if len(*asked) != 1 {
				t.Fatalf("the PATH:LINE was looked up as a name: %v", *asked)
			}
		})
	}
}

// Promise 2 in a multibuffer and the review's code view: the key there is
// the definition's (follow is the file pane's); in a box it parks the box.
func TestDefinitionKeyInMultibufferAndBox(t *testing.T) {
	for _, tc := range []struct {
		name, key string
		km        Keymap
	}{{"jetbrains", "cmd-B", PresetKeymap(PresetJetBrains)}, {"vscode", "F12", PresetKeymap(PresetVSCode)}} {
		t.Run(tc.name, func(t *testing.T) {
			w := keymapWorkspace(t, &tc.km)
			s := newSurface(t, w)
			s.settle()
			asked := defCalls(w)
			if err := w.OpenMultibuffer(s.h, []string{Sample + ":1-40"}); err != nil {
				t.Fatal(err)
			}
			s.until("excerpt", func() bool { s.frame(); return w.Multibuffer() != nil && w.Focus() == "results" })
			s.settle()
			if err := w.MultibufferGoTo(s.h, "Point struct"); err != nil {
				t.Fatal(err)
			}
			s.settle()
			press(t, w, s.h, tc.key)
			s.until("the lookup", func() bool { s.frame(); return len(*asked) == 1 })
			if (*asked)[0] != "Point" {
				t.Fatalf("asked %v", *asked)
			}
			// in the comment box: the box is parked, the key goes to the name
			press(t, w, s.h, "ctrl-alt-C")
			s.settle()
			if w.comp == nil {
				t.Fatal("ctrl-alt-C opened no box")
			}
			s.driver().Type("draft")
			press(t, w, s.h, tc.key)
			s.until("the second lookup", func() bool { s.frame(); return len(*asked) == 2 })
			if w.comp != nil {
				t.Error("the definition key left the box open")
			}
		})
	}
}

// keysFoldRig is two review items, the first reviewed, under keymap km,
// the review pane with the keys and its caret in the first item.
func keysFoldRig(t *testing.T, km Keymap) (*Workspace, *surface, reviewdoc.ContentID, reviewdoc.ContentID) {
	l, s := twoLaneSurface(t)
	t.Cleanup(func() { l.Close() })
	w := l.W
	setKeys(w, km)
	snap := w.ReviewComposite()
	a, b := snap.Doc.Items[0].Content, snap.Doc.Items[1].Content
	ha, _ := snap.Head(a)
	w.codeAction(s.h, ha, reviewcomp.ActMark)
	s.frame()
	unfoldByKey(t, w, s)
	w.setFocus(s.h, paneRight)
	w.ReviewList().FocusItem(s.h, w.ReviewComposite().Texts(a)[0])
	s.frame()
	return w, s, a, b
}

// Promise 3: the fold pair (job B's fold.close / fold.open) on the keys
// of each keymap, on a review item: fold never opens, unfold never folds,
// repeated presses keep the state.
func TestFoldPairOnReviewItem(t *testing.T) {
	for _, tc := range []struct {
		name, fold, unfold string
		km                 Keymap
	}{
		{"jetbrains", "cmd-minus", "cmd-=", PresetKeymap(PresetJetBrains)},
		{"vscode", "cmd-alt-[", "cmd-alt-]", PresetKeymap(PresetVSCode)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, s, a, _ := keysFoldRig(t, tc.km)
			press(t, w, s.h, tc.unfold) // open already: nothing
			s.frame()
			if w.rv.code.fold[a] {
				t.Fatal("unfold folded")
			}
			press(t, w, s.h, tc.fold)
			s.frame()
			if !w.rv.code.fold[a] {
				t.Fatalf("%s did not fold the item: %q", tc.fold, w.Message())
			}
			for range 3 { // repeats: it stays folded
				press(t, w, s.h, tc.fold)
				s.frame()
				if !w.rv.code.fold[a] {
					t.Fatal("fold again opened")
				}
			}
			press(t, w, s.h, tc.unfold)
			s.frame()
			if w.rv.code.fold[a] {
				t.Fatal("unfold did not open")
			}
			press(t, w, s.h, tc.unfold)
			s.frame()
			if w.rv.code.fold[a] {
				t.Fatal("unfold again folded")
			}
			// the file side: nothing
			w.setFocus(s.h, paneLeft)
			before := edState(w.cur.ed)
			press(t, w, s.h, tc.fold)
			press(t, w, s.h, tc.unfold)
			s.frame()
			if edState(w.cur.ed) != before {
				t.Error("the fold keys changed the file")
			}
		})
	}
}

// Fold all and open all, one way each, in both presets (job B's rows);
// dt's toggles (cmd-alt-F, cmd-alt-shift-F) do nothing in a preset.
func TestFoldAllPair(t *testing.T) {
	for _, tc := range []struct {
		name, fold, open string
		km               Keymap
	}{
		{"jetbrains", "cmd-shift-minus", "cmd-shift-=", PresetKeymap(PresetJetBrains)},
		{"vscode", "cmd-alt-shift-[", "cmd-alt-shift-]", PresetKeymap(PresetVSCode)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, s, a, _ := keysFoldRig(t, tc.km)
			press(t, w, s.h, tc.open) // nothing folded: nothing
			s.frame()
			if w.rv.code.fold[a] {
				t.Fatal("open all folded")
			}
			press(t, w, s.h, tc.fold)
			s.frame()
			if !w.rv.code.fold[a] {
				t.Fatalf("fold all did not fold: %q", w.Message())
			}
			press(t, w, s.h, tc.fold)
			s.frame()
			if !w.rv.code.fold[a] {
				t.Fatal("fold all again opened")
			}
			press(t, w, s.h, tc.open)
			s.frame()
			if w.rv.code.fold[a] {
				t.Fatal("open all did not open")
			}
			for _, old := range []string{"cmd-alt-F", "cmd-alt-shift-F"} {
				if id := w.keymap().Command(key(t, old)); id == CmdFoldItem || id == CmdFoldReviewed { // cmd-alt-F is replace's now (VS Code's own)
					t.Errorf("%s runs %s", old, id)
				}
			}
		})
	}
}

// Promise 3 on a multibuffer's excerpt (job B: its head folds it).
func TestFoldPairOnExcerpt(t *testing.T) {
	for _, tc := range []struct {
		name, fold, unfold string
		km                 Keymap
	}{
		{"jetbrains", "cmd-minus", "cmd-=", PresetKeymap(PresetJetBrains)},
		{"vscode", "cmd-alt-[", "cmd-alt-]", PresetKeymap(PresetVSCode)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := keymapWorkspace(t, &tc.km)
			s := newSurface(t, w)
			s.settle()
			if err := w.OpenMultibuffer(s.h, []string{Sample + ":1-12"}); err != nil {
				t.Fatal(err)
			}
			s.until("excerpt", func() bool { s.frame(); return w.Multibuffer() != nil && w.Focus() == "results" })
			if err := w.MultibufferGoTo(s.h, "package"); err != nil {
				t.Fatal(err)
			}
			s.settle()
			folded := func() bool { return strings.Contains(w.MultibufferDump(), "· unfold") }
			press(t, w, s.h, tc.unfold)
			s.settle()
			if folded() {
				t.Fatal("unfold folded the excerpt")
			}
			press(t, w, s.h, tc.fold)
			s.settle()
			if !folded() {
				t.Fatalf("fold did not fold the excerpt: %s", w.MultibufferDump())
			}
			press(t, w, s.h, tc.fold)
			s.settle()
			if !folded() {
				t.Fatal("fold again unfolded the excerpt")
			}
			press(t, w, s.h, tc.unfold)
			s.settle()
			if folded() {
				t.Fatal("unfold did not unfold the excerpt")
			}
		})
	}
}

// writeOpen writes name under the workspace and opens it with edits.
func writeOpen(t *testing.T, w *Workspace, s *surface, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(w.cfg.Root, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := w.Open(s.h, name, nil); err != nil {
		t.Fatal(err)
	}
	s.until("opened "+name, func() bool { s.frame(); return w.Summary().File == name })
	s.driver().Type("// x\n")
}

// The front's fallback (2026-11-24): JetBrains' cmd-S saves the shown file
// only, as VS Code's and standalone's do; the strip says "save".
func TestJetBrainsSaveOneFile(t *testing.T) {
	km := PresetKeymap(PresetJetBrains)
	w := keymapWorkspace(t, &km)
	s := newSurface(t, w)
	s.settle()
	s.driver().Type("// one\n")
	writeOpen(t, w, s, "b.go", "package b\n")
	press(t, w, s.h, "cmd-S")
	s.until("b saved", func() bool { s.frame(); return !w.tabs["b.go"].doc.Modified() && !w.tabs["b.go"].doc.Busy() })
	if !w.tabs[Sample].doc.Modified() {
		t.Error("cmd-S saved the background file too")
	}
	if h := strings.Join(w.Hints(), "|"); strings.Contains(h, "save all") {
		t.Errorf("strip %s", h)
	}
}

// Promise 4: the demo keys act only in dt without -keys (and with the
// stand-in agent): F2 and cmd-shift-R poke it, cmd-alt-Z wraps.
func TestDemoKeysOnlyWithoutKeysFlag(t *testing.T) {
	jb, _ := WindowKeymap(PresetJetBrains)
	vs, _ := WindowKeymap(PresetVSCode)
	for _, tc := range []struct {
		name   string
		window *Keymap
		want   bool
	}{{"dt", nil, true}, {"dt -keys jetbrains", &jb, false}, {"dt -keys vscode", &vs, false}} {
		t.Run(tc.name, func(t *testing.T) {
			w := keymapWorkspace(t, nil)
			pokes := 0
			w.cfg.Poke = func([]string) error { pokes++; return nil }
			if tc.window != nil {
				w.standalone, w.cfg.Window = *tc.window, tc.window
			}
			s := newSurface(t, w)
			s.settle()
			wrap := w.cur.ed.Wrap
			press(t, w, s.h, "F2")
			press(t, w, s.h, "cmd-shift-R")
			press(t, w, s.h, "cmd-alt-Z")
			s.settle()
			if got := pokes == 2 && w.cur.ed.Wrap != wrap; got != tc.want {
				t.Errorf("pokes %d, wrap %v -> %v; want acting %v", pokes, wrap, w.cur.ed.Wrap, tc.want)
			}
			if got := slices.ContainsFunc(w.Hints(), func(h string) bool { return strings.Contains(h, "(demo)") }); got != tc.want && pokes == 0 {
				t.Errorf("demo hint shown %v", got)
			}
		})
	}
}

// keys-nav's forward keys (kept free by keys-fix, taken by keys-nav):
// nav.forward's, and no text binding on JetBrains' cmd-] and
// cmd-alt-right, nor VS Code's (and standalone's) ctrl-shift-minus.
func TestForwardKeysFreeForKeysNav(t *testing.T) {
	wjb, _ := WindowKeymap(PresetJetBrains)
	for _, tc := range []struct {
		name string
		k    Keymap
		keys []string
	}{
		{"jetbrains", PresetKeymap(PresetJetBrains), []string{"cmd-]", "cmd-alt-right"}},
		{"dt -keys jetbrains", wjb, []string{"cmd-]", "cmd-alt-right"}},
		{"vscode", PresetKeymap(PresetVSCode), []string{"ctrl-shift-minus"}},
		{"standalone", StandaloneKeymap(), []string{"ctrl-shift-minus"}},
	} {
		for _, spec := range tc.keys {
			s := key(t, spec)
			if id := tc.k.Command(s); id != CmdNavForward {
				t.Errorf("%s %s: %s", tc.name, spec, id)
			}
			if what, ok := textBound(tc.k.Text(), s); ok {
				t.Errorf("%s %s: the text's %s", tc.name, spec, what)
			}
		}
	}
}
