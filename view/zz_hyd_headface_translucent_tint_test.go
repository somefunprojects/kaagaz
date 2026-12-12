package view

import "testing"

// SMALL: Theme.ListStyle computes ItemBg as Over(WithAlpha(l.Tints.Heading, 0.5),
// l.Canvas). When a host supplies a translucent Tints.Heading (which Theme.Check
// supports by compositing over Canvas), WithAlpha discards the host's alpha and
// composites 50% of Heading's RGB over Canvas, making ItemBg stronger than FileBg
// and breaking contrast.
func TestZZHydHeadfaceTranslucentHeadingTint(t *testing.T) {
	for _, dark := range []bool{true, false} {
		def := DefaultTheme(dark)
		alpha := 0.09
		if !dark {
			alpha = 0.075
		}
		th := Theme{
			Light:  !dark,
			Canvas: def.Canvas,
			Text:   def.Text,
			Tints:  Tints{Heading: WithAlpha(def.Text, alpha)},
		}.Resolve()
		st := th.ListStyle()
		wantHalf := Over(WithAlpha(Over(th.Tints.Heading, th.Canvas), itemHeadSurface), th.Canvas)
		if st.ItemBg != wantHalf {
			t.Errorf("dark=%v: ListStyle.ItemBg=%08x (tertiary contrast %.2f:1), want %08x (half of composited Heading %08x over Canvas %08x)",
				dark, uint32(st.ItemBg), Contrast(th.Tertiary, st.ItemBg), uint32(wantHalf),
				uint32(Over(th.Tints.Heading, th.Canvas)), uint32(th.Canvas))
		}
	}
}
