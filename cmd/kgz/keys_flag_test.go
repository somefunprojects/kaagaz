//go:build darwin || cgo

package main

import (
	"errors"
	"flag"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/giosurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view"
)

// dt -keys: vscode and jetbrains are the window's keymaps, none is dt's
// own (nil), anything else exits 2 with one line.
func TestKeysFlag(t *testing.T) {
	if os.Getenv("DT_KEYS_CHILD") != "" {
		flag.CommandLine = flag.NewFlagSet("dt", flag.ContinueOnError)
		os.Args = []string{"dt", "-keys", os.Getenv("DT_KEYS_CHILD")}
		windowMain()
		return
	}
	if k, err := windowKeys(""); k != nil || err != nil {
		t.Errorf("no -keys: %v %v", k, err)
	}
	jb, err := windowKeys("jetbrains")
	if err != nil || jb == nil {
		t.Fatal(err)
	}
	if l := strings.Join(jb.List(), "\n"); !strings.Contains(l, "ctrl-G  select.addNextOccurrence") || strings.Contains(l, "cmd-D  select.addNextOccurrence") {
		t.Errorf("jetbrains keys:\n%s", l)
	}
	if k, _ := windowKeys("vscode"); k == nil || k.Text().Name != ui.PresetKeymap(ui.PresetVSCode).Text().Name {
		t.Error("vscode")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestKeysFlag$")
	cmd.Env = withChildTmpDir(t, append(os.Environ(), "DT_KEYS_CHILD=bogus"))
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 {
		t.Fatalf("-keys bogus: %v\n%s", err, out)
	}
	if lines := strings.Split(strings.TrimSpace(string(out)), "\n"); len(lines) != 1 || !strings.Contains(lines[0], "-keys") {
		t.Errorf("-keys bogus said %q", out)
	}
}

// -bare -keys jetbrains: no demo keys (keys-fix: each is a real key of
// both editors; F3 unclaimed), the text view's table is JetBrains' (cmd-D
// nothing, ctrl-G adds the next occurrence), its size keys are ctrl-alt-=
// (JetBrains' zoom; cmd-= changes nothing), and the save key it names is
// cmd-S.
func TestBareKeysJetBrains(t *testing.T) {
	ed := view.NewEditor(view.NewDocument("zq zq zq\n", buffer.Options{}), port.FontSpec{Family: "Go Mono", Weight: 400, Size: 18})
	defer ed.Close()
	jb, _ := windowKeys("jetbrains")
	b := newBareKeys(ed, jb)
	o, err := giosurface.NewOffscreen(b, giosurface.OffscreenOptions{Width: 700, Height: 400, Scale: 2})
	if err != nil {
		t.Skip("no offscreen surface:", err)
	}
	defer o.Release()
	o.Frame(time.Now())
	if c := ed.Input.Claims(port.Stroke{Key: port.KeyF3}, view.Context{}); c != view.ClaimNo {
		t.Error("the demo F3 acts under -keys")
	}
	ed.SelectRange(nopHost{}, 0, 2)
	o.Send(port.Stroke{Key: port.KeyRune, Rune: 'D', Mods: port.ModCmd})
	o.Frame(time.Now())
	if n := len(ed.Selections().Ranges()); n != 1 || ed.Text() != "zqzq zq zq\n" { // JetBrains' duplicate (keys-lines), no added cursor
		t.Errorf("cmd-D: %d cursors, text %q", n, ed.Text())
	}
	o.Send(port.Stroke{Key: port.KeyRune, Rune: 'G', Mods: port.ModCtrl})
	o.Frame(time.Now())
	if n := len(ed.Selections().Ranges()); n != 2 {
		t.Errorf("ctrl-G: %d cursors", n)
	}
	o.Send(port.Stroke{Key: port.KeyRune, Rune: '=', Mods: port.ModCmd})
	o.Frame(time.Now())
	if ed.Font.Size != 18 {
		t.Errorf("cmd-= under jetbrains: %v", ed.Font.Size)
	}
	o.Send(port.Stroke{Key: port.KeyRune, Rune: '=', Mods: port.ModCtrl | port.ModAlt})
	o.Frame(time.Now())
	if ed.Font.Size != 19 {
		t.Errorf("ctrl-alt-=: %v", ed.Font.Size)
	}
	if ed.Text() != "zqzq zq zq\n" {
		t.Errorf("text %q", ed.Text())
	}
	if got := saveKeyName(b.text); got != "cmd-S" {
		t.Errorf("save key %q", got)
	}
}
