package fyneembed

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"

	"github.com/somefunprojects/kaagaz/embed"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// ThemeFromFyne is the editor's look (view.Theme) read from a Fyne theme in
// variant v: each Fyne colour goes to the role that means the same thing.
//
//	Background        -> Canvas          Foreground   -> Text
//	InputBackground   -> Panel           PlaceHolder  -> Tertiary (Disabled if unset)
//	MenuBackground    -> Floating        Primary      -> You
//	Separator         -> Hairline        Success      -> Added
//	InputBorder       -> ControlBorder   Error        -> Removed
//	Selection, Hover  -> Tints           Warning      -> NeedsYou
//	SizeNameText      -> Interface size and Code size
//	Font(Monospace)   -> Code face, its bytes (CodeFont)
//
// Fonts and sizes come from the host like colours (R47(4)): the code face
// is Fyne's monospace font, handed over as bytes under the family
// "fyne: " and the resource's name; the interface face stays note 14's
// sans (Fyne's regular font is not passed: the interface keeps its
// weights). Secondary, Agent, LineNumber, the syntax colours and the
// density have no Fyne counterpart and keep note 14's defaults for the
// variant (Light is set for theme.VariantLight). Translucent Fyne colours
// are composited over the background, so every role is opaque. The result
// is not checked or adjusted: Editor.SetLook reports its contrast issues.
func ThemeFromFyne(t fyne.Theme, v fyne.ThemeVariant) (l view.Theme) {
	defer safego.Catch("fyneembed: ThemeFromFyne", func(what string, r any, stack []byte) {
		display.Logf("internal error in %s: %v\n%s", what, r, display.Lines(stack))
		l = view.Theme{Light: v == theme.VariantLight}
	})
	l, pe := themeFromFyne(t, v)
	if pe != nil {
		display.Logf("%v\n%s", pe, display.Lines(pe.Stack))
	}
	return l
}

// themeFromFyne is ThemeFromFyne with the host's panic handed back: the
// theme's methods are the host's code, called through the host-call
// wrapper (R100). A theme that panics gives note 14's look for the
// variant, and pe.
func themeFromFyne(t fyne.Theme, v fyne.ThemeVariant) (l view.Theme, pe *embed.PanicError) {
	safego.Host("fyneembed: the app's theme", func(what string, r any, stack []byte) {
		pe = &embed.PanicError{What: what, Value: r, Stack: stack, Host: true}
		l = view.Theme{Light: v == theme.VariantLight}
	}, func() {
		c := func(n fyne.ThemeColorName) port.Color { return portColor(t.Color(n, v)) }
		l = view.Theme{Light: v == theme.VariantLight}
		canvas := c(theme.ColorNameBackground)
		if canvas != 0 {
			canvas |= 0xff // the canvas is what everything else lies on
		}
		l.Canvas = canvas
		over := func(n fyne.ThemeColorName) port.Color {
			col := c(n)
			if col == 0 || canvas == 0 {
				return col
			}
			return view.Over(col, canvas)
		}
		l.Panel = over(theme.ColorNameInputBackground)
		l.Floating = over(theme.ColorNameMenuBackground)
		l.Hairline = over(theme.ColorNameSeparator)
		l.ControlBorder = over(theme.ColorNameInputBorder)
		l.Text = over(theme.ColorNameForeground)
		l.Tertiary = over(theme.ColorNamePlaceHolder)
		if l.Tertiary == 0 {
			l.Tertiary = over(theme.ColorNameDisabled)
		}
		l.You = over(theme.ColorNamePrimary)
		l.NeedsYou = over(theme.ColorNameWarning)
		l.Added = over(theme.ColorNameSuccess)
		l.Removed = over(theme.ColorNameError)
		l.Tints.Selection = over(theme.ColorNameSelection)
		l.Tints.Hover = over(theme.ColorNameHover)
		if s := t.Size(theme.SizeNameText); s > 0 {
			l.Interface.Size, l.Code.Size = s, s
		}
		if r := t.Font(fyne.TextStyle{Monospace: true}); r != nil {
			if b := r.Content(); len(b) > 0 {
				l.Code.Family, l.CodeFont = "fyne: "+r.Name(), string(b)
			}
		}
	})
	return l, pe
}

// portColor is c as 0xRRGGBBAA, not premultiplied; nil is 0 (unset). So is
// a colour that cannot be read: a typed nil (a nil *color.NRGBA in the
// interface) or a host's colour type whose RGBA panics. The theme is the
// host's code, run on Fyne's main thread: it never takes the host down.
func portColor(c color.Color) (pc port.Color) {
	if c == nil {
		return 0
	}
	err := safego.Call("fyneembed: reading a theme colour", func() error {
		if n, ok := color.NRGBAModel.Convert(c).(color.NRGBA); ok {
			pc = port.Color(n.R)<<24 | port.Color(n.G)<<16 | port.Color(n.B)<<8 | port.Color(n.A)
		}
		return nil
	})
	if err != nil {
		return 0
	}
	return pc
}

// currentLook is the look of the app's current theme and variant.
func currentLook() view.Theme {
	l, _ := currentLookChecked()
	return l
}

// currentLookChecked is currentLook and the host's panic, if its theme
// panicked (the look is then note 14's).
func currentLookChecked() (view.Theme, *embed.PanicError) {
	s := fyne.CurrentApp().Settings()
	return themeFromFyne(s.Theme(), s.ThemeVariant())
}
