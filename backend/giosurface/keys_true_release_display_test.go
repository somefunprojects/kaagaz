//go:build darwin && !ios && giosurface_display

package giosurface

// The promise of the key hook's key-up (keyhook_darwin.m) and drain's
// "told once": every key whose press reached the client as a Stroke gets
// exactly one KeyRelease when it is let go, Command or Control held or not,
// in either release order, after its Stroke and before that key's next
// Stroke; a typed letter gets none; no Stroke carries Repeat; the Strokes
// and mods-only Strokes are as before. Rows are the measuring test's
// (keys_monitor_measure_display_test.go), played the same two ways; one host
// a process:
//
//	KM_HOST=standalone go test -tags giosurface_display -run TestDisplayKeyTrueRelease -v ./backend/giosurface
//	KM_HOST=embedded go test (same)

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// trWant is each row's client sequence under "ns", a run of a held key's
// Strokes written "S+" (the press and the test's ten repeats, trHeldNS).
// Under "cg" the guest's window server gives no auto-repeat and can lose a
// press (row 3's first Enter, on editor too, where its key-up then reached
// the client alone): there each press that reached the client must get
// one KeyRelease, and the mods-only Strokes are the row's (trPaired).
var trWant = map[string]string{
	"1": "", "2": "", // typed text: no Stroke, no KeyRelease
	"3":  "S K S+ K",
	"4":  "M S K M",
	"5":  "M S M K",
	"6":  "M S+ K M",
	"7":  "M S+ M K",
	"8":  "M S K S K M",
	"9a": "M S K M",
	"9b": "M S M K",
	"10": "M M S K M M",
	"11": "M M", "12": "M M", // shift-s, option-s: typed, nothing new told
	"13": "M S K M", "14": "M S K M", "15": "M S K M", // shift-Enter, cmd-left, cmd-F6
	"16": "M M S K M M", // cmd-option-s
}

const trHeldNS = 11

