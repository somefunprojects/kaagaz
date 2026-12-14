//go:build darwin && !ios && giosurface_display

package giosurface

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

const zzKeyhookCmd = 1 << 3 // keyhook.Cmd

func zzSetupEmbedded(t *testing.T, hostKey func(KeyPress) bool) (win uintptr, p *krProbe, nv uintptr, cleanup func()) {
	t.Helper()
	if !dthDisplayOK() || dthScreenLocked() {
		t.Skip("no usable display (asleep or locked)")
	}
	const sec = time.Second
	onMainWait(func() { win = dthWindowNew(900, 600) })
	host := &hostSide{focus: map[string][]bool{}}
	opt := host.options("EMB", win)
	opt.HostKey = hostKey
	p = &krProbe{dprobe: newProbe("EMB")}
	v := NewView(p, opt)
	v.SetFrame(100, 0, 600, 600)
	waitFor(5*sec, func() bool { return p.snap().frames > 0 })
	v.Focus()
	nv = nativePtr(v)
	if !waitFor(2*sec, func() bool {
		var fr uintptr
		onMainWait(func() { fr = dthFirstResponder(win) })
		return p.snap().frames > 0 && fr == nv
	}) {
		v.Close()
		onMainWait(func() { dthWindowClose(win) })
		t.Fatalf("embedded view: no frames or not first responder: err %v", v.Err())
	}
	return win, p, nv, func() {
		v.Close()
		<-v.Done()
		onMainWait(func() { dthWindowClose(win) })
	}
}

func zzSetupHost(t *testing.T) (win uintptr, p *krProbe, nv uintptr, cleanup func()) {
	t.Helper()
	if !dthDisplayOK() || dthScreenLocked() {
		t.Skip("no usable display (asleep or locked)")
	}
	const sec = time.Second
	switch h := os.Getenv("KM_HOST"); h {
	case "standalone":
		p = &krProbe{dprobe: newProbe("SA")}
		go func() { _ = Run(p, Options{Title: "rev key true release", Width: 700, Height: 500}) }()
		if !waitFor(5*sec, func() bool { onMainWait(func() { win = kmGioWindow() }); return win != 0 && p.snap().focused }) {
			t.Fatalf("standalone window not up and focused (win %x)", win)
		}
		onMainWait(func() { nv = dthFirstResponder(win) })
		return win, p, nv, func() {}
	case "", "embedded":
		return zzSetupEmbedded(t, nil)
	default:
		t.Fatalf("KM_HOST=%q: set standalone or embedded", h)
		return 0, nil, 0, nil
	}
}

func zzStepDelay() { time.Sleep(60 * time.Millisecond) }

// Fault (Q1 / P1): A plain letter pressed without modifiers, then held while
// Ctrl or Cmd is pressed so an auto-repeat delivers a chord Stroke, then let
// go. Because keyhook_darwin.m keeps only the first key-down (mods=0), the
// made keyUp carries mods=0, which Gio's chord filters drop: ZERO KeyReleases.
// For Ctrl (d up under Ctrl), this passed on editor and is added by 78f3a2020.
func TestZZRevDisplayRepeatAddsModifierDropsKeyRelease(t *testing.T) {
	win, p, _, cleanup := zzSetupHost(t)
	defer cleanup()

	cases := []struct {
		name      string
		ch        string
		code      uint16
		modCode   uint16
		modFlag   uint64
		wantKey   string
		releaseUp uint64
	}{
		{"plain d then Ctrl repeat, d up under Ctrl", "d", 2, 59, dthCtrl, "D", dthCtrl},
		{"plain s then Cmd repeat, s up under Cmd", "s", 1, 55, dthCmd, "S", dthCmd},
		{"plain s then Cmd repeat, Cmd up first", "s", 1, 55, dthCmd, "S", 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			time.Sleep(250 * time.Millisecond)
			start := p.n()
			onMainWait(func() { kmNS(win, tc.ch, tc.code, 0, 0) })
			zzStepDelay()
			onMainWait(func() { kmNS(win, "", tc.modCode, 3, tc.modFlag) })
			zzStepDelay()
			onMainWait(func() { kmNS(win, tc.ch, tc.code, 1, tc.modFlag) })
			zzStepDelay()
			if tc.releaseUp == 0 {
				onMainWait(func() { kmNS(win, "", tc.modCode, 3, 0) })
				zzStepDelay()
			}
			onMainWait(func() { kmNS(win, tc.ch, tc.code, 2, tc.releaseUp) })
			zzStepDelay()
			if tc.releaseUp != 0 {
				onMainWait(func() { kmNS(win, "", tc.modCode, 3, 0) })
				zzStepDelay()
			}
			time.Sleep(300 * time.Millisecond)

			cli := p.since(start)
			strokes, releases := 0, 0
			for _, c := range cli {
				if strings.HasPrefix(c, "Stroke "+tc.wantKey) {
					strokes++
				}
				if c == "KeyRelease "+tc.wantKey {
					releases++
				}
			}
			if strokes == 0 {
				t.Fatalf("rig: expected Stroke for %s, got %v", tc.wantKey, cli)
			}
			if releases != 1 {
				t.Errorf("P1 violated: Stroke for %s reached client (%d times) and key was let go with focus in view, got %d KeyReleases (want 1): %v", tc.wantKey, strokes, releases, cli)
			}
		})
	}
}

