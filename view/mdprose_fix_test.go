package view

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/selection"
	"github.com/somefunprojects/kaagaz/view/mdstyle"
)

func TestMdproseEnterClassFixes(t *testing.T) {
	t.Run("quoted-paragraph-non1-number", func(t *testing.T) {
		src := "> The year was\n> 2019. It rained"
		rig := newProse1bRig(t, src, 800, 400)
		rig.settle()
		rig.ed.SelectRange(rig.host, len(src), len(src))
		rig.pressKey(port.KeyEnter, 0)
		if got, want := rig.ed.Text(), src+"\n> "; got != want {
			t.Fatalf("Enter on quoted para continuation = %q, want %q", got, want)
		}
	})

	t.Run("four-space-paragraph-continuation-dash", func(t *testing.T) {
		src := "Hello\n    - foo"
		rig := newProse1bRig(t, src, 800, 400)
		rig.settle()
		rig.ed.SelectRange(rig.host, len(src), len(src))
		rig.pressKey(port.KeyEnter, 0)
		if got, want := rig.ed.Text(), src+"\n    "; got != want {
			t.Fatalf("Enter on 4-space para continuation = %q, want %q", got, want)
		}
	})

	t.Run("fence-openers-in-containers-stay-open", func(t *testing.T) {
		cases := []struct {
			in   string
			want string
		}{
			{"- ```go", "- ```go\n  "},
			{"-   ```go", "-   ```go\n    "},
			{"10. ```go", "10. ```go\n    "},
			{"> ```go", "> ```go\n> "},
			{"> - ```go", "> - ```go\n>   "},
		}
		for _, tc := range cases {
			rig := newProse1bRig(t, tc.in, 800, 400)
			rig.settle()
			rig.ed.SelectRange(rig.host, len(tc.in), len(tc.in))
			rig.pressKey(port.KeyEnter, 0)
			if got := rig.ed.Text(); got != tc.want {
				t.Fatalf("Enter on %q = %q, want %q", tc.in, got, tc.want)
			}
			rig.settle()
			if k := rig.ed.mdKind(1); k != mdstyle.FenceBody {
				t.Fatalf("after Enter on %q, line 1 kind = %v, want FenceBody", tc.in, k)
			}
		}
	})

	t.Run("nested-list-empty-clear-chain", func(t *testing.T) {
		src := "- item\n  - sub"
		rig := newProse1bRig(t, src, 800, 400)
		rig.settle()
		rig.ed.SelectRange(rig.host, len(src), len(src))
		rig.pressKey(port.KeyEnter, 0) // "- item\n  - sub\n  - "
		if got, want := rig.ed.Text(), src+"\n  - "; got != want {
			t.Fatalf("1st Enter = %q, want %q", got, want)
		}
		rig.pressKey(port.KeyEnter, 0) // outdent to "- item\n  - sub\n- "
		if got, want := rig.ed.Text(), src+"\n- "; got != want {
			t.Fatalf("2nd Enter = %q, want %q", got, want)
		}
		rig.pressKey(port.KeyEnter, 0) // clear to "- item\n  - sub\n"
		if got, want := rig.ed.Text(), src+"\n"; got != want {
			t.Fatalf("3rd Enter = %q, want %q", got, want)
		}
	})

	t.Run("multicaret-merged-outdent-preserves-other-automark", func(t *testing.T) {
		src := "- a\n\n  - \n- b\n"
		rig := newProse1bRig(t, src, 800, 400)
		rig.settle()
		// Two carets on the empty nested item (will merge after outdent) + one at end of "- b".
		bEnd := strings.Index(src, "- b") + 3
		rig.ed.setSel(0, selection.Caret(9), selection.Caret(bEnd))
		rig.pressKey(port.KeyEnter, 0)
		if got, want := rig.ed.Text(), "- a\n\n- \n- b\n- \n"; got != want {
			t.Fatalf("after Enter = %q, want %q", got, want)
		}
		rig.pressKey(port.KeyUp, 0)
		if got, want := rig.ed.Text(), "- a\n\n- \n- b\n\n"; got != want {
			t.Fatalf("after leaving = %q, want %q", got, want)
		}
	})
}

func TestMdprosePageUpDownVisualHeight(t *testing.T) {
	var sb strings.Builder
	for i := range 200 {
		fmt.Fprintf(&sb, "# Heading %d\n", i)
	}
	for _, wrap := range []bool{true, false} {
		t.Run(fmt.Sprintf("wrap=%v", wrap), func(t *testing.T) {
			rig := newProse1bRig(t, sb.String(), 800, 400)
			rig.ed.Wrap = wrap
			rig.settle()
			rig.ed.SelectRange(rig.host, 0, 0)
			rig.settle()
			h1 := rig.ed.proseMet[proseH1].rowH

			rig.runCmd("cursor.pageDown", Args{})
			rig.settle()
			l1 := rig.ed.pt(rig.ed.sel.Main().Head).Line
			if l1 == 0 {
				t.Fatal("pageDown did not move")
			}
			if moved := float32(l1) * h1; moved > rig.ed.viewH() {
				t.Fatalf("pageDown moved %d H1 rows = %.0f px > viewH %.0f px", l1, moved, rig.ed.viewH())
			}

			rig.runCmd("cursor.pageDown", Args{})
			rig.settle()
			l2 := rig.ed.pt(rig.ed.sel.Main().Head).Line
			if l2 <= l1 {
				t.Fatalf("2nd pageDown did not advance: l1=%d l2=%d", l1, l2)
			}
			if moved := float32(l2-l1) * h1; moved > rig.ed.viewH() {
				t.Fatalf("2nd pageDown moved %d H1 rows = %.0f px > viewH %.0f px", l2-l1, moved, rig.ed.viewH())
			}

			rig.runCmd("cursor.pageUp", Args{})
			rig.settle()
			l3 := rig.ed.pt(rig.ed.sel.Main().Head).Line
			if l3 >= l2 {
				t.Fatalf("pageUp did not move up: l2=%d l3=%d", l2, l3)
			}
			if moved := float32(l2-l3) * h1; moved > rig.ed.viewH() {
				t.Fatalf("pageUp moved %d H1 rows = %.0f px > viewH %.0f px", l2-l3, moved, rig.ed.viewH())
			}
		})
	}
}