func TestDisplayKeyTrueRelease(t *testing.T) {
	if !dthDisplayOK() || dthScreenLocked() {
		t.Skip("no usable display (asleep or locked): the key release promise was NOT checked")
	}
	const sec = time.Second
	onMainWait(kmInstall) // for the log beside each row
	defer onMainWait(func() { kmRemove() })
	var cg bool
	onMainWait(func() { cg = kmCanPost() })
	drivers := []string{"ns"}
	if cg {
		drivers = append(drivers, "cg")
	}
	t.Logf("drivers %v", drivers)

	var win uintptr
	var p *krProbe
	var leaves []trLeave
	other := trLeave{"another window",
		func() (o uintptr) { onMainWait(func() { o = dthStealKey() }); return o },
		func(o uintptr) { onMainWait(func() { dthGiveKeyBack(win, o) }) }}
	switch h := os.Getenv("KM_HOST"); h {
	case "standalone":
		p = &krProbe{dprobe: newProbe("A")}
		go func() { _ = Run(p, Options{Title: "key true release", Width: 700, Height: 500}) }()
		if !waitFor(5*sec, func() bool { onMainWait(func() { win = kmGioWindow() }); return win != 0 && p.snap().focused }) {
			t.Fatalf("standalone window not up and focused (win %x)", win)
		}
		leaves = []trLeave{other}
	case "", "embedded": // unset: embedded, as zzSetupHost (the guest run sets no KM_HOST)
		onMainWait(func() { win = dthWindowNew(900, 600) })
		defer onMainWait(func() { dthWindowClose(win) })
		host := &hostSide{focus: map[string][]bool{}}
		p = &krProbe{dprobe: newProbe("B")}
		b := NewView(p, host.options("B", win))
		defer b.Close()
		b.SetFrame(100, 0, 600, 600)
		waitFor(5*sec, func() bool { return p.snap().frames > 0 })
		b.Focus()
		nb := nativePtr(b)
		if !waitFor(2*sec, func() bool {
			var fr uintptr
			onMainWait(func() { fr = dthFirstResponder(win) })
			return p.snap().frames > 0 && fr == nb
		}) {
			t.Fatalf("embedded view: no frames or not first responder: err %v", b.Err())
		}
		leaves = []trLeave{other,
			{"the host takes it", func() uintptr { onMainWait(func() { dthHostFocus(win) }); return win }, func(uintptr) { b.Focus() }},
			{"the view hidden", func() uintptr { b.SetHidden(true); return win }, func(uintptr) { b.SetHidden(false); b.Focus() }}}
	default:
		t.Fatalf("KM_HOST=%q: set standalone or embedded", h)
	}

	for _, drv := range drivers {
		for _, r := range kmRows {
			time.Sleep(400 * time.Millisecond)
			onMainWait(func() { kmTake() })
			start, text0 := p.n(), p.snap().text
			kmPlay(win, drv, r.steps)
			time.Sleep(500 * time.Millisecond)
			var mon []string
			onMainWait(func() { mon = kmTake() })
			cli := p.since(start)
			typed := len(p.snap().text) - len(text0)
			got, held, why := trSeq(cli)
			label := fmt.Sprintf("row %-2s %s %s", r.name, os.Getenv("KM_HOST"), drv)
			t.Logf("TRROW %-24s [%-18s] cli %-14s (%s) typed %d mon %s", label, r.steps, got, strings.Join(cli, ", "), typed, strings.Join(mon, " | "))
			if why != "" {
				t.Errorf("%s: %s: %v", label, why, cli)
			}
			if drv == "cg" {
				if err := trPaired(got, trWant[r.name]); err != "" {
					t.Errorf("%s: client %q: %s: %v", label, got, err, cli)
				}
			} else if got != trWant[r.name] {
				t.Errorf("%s: client %q, want %q: %v", label, got, trWant[r.name], cli)
			}
			if drv == "ns" && held != 0 && held != trHeldNS {
				t.Errorf("%s: a held key gave %d Strokes, want %d: %v", label, held, trHeldNS, cli)
			}
			if (r.name == "1" || r.name == "2" || r.name == "11" || r.name == "12") && typed == 0 {
				t.Errorf("%s: nothing typed: the row checks nothing", label)
			}
		}
		for _, l := range leaves {
			trLeaveRows(t, win, p, drv, l)
		}
	}
}

// trLeave is a way the keyboard leaves the view (leave returns the window a
// key let go elsewhere is posted to under "ns") and comes back.
type trLeave struct {
	name  string
	leave func() (away uintptr)
	back  func(away uintptr)
}

