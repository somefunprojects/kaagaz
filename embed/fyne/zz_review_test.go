package fyneembed

// Adversarial review (d-rev-embed). Each test fails only because of a
// defect; see the comment on each.

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/somefunprojects/kaagaz/embed"
)

// Host shortcuts must match as Fyne names the same key press, or the
// shortcut silently goes to the editor. Fyne (glfw driver keyToName) names
// digit keys by their code (Key8 with or without Shift, on any layout) and
// other printable keys by their unshifted character (KeyEqual for Shift-=).
// match names them by the Shift-applied character instead: Cmd-Shift-8
// becomes KeyAsterisk, Cmd-Shift-= KeyPlus, and on AZERTY the 6 key (which
// types "-") becomes KeyMinus, so none of these host shortcuts match.
func TestZZReviewShortcutMatchesAsFyneNamesKeys(t *testing.T) {
	sc := func(k fyne.KeyName, m fyne.KeyModifier) shortcuts {
		return shortcuts{&desktop.CustomShortcut{KeyName: k, Modifier: m}}
	}
	cmd, shift := fyne.KeyModifierSuper, fyne.KeyModifierShift
	for _, c := range []struct {
		name string
		s    shortcuts
		k    embed.KeyPress
	}{
		{"cmd-shift-8 (US)", sc(fyne.Key8, cmd|shift), embed.KeyPress{Code: 28, Chars: "*", Mods: embed.ModCmd | embed.ModShift}},
		{"cmd-shift-= (US)", sc(fyne.KeyEqual, cmd|shift), embed.KeyPress{Code: 24, Chars: "+", Mods: embed.ModCmd | embed.ModShift}},
		{"cmd-6 (AZERTY types '-')", sc(fyne.Key6, cmd), embed.KeyPress{Code: 22, Chars: "-", Mods: embed.ModCmd}},
	} {
		if !c.s.match(c.k) {
			t.Errorf("%s: host shortcut not matched; the key goes to the editor", c.name)
		}
	}
}

// A native view cannot be clipped, so the pane cuts its frame to the
// scroll's viewport. scrollClip only descends through the containers it
// knows; any widget on the path (container.ThemeOverride, widget.Card, a
// host's own widget) loses the path, and the clip falls back to the whole
// canvas even though the Scroll above it was found. The editor then draws
// over whatever lies outside the scroll's viewport (here: the status bar
// under it).
func TestZZReviewScrollClipThroughAWidget(t *testing.T) {
	var sc *container.Scroll
	r := newRig(t, func(p *Pane) fyne.CanvasObject {
		p.opts.MinSize = fyne.NewSize(200, 1000)
		sc = container.NewVScroll(container.NewThemeOverride(p, theme.DefaultTheme()))
		return container.NewBorder(nil, widget.NewLabel("status bar"), nil, nil, sc)
	})
	pos := fyne.CurrentApp().Driver().AbsolutePositionForObject(sc)
	want := [4]float32{pos.X * 2, pos.Y * 2, sc.Size().Width * 2, sc.Size().Height * 2}
	if r.ed.frame != want || r.ed.hidden {
		t.Fatalf("frame %v hidden %v, want %v (the scroll's viewport): the view spills outside the scroll", r.ed.frame, r.ed.hidden, want)
	}
}
