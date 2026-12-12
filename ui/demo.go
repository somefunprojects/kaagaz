package ui

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/demoagent"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// SelectedText is the text of the file pane's main selection.
func (w *Workspace) SelectedText() string {
	tv := w.cur.ed.TextView()
	r := tv.Selections.Main()
	return tv.Text.Slice(r.From(), r.To()).String()
}

// ShowReviewItem scrolls the review pane to item i (in ReviewItems order)
// at the next frame and puts the focus in its first text.
func (w *Workspace) ShowReviewItem(h port.Host, i int) error {
	l, head, text, ok := w.reviewItemRows(i)
	if !ok {
		return fmt.Errorf("review item %d is not shown (%d items)", i, len(w.ReviewItems()))
	}
	l.ScrollToItem(head)
	if text != 0 {
		l.FocusItem(h, text)
	}
	return nil
}

// ReviewMarkPoint is where the last frame painted the mark control of item
// i (in ReviewItems order), in window coordinates.
func (w *Workspace) ReviewMarkPoint(i int) (port.Point, bool) {
	l, head, _, ok := w.reviewItemRows(i)
	if !ok {
		return port.Point{}, false
	}
	p, ok := l.ActionPoint(head, reviewcomp.ActMark)
	r := w.bodyOf(w.listSide())
	return port.Point{X: r.Min.X + p.X, Y: r.Min.Y + p.Y}, ok
}

// reviewItemRows is the head row and the first text row (0: none) of item
// i (in ReviewItems order) in the code view.
func (w *Workspace) reviewItemRows(i int) (l *view.List, head, text view.ItemID, ok bool) {
	l, snap := w.reviewCode(), w.ReviewComposite()
	if l == nil || snap == nil || w.rv.shown == nil || i < 0 || i >= len(w.rv.shown.Items) {
		return nil, 0, 0, false
	}
	c := w.rv.shown.Items[i].Content
	head, ok = snap.Head(c)
	if ts := snap.Texts(c); len(ts) > 0 {
		text = ts[0]
	}
	return l, head, text, ok
}

// focusedItem is the index (in ReviewItems order) of the item that holds
// the code view's focus, or -1.
func (w *Workspace) focusedItem() int {
	l, snap := w.reviewCode(), w.ReviewComposite()
	if l == nil || snap == nil || w.rv.shown == nil {
		return -1
	}
	id, _ := l.Focused()
	it := snap.ItemOf(id)
	for i := range w.rv.shown.Items {
		if it != nil && w.rv.shown.Items[i].Content == it.Content {
			return i
		}
	}
	return -1
}

// commentsBy returns the comments whose body is body.
func (w *Workspace) commentsBy(body string) []comments.View {
	var out []comments.View
	for _, v := range w.cfg.Book.List("") {
		if v.Body == body {
			out = append(out, v)
		}
	}
	return out
}

func want(ok bool, format string, args ...any) error {
	if ok {
		return nil
	}
	return fmt.Errorf(format, args...)
}

