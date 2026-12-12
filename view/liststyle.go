package view

import (
	"slices"

	"github.com/somefunprojects/kaagaz/port"
)

// Px is a length in logical pixels: a style token.
type Px float32

// ListStyle is the look of a List: every size, colour and font it paints
// with, by name (note 12, Revision R6). The structure code holds no
// literal of its own; the values are made of a Theme (Theme.ListStyle), so
// the pane is restyled by handing the list another theme (List.SetTheme).
// Nothing here decides what is shown.
type ListStyle struct {
	Bg, Rule port.Color

	// header rows: background by kind (0 paints none), height, and the
	// space above
	LaneBg, FileBg, ItemBg, NoticeBg, BannerBg port.Color
	LaneH, FileH, ItemH, NoticeH, BannerH      Px
	LaneGap, FileGap, ItemGap                  Px
	PadX, CellGap, MarkGap                     Px // MarkGap: right of a mark

	// text of header cells: UI fonts (a sans family), but for an item's
	// place: it names code, so it is set in the code face at the code's
	// size, the face of the lines under it (CodeFont)
	LaneFont, PathFont, PlaceFont, NoteFont, CountFont port.FontSpec
	CodeFont                                           port.FontSpec
	WordsFont                                          port.FontSpec // CellWords: the interface face at the code's size
	Text, Dim, Title, Added, Removed, BannerText       port.Color

	// reasons: a mark and words, never a pill (note 14 §7.2): an amber
	// dot and primary words for a suspicion, a small grey dot and the dim
	// words for a hint
	ReasonFont                port.FontSpec
	ReasonText, SuspicionText port.Color
	SuspicionDot, Fact        port.Color
	ReasonMark                Px // the room of a reason's mark
	// Reviewed: the words of a reviewed item's head, in the done grey
	// (R69; note 14 §3)
	Reviewed           port.Color
	ButtonFont         port.FontSpec
	ButtonBg           port.Color
	ButtonText         port.Color
	ButtonH            Px
	ButtonPadX         Px
	ButtonRadius       Px
	MarkR              Px // radius of the mark control
	FoldW              Px // the fold control's narrowest target (CellFold); the row's margin when wider
	MarkOpen, MarkDone port.Color
	MarkCheck          port.Color
	MarkChanged        port.Color
	MarkBlocked        port.Color

	// removed lines shown inline (row blocks)
	Blocks BlockStyle
}

// itemHeadSurface is where an item head's row sits between the canvas (0)
// and a file head's surface (1, Tints.Heading): its background is the file
// head's surface as painted (a translucent tint over the canvas) at that
// share over the canvas.
const itemHeadSurface = 0.5

// ListStyle is the list's tokens made of the theme's roles: every colour
// is a role, every face a step of the interface face, and every length a
// length of the theme (Space: note 14 §2 at the theme's density, scaled
// with the code face's size, as the rows of code between the headers are).
func (l Theme) ListStyle() ListStyle {
	l = l.Resolve()
	sp := l.Space
	return ListStyle{
		Bg: l.Canvas, Rule: l.Hairline,
		LaneBg: 0, FileBg: l.Tints.Heading, ItemBg: Over(WithAlpha(Over(l.Tints.Heading, l.Canvas), itemHeadSurface), l.Canvas), NoticeBg: 0, BannerBg: l.Tints.Notice,
		LaneH: Px(sp.LaneHead), FileH: Px(sp.ItemHead), ItemH: Px(sp.ItemHead), NoticeH: Px(sp.NoticeRow), BannerH: Px(sp.Banner),
		LaneGap: Px(sp.LaneGap), FileGap: Px(sp.ItemGap), ItemGap: Px(int(sp.Gap*2/3 + 0.5)), // above an item's band: a third under Gap (the owner's ask), whole px
		PadX: Px(sp.Side), CellGap: Px(sp.Gap), MarkGap: Px(sp.Unit),
		LaneFont: l.UI(StepHead, 600), PathFont: l.UI(StepUI, 600), PlaceFont: l.UI(StepUI, 400),
		NoteFont: l.UI(StepSmall, 400), CountFont: l.UI(StepSmall, 600), CodeFont: l.Code, WordsFont: func() port.FontSpec { f := l.UI(StepUI, 400); f.Size = l.Code.Size; return f }(),
		Text: l.Text, Dim: l.Secondary, Title: l.Text, Added: l.Added, Removed: l.Removed, BannerText: l.Text,
		ReasonFont: l.UI(StepSmall, 400), ReasonText: l.Secondary, SuspicionText: l.Text,
		SuspicionDot: l.NeedsYou, Fact: l.Tertiary,
		ReasonMark: Px(sp.Mark), Reviewed: l.Tertiary,
		ButtonFont: l.UI(StepSmall, 600), ButtonBg: l.You, ButtonText: l.Canvas,
		ButtonH: Px(sp.Button), ButtonPadX: Px(sp.ButtonPad), ButtonRadius: Px(sp.Radius),
		// done is grey, never green (note 14 §3: a done checkbox is filled tertiary)
		MarkR: Px(sp.Check / 2), FoldW: Px(sp.FoldTarget()), MarkOpen: l.Tertiary, MarkDone: l.Tertiary, MarkCheck: l.Canvas,
		MarkChanged: l.NeedsYou, MarkBlocked: l.Removed,
		Blocks: BlockStyle{Band: l.Tints.RemovedTint, Gutter: l.Tints.RemovedTint, Sign: l.Removed, Number: l.Tertiary},
	}
}