// trLeaveRows: Cmd-S down, the keyboard leaves the view: the client is told
// S's KeyRelease by the time it hears the focus go, once. (a) S and Cmd let
// go elsewhere, the keyboard back, Cmd-S again: S K S K, the late key-up
// telling nothing. (b) S still down when the keyboard comes back, let go
// then: S K, one KeyRelease in all.
func trLeaveRows(t *testing.T, win uintptr, p *krProbe, drv string, l trLeave) {
	const sec = time.Second
	cmd := func(to uintptr, down bool) {
		f := map[bool]uint64{true: dthCmd}[down]
		onMainWait(func() {
			if drv == "cg" {
				kmCG(55, down, true, f)
			} else {
				kmNS(to, "", 55, 3, f)
			}
		})
		time.Sleep(80 * time.Millisecond)
	}
	key := func(to uintptr, down bool) {
		onMainWait(func() {
			if drv == "cg" {
				kmCG(1, down, false, dthCmd)
			} else {
				kmNS(to, "s", 1, map[bool]int{true: 0, false: 2}[down], dthCmd)
			}
		})
		time.Sleep(80 * time.Millisecond)
	}
	focused := func(f bool) bool { return waitFor(3*sec, func() bool { return p.snap().focused == f }) }
	for _, stillDown := range []bool{false, true} {
		label := fmt.Sprintf("leave %s %s %s still-down=%v", l.name, os.Getenv("KM_HOST"), drv, stillDown)
		time.Sleep(400 * time.Millisecond)
		start := p.n()
		cmd(win, true)
		key(win, true)
		time.Sleep(200 * time.Millisecond)
		n0 := p.n()
		away := l.leave()
		if !focused(false) {
			t.Errorf("%s: the client never heard the keyboard go", label)
		}
		atLeave := trCodes(p.since(n0)) // K comes before the FocusEvent
		if !stillDown {
			key(away, false)
			cmd(away, false)
			time.Sleep(400 * time.Millisecond)
		}
		late := trCodes(p.since(n0))
		l.back(away)
		if !focused(true) {
			t.Errorf("%s: the keyboard did not come back", label)
		}
		time.Sleep(300 * time.Millisecond)
		if stillDown {
			key(win, false)
			cmd(win, false)
		} else {
			cmd(win, true)
			key(win, true)
			key(win, false)
			cmd(win, false)
		}
		time.Sleep(400 * time.Millisecond)
		all := trCodes(p.since(start))
		want := map[bool]string{false: "S K S K", true: "S K"}[stillDown]
		t.Logf("TRLEAVE %-50s at leave %q after the late key-up %q all %q (%s)", label, atLeave, late, all, strings.Join(p.since(start), ", "))
		if atLeave != "K" || late != "K" || all != want {
			t.Errorf("%s: at leave %q (want \"K\"), after the late key-up %q (want \"K\"), all %q (want %q): %v", label, atLeave, late, all, want, p.since(start))
		}
	}
}

// trCodes: the client's Strokes and KeyReleases as S and K, mods-only
// Strokes left out (a modifier let go elsewhere is the platform's to tell).
func trCodes(cli []string) string {
	var out []string
	for _, c := range cli {
		if k := kmCode(c); k != "M" {
			out = append(out, k)
		}
	}
	return strings.Join(out, " ")
}

// trSeq is the client's records as codes (M a mods-only Stroke, S a
// Stroke, K a KeyRelease), a run of one key's Strokes as "S+" with its
// length; why is set when a KeyRelease names a key other than the Stroke
// before it, or a Stroke carries Repeat.
func trSeq(cli []string) (seq string, held int, why string) {
	var out []string
	var last string // the key of the last Stroke
	run := 0
	for _, c := range cli {
		switch code := kmCode(c); code {
		case "S*":
			why = "a Stroke with Repeat"
		case "S":
			k := strings.ToLower(strings.SplitN(strings.TrimPrefix(c, "Stroke "), "+", 2)[0])
			if len(out) > 0 && (out[len(out)-1] == "S" || out[len(out)-1] == "S+") && k == last {
				out[len(out)-1] = "S+"
				run++
				held = run
				continue
			}
			last, run = k, 1
			out = append(out, "S")
		case "K":
			if k := strings.ToLower(strings.TrimPrefix(c, "KeyRelease ")); k != last {
				why = fmt.Sprintf("KeyRelease %q after a Stroke of %q", k, last)
			}
			out = append(out, "K")
		default:
			out = append(out, code)
		}
	}
	return strings.Join(out, " "), held, why
}

// trPaired: in seq each Stroke (or run of one key's Strokes) is followed by
// one KeyRelease before the next Stroke and before the end, no KeyRelease
// comes without one, and the mods-only Strokes are want's.
func trPaired(seq, want string) string {
	open := false
	for _, c := range strings.Fields(seq) {
		switch c {
		case "S", "S+":
			if open {
				return "a Stroke before the last one's KeyRelease"
			}
			open = true
		case "K":
			if !open {
				return "a KeyRelease without a Stroke"
			}
			open = false
		}
	}
	if open {
		return "a Stroke with no KeyRelease"
	}
	if strings.Count(seq, "M") != strings.Count(want, "M") {
		return "mods-only Strokes not the row's"
	}
	return ""
}
