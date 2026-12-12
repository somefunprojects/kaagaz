package ui

import (
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// ColorNames names the colours a workspace in theme t paints with, by what
// they carry, for surfaces that cannot show colour (backend/textsurface
// writes them into the legend of a text frame). t is resolved here; pass
// Workspace.Theme() for a running workspace. Several roles can share one
// colour in a theme: the first name in the order below wins, which is the
// role a reader of a frame most needs (You is the caret, the focus
// underline and the bar of a sent comment: "accent"). A test hook: the
// window never reads it.
func ColorNames(t view.Theme) map[port.Color]string {
	t = t.Resolve()
	m := map[port.Color]string{}
	add := func(c port.Color, name string) {
		if _, ok := m[c]; !ok {
			m[c] = name
		}
	}
	// plain backgrounds first: a frame's legend leaves them out
	add(t.Canvas, "bg")
	add(t.Panel, "chrome")
	add(t.Floating, "box")
	add(t.Tints.SelectedRow, "curline")
	add(t.Tints.Selection, "sel")
	add(t.You, "accent")
	add(t.NeedsYou, "warn")
	add(t.Added, "ok")
	add(t.Removed, "bad")
	add(t.Tertiary, "dim")
	add(t.Hairline, "line")
	add(t.Tints.Draft, "draft")
	add(t.Tints.Sent, "sent")
	add(t.Tints.Done, "done")
	add(t.Tints.Composing, "pending")
	add(t.Tints.DraftQuiet, "draft-quiet")
	add(t.Tints.SentQuiet, "sent-quiet")
	add(t.Tints.DoneQuiet, "done-quiet")
	add(t.Tints.AddedTint, "add")
	add(t.Tints.RemovedTint, "del")
	add(t.Tints.Heading, "title")
	add(t.ListStyle().ItemBg, "item") // an item head's band: title halfway over bg
	add(t.Tints.Lane, "lane")
	add(t.Tints.RemovedEmphasis, "banner")
	add(t.Tints.Notice, "notice")
	add(t.Tints.Pill, "pill")
	add(t.IndentGuide, "guide")
	add(t.TabMark, "tab")
	// unnamed till the controls named themselves (note 14 step 2)
	add(t.Agent, "agent")
	add(t.ControlBorder, "border")
	add(t.Secondary, "text2")
	add(t.Tints.Focus, "focus")
	add(t.Tints.ThumbActive, "thumb-active")
	// set apart: unset, each is a colour named above, so nothing is added
	// (FindTick has no name, as FindCurrent has none)
	add(t.CaretColor(), "caret")
	add(t.ListRowColor(), "list-row")
	add(t.ThumbColor(), "thumb")
	return m
}
