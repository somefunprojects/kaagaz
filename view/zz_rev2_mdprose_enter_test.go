package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/selection"
	"github.com/somefunprojects/kaagaz/view/mdstyle"
)

func TestZZRev2MdproseEnterNestedContainersAndFences(t *testing.T) {
	t.Run("nested-list-fence-stays-open", func(t *testing.T) {
		src := "- - ```go"
		rig := newProse1bRig(t, src, 800, 400)
		rig.settle()
		rig.ed.SelectRange(rig.host, len(src), len(src))
		rig.pressKey(port.KeyEnter, 0)
		rig.runCmd("edit.insert", Args{Text: "x"})
		rig.settle()
		if k := rig.ed.mdKind(1); k != mdstyle.FenceBody {
			t.Fatalf("after Enter + typing inside '- - ```go', text=%q line 1 kind=%v, want FenceBody", rig.ed.Text(), k)
		}
	})

	t.Run("list-quote-fence-stays-open", func(t *testing.T) {
		src := "- > ```go"
		rig := newProse1bRig(t, src, 800, 400)
		rig.settle()
		rig.ed.SelectRange(rig.host, len(src), len(src))
		rig.pressKey(port.KeyEnter, 0)
		rig.runCmd("edit.insert", Args{Text: "x"})
		rig.settle()
		if k := rig.ed.mdKind(1); k != mdstyle.FenceBody {
			t.Fatalf("after Enter + typing inside '- > ```go', text=%q line 1 kind=%v, want FenceBody", rig.ed.Text(), k)
		}
	})

	t.Run("tab-after-list-fence-stays-open", func(t *testing.T) {
		src := "-\t```go"
		rig := newProse1bRig(t, src, 800, 400)
		rig.settle()
		rig.ed.SelectRange(rig.host, len(src), len(src))
		rig.pressKey(port.KeyEnter, 0)
		rig.runCmd("edit.insert", Args{Text: "x"})
		rig.settle()
		if k := rig.ed.mdKind(1); k != mdstyle.FenceBody {
			t.Fatalf("after Enter + typing inside '-\\t```go', text=%q line 1 kind=%v, want FenceBody", rig.ed.Text(), k)
		}
	})

	t.Run("nested-list-continues-inner-marker", func(t *testing.T) {
		src := "- - item"
		rig := newProse1bRig(t, src, 800, 400)
		rig.settle()
		rig.ed.SelectRange(rig.host, len(src), len(src))
		rig.pressKey(port.KeyEnter, 0)
		got := rig.ed.Text()
		if got == "- - item\n- " {
			t.Fatalf("Enter on '- - item' dropped the inner list layer: got %q", got)
		}
	})
}

func TestZZRev2MdproseEnterParagraphInContainerNotDeleted(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{"quote-non1-ordered-para", "> The year was\n2019. "},
		{"list-non1-ordered-para", "- item\n2019. "},
		{"quote-lazy-dash", "> Hello\n- "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rig := newProse1bRig(t, tc.src, 800, 400)
			rig.settle()
			rig.ed.SelectRange(rig.host, len(tc.src), len(tc.src))
			rig.pressKey(port.KeyEnter, 0)
			if got, want := rig.ed.Text(), tc.src+"\n"; got != want {
				t.Fatalf("Enter on paragraph text %q deleted text: got %q, want %q", tc.src, got, want)
			}
		})
	}
}

func TestZZRev2MdproseMultiCaretSameEmptyNestedPrefix(t *testing.T) {
	src := "- a\n\n  -   \n"
	rig := newProse1bRig(t, src, 800, 400)
	rig.settle()
	// Two carets on the same empty nested list line "  -   " (col 4 and col 6).
	ls := strings.Index(src, "  -   ")
	rig.ed.setSel(0, selection.Caret(ls+4), selection.Caret(ls+6))
	rig.pressKey(port.KeyEnter, 0)
	if got, want := rig.ed.Text(), "- a\n\n- \n"; got != want {
		t.Fatalf("Enter with two carets on same empty nested prefix = %q, want %q", got, want)
	}
}
