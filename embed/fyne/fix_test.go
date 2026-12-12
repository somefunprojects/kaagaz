package fyneembed

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"
)

// opaque is a host widget that shows its child through an unexported field.
type opaque struct {
	widget.BaseWidget
	child fyne.CanvasObject
}

func newOpaque(c fyne.CanvasObject) *opaque {
	o := &opaque{child: c}
	o.ExtendBaseWidget(o)
	return o
}

func (o *opaque) CreateRenderer() fyne.WidgetRenderer { return widget.NewSimpleRenderer(o.child) }

// The clip follows scrolls through a widget's exported Content, and above
// a widget whose children cannot be seen.
func TestScrollClipThroughWidgets(t *testing.T) {
	for name, wrap := range map[string]func(fyne.CanvasObject) fyne.CanvasObject{
		"card":   func(p fyne.CanvasObject) fyne.CanvasObject { return widget.NewCard("t", "", p) },
		"opaque": func(p fyne.CanvasObject) fyne.CanvasObject { return newOpaque(p) },
	} {
		var sc *container.Scroll
		r := newRig(t, func(p *Pane) fyne.CanvasObject {
			p.opts.MinSize = fyne.NewSize(200, 1000)
			sc = container.NewVScroll(wrap(p))
			return container.NewBorder(nil, widget.NewLabel("status bar"), nil, nil, sc)
		})
		pos := fyne.CurrentApp().Driver().AbsolutePositionForObject(sc)
		bottom := (pos.Y + sc.Size().Height) * 2
		if r.ed.hidden || r.ed.frame[1]+r.ed.frame[3] > bottom+0.5 || r.ed.frame[3] <= 0 {
			t.Errorf("%s: frame %v hidden %v: spills below the scroll (bottom %v)", name, r.ed.frame, r.ed.hidden, bottom)
		}
	}
}
