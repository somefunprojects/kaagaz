//go:build darwin || cgo

package main

import (
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/somefunprojects/kaagaz/backend/giosurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// sample is one frame's cost. total is keystroke (or other input) to
// finished paint list: event handling plus the whole Frame call.
type sample struct{ view, backend, total, gpu time.Duration }

type series []sample

func (s series) stat(f func(sample) time.Duration) (median, worst time.Duration) {
	v := make([]time.Duration, len(s))
	for i, x := range s {
		v[i] = f(x)
	}
	slices.Sort(v)
	return v[len(v)/2], v[len(v)-1]
}

func us(d time.Duration) string { return fmt.Sprintf("%.3f", float64(d.Nanoseconds())/1e6) }

func (s series) row(name string) string {
	vm, vw := s.stat(func(x sample) time.Duration { return x.view })
	bm, bw := s.stat(func(x sample) time.Duration { return x.backend })
	tm, tw := s.stat(func(x sample) time.Duration { return x.total })
	gm, gw := s.stat(func(x sample) time.Duration { return x.gpu })
	return fmt.Sprintf("  %-24s %7s %7s   %7s %7s   %7s %7s   %7s %7s", name,
		us(vm), us(vw), us(bm), us(bw), us(tm), us(tw), us(gm), us(gw))
}

func syntheticDoc(lines int) string {
	var sb strings.Builder
	for i := range lines {
		fmt.Fprintf(&sb, "\tif err := s.client.Event(ctx, %d); err != nil { return fmt.Errorf(\"line %%d\", %d) } // note\n", i, i)
	}
	return sb.String()
}

// benchDoc measures the four interactions on one document.
func benchDoc(name, text string, font port.FontSpec, sys bool) error {
	ed := view.NewEditor(view.NewDocument(text, buffer.Options{}), font)
	o, err := giosurface.NewOffscreen(ed, giosurface.OffscreenOptions{Width: shotW, Height: shotH, Scale: shotScale, SystemFonts: sys})
	if err != nil {
		return err
	}
	defer o.Release()
	lineH := float32(int(font.Size*1.5 + 0.5))
	nLines := ed.Lines()
	frame := func() (sample, error) {
		ft := o.Frame(time.Now())
		_, gpu, err := o.Render()
		return sample{view: ft.View(), backend: ft.Backend, total: ft.Events + ft.Build, gpu: gpu}, err
	}
	run := func(n int, input func(i int)) (series, error) {
		var s series
		for i := range n {
			if input != nil {
				input(i)
			}
			x, err := frame()
			if err != nil {
				return nil, err
			}
			s = append(s, x)
		}
		return s, nil
	}
	if _, err := run(3, nil); err != nil { // first frames: font loading, atlas
		return err
	}
	// put the caret mid-document, mid-line, so typing happens in view
	mid := float32(ed.Lines()/2) * lineH
	o.Send(port.ScrollEvent{Delta: port.Point{Y: mid}})
	o.Send(port.PointerEvent{Kind: port.PointerPress, Pos: port.Point{X: 300, Y: 400}, Clicks: 1},
		port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: 300, Y: 400}})
	if _, err := run(3, nil); err != nil {
		return err
	}

	idle, err := run(300, nil)
	if err != nil {
		return err
	}
	typing, err := run(300, func(i int) {
		if i%8 < 4 { // four characters in, four out: the line does not grow
			o.Type(string(rune('a' + i%26)))
		} else {
			o.Send(port.KeyEvent{Key: port.KeyBackspace})
		}
	})
	if err != nil {
		return err
	}
	dir := float32(1)
	page := shotH - 24 - 2*lineH
	scroll, err := run(300, func(i int) {
		y := ed.ScrollY() + float64(dir*page)
		if y < 0 || y > float64(ed.Lines()-40)*float64(lineH) {
			dir = -dir
		}
		o.Send(port.ScrollEvent{Delta: port.Point{Y: dir * page}})
	})
	if err != nil {
		return err
	}
	o.Send(port.ScrollEvent{Delta: port.Point{Y: -1e9}}, port.ScrollEvent{Delta: port.Point{Y: mid}})
	if _, err := run(2, nil); err != nil {
		return err
	}
	agent, err := run(100, func(int) { o.Send(port.KeyEvent{Key: port.KeyF2}) })
	if err != nil {
		return err
	}

	// Selecting. Each case is measured for a selection inside one line and
	// for one spanning selLines lines (its far end thousands of lines off
	// screen), by shift-arrow and by dragging: one input event, one frame.
	selLines := min(5000, nLines-60)
	click := func(p port.Point, m port.Mods) {
		o.Send(port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1, Mods: m}, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
	}
	home := func() {
		o.Send(port.ScrollEvent{Delta: port.Point{Y: -1e9}}, port.ScrollEvent{Delta: port.Point{Y: mid}})
		click(port.Point{X: 300, Y: 400}, 0)
	}
	far := func() { // extend the selection to selLines further down, leaving the view there
		o.Send(port.ScrollEvent{Delta: port.Point{Y: float32(selLines) * lineH}})
		click(port.Point{X: 420, Y: 400}, port.ModShift)
	}
	shiftArrows := func(i int) {
		k := port.KeyRight
		if i%16 >= 8 {
			k = port.KeyLeft
		}
		if i%4 == 3 { // every fourth step a line, so vertical extension is in the mix
			k = port.KeyDown
			if i%16 >= 8 {
				k = port.KeyUp
			}
		}
		o.Send(port.KeyEvent{Key: k, Mods: port.ModShift})
	}
	home()
	o.Send(port.KeyEvent{Key: port.KeyRight, Mods: port.ModShift})
	shift1, err := run(300, func(i int) {
		k := port.KeyRight
		if i%16 >= 8 {
			k = port.KeyLeft
		}
		o.Send(port.KeyEvent{Key: k, Mods: port.ModShift})
	})
	if err != nil {
		return err
	}
	home()
	far()
	shiftN, err := run(300, shiftArrows)
	if err != nil {
		return err
	}
	dragPath := func(i int) port.Point { // a hand moving over a few lines and columns
		t := float64(i) * 0.21
		return port.Point{X: 420 + 220*float32(math.Sin(t)), Y: 400 + 150*float32(math.Sin(t*0.37))}
	}
	home()
	o.Send(port.PointerEvent{Kind: port.PointerPress, Pos: port.Point{X: 300, Y: 400}, Clicks: 1})
	drag1, err := run(300, func(i int) {
		o.Send(port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: 300 + float32(i%60)*6, Y: 400}})
	})
	if err != nil {
		return err
	}
	o.Send(port.PointerEvent{Kind: port.PointerRelease})
	home()
	o.Send(port.PointerEvent{Kind: port.PointerPress, Pos: port.Point{X: 300, Y: 400}, Clicks: 1})
	o.Send(port.ScrollEvent{Delta: port.Point{Y: float32(selLines) * lineH}})
	dragN, err := run(300, func(i int) { o.Send(port.PointerEvent{Kind: port.PointerDrag, Pos: dragPath(i)}) })
	if err != nil {
		return err
	}
	o.Send(port.PointerEvent{Kind: port.PointerRelease})
	// several pointer events between two frames, as a fast hand or a slow
	// frame produces: the frame still paints once
	burst, err := run(300, func(i int) {
		if i == 0 {
			o.Send(port.PointerEvent{Kind: port.PointerPress, Pos: port.Point{X: 300, Y: 400}, Clicks: 1})
		}
		for j := range 8 {
			o.Send(port.PointerEvent{Kind: port.PointerDrag, Pos: dragPath(i*8 + j)})
		}
	})
	if err != nil {
		return err
	}
	o.Send(port.PointerEvent{Kind: port.PointerRelease})

	fmt.Printf("%s (%d lines), ms per frame at %dx%d @%dx\n", name, nLines, shotW, shotH, shotScale)
	fmt.Printf("  %-24s %15s   %15s   %15s   %15s\n", "", "view", "backend", "input->list", "gpu submit")
	fmt.Printf("  %-24s %7s %7s   %7s %7s   %7s %7s   %7s %7s\n", "", "median", "worst", "median", "worst", "median", "worst", "median", "worst")
	fmt.Println(idle.row("idle frame"))
	fmt.Println(typing.row("keystroke"))
	fmt.Println(scroll.row("page scroll"))
	fmt.Println(agent.row("F2 insert"))
	fmt.Println(shift1.row("shift-arrow, 1 line"))
	fmt.Println(shiftN.row(fmt.Sprintf("shift-arrow, %d lines", selLines)))
	fmt.Println(drag1.row("drag, 1 line"))
	fmt.Println(dragN.row(fmt.Sprintf("drag, %d lines", selLines)))
	fmt.Println(burst.row("8 drags per frame"))
	return nil
}

func runBench(path, text string, font port.FontSpec, sys bool) error {
	if err := benchDoc(filepath.Base(path), text, font, sys); err != nil {
		return err
	}
	return benchDoc("synthetic", syntheticDoc(200_000), font, sys)
}
