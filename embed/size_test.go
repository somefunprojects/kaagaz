package embed

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// R78 3: the host's sizes rule, and the size keys stay the host's.

func (r *rig) sizes() (code, ui float32) {
	r.sf.on(func(port.Client, port.Host) {
		th := r.ed.cl.ws.Load().Theme()
		code, ui = th.Code.Size, th.UI(view.StepUI, 400).Size
	})
	return code, ui
}

func (r *rig) wantSizes(what string, code, ui float32) {
	r.t.Helper()
	waitFor(r.t, what, func() bool {
		c, u := r.sizes()
		return c == code && u == ui
	})
}

func TestTheHostsCodeSizeBringsTheRest(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t), Font: Font{Size: 18}})
	r.open("a.go", Lines{})
	r.wantSizes("Options.Font's size alone", 18, 18)
	l := view.DefaultTheme(true)
	l.Code.Size = 21
	r.ed.SetLook(l)
	r.wantSizes("a live look with the code size alone", 21, 21)
	r.ed.SetLook(view.Theme{Code: port.FontSpec{Size: 12}, Interface: port.FontSpec{Size: 16}})
	r.wantSizes("a look with both", 12, 16)
	r.ed.SetLook(view.Theme{})
	r.wantSizes("a look with neither", 18, 18)
}

func TestALookBeforeTheFirstOpen(t *testing.T) {
	l := view.Theme{Code: port.FontSpec{Size: 24}}
	r := newRig(t, Options{Root: localRoot(t), Look: &l})
	r.open("a.go", Lines{})
	r.wantSizes("Options.Look", 24, 24)
}

func TestTheSizeKeysStayTheHosts(t *testing.T) {
	for _, reserved := range []bool{false, true} {
		o := Options{Root: localRoot(t)}
		if reserved {
			kh := &keyHost{}
			kh.sc = []Shortcut{{Mods: primary(), Key: "="}, {Mods: primary(), Key: "-"}, {Mods: primary(), Key: "0"}}
			o.Shortcuts, o.HostKey = kh.sc, kh.hostKey
		}
		r := newRig(t, o)
		r.open("a.go", Lines{})
		text := r.text()
		for _, k := range []struct {
			code uint16
			r    rune
		}{{24, '='}, {27, '-'}, {29, '0'}} {
			kp := KeyPress{Code: k.code, Chars: string(k.r), Mods: primary()}
			if reserved {
				if hk := r.sf.opts.HostKey; hk == nil || !hk(kp) {
					t.Fatalf("cmd-%c did not reach the host", k.r)
				}
			}
			r.sf.event(port.Stroke{Key: port.KeyRune, Rune: k.r, Mods: port.ModCmd}) // and one let by
			r.wantSizes("after the key", 14, 14)
		}
		if r.text() != text {
			t.Fatal("a size key typed")
		}
	}
}