func all(errs ...error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

func itemIndex(w *Workspace, path string, state string) int {
	for i, it := range w.ReviewItems() {
		if it.Path == path && (state == "" || it.State == state) {
			return i
		}
	}
	return -1
}

// DemoScript is the whole loop as a script on the sample file of a scratch
// workspace: edit, comment twice, send, the agent writes while unsaved text
// is in the buffer, review with marks, a jump to a comment, the agent edits
// again and marks lapse, a question, a draft left behind. agent is the
// stand-in agent, driven by the script (LoopOptions.ManualAgent).
func DemoScript(l *Loop) []Step {
	const (
		c1    = "rename w to width"
		c2    = "say which unit the distance is in"
		c3    = "why around the origin?"
		c4    = "keep me as a draft"
		tmp   = "this one gets removed"
		typed = "// Edited by hand.\n"
		loose = "// unsaved line, typed while the agent works\n"
		area  = "\tw := r.Dx()\n\th := r.Dy()\n\treturn w * h"
	)
	idle := func(w *Workspace) bool { return !w.Busy() }
	disk := func(w *Workspace, name string) string {
		// the demo's own check of what the disk holds, between its steps: a
		// script's look, not the host's (the guard's one named exception)
		var data []byte
		diskguard.Allow(func() { data, _ = diskguard.ReadFile(filepath.Join(w.cfg.Root, filepath.FromSlash(name))) })
		return string(data)
	}
	comment := func(d *Driver, body string) {
		d.Chord('K', 0)
		d.Type(body)
	}
	var marked int
	var gutterMark comments.ID
	var codeEdited reviewdoc.ContentID
	steps := []Step{
		{Name: "open", Until: func(w *Workspace) bool { return !w.Busy() && w.rv.sess != nil }, Shot: true,
			Do: func(d *Driver) error {
				var err error
				d.W.openThen(d.H, Sample, func(_ port.Host, t *tab, e error) {
					if err = e; e == nil {
						d.W.show(t)
					}
				})
				return err // a read error lands later: Check sees the sample is not open
			},
			Check: func(w *Workspace) error {
				return all(
					want(strings.Contains(w.Text(), "package geometry"), "the sample is not open"),
					want(w.Focus() == "file", "focus is %s", w.Focus()),
					want(len(w.Hints()) > 0 && strings.HasPrefix(w.Hints()[0], "cmd-K"), "hints: %v", w.Hints()))
			}},
		{Name: "edit", Shot: true,
			Do: func(d *Driver) error {
				if err := d.GoTo("// Point is"); err != nil {
					return err
				}
				d.Type(typed)
				return nil
			},
			Check: func(w *Workspace) error {
				return all(
					want(strings.Contains(w.Text(), typed+"// Point is"), "typed text is not where it was typed"),
					want(w.Document().Modified(), "the document is not modified after typing"))
			}},
		{Name: "save", Until: func(w *Workspace) bool { return !w.Document().Modified() && !w.Busy() && len(w.ReviewItems()) == 1 },
			Do: func(d *Driver) error { d.Chord('S', 0); return nil },
			Check: func(w *Workspace) error {
				it := w.ReviewItems()
				return all(
					want(strings.Contains(disk(w, Sample), typed), "the save did not reach the file"),
					want(it[0].Path == Sample && it[0].State == "unreviewed", "review item: %+v", it[0]),
					want(strings.Contains(w.ReviewText(), "+// Edited by hand."), "the review does not show the new line:\n%s", w.ReviewText()))
			}},
		{Name: "comment-box", Shot: true,
			Do: func(d *Driver) error {
				if err := d.Select(area); err != nil {
					return err
				}
				comment(d, c1)
				return nil
			},
			Check: func(w *Workspace) error {
				return all(
					want(w.Composing() && w.Focus() == "comment", "the comment box is not open"),
					want(w.comp.ed.Text() == c1, "comment box holds %q", w.comp.ed.Text()),
					want(w.comp.sel.Quote == area, "the box is on %q", w.comp.sel.Quote),
					want(strings.HasPrefix(w.Hints()[0], "enter"), "hints: %v", w.Hints()))
			}},
		{Name: "comment-added",
			Do: func(d *Driver) error { d.Key(port.KeyEnter, 0); return nil },
			Check: func(w *Workspace) error {
				s := w.Summary()
				rs := w.CommentRanges()
				return all(
					want(!w.Composing() && w.Focus() == "file", "the box did not close"),
					want(s.Drafts == 1, "drafts: %d", s.Drafts),
					want(len(rs) == 1 && w.Text()[rs[0][0]:rs[0][1]] == area, "marked ranges: %v", rs))
			}},
		// Changed (R84 round 7: the key acts on what was painted): a frame
		// after each jump, before its comment key, as a person's speed allows.
		{Name: "second-line", Do: func(d *Driver) error { return d.GoTo("func Dist") }},
		{Name: "third-line",
			Do: func(d *Driver) error {
				comment(d, c2) // no selection: the line
				d.Key(port.KeyEnter, 0)
				return d.GoTo("// Empty reports")
			}},
		{Name: "second-comment",
			Do: func(d *Driver) error {
				comment(d, tmp)
				d.Key(port.KeyEnter, 0)
				return nil
			},
			Check: func(w *Workspace) error {
				return all(
					want(w.Summary().Drafts == 3, "drafts: %d", w.Summary().Drafts),
					want(len(w.CommentRanges()) == 3, "marked ranges: %v", w.CommentRanges()))
			}},
		{Name: "tray", Shot: true, // the frame before painted the tray: its rows can be clicked now
			Check: func(w *Workspace) error {
				ids, _, _ := w.TrayRows()
				return want(len(ids) == 3, "the tray lists %d comments", len(ids))
			}},
		{Name: "tray-remove",
			Do: func(d *Driver) error {
				ids, _, remove := d.W.TrayRows()
				for i, id := range ids {
					if v, _ := d.W.cfg.Book.Get(id); v.Body == tmp {
						d.Click(remove[i], 1)
						return nil
					}
				}
				return fmt.Errorf("the comment to remove is not in the tray")
			},
			Check: func(w *Workspace) error {
				return want(w.Summary().Drafts == 2 && len(w.commentsBy(tmp)) == 0, "after removing: %+v", w.Summary())
			}},
		{Name: "sent", Shot: true,
			Do: func(d *Driver) error { d.Press("ctrl-alt-enter"); return nil },
			Until: func(w *Workspace) bool {
				v := w.commentsBy(c1)
				return len(v) == 1 && v[0].State == comments.Sent && v[0].Delivery == comments.Delivered
			},
			Check: func(w *Workspace) error {
				s := w.Summary()
				id := w.commentsBy(c2)[0].ID
				line, _ := w.AgentLine()
				return all(
					want(s.Sent == 2 && s.Drafts == 0 && s.Batches == 1, "after send: %+v", s),
					want(strings.HasPrefix(w.DeliveryOf(id), "sent"), "delivery shown as %q", w.DeliveryOf(id)),
					want(strings.Contains(line, "working"), "agent line %q", line))
			}},
		{Name: "typing-while-agent-works",
			Do: func(d *Driver) error {
				d.Key(port.KeyDown, port.ModCmd)
				d.Type(loose)
				return nil
			},
			Check: func(w *Workspace) error {
				return want(strings.HasSuffix(w.Text(), loose) && w.Document().Modified(), "unsaved typing is not in the buffer")
			}},
		{Name: "agent-edit", Shot: true,
			Do: func(d *Driver) error {
				if n := l.RunAgent(); n != 1 { // RunAgent: its writes are looked at now, so Until waits for both (not a poll later)
					return fmt.Errorf("the agent had %d prompts, want 1", n)
				}
				return nil
			},
			Until: func(w *Workspace) bool {
				v1, v2 := w.commentsBy(c1), w.commentsBy(c2)
				return len(v1) == 1 && len(v2) == 1 && v1[0].Outcome != "" && v2[0].Outcome != "" &&
					strings.Contains(w.Text(), "width := r.Dx()") && !w.Busy() && len(w.ReviewItems()) >= 4
			},
			Check: func(w *Workspace) error {
				text := w.Text()
				v1, v2 := w.commentsBy(c1)[0], w.commentsBy(c2)[0]
				cov, _ := w.Coverage()
				s := w.Summary()
				return all(
					want(strings.Contains(text, "\treturn width * h"), "the rename is not in the buffer"),
					want(strings.Contains(text, "// NOTE(agent): "+c2+"\nfunc Dist"), "the agent's note is not in the buffer"),
					want(strings.HasSuffix(text, loose), "the unsaved line did not survive the agent's edit"),
					want(strings.Contains(text, typed), "the hand edit is gone"),
					want(w.Document().Modified(), "the buffer should still be modified: the unsaved line is not on disk"),
					want(!strings.Contains(disk(w, Sample), loose), "the unsaved line reached the disk"),
					want(v1.Outcome == comments.Edited && v2.Outcome == comments.Edited, "outcomes %q %q", v1.Outcome, v2.Outcome),
					want(strings.HasPrefix(w.DeliveryOf(v1.ID), "done: edited · renamed w to width"), "tray says %q", w.DeliveryOf(v1.ID)),
					want(v1.Status == comments.Changed && (v2.Status == comments.Moved || v2.Status == comments.Current), "anchors: %s %s", v1.Status, v2.Status),
					want(itemIndex(w, demoagent.Notes, "") >= 0 && itemIndex(w, Sample, "") >= 0, "review items: %+v", w.ReviewItems()),
					want(s.Complete && s.Reviewed == 0 && s.Total >= 4, "review: %+v", s),
					want(strings.HasPrefix(cov, fmt.Sprintf("0 reviewed · %d open", s.Total)), "coverage line %q", cov))
			}},
		{Name: "review-pane",
			Do: func(d *Driver) error {
				d.Chord('R', port.ModAlt)
				return d.W.ShowReviewItem(d.H, 0)
			},
			Check: func(w *Workspace) error {
				it := w.ReviewItems()
				return all(
					want(w.Focus() == "review", "focus is %s", w.Focus()),
					want(w.focusedItem() == 0, "the focus is not in the first item: item %d, msg %q", w.focusedItem(), w.msg),
					want(it[0].Lane != "" && len(it[0].Reasons) > 0, "item without lane or reason: %+v", it[0]),
					want(strings.HasPrefix(w.Hints()[0], "ctrl-alt-E "), "hints: %v", w.Hints()))
			}},
		{Name: "mark-with-key", Shot: true,
			Do: func(d *Driver) error { d.Press("ctrl-alt-E"); return nil },
			Check: func(w *Workspace) error {
				s := w.Summary()
				return all(
					want(s.Reviewed == 1 && w.ReviewItems()[0].State == "reviewed", "after ctrl-alt-E: %+v (%s)", s, w.msg),
					want(strings.Contains(w.ReviewText(), "[x]"), "no mark box is ticked"))
			}},
		{Name: "reveal-agent-item",
			Do: func(d *Driver) error {
				// every item the agent's turn made in the sample gets marked: the next one by click
				marked = itemIndex(d.W, Sample, "unreviewed")
				return d.W.ShowReviewItem(d.H, marked)
			}},
		{Name: "mark-with-click",
			Do: func(d *Driver) error {
				p, ok := d.W.ReviewMarkPoint(marked)
				if !ok {
					return fmt.Errorf("the item's mark control is not in view")
				}
				d.Click(p, 1)
				return nil
			},
			Check: func(w *Workspace) error {
				return want(w.Summary().Reviewed == 2 && w.ReviewItems()[marked].State == "reviewed", "after the click: %+v (%s)", w.Summary(), w.msg)
			}},
	}
	// the rest by key: each shown in one frame, marked after it
	for range 10 {
		steps = append(steps,
			Step{Name: "mark-the-rest", Do: func(d *Driver) error {
				if i := itemIndex(d.W, Sample, "unreviewed"); i >= 0 {
					return d.W.ShowReviewItem(d.H, i)
				}
				return nil
			}},
			Step{Name: "mark-the-rest", Do: func(d *Driver) error {
				if itemIndex(d.W, Sample, "unreviewed") >= 0 {
					d.Press("ctrl-alt-E")
				}
				return nil
			}})
	}
	return append(steps, []Step{
		{Name: "all-marked",
			Check: func(w *Workspace) error {
				s := w.Summary()
				return want(itemIndex(w, Sample, "unreviewed") < 0 && s.Reviewed == s.Total-1, "the sample's items are not all reviewed: %+v (%s)", s, w.msg)
			}},
		{Name: "jump-to-comment",
			Do: func(d *Driver) error {
				d.W.traySel = ""
				d.Press("ctrl-alt-J")
				return nil
			},
			Check: func(w *Workspace) error {
				return all(
					want(w.Summary().File == Sample, "the comment's file is not shown: %s", w.Summary().File),
					want(strings.Contains(w.SelectedText(), "width := r.Dx()"), "the comment's range is not selected: %q", w.SelectedText()))
			}},
		{Name: "agent-edits-again", Shot: true,
			Do: func(d *Driver) error { d.Key(port.KeyF2, 0); return nil },
			Until: func(w *Workspace) bool {
				return !w.Busy() && w.Summary().Lapsed > 0 && strings.Contains(w.Text(), "[revised 1]")
			},
			Check: func(w *Workspace) error {
				s := w.Summary()
				cov, _ := w.Coverage()
				return all(
					want(s.Reviewed < s.Total-1 && s.Lapsed >= 1, "marks did not lapse: %+v", s),
					want(strings.Contains(cov, fmt.Sprintf("%d lapsed", s.Lapsed)), "coverage line %q", cov),
					want(itemIndex(w, Sample, "lapsed") >= 0, "no item shows a lapsed mark: %+v", w.ReviewItems()),
					want(strings.HasSuffix(w.Text(), loose), "the unsaved line did not survive the second edit"),
					want(s.Complete, "the review's coverage check failed"))
			}},
		{Name: "question",
			Do: func(d *Driver) error {
				if err := d.GoTo("func (r Rect) Scale"); err != nil {
					return err
				}
				comment(d, c3)
				d.Key(port.KeyEnter, 0)
				d.Press("ctrl-alt-enter")
				return nil
			},
			Until: func(w *Workspace) bool {
				v := w.commentsBy(c3)
				return len(v) == 1 && v[0].Delivery == comments.Delivered && !w.Document().Modified()
			},
			Check: func(w *Workspace) error {
				// sending saved the file: the line that was unsaved is on disk now
				return want(strings.HasSuffix(disk(w, Sample), loose), "send did not save the file first")
			}},
		{Name: "answered", Shot: true,
			Do: func(d *Driver) error { l.RunAgent(); return nil },
			Until: func(w *Workspace) bool {
				v := w.commentsBy(c3)
				return len(v) == 1 && v[0].Outcome == comments.Replied && !w.Busy()
			},
			Check: func(w *Workspace) error {
				v := w.commentsBy(c3)[0]
				return all(
					want(strings.HasPrefix(w.DeliveryOf(v.ID), "done: replied"), "tray says %q", w.DeliveryOf(v.ID)),
					want(strings.Contains(disk(w, demoagent.Notes), "Q "+string(v.ID)), "the answer is not in the notes file"),
					want(w.Summary().Batches == 2, "batches: %d", w.Summary().Batches))
			}},
		{Name: "draft-left-behind", Shot: true,
			Do: func(d *Driver) error {
				if err := d.GoTo("// Dy returns"); err != nil {
					return err
				}
				comment(d, c4)
				d.Key(port.KeyEnter, 0)
				return nil
			},
			Until: idle,
			Check: func(w *Workspace) error {
				s := w.Summary()
				n, last := w.Panics()
				return all(
					want(s.Drafts == 1 && s.Sent == 3 && s.Batches == 2, "end state: %+v", s),
					want(n == 0, "internal errors: %d (%s)", n, last))
			}},
		// Gutter marks: every commented line carries one, its shape says the
		// state, and a press on it selects the comment in the tray.
		{Name: "gutter-marks", Shot: true,
			Do: func(d *Driver) error {
				v := d.W.commentsBy(c3)
				if len(v) != 1 {
					return fmt.Errorf("the answered comment is gone")
				}
				if err := d.GoTo("// Scale returns"); err != nil {
					return err
				}
				gutterMark = v[0].ID
				return nil
			},
			Check: func(w *Workspace) error {
				drafts := w.commentsBy(c4)
				_, drawn := w.MarkPoint(gutterMark)
				return all(
					want(drawn, "the answered comment has no gutter mark in view"),
					want(w.CommentMark(gutterMark) == "answered", "its mark says %q", w.CommentMark(gutterMark)),
					want(len(drafts) == 1 && w.CommentMark(drafts[0].ID) == "draft", "the draft's mark does not say draft"))
			}},
		{Name: "gutter-mark-pressed", Shot: true,
			Do: func(d *Driver) error {
				p, ok := d.W.MarkPoint(gutterMark)
				if !ok {
					return fmt.Errorf("no gutter mark to press")
				}
				d.Click(p, 1)
				return nil
			},
			Check: func(w *Workspace) error {
				tinted := false
				for _, id := range w.TintedComments() {
					tinted = tinted || id == gutterMark
				}
				return all(
					want(w.TraySelected() == gutterMark, "the press on the mark selected %q in the tray", w.TraySelected()),
					want(tinted, "the range of the comment looked at is not tinted"))
			}},
		// The review pane as code: live excerpts of the files, edited in
		// place, marked with the pointer.
		{Name: "code-view", Shot: true,
			Do: func(d *Driver) error {
				d.Chord('R', port.ModAlt)
				return nil
			},
			Until: func(w *Workspace) bool { return w.CodeView() && !w.Busy() },
			Check: func(w *Workspace) error {
				_, _, _, ok := codeItem(w)
				return all(
					want(ok, "no item of %s is shown as the live file", Sample),
					want(strings.HasPrefix(w.Hints()[0], "ctrl-alt-E"), "hints: %v", w.Hints()))
			}},
		{Name: "code-view-reveal",
			Do: func(d *Driver) error {
				_, head, _, _ := codeItem(d.W)
				d.W.ReviewList().ScrollToItem(head)
				return nil
			}},
		{Name: "code-view-typed", Shot: true,
			Do: func(d *Driver) error {
				w := d.W
				it, _, text, ok := codeItem(w)
				if !ok {
					return fmt.Errorf("no live item")
				}
				neu := string(it.Excerpts[0].Parts[0].New)
				at := strings.Index(w.tabs[Sample].ed.Text(), neu)
				ed := w.ReviewList().EditorOf(text)
				if at < 0 || ed == nil {
					return fmt.Errorf("the item's text is not in the buffer")
				}
				at += strings.IndexByte(neu, '\n')
				w.ReviewList().FocusItem(d.H, text)
				ed.SelectRange(d.H, at, at)
				codeEdited = it.Content
				d.Type(inReview)
				return nil
			},
			Check: func(w *Workspace) error {
				return all(
					want(strings.Contains(w.tabs[Sample].ed.Text(), inReview+"\n"), "typing in the excerpt did not edit the file"),
					want(w.ReviewComposite().Drifted(codeEdited), "the item does not show that its lines changed"),
					want(strings.Contains(strings.Join(w.ReviewList().Dump(), "\n"), "(changed)"), "no mark control says changed:\n%s", strings.Join(w.ReviewList().Dump(), "\n")))
			}},
		{Name: "code-view-saved",
			Do: func(d *Driver) error { d.Chord('S', 0); return nil },
			Until: func(w *Workspace) bool {
				if w.Busy() || w.tabs[Sample].doc.Modified() {
					return false
				}
				it, _, _, ok := codeItem(w)
				return ok && strings.Contains(string(it.Excerpts[0].Parts[0].New), inReview)
			},
			Check: func(w *Workspace) error {
				it, head, _, _ := codeItem(w)
				w.ReviewList().ScrollToItem(head)
				marked = w.Summary().Reviewed
				return all(
					want(strings.Contains(disk(w, Sample), inReview), "the line typed in the review is not on disk"),
					want(!w.ReviewComposite().Drifted(it.Content), "the saved item still shows as changed"))
			}},
		{Name: "code-view-marked", Shot: true,
			Do: func(d *Driver) error {
				_, head, _, _ := codeItem(d.W)
				p, ok := d.W.ReviewList().ActionPoint(head, reviewcomp.ActMark)
				if !ok {
					return fmt.Errorf("the item's mark control is not in view")
				}
				r := d.W.bodyOf(d.W.listSide())
				d.Click(port.Point{X: r.Min.X + p.X, Y: r.Min.Y + p.Y}, 1)
				return nil
			},
			Check: func(w *Workspace) error {
				n, last := w.Panics()
				return all(
					want(w.Summary().Reviewed == marked+1, "a press on the mark control: %d reviewed, was %d (%s)", w.Summary().Reviewed, marked, w.Message()),
					want(n == 0, "internal errors: %d (%s)", n, last))
			}},
		{Name: "back-to-the-file",
			Do:    func(d *Driver) error { d.Chord('\\', port.ModAlt); return nil },
			Check: func(w *Workspace) error { return want(w.Focus() == "file", "focus is %s", w.Focus()) }},
	}...)
}

// codeItem is the item of the sample the code view shows live that holds
// the line the demo types in the review (or, before that, the first one
// not reviewed): its head row and its text.
func codeItem(w *Workspace) (it *reviewdoc.Item, head, text view.ItemID, ok bool) {
	snap := w.ReviewComposite()
	if snap.Doc == nil {
		return nil, 0, 0, false
	}
	pick := func(typed bool, state reviewdoc.State) bool {
		for _, x := range snap.Doc.Items {
			if !typed && x.State != state {
				continue
			}
			if x.NewPath != Sample || len(x.Excerpts) == 0 || len(x.Excerpts[0].Parts) == 0 || !x.Excerpts[0].Parts[0].Lines {
				continue
			}
			neu := string(x.Excerpts[0].Parts[0].New)
			if typed != strings.Contains(neu, inReview) || (!typed && (x.State == reviewdoc.Reviewed || !strings.Contains(neu, "\n"))) {
				continue
			}
			h, okH := snap.Head(x.Content)
			ts := snap.Texts(x.Content)
			if !okH || len(ts) == 0 || snap.Drifted(x.Content) && !typed {
				continue
			}
			for i := 0; i < snap.Len(); i++ {
				if n := snap.Item(i); n.ID == ts[0] && n.Text != nil && n.Text.Path == Sample {
					it, head, text, ok = x, h, ts[0], true
					return true
				}
			}
		}
		return false
	}
	// one never marked before one with a lapsed mark: the demo's lapsed
	// mark stays for the reader to see
	if !pick(true, 0) && !pick(false, reviewdoc.Unreviewed) {
		pick(false, reviewdoc.Lapsed)
	}
	return it, head, text, ok
}

// inReview is what the demo types into an excerpt of the review pane.
const inReview = " // typed in the review"
