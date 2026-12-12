package fyneembed

import (
	"reflect"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"
)

// Fyne draws dialogs, pop-ups and menus (its overlays) in its GL canvas,
// which lies under every native view: one drawn over the editor would be
// invisible, and a modal one would not stop the editor taking input. The
// pane looks at the canvas's overlay stack at every sync and hides its view
// while a modal overlay is up, or while a non-modal one draws over the
// view. Nothing for the host to do (see README).
//
// Fyne has no public way to ask what an overlay covers, so this reads it:
// a widget.PopUp and a widget.PopUpMenu sit in an overlay container with an
// exported Content (what is drawn) and Background (set only for a modal
// pop-up: the shade over the whole window). An overlay of any other shape
// counts as covering everything, so a change in Fyne makes the editor hide
// more often, never draw over a dialog.

// overlayCovers lists what the canvas's overlays draw.
func overlayCovers(c fyne.Canvas, d fyne.Driver) []cover {
	var out []cover
	for _, o := range c.Overlays().List() {
		if o == nil || !o.Visible() {
			continue
		}
		out = append(out, coverOf(o, d))
	}
	return out
}

// modal: o is a modal overlay, or one of a shape the pane does not know.
func modal(o fyne.CanvasObject) bool {
	_, bg, ok := overlayParts(o)
	return !ok || bg != nil
}

func coverOf(o fyne.CanvasObject, d fyne.Driver) cover {
	if modal(o) {
		return cover{modal: true}
	}
	content, _, _ := overlayParts(o)
	c := cover{r: []rect{absRect(content, d)}}
	switch m := content.(type) {
	case *widget.PopUpMenu:
		c.r = appendSubmenus(c.r, m.Menu, d)
	case *widget.Menu:
		c.r = appendSubmenus(c.r, m, d)
	}
	return c
}

// dismissOverlays does what Fyne does on a click outside the top overlay
// (it taps the overlay's container, whose Tapped dismisses it), from the
// top down, for every non-modal overlay: the click went into the editor's
// view, which Fyne does not see. A modal one stays (the view is hidden
// under it), and stops the walk.
func dismissOverlays(c fyne.Canvas) {
	ov := c.Overlays()
	for range len(ov.List()) {
		top := ov.Top()
		if top == nil || modal(top) {
			return
		}
		t, ok := top.(fyne.Tappable)
		if !ok {
			return
		}
		t.Tapped(&fyne.PointEvent{})
		if ov.Top() == top { // it would not go: leave it
			return
		}
	}
}

// overlayParts reads an overlay container's Content and Background fields.
func overlayParts(o fyne.CanvasObject) (content, background fyne.CanvasObject, ok bool) {
	v := reflect.ValueOf(o)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return nil, nil, false
	}
	field := func(name string) (fyne.CanvasObject, bool) {
		f := v.Elem().FieldByName(name)
		if !f.IsValid() || !f.CanInterface() || f.Kind() != reflect.Interface {
			return nil, false
		}
		if f.IsNil() {
			return nil, true
		}
		co, isObj := f.Interface().(fyne.CanvasObject)
		return co, isObj
	}
	content, okc := field("Content")
	background, okb := field("Background")
	if !okc || !okb || content == nil {
		return nil, nil, false
	}
	return content, background, true
}

// appendSubmenus adds the open submenus of m, which draw outside its rect.
func appendSubmenus(rs []rect, m *widget.Menu, d fyne.Driver) []rect {
	if m == nil {
		return rs
	}
	type parent interface{ Child() *widget.Menu }
	for _, it := range m.Items {
		p, ok := it.(parent)
		if !ok {
			continue
		}
		if ch := p.Child(); ch != nil && ch.Visible() {
			rs = append(rs, absRect(ch, d))
			rs = appendSubmenus(rs, ch, d)
		}
	}
	return rs
}

func absRect(o fyne.CanvasObject, d fyne.Driver) rect {
	return rectOf(d.AbsolutePositionForObject(o), o.Size())
}

