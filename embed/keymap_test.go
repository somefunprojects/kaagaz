package embed

import (
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

// primary is the physical key a host's shortcuts use: Cmd on macOS, Ctrl
// elsewhere (the port's ModCmd either way).
func primary() Mods {
	if runtime.GOOS != "darwin" && runtime.GOOS != "ios" {
		return ModCtrl
	}
	return ModCmd
}

// harnessShortcuts is a host's shortcut set: Cmd-K the palette, Cmd-1..9 and
// Cmd-Option-1..9 quick switching.
func harnessShortcuts() []Shortcut {
	sc := []Shortcut{{Mods: primary(), Key: "K"}}
	for d := '1'; d <= '9'; d++ {
		sc = append(sc, Shortcut{Mods: primary(), Key: string(d)}, Shortcut{Mods: primary() | ModOption, Key: string(d)})
	}
	return sc
}

// keyHost is a host's HostKey over its Shortcuts, as embed/fyne's: it
// takes a listed key unless capture is on, and counts what it took.
type keyHost struct {
	mu    sync.Mutex
	sc    []Shortcut
	taken []string
}

func (h *keyHost) hostKey(k KeyPress) bool {
	if k.Capturing {
		return false
	}
	for _, s := range h.sc {
		if s.Mods == k.Mods&(ModShift|ModCtrl|ModOption|ModCmd) && strings.EqualFold(s.Key, k.Chars) {
			h.mu.Lock()
			h.taken = append(h.taken, k.Chars)
			h.mu.Unlock()
			return true
		}
	}
	return false
}

func (h *keyHost) took() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.taken)
}

// press is a key-down as the view delivers it: HostKey first, then (if the
// host declines) the stroke to the editor.
func (r *rig) press(k KeyPress, s port.Stroke) {
	if hk := r.sf.opts.HostKey; hk != nil && hk(k) {
		return
	}
	r.sf.event(s)
}

func (r *rig) pressCmdK() {
	r.press(KeyPress{Code: 40, Chars: "k", Mods: primary()}, port.Stroke{Key: port.KeyRune, Rune: 'K', Mods: port.ModCmd})
}

func (r *rig) hints() string {
	var s string
	r.sf.on(func(port.Client, port.Host) { s = strings.Join(r.ed.cl.ws.Load().Hints(), "|") })
	return s
}

func keysOf(cs []Command, id string) []string {
	for _, c := range cs {
		if c.ID == id {
			return c.Keys
		}
	}
	return nil
}