// Fault (Q1 / P1): Plain Enter gives Stroke KeyEnter; while held, Cmd is
// pressed and the repeat Cmd+Enter is claimed by HostKey (ToHost), which wipes
// keyhookDown[36] to nil. Releasing Enter under Cmd then gives ZERO
// KeyReleases while focus never left the view.
func TestZZRevDisplayRepeatToHostDropsKeyRelease(t *testing.T) {
	win, p, _, cleanup := zzSetupEmbedded(t, func(k KeyPress) bool {
		return k.Code == 36 && k.Mods&zzKeyhookCmd != 0
	})
	defer cleanup()

	time.Sleep(250 * time.Millisecond)
	start := p.n()
	onMainWait(func() { kmNS(win, "\r", 36, 0, 0) })
	zzStepDelay()
	onMainWait(func() { kmNS(win, "", 55, 3, dthCmd) })
	zzStepDelay()
	onMainWait(func() { kmNS(win, "\r", 36, 1, dthCmd) })
	zzStepDelay()
	onMainWait(func() { kmNS(win, "\r", 36, 2, dthCmd) })
	zzStepDelay()
	onMainWait(func() { kmNS(win, "", 55, 3, 0) })
	time.Sleep(300 * time.Millisecond)

	cli := p.since(start)
	strokes, releases := 0, 0
	for _, c := range cli {
		if strings.HasPrefix(c, "Stroke key11") {
			strokes++
		}
		if c == "KeyRelease key11" {
			releases++
		}
	}
	if strokes == 0 {
		t.Fatalf("rig: expected Stroke key11, got %v", cli)
	}
	if releases != 1 {
		t.Errorf("P1 violated: plain Enter gave Stroke (focus stayed in view), repeat Cmd+Enter went ToHost, releasing Enter under Cmd gave %d KeyReleases (want 1): %v", releases, cli)
	}
}

// Fault (Q1 / P1): Regular '1' (code 18) and keypad '1' (code 83) both pressed
// under Cmd and both released deliver 2 Strokes but only 1 KeyRelease, because
// Gio's keysDown and drain's stroked map are keyed by key.Name ("1").
func TestZZRevDisplayTwoPhysicalKeysSameName(t *testing.T) {
	t.Skip("a written limit, not fixed (notes/KNOWN-LIMITS.md: 1 and keypad 1 held together under Cmd: one KeyRelease at the first key-up (one name)); ruled skip, scripts/check.ruled-skips")
	win, p, _, cleanup := zzSetupHost(t)
	defer cleanup()

	time.Sleep(250 * time.Millisecond)
	start := p.n()
	onMainWait(func() { kmNS(win, "", 55, 3, dthCmd) })
	zzStepDelay()
	onMainWait(func() { kmNS(win, "1", 18, 0, dthCmd) })
	zzStepDelay()
	onMainWait(func() { kmNS(win, "1", 83, 0, dthCmd) })
	zzStepDelay()
	onMainWait(func() { kmNS(win, "1", 18, 2, dthCmd) })
	zzStepDelay()
	onMainWait(func() { kmNS(win, "1", 83, 2, dthCmd) })
	zzStepDelay()
	onMainWait(func() { kmNS(win, "", 55, 3, 0) })
	time.Sleep(300 * time.Millisecond)

	cli := p.since(start)
	strokes, releases := 0, 0
	for _, c := range cli {
		if c == "Stroke 1+cmd" {
			strokes++
		}
		if c == "KeyRelease 1" {
			releases++
		}
	}
	if strokes != 2 {
		t.Fatalf("rig: expected 2 Strokes for 1+cmd, got %d (%v)", strokes, cli)
	}
	if releases != 2 {
		t.Errorf("P1 violated: regular 1 and keypad 1 under Cmd gave %d Strokes and %d KeyReleases (want 2): %v", strokes, releases, cli)
	}
}

