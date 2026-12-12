//go:build latencyprobe

// Click latency probe (research, not a test of behaviour): how long a
// cmd-click's go to definition takes at the pane, through the real embed
// path (Editor + Serve with gopls, a ui.Workspace, pointer events on painted
// glyphs), and every strip line shown meanwhile. It runs only with
// -tags latencyprobe and KGZ_PROBE_TREE set to a scratch kubernetes copy
// (rooted at its worktree top). KGZ_PROBE_OPEN picks how pod.go is opened:
// "dt" (a dt show over Serve's listener) or "host" (Editor.Open). Run
// through scripts/bprobe, one scenario per process so gopls starts cold:
//
//	KGZ_PROBE_TREE=/path/k8s KGZ_PROBE_OPEN=host KGZ_PROBE_FASTWHY=1 \
//	  scripts/bprobe ./embed TestZZClickLatencyProbe -tags latencyprobe -v -count=1 -timeout 30m
package embed

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

const probeFile = "pkg/util/pod/pod.go"

type probeTarget struct {
	label, token string
	line, nth    int // 1-based line in pod.go; nth occurrence of token on it (0-based)
}

type probeSample struct {
	at                      time.Duration
	msg, file, sel, lookups string
	busy                    bool
}

func TestZZClickLatencyProbe(t *testing.T) {
	root := os.Getenv("KGZ_PROBE_TREE")
	if root == "" {
		t.Skip("KGZ_PROBE_TREE not set")
	}
	how := os.Getenv("KGZ_PROBE_OPEN")
	if how == "" {
		how = "host"
	}
	r := newRig(t, Options{Root: root, StateDir: t.TempDir()})
	l := inproc.Listen("probe")
	if err := r.ed.Serve(context.Background(), l, ServeOptions{Workspace: "probe", Lookups: LookupGopls}); err != nil {
		t.Fatal(err)
	}
	opened := time.Now()
	switch how {
	case "dt":
		c, err := dial(t, l, "probe", 60*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: probeFile, Lines: &wire.LineRange{From: 34, To: 34}}}); err != nil {
			t.Fatal(err)
		}
		r.state("pod.go shown", func(s State) bool { return s.Path == probeFile })
		r.ed.Focus() // the person clicks into the pane
	default:
		r.open(probeFile, Lines{From: 34, To: 34})
	}
	waitForUpTo(t, "the workspace", 60*time.Second, func() bool { return r.ed.cl.ws.Load() != nil })
	// settle as a person would: the pane idle for a moment after it opened
	waitForUpTo(t, "not busy after open", 120*time.Second, func() bool {
		var b bool
		r.onWS(func(ws *ui.Workspace, _ port.Host) { b = ws.Busy() })
		return !b
	})
	t.Logf("opened (%s) and idle after %v", how, time.Since(opened).Round(time.Millisecond))
	time.Sleep(2 * time.Second)

	types := probeTarget{"qualifier types (types.UID)", "types", 34, 0}
	uid := probeTarget{"type UID (types.UID)", "UID", 34, 0}
	meta := probeTarget{"qualifier metav1 (metav1.ObjectMeta)", "metav1", 59, 0}
	objMeta := probeTarget{"type ObjectMeta (metav1.ObjectMeta)", "ObjectMeta", 59, 1}
	field := probeTarget{"field key ObjectMeta: (v1.Pod)", "ObjectMeta", 59, 0}
	v1 := probeTarget{"qualifier v1, aliased (v1.Pod)", "v1", 51, 0}
	sp := probeTarget{"qualifier strategicpatch, unaliased", "strategicpatch", 66, 0}
	fmtq := probeTarget{"qualifier fmt, unaliased stdlib", "fmt", 68, 0}

	type step struct {
		tg    probeTarget
		note  string
		quick bool // click again 300 ms after landing, confirm maybe in flight
	}
	plan := []step{
		{types, "1st (gopls cold)", false},
		{types, "2nd, same target", false},
		{objMeta, "1st", false},
		{objMeta, "2nd, same target", false},
		{meta, "1st", false},
		{meta, "2nd, same target", false},
		{types, "after a click elsewhere", false},
		{uid, "1st", false},
		{uid, "2nd, same target", false},
		{field, "1st", false},
		{v1, "1st", false},
		{v1, "2nd, same target", false},
		{sp, "1st", false},
		{sp, "2nd, same target", false},
		{fmtq, "1st", false},
		{fmtq, "2nd, same target", false},
		{objMeta, "again, quick (300 ms after landing)", true},
		{objMeta, "again, quick", true},
	}
	var report strings.Builder
	fmt.Fprintf(&report, "open=%s tree=%s\n", how, root)
	prevQuick := false
	for i, s := range plan {
		if !prevQuick {
			// let the last confirm end before going back, as a person reading the jump would
			waitForUpTo(t, "quiet", 120*time.Second, func() bool {
				var b bool
				r.onWS(func(ws *ui.Workspace, _ port.Host) { b = ws.Busy() })
				return !b
			})
		}
		line := probeClick(t, r, i+1, s.tg, s.note, s.quick)
		report.WriteString(line)
		prevQuick = s.quick
	}
	t.Log("\n" + report.String())
	if out := os.Getenv("KGZ_PROBE_OUT"); out != "" {
		if err := os.WriteFile(out, []byte(report.String()), 0o644); err != nil {
			t.Error(err)
		}
	}
}