// The class end to end with a fake view: the harness keeps Cmd-K, the
// comment is rebound; Cmd-K reaches the host and comments nothing, the
// strip and Commands name the rebound key, which comments. Capture on:
// Cmd-K is the editor's (comments), the strip and Commands say cmd-K;
// off: Cmd-K is the host's again. Unbound names what the host's keys
// left without one; Run comments with no key.
func TestHostKeymapCaptureAndRun(t *testing.T) {
	kh := &keyHost{sc: append(harnessShortcuts(), Shortcut{Mods: ModCtrl | ModOption, Key: "Y"})}
	r := newRig(t, Options{Root: localRoot(t), Shortcuts: kh.sc, HostKey: kh.hostKey,
		Keymap: Keymap{Bind: map[string][]string{CmdComment: {"cmd-shift-M"}, CmdSend: {}}}})
	r.open("a.go", Lines{From: 3, To: 3})
	notComment := func(what string) {
		t.Helper()
		r.settle()
		if p := r.ed.State().Pane; p == "comment" {
			t.Fatalf("%s: a comment box opened", what)
		}
	}
	comment := func(what string) {
		t.Helper()
		r.state(what, func(s State) bool { return s.Pane == "comment" })
		r.sf.key(port.KeyEscape, 0)
		r.state("the box closed", func(s State) bool { return s.Pane != "comment" })
	}

	// changed (job B, R86; tabs-d: "Turn the split" has none either): the fold toggles have no key in a preset
	if u := r.ed.Unbound(); !slices.Equal(u, []string{CmdSend, CmdFilePane, ui.CmdSplitTurn, ui.CmdFoldItem, ui.CmdFoldReviewed, ui.CmdFoldFile, ui.CmdUnfoldFile, ui.CmdShowGenerated, ui.CmdHideGenerated, ui.CmdShowTests, ui.CmdHideTests, ui.CmdShowBinary, ui.CmdHideBinary, ui.CmdOrderByCalls, ui.CmdOrderDefault, ui.CmdReviewOrder, ui.CmdOpenOld, ui.CmdOldFollow, CmdAllow, ui.CmdToggleRemoved, ui.CmdToggleTabMarks}) {
		t.Errorf("Unbound %v, want batch.send (unbound), the fold toggles (none in a preset) and agent.allow (ctrl-alt-Y kept by the host)", u)
	}
	if k := keysOf(r.ed.Commands(), CmdComment); !slices.Equal(k, []string{"cmd-shift-M"}) {
		t.Errorf("Commands: comment.add on %v", k)
	}
	if h := r.hints(); !strings.Contains(h, "cmd-shift-M comment on selection") || strings.Contains(h, "cmd-K") || strings.Contains(h, "cmd-2") {
		t.Errorf("strip: %s", h)
	}
	r.pressCmdK()
	if kh.took() != 1 {
		t.Fatalf("Cmd-K did not reach the host (took %d)", kh.took())
	}
	notComment("Cmd-K")
	r.press(KeyPress{Code: 46, Chars: "m", Mods: primary() | ModShift}, port.Stroke{Key: port.KeyRune, Rune: 'M', Mods: port.ModCmd | port.ModShift})
	comment("the rebound key")

	r.ed.SetCapture(true)
	if !r.ed.Capturing() {
		t.Fatal("Capturing false after SetCapture(true)")
	}
	if k := keysOf(r.ed.Commands(), CmdComment); !slices.Equal(k, []string{"cmd-K", "ctrl-alt-C"}) {
		t.Errorf("capture: Commands has comment.add on %v", k)
	}
	r.settle()
	if h := r.hints(); !strings.Contains(h, "cmd-K comment on selection") || !strings.Contains(h, "captures all keys") {
		t.Errorf("capture strip: %s", h)
	}
	r.pressCmdK()
	if kh.took() != 1 {
		t.Fatal("capture: the host took Cmd-K")
	}
	comment("capture: Cmd-K")

	r.ed.SetCapture(false)
	r.settle()
	r.pressCmdK()
	if kh.took() != 2 {
		t.Fatal("capture off: Cmd-K did not reach the host")
	}
	notComment("capture off: Cmd-K")
	if h := r.hints(); strings.Contains(h, "cmd-K") {
		t.Errorf("capture off strip: %s", h)
	}

	if err := r.ed.Run(CmdComment); err != nil {
		t.Fatal(err)
	}
	comment("Run(comment.add)")
	if err := r.ed.Run("comment.nope"); err == nil {
		t.Error("Run of an unknown command: no error")
	}
}

