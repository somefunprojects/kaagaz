package reviewcomp

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/view"
)

// TestZZHydCopyCauseDeletedGoFileCopyHasNoCause: a deleted Go file with
// declarations is shown as read-only copies (Locked: "Read-only review
// snapshot"), yet item() skips why whenever it.NewPath == "" and MainReason()
// picks "function removed" over "file deleted", so every copy shows no cause
// in its head.
func TestZZHydCopyCauseDeletedGoFileCopyHasNoCause(t *testing.T) {
	r := newCopyCauseRig(t,
		map[string]string{
			"gone.go": "package p\n\nfunc A() int {\n\treturn 1\n}\n\nfunc B() int {\n\treturn 2\n}\n",
		},
		map[string]string{
			"gone.go": "\x00gone",
		},
	)
	for _, decl := range []string{"func A", "func B"} {
		it := r.item(t, "gone.go", decl)
		hasCopy := false
		for i := 0; i < r.snap.Len(); i++ {
			vi := r.snap.Item(i)
			if vi.Kind == view.TextWindow && r.snap.ItemOf(vi.ID) == it && vi.Text != nil && vi.Text.Path == "" {
				if vi.Text.Doc == nil && vi.Text.EnsureDoc != nil {
					vi.Text.EnsureDoc()
				}
				if vi.Text.Doc != nil && vi.Text.Doc.ReadOnlyReason() != "" {
					hasCopy = true
				}
			}
		}
		if !hasCopy {
			t.Fatalf("premise: %s has no read-only copy TextWindow", decl)
		}
		h := r.head(t, it)
		if !strings.Contains(h, "read-only copy:") && !strings.Contains(h, "file deleted") {
			t.Errorf("%s is a read-only copy but its head %q names no cause", decl, h)
		}
	}
}