// Fault (Q2 / P4): Real AppKit + Gio stale s.mods after Cmd+Return when Cmd
// was already held before focus arrived (Gio's w.lastMods is 0). Passes on
// editor; added by 78f3a2020.
func TestZZRevDisplayStaleModsAfterNamedKeyChord(t *testing.T) {
	win, p, _, cleanup := zzSetupHost(t)
	defer cleanup()

	time.Sleep(250 * time.Millisecond)
	start := p.n()
	onMainWait(func() { kmNS(win, "\r", 36, 0, dthCmd) })
	zzStepDelay()
	onMainWait(func() { kmNS(win, "", 55, 3, 0) })
	zzStepDelay()
	onMainWait(func() { kmNS(win, "\r", 36, 2, 0) })
	zzStepDelay()
	onMainWait(func() { kmNS(win, "", 56, 3, dthShift) })
	zzStepDelay()
	onMainWait(func() { kmNS(win, "", 56, 3, 0) })
	time.Sleep(300 * time.Millisecond)

	cli := p.since(start)
	want := "[Stroke key11+cmd KeyRelease key11 mods+shift mods=0]"
	if got := fmt.Sprint(cli); got != want {
		t.Errorf("P4 violated (stale s.mods): client got %s, want %s", got, want)
	}
}

// Fault (Q6 / P6): Cmd+S held across focus leave and return, auto-repeating
// once focus returns, then let go: tellFocus() emitted KeyRelease S at leave,
// and after return the auto-repeat fires a second Stroke (acting again even
// though the key was never let go) and letting go emits a second KeyRelease S
// for that single press. Added by 8a1f653fd.
func TestZZRevDisplayHeldKeyRepeatsAfterFocusReturn(t *testing.T) {
	t.Skip("a written limit, not fixed (notes/KNOWN-LIMITS.md: Cmd-S held across the keyboard leaving and coming back while it repeats: a second Stroke and a second KeyRelease); ruled skip, scripts/check.ruled-skips")
	win, p, nv, cleanup := zzSetupHost(t)
	defer cleanup()

	time.Sleep(250 * time.Millisecond)
	start := p.n()
	onMainWait(func() { kmNS(win, "", 55, 3, dthCmd) })
	zzStepDelay()
	onMainWait(func() { kmNS(win, "s", 1, 0, dthCmd) })
	time.Sleep(250 * time.Millisecond)
	var other uintptr
	onMainWait(func() { other = dthStealKey() })
	if !waitFor(3*time.Second, func() bool { return !p.snap().focused }) {
		t.Fatalf("rig: never lost focus")
	}
	time.Sleep(200 * time.Millisecond)
	onMainWait(func() { dthGiveKeyBack(win, other) })
	if !waitFor(3*time.Second, func() bool {
		var fr uintptr
		onMainWait(func() { fr = dthFirstResponder(win) })
		return p.snap().focused && fr == nv
	}) {
		t.Fatalf("rig: focus did not return")
	}
	time.Sleep(200 * time.Millisecond)
	onMainWait(func() { kmNS(win, "s", 1, 1, dthCmd) })
	zzStepDelay()
	onMainWait(func() { kmNS(win, "s", 1, 2, dthCmd) })
	zzStepDelay()
	onMainWait(func() { kmNS(win, "", 55, 3, 0) })
	time.Sleep(300 * time.Millisecond)

	cli := p.since(start)
	releases := 0
	for _, c := range cli {
		if c == "KeyRelease S" {
			releases++
		}
	}
	if releases != 1 {
		t.Errorf("P6 violated: single hold of Cmd+S across focus leave+return with auto-repeat gave %d KeyReleases (want 1 in all for that press): %v", releases, cli)
	}
}
