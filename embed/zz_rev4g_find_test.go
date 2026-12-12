package embed

// Fourth review of G (R84): what the matrix found, and what is not on the list.

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// R84 4: "any edit or scroll since that frame ... refuses". The wheel moves
// the view, and a press lands before the next frame: it is aimed at what
// was painted there, so it is that line or nothing.
func TestZZRev4gWheelThenPressBeforeTheFrame(t *testing.T) {
	for _, s := range ev12CodeSurfaces {
		t.Run(string(s), func(t *testing.T) {
			root, head := ev12Repo(t, map[string]string{ev12Path: ev12Twenty(ev12Old)}, map[string]string{ev12Path: ev12Twenty(ev12Fresh)})
			p := ev12New(t, root, head, "", ev12Size(900, 300))
			p.into(s, ev12Path)
			at := p.r4Line(10, ev12Fresh)
			p.sf.on(func(c port.Client, h port.Host) { // no frame between
				c.Event(h, port.ScrollEvent{Pos: at, Delta: port.Point{Y: 40}})
				c.Event(h, port.PointerEvent{Kind: port.PointerPress, Pos: at, Clicks: 1})
				c.Event(h, port.PointerEvent{Kind: port.PointerRelease, Pos: at})
			})
			p.frame()
			p.commentKey()
			if !p.composing() {
				if p.note() == "" {
					t.Error("SILENT")
				}
				return
			}
			p.say(g84Words)
			p.send()
			p.quiet()
			for _, g := range p.deliveries() {
				for _, it := range g.Items {
					if it.Quote != ev12Fresh {
						t.Errorf("OTHER LINES: the press was on %q as painted, delivered %s:%v %q", ev12Fresh, it.Path, it.Lines, it.Quote)
					}
				}
			}
		})
	}
}