// probeClick shows pod.go at tg's line, cmd-clicks tg there and samples the
// pane every millisecond until it lands (or 60 s); the timeline as text.
func probeClick(t *testing.T, r *rig, n int, tg probeTarget, note string, quick bool) string {
	t.Helper()
	if err := r.ed.Reveal(probeFile, Lines{From: tg.line, To: tg.line}); err != nil {
		t.Fatal(err)
	}
	r.state("pod.go shown", func(s State) bool { return s.Path == probeFile })
	r.settle()
	pt, ok := probeFind(r, tg)
	if !ok {
		t.Fatalf("%s: not painted", tg.label)
	}
	var busyAtClick bool
	r.onWS(func(ws *ui.Workspace, _ port.Host) { busyAtClick = ws.Busy() })
	var rh recHost
	send := func(ev port.Event) {
		r.sf.on(func(c port.Client, _ port.Host) { c.Event(&rh, ev) })
	}
	send(port.PointerEvent{Kind: port.PointerMove, Pos: pt, Mods: port.ModCmd})
	nLook := len(r.h.seen(EvLookups))
	t0 := time.Now()
	send(port.PointerEvent{Kind: port.PointerPress, Pos: pt, Mods: port.ModCmd, Clicks: 1})
	send(port.PointerEvent{Kind: port.PointerRelease, Pos: pt, Mods: port.ModCmd})
	fmt.Fprintf(os.Stderr, "PROBE %s click %d %s\n", t0.Format("15:04:05.000"), n, tg.label)

	var samples []probeSample
	var last probeSample
	first := true
	var landed, answered time.Duration = -1, -1
	deadline := t0.Add(60 * time.Second)
	for time.Now().Before(deadline) {
		var s probeSample
		r.onWS(func(ws *ui.Workspace, _ port.Host) {
			s.msg, s.file, s.busy = ws.Message(), ws.Summary().File, ws.Busy()
			if ed := ws.FileEditor(); ed != nil {
				if m := ed.Selections().Main(); !m.Empty() && m.To()-m.From() < 80 {
					s.sel = ed.TextView().Text.Slice(m.From(), m.To()).String()
				}
			}
		})
		s.at = time.Since(t0)
		if ev := r.h.seen(EvLookups); len(ev) > nLook {
			s.lookups = fmt.Sprintf("%v", ev[len(ev)-1].Lookups)
		}
		if first || s.msg != last.msg || s.file != last.file || s.sel != last.sel || s.busy != last.busy || s.lookups != last.lookups {
			samples = append(samples, s)
			last, first = s, false
		}
		if landed < 0 && s.file != probeFile && s.file != "" {
			landed = s.at
		}
		if answered < 0 && !strings.HasPrefix(s.msg, "finding ") {
			answered = s.at
		}
		if answered >= 0 && (quick || !s.busy) && s.at > answered+50*time.Millisecond {
			if quick && landed >= 0 && s.at < landed+300*time.Millisecond {
				time.Sleep(time.Millisecond)
				continue
			}
			break
		}
		time.Sleep(time.Millisecond)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\n#%d %s — %s (busy at click: %v)\n", n, tg.label, note, busyAtClick)
	fmt.Fprintf(&b, "   landed in another file: %s; the finding line gone: %s\n", ms(landed), ms(answered))
	for _, s := range samples {
		fmt.Fprintf(&b, "   %8s  busy=%-5v file=%s sel=%q msg=%q", ms(s.at), s.busy, s.file, s.sel, s.msg)
		if s.lookups != "" {
			fmt.Fprintf(&b, " gopls=%s", s.lookups)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func ms(d time.Duration) string {
	if d < 0 {
		return "never"
	}
	return fmt.Sprintf("%d ms", d.Milliseconds())
}

var probePaintMu sync.Mutex

// probeFind paints the pane as the surface does and finds tg's token on
// its line (the line's Y from the line-number gutter's glyph).
func probeFind(r *rig, tg probeTarget) (port.Point, bool) {
	probePaintMu.Lock()
	defer probePaintMu.Unlock()
	var rh recHost
	cv := &recCanvas{}
	r.sf.on(func(c port.Client, _ port.Host) {
		c.Frame(&rh, port.FrameInfo{Now: time.Now(), Size: port.Point{X: 900, Y: 700}, Scale: 2}, cv, testShaper{W: 8})
	})
	// the line's Y: the gutter's line number, else the run holding this line's anchor text
	y, found := float32(0), false
	for _, g := range cv.glyphs {
		if g.text == strconv.Itoa(tg.line) && g.at.X < 80 {
			y, found = g.at.Y, true
			break
		}
	}
	// anchors: a run equal to a lone word, or holding a phrase (the first painted, top down)
	anchor := map[int]string{34: "PatchPodStatus", 51: "oldData", 59: "only put the uid", 66: "CreateTwoWayMergePatch", 68: "failed to CreateTwoWayMergePatch"}[tg.line]
	for _, g := range cv.glyphs {
		if found || anchor == "" {
			break
		}
		if strings.Contains(anchor, " ") && strings.Contains(g.text, anchor) || g.text == anchor {
			y, found = g.at.Y, true
		}
	}
	if !found {
		return port.Point{}, false
	}
	type occ struct{ x0 float32 }
	var occs []occ
	for _, g := range cv.glyphs {
		if g.at.Y < y-1 || g.at.Y > y+1 {
			continue
		}
		for i := 0; i+len(tg.token) <= len(g.text); i++ {
			if g.text[i:i+len(tg.token)] != tg.token {
				continue
			}
			if i > 0 && isWord(rune(g.text[i-1])) || i+len(tg.token) < len(g.text) && isWord(rune(g.text[i+len(tg.token)])) {
				continue
			}
			occs = append(occs, occ{g.at.X + float32(i)*8})
		}
	}
	sort.Slice(occs, func(i, j int) bool { return occs[i].x0 < occs[j].x0 })
	if tg.nth >= len(occs) {
		return port.Point{}, false
	}
	x0 := occs[tg.nth].x0
	return port.Point{X: x0 + float32(len(tg.token))*4, Y: y - 4}, true
}

func isWord(c rune) bool { return c == '_' || unicode.IsLetter(c) || unicode.IsDigit(c) }