// headSize is the space above a header row of a kind, and its height.
func (st *ListStyle) headSize(k HeadKind) (gap, h Px) {
	switch k {
	case HeadLane:
		return st.LaneGap, st.LaneH
	case HeadFile:
		return st.FileGap, st.FileH
	case HeadItem:
		return st.ItemGap, st.ItemH
	case HeadBanner:
		return 0, st.BannerH
	}
	return 0, st.NoticeH
}

func (st *ListStyle) headBg(hd *HeadRow) port.Color {
	if hd.Kind == HeadItem && !namesCode(hd) {
		return st.Bg // a row of sentences: no band
	}
	switch hd.Kind {
	case HeadLane:
		return st.LaneBg
	case HeadFile:
		return st.FileBg
	case HeadItem:
		return st.ItemBg
	case HeadBanner:
		return st.BannerBg
	}
	return st.NoticeBg
}

// headBgOr is the colour behind a header row's cells.
func (st *ListStyle) headBgOr(hd *HeadRow) port.Color {
	if bg := st.headBg(hd); bg != 0 {
		return bg
	}
	return st.Bg
}

// namesCode is whether hd is an item head that names code (its place: a
// review item's, a ghost's), not one of sentences (a tour's stop): only
// those take the band and the code face's baseline.
func namesCode(hd *HeadRow) bool {
	return hd.Kind == HeadItem && slices.ContainsFunc(hd.Cells, func(c HeadCell) bool { return c.Role == CellPlace })
}

// rowFont is the face that sets a header row's baseline: every cell's
// words on a row sit on its line, whatever their own face.
func (st *ListStyle) rowFont(hd *HeadRow) port.FontSpec {
	switch hd.Kind {
	case HeadLane:
		return st.LaneFont
	case HeadFile:
		return st.PathFont
	case HeadItem:
		if namesCode(hd) {
			return st.CodeFont
		}
	}
	if slices.ContainsFunc(hd.Cells, func(c HeadCell) bool { return c.Role == CellWords }) {
		return st.WordsFont
	}
	return st.NoteFont
}

// cellFont is the font and colour of a text cell.
func (st *ListStyle) cellFont(k HeadKind, r CellRole) (port.FontSpec, port.Color) {
	switch r {
	case CellTitle:
		return st.LaneFont, st.Title
	case CellDir:
		return st.PlaceFont, st.Dim
	case CellPath:
		return st.PathFont, st.Title
	case CellPlace:
		if k == HeadItem {
			return st.CodeFont, st.Text
		}
		return st.PlaceFont, st.Text
	case CellAdded:
		return st.CountFont, st.Added
	case CellRemoved:
		return st.CountFont, st.Removed
	case CellDim:
		return st.NoteFont, st.Dim
	case CellWords:
		return st.WordsFont, st.Text
	}
	if k == HeadBanner {
		return st.NoteFont, st.BannerText
	}
	return st.NoteFont, st.Text
}
