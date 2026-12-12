package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

const cfSampleGo = `package sample

func Alpha(x int) int {
	a := x + 1
	b := a * 2
	c := b + 3
	return c
}

func Beta(y int) int {
	p := y + 10
	q := p * 3
	return q
}
`

func cfInsert(w *Workspace, h port.Host, text string) {
	if w.comp != nil {
		_, _ = w.comp.ed.Exec(paneHost{h}, "edit.insert", view.Args{Text: text})
	}
}

// BIG: editing a draft whose range begins on a folded head and ends on a hidden
// line opens the composer with keyboard focus while its box stays hidden inside
// the fold (invisible typing).
func TestZZCF_CommentComposerSpanningHeadAndHidden(t *testing.T) {
	l, s := chgLoop(t, map[string]string{"a.go": cfSampleGo}, map[string]string{"a.go": cfSampleGo}, "a.go")
	w := l.W
	ed := w.cur.ed
	txt := ed.TextView().Text

	ed.SelectRange(paneHost{s.h}, txt.LineStart(2), txt.LineEnd(4))
	s.settle()
	w.Run(s.h, CmdComment)
	s.settle()
	if w.comp == nil {
		t.Fatal("premise: composer did not open")
	}
	cfInsert(w, s.h, "check alpha")
	w.Event(s.h, port.Stroke{Key: port.KeyEscape})
	s.settle()

	ed.SelectRange(paneHost{s.h}, txt.LineStart(2), txt.LineStart(2))
	s.settle()
	w.Run(s.h, CmdFoldClose)
	s.settle()
	if ed.Folded(2) == 0 {
		t.Fatal("premise: Alpha not folded")
	}

	w.Run(s.h, CmdCommentEdit)
	s.settle()
	if w.comp == nil {
		t.Fatal("premise: CmdCommentEdit did not open draft")
	}
	if _, visible := ed.BoxRect(composeKey); !visible {
		t.Errorf("composer opened with keyboard focus on hidden line 4 (invisible; Alpha Folded=%d)", ed.Folded(2))
	}
}

// BIG: toggling a comment box from a folded head whose comment spans into hidden
// lines opens an invisible box and reports "Comment opened below — scroll down".
func TestZZCF_CommentBoxToggleSpanningHeadAndHidden(t *testing.T) {
	l, s := chgLoop(t, map[string]string{"a.go": cfSampleGo}, map[string]string{"a.go": cfSampleGo}, "a.go")
	w := l.W
	ed := w.cur.ed
	txt := ed.TextView().Text

	ed.SelectRange(paneHost{s.h}, txt.LineStart(2), txt.LineEnd(4))
	s.settle()
	w.Run(s.h, CmdComment)
	s.settle()
	cfInsert(w, s.h, "note on alpha")
	w.Event(s.h, port.Stroke{Key: port.KeyEnter})
	s.settle()

	ed.SelectRange(paneHost{s.h}, txt.LineStart(2), txt.LineStart(2))
	s.settle()
	w.Run(s.h, CmdFoldClose)
	s.settle()
	if ed.Folded(2) == 0 {
		t.Fatal("premise: Alpha not folded")
	}

	w.Run(s.h, CmdCommentBox)
	s.settle()
	groups := w.boxGroups(w.cur.path, w.cur.doc.Buf.Snapshot(), nil)
	if len(groups) != 1 {
		t.Fatalf("premise: expected 1 comment group, got %d", len(groups))
	}
	if _, visible := ed.BoxRect(boxKey(&groups[0])); !visible {
		t.Errorf("CmdCommentBox on folded head opened invisible box on hidden line 4 (Folded=%d, msg=%q)", ed.Folded(2), w.Message())
	}
}

// BIG: openDraft on a draft completely inside a folded declaration (e.g. opened
// from the review pane) opens an invisible composer with keyboard focus.
func TestZZCF_DraftInsideFoldOpenedDirectly(t *testing.T) {
	l, s := chgLoop(t, map[string]string{"a.go": cfSampleGo}, map[string]string{"a.go": cfSampleGo}, "a.go")
	w := l.W
	ed := w.cur.ed
	txt := ed.TextView().Text

	ed.SelectRange(paneHost{s.h}, txt.LineStart(4), txt.LineEnd(4))
	s.settle()
	w.Run(s.h, CmdComment)
	s.settle()
	cfInsert(w, s.h, "inside alpha")
	w.Event(s.h, port.Stroke{Key: port.KeyEnter})
	s.settle()
	id := w.commentList()[0].ID

	ed.SelectRange(paneHost{s.h}, txt.LineStart(2), txt.LineStart(2))
	s.settle()
	w.Run(s.h, CmdFoldClose)
	s.settle()
	if ed.Folded(2) == 0 {
		t.Fatal("premise: Alpha not folded")
	}

	w.openDraft(s.h, id, 0, -1)
	s.settle()
	if w.comp == nil {
		t.Fatal("premise: openDraft did not open composer")
	}
	if _, visible := ed.BoxRect(composeKey); !visible {
		t.Errorf("openDraft on draft inside folded Alpha opened invisible composer with keyboard focus (Folded=%d)", ed.Folded(2))
	}
}