// scrollClip is the part of the canvas that can show target: the canvas cut
// by every scroll container above it, wherever it sits in the chain.
//
// Fyne has no public way up the tree or into a widget's renderer, so the
// path is found going down: through the standard containers (Container,
// Split, Scroll, AppTabs, DocTabs) and, for any other object (a widget
// such as container.ThemeOverride or widget.Card, or a host's own), through
// its exported fields that hold canvas objects. Each scroll's viewport is
// read where Fyne places it (AbsolutePositionForObject), so offsets inside
// widgets do not matter. If the path is still lost inside a widget whose
// children cannot be seen, the clip is the one of the deepest object seen
// that contains target on the canvas: the scrolls above that object count.
func scrollClip(root, target fyne.CanvasObject, canvas rect, d fyne.Driver) rect {
	tpos := d.AbsolutePositionForObject(target)
	tarea := rectOf(tpos, target.Size())
	contains := func(o fyne.CanvasObject) bool {
		s := o.Size()
		if s.Width < tarea.W || s.Height < tarea.H {
			return false
		}
		r := rectOf(d.AbsolutePositionForObject(o), s)
		return tpos.X >= r.X && tpos.Y >= r.Y && tpos.X+tarea.W <= r.X+r.W && tpos.Y+tarea.H <= r.Y+r.H
	}
	best, bestDepth := canvas, -1
	seen := map[fyne.CanvasObject]bool{}
	var walk func(o fyne.CanvasObject, cl rect, depth int) bool
	walk = func(o fyne.CanvasObject, cl rect, depth int) bool {
		if o == nil || !o.Visible() || seen[o] {
			return false
		}
		seen[o] = true
		if o == target {
			best = cl
			return true
		}
		if sc, ok := o.(*container.Scroll); ok {
			cl = cl.intersect(absRect(sc, d))
		}
		kids := children(o)
		for _, k := range kids {
			if walk(k, cl, depth+1) {
				return true
			}
		}
		// A widget whose renderer may hold target out of sight: if
		// target lies in it, the scrolls on the way here clip it.
		if _, isWidget := o.(fyne.Widget); isWidget && depth > bestDepth && contains(o) {
			best, bestDepth = cl, depth
		}
		return false
	}
	walk(root, canvas, 0)
	return best
}

// children are the objects o shows that scrollClip can see.
func children(o fyne.CanvasObject) []fyne.CanvasObject {
	switch c := o.(type) {
	case *fyne.Container:
		return c.Objects
	case *container.Split:
		return []fyne.CanvasObject{c.Leading, c.Trailing}
	case *container.Scroll:
		return []fyne.CanvasObject{c.Content}
	case *container.AppTabs:
		if t := c.Selected(); t != nil {
			return []fyne.CanvasObject{t.Content}
		}
		return nil
	case *container.DocTabs:
		if t := c.Selected(); t != nil {
			return []fyne.CanvasObject{t.Content}
		}
		return nil
	}
	return exportedObjects(o)
}

var canvasObjectType = reflect.TypeFor[fyne.CanvasObject]()

// exportedObjects lists the canvas objects held in o's exported fields
// (Content, Objects, ...): how a widget shows what it was given.
func exportedObjects(o fyne.CanvasObject) []fyne.CanvasObject {
	v := reflect.ValueOf(o)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return nil
	}
	v = v.Elem()
	var out []fyne.CanvasObject
	add := func(f reflect.Value) {
		if (f.Kind() == reflect.Interface || f.Kind() == reflect.Pointer) && f.IsNil() {
			return
		}
		if co, ok := f.Interface().(fyne.CanvasObject); ok && co != nil {
			out = append(out, co)
		}
	}
	t := v.Type()
	for i := range t.NumField() {
		sf := t.Field(i)
		if !sf.IsExported() || sf.Anonymous {
			continue
		}
		f := v.Field(i)
		switch {
		case f.Kind() == reflect.Interface && sf.Type.Implements(canvasObjectType) || f.Kind() == reflect.Pointer && sf.Type.Implements(canvasObjectType):
			add(f)
		case f.Kind() == reflect.Slice && (f.Type().Elem().Kind() == reflect.Interface || f.Type().Elem().Kind() == reflect.Pointer) && f.Type().Elem().Implements(canvasObjectType):
			for j := range f.Len() {
				add(f.Index(j))
			}
		}
	}
	return out
}
