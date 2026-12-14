//go:build darwin && !ios && giosurface_display

package giosurface

// A measurement, not a promise: what an AppKit local monitor sees (type,
// key, modifiers, isARepeat) beside what the client receives, for keys
// under Command and Control, in Gio's standalone window (Run) and in an
// embedded View. Rows are posted on the app's queue ("ns"; a hold is then
// synthetic key-downs with isARepeat set) and, when this process may post
// to the window server, through its HID tap ("cg"; a hold is a key-down
// left down 1.2 s, so any repeat is the system's own). The table is the log.
//
//	KM_HOST=standalone go test -tags giosurface_display -run TestDisplayKeyMonitorMeasure -v ./backend/giosurface
//	KM_HOST=embedded go test (same)

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

var kmRows = []struct{ name, steps string }{
	{"1", "s+ s-"}, {"2", "s+ s~ s-"}, {"3", "e+ e- e+ e~ e-"},
	{"4", "C+ s+ s- C-"}, {"5", "C+ s+ C- s-"}, {"6", "C+ s+ s~ s- C-"},
	{"7", "C+ s+ s~ C- w s-"}, {"8", "C+ s+ s- s+ s- C-"},
	{"9a", "K+ d+ d- K-"}, {"9b", "K+ d+ K- d-"}, {"10", "C+ H+ s+ s- H- C-"},
	{"11", "H+ s+ s- H-"}, {"12", "O+ s+ s- O-"}, {"13", "H+ e+ e- H-"},
	{"14", "C+ l+ l- C-"}, {"15", "C+ f+ f- C-"}, {"16", "C+ O+ s+ s- O- C-"},
}

// kmPlay posts one row: X+ / X- a modifier (C cmd, K ctrl, H shift) or a key
// (s, e enter, d, l left arrow, f F6; O option) down or up, X~ the key held 1.2 s, w a 0.3 s wait.
func kmPlay(win uintptr, drv, steps string) {
	var flags uint64
	for _, st := range strings.Fields(steps) {
		if st == "w" {
			time.Sleep(300 * time.Millisecond)
			continue
		}
		down := st[1] == '+'
		if m, ok := map[byte]struct {
			code uint16
			f    uint64
		}{'C': {55, dthCmd}, 'K': {59, dthCtrl}, 'H': {56, dthShift}, 'O': {58, 1 << 19}}[st[0]]; ok {
			if down {
				flags |= m.f
			} else {
				flags &^= m.f
			}
			onMainWait(func() {
				if drv == "cg" {
					kmCG(m.code, down, true, flags)
				} else {
					kmNS(win, "", m.code, 3, flags)
				}
			})
		} else {
			code := map[byte]uint16{'s': 1, 'e': 36, 'd': 2, 'l': 123, 'f': 97}[st[0]]
			ch := map[byte]string{'s': "s", 'e': "\r", 'd': "d", 'l': "\uf702", 'f': "\uf709"}[st[0]]
			if flags&dthShift != 0 {
				ch = strings.ToUpper(ch)
			}
			switch {
			case st[1] == '~' && drv == "cg":
				time.Sleep(1200 * time.Millisecond)
			case st[1] == '~': // synthetic: 0.5 s, then a repeat every 70 ms to 1.2 s
				time.Sleep(500 * time.Millisecond)
				for range 10 {
					onMainWait(func() { kmNS(win, ch, code, 1, flags) })
					time.Sleep(70 * time.Millisecond)
				}
			case drv == "cg":
				onMainWait(func() { kmCG(code, down, false, flags) })
			default:
				onMainWait(func() { kmNS(win, ch, code, map[bool]int{true: 0, false: 2}[down], flags) })
			}
		}
		time.Sleep(80 * time.Millisecond)
	}
}