// The preset decides the defaults; a bad keymap is refused by New.
func TestKeymapPresetAndErrors(t *testing.T) {
	root := localRoot(t)
	for p, want := range map[Preset][]string{PresetVSCode: {"F12", "alt-enter"}, PresetJetBrains: {"cmd-B"}} {
		ed, err := newEditor(Options{Root: root, Shortcuts: harnessShortcuts(), Keymap: Keymap{Preset: p}}, (&fakeMaker{}).make)
		if err != nil {
			t.Fatal(err)
		}
		cs := ed.Commands()
		if k := keysOf(cs, CmdFollow); !slices.Equal(k, want) {
			t.Errorf("%v: reference.follow on %v, want %v", p, k, want)
		}
		// changed (job B, R86; tabs-d: "Turn the split" has none either): the fold toggles, which a preset gives no key; JetBrains'
		// follow-elsewhere gave cmd-alt-B to implementations
		unbound := map[Preset][]string{
			PresetVSCode:    {CmdFilePane, ui.CmdSplitTurn, ui.CmdFoldItem, ui.CmdFoldReviewed, ui.CmdFoldFile, ui.CmdUnfoldFile, ui.CmdShowGenerated, ui.CmdHideGenerated, ui.CmdShowTests, ui.CmdHideTests, ui.CmdShowBinary, ui.CmdHideBinary, ui.CmdOrderByCalls, ui.CmdOrderDefault, ui.CmdReviewOrder, ui.CmdOpenOld, ui.CmdOldFollow, ui.CmdToggleRemoved, ui.CmdToggleTabMarks}, // R114: VS Code's file fold is on cmd-K
			PresetJetBrains: {CmdFilePane, ui.CmdSplitTurn, ui.CmdFoldItem, ui.CmdFoldReviewed, ui.CmdShowGenerated, ui.CmdHideGenerated, ui.CmdShowTests, ui.CmdHideTests, ui.CmdShowBinary, ui.CmdHideBinary, ui.CmdOrderByCalls, ui.CmdOrderDefault, ui.CmdReviewOrder, ui.CmdOpenOld, ui.CmdOldFollow, CmdTabReopen, ui.CmdToggleRemoved, ui.CmdToggleTabMarks},                     // keys-nav: JetBrains has no reopen key; // follow elsewhere: alt-shift-enter (the R86 table)
		}[p]
		if u := ed.Unbound(); !slices.Equal(u, unbound) {
			t.Errorf("%v under the harness keys: unbound %v", p, u)
		}
		qo := map[Preset][]string{PresetVSCode: {"cmd-P"}, PresetJetBrains: {"cmd-shift-O", "cmd-E"}}[p]
		if k := keysOf(cs, CmdQuickOpen); !slices.Equal(k, qo) || CmdQuickOpen != ui.CmdQuickOpen {
			t.Errorf("%v: quick open on %v, want %s", p, k, qo)
		}
		for _, c := range cs {
			for _, k := range c.Keys {
				if k == "cmd-K" || strings.HasPrefix(k, "cmd-") && len(k) == 5 && k[4] >= '1' && k[4] <= '9' {
					t.Errorf("%v: %s on %s, a harness key", p, c.ID, k)
				}
			}
		}
		closeOK(t, ed)
		<-ed.Done()
	}
	for name, km := range map[string]Keymap{
		"bad key":         {Bind: map[string][]string{CmdComment: {"cmd-nope"}}},
		"unknown command": {Bind: map[string][]string{"x.y": {"cmd-shift-M"}}},
		"a host key":      {Bind: map[string][]string{CmdComment: {"cmd-K"}}},
	} {
		if _, err := newEditor(Options{Root: root, Shortcuts: harnessShortcuts(), Keymap: km}, (&fakeMaker{}).make); err == nil {
			t.Errorf("%s: New did not refuse it", name)
		}
	}
}

// The text's own keys: Bind on one is refused (undo, paste, enter,
// typing); a Shortcut on one is the host's, and Lost says what the text
// lost. Fyne's key names "-" and "Space" read.
func TestKeymapTextKeysRefusedAndLost(t *testing.T) {
	root := localRoot(t)
	for _, k := range []string{"cmd-Z", "cmd-V", "enter", "A", "shift-left"} {
		km := Keymap{Bind: map[string][]string{CmdComment: {k}}}
		if _, err := newEditor(Options{Root: root, Keymap: km}, (&fakeMaker{}).make); err == nil || !strings.Contains(err.Error(), "text view's own key") {
			t.Errorf("Bind comment.add %s: %v", k, err)
		}
	}
	sc := append(harnessShortcuts(), Shortcut{Mods: primary(), Key: "Z"}, Shortcut{Mods: primary(), Key: "-"}, Shortcut{Key: "Space"})
	ed, err := newEditor(Options{Root: root, Shortcuts: sc}, (&fakeMaker{}).make)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { ed.Close(); <-ed.Done() }()
	if got, want := ed.Lost(), []string{"cmd-Z (edit.undo)", "space (typing)"}; !slices.Equal(got, want) {
		t.Errorf("Lost = %q, want %q", got, want)
	}
	if ui.KeyString(hostKeys(sc)[len(sc)-2]) != "cmd-minus" {
		t.Errorf("Shortcut \"-\" reads as %v", hostKeys(sc))
	}
}
