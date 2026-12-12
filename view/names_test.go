package view

import (
	"strings"
	"testing"
)

// A fence line (HighlightLine) gets the per-line context rules for names.
func TestHighlightLineNames(t *testing.T) {
	s := "func (s *S) Push(v T) int { return s.items.Len() + len(x) }"
	style := func(word string) Style {
		at := strings.Index(s, word)
		for _, sp := range HighlightLine(s) {
			if sp.From <= at && at < sp.To {
				return sp.Style
			}
		}
		return StyleText
	}
	for word, want := range map[string]Style{"Push": StyleFunc, "items": StyleField, "Len": StyleFunc,
		"len": StyleFunc, "v T": StyleText, "func": StyleKeyword} {
		if got := style(word); got != want {
			t.Errorf("%q: style %d, want %d", word, got, want)
		}
	}
	if sp := HighlightLine("type Point struct {"); len(sp) < 3 || sp[2].Style != StyleType {
		t.Errorf("type name: %+v", sp)
	}
	if sp := HighlightLine("see e. g (this)"); len(sp) != 0 && sp[2].Style == StyleField {
		t.Errorf("prose with a blank after the dot: %+v", sp)
	}
}

// A host that sets only the five old tones gets Func and Field from them.
func TestOldHostThemeNames(t *testing.T) {
	var l Theme
	l.Syntax = Syntax{Keyword: 0x112233FF, String: 0x223344FF, Comment: 0x334455FF, Number: 0x445566FF, Type: 0x556677FF}
	r := l.Resolve()
	if r.Style(StyleFunc) != 0x445566FF || r.Style(StyleType) != 0x556677FF {
		t.Errorf("func %08x type %08x", r.Style(StyleFunc), r.Style(StyleType))
	}
	if f := r.Style(StyleField); f == r.Text || f == r.Syntax.Keyword || f&0xff != 0xff {
		t.Errorf("field %08x: not between the text and the keyword", f)
	}
	if r2 := r.Resolve(); r2.Syntax != r.Syntax {
		t.Error("resolving twice changed the syntax colours")
	}
}