func TestDisplayKeyMonitorMeasure(t *testing.T) {
	if !dthDisplayOK() || dthScreenLocked() {
		t.Skip("no usable display (asleep or locked): the key monitor measurement was NOT run")
	}
	const sec = time.Second
	onMainWait(kmInstall)
	var cg bool
	onMainWait(func() { cg = kmCanPost() })
	drivers := []string{"ns"}
	if cg {
		drivers = append(drivers, "cg")
	}
	t.Logf("window-server posting (CGPreflightPostEventAccess): %v; drivers %v. ns holds are synthetic (isARepeat set by the test); cg holds are a key left down 1.2 s", cg, drivers)

	// One host a process (KM_HOST standalone or embedded): Gio ends Run's
	// window only when its view is freed, and the next window waits for it.
	var win uintptr
	switch h := os.Getenv("KM_HOST"); h {
	case "":
		t.Skip("a measurement run by hand (KM_HOST standalone or embedded); embedded in the guest, rows 14 and 15 say the first press never reached the monitor; ruled skip, scripts/check.ruled-skips")
	case "standalone":
		pa := &krProbe{dprobe: newProbe("A")}
		go func() { _ = Run(pa, Options{Title: "key monitor measure", Width: 700, Height: 500}) }()
		if !waitFor(5*sec, func() bool { onMainWait(func() { win = kmGioWindow() }); return win != 0 && pa.snap().focused }) {
			t.Fatalf("standalone window not up and focused (win %x)", win)
		}
		kmMeasure(t, h, win, pa, drivers)
	case "embedded":
		onMainWait(func() { win = dthWindowNew(900, 600) })
		defer onMainWait(func() { dthWindowClose(win) })
		host := &hostSide{focus: map[string][]bool{}}
		pb := &krProbe{dprobe: newProbe("B")}
		b := NewView(pb, host.options("B", win))
		defer b.Close()
		b.SetFrame(100, 0, 600, 600)
		waitFor(5*sec, func() bool { return pb.snap().frames > 0 })
		b.Focus()
		nb := nativePtr(b)
		if !waitFor(2*sec, func() bool {
			var fr uintptr
			onMainWait(func() { fr = dthFirstResponder(win) })
			return pb.snap().frames > 0 && fr == nb
		}) {
			t.Fatalf("embedded view: no frames or not first responder: err %v", b.Err())
		}
		kmMeasure(t, h, win, pb, drivers)
	default:
		t.Fatalf("KM_HOST=%q: set standalone or embedded", h)
	}

	var removed bool
	onMainWait(func() { removed = kmRemove() })
	if !removed {
		t.Errorf("the test's monitor was not removed")
	}
}

func kmMeasure(t *testing.T, host string, win uintptr, p *krProbe, drivers []string) {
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
			label := fmt.Sprintf("row %-2s %-10s %s", r.name, host, drv)
			if drv == "ns" && strings.Contains(r.steps, "~") {
				label += " synthetic"
			}
			var mc, cc []string
			for i := 0; i < len(mon) || i < len(cli); i++ {
				var m, c string
				if i < len(mon) {
					m = mon[i]
					mc = append(mc, m[:1])
				}
				if i < len(cli) {
					c = cli[i]
					cc = append(cc, kmCode(c))
				}
				t.Logf("%s | %-22s | %s", label, m, c)
			}
			typed := len(p.snap().text) - len(text0)
			t.Logf("KMROW %-28s [%-18s] mon %-22s cli %s (typed %d)", label, r.steps, strings.Join(mc, " "), strings.Join(cc, " "), typed)
			first := strings.Fields(r.steps)
			key := map[string]string{"s": "s", "e": "enter", "d": "d"}[string(kmFirstKey(first))]
			seen := false
			for _, m := range mon {
				seen = seen || strings.HasPrefix(strings.ToLower(m), "d "+key+"#")
			}
			if !seen {
				t.Errorf("%s: the first %s press never reached the monitor: the row measures nothing", label, key)
			}
		}
	}
}

func kmFirstKey(steps []string) byte {
	for _, s := range steps {
		if strings.ContainsRune("sed", rune(s[0])) {
			return s[0]
		}
	}
	return 0
}

// kmCode: M a modifiers change, K a KeyRelease, S* a Stroke with Repeat, S a Stroke.
func kmCode(c string) string {
	switch {
	case strings.HasPrefix(c, "mods"):
		return "M"
	case strings.HasPrefix(c, "KeyRelease"):
		return "K"
	case strings.HasSuffix(c, "(Repeat)"):
		return "S*"
	}
	return "S"
}
