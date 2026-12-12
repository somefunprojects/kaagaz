package ui

import (
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// Finding (BIG): an added executable binary (mode 0100755) drops its executable
// mode from the review pane. BinaryFacts only emits a mode when OldMode != 0
// && NewMode != 0, and project.go suppresses LineMeta (which used to show
// mode=0→100755) whenever binRow is true, making an added executable binary
// indistinguishable from an added 0644 data file.
func TestZZNeonBinaryAddedExecutableShowsModeInPane(t *testing.T) {
	elf := []byte("\x7fELF\x00\x01\x02\x03\x04\x05\x06\x07")
	rig := r81Rig(t, []r81File{
		{path: "bin/tool", base: nil, target: elf, mode: 0o755},
	})
	snap := rig.w.ReviewComposite()
	var it *reviewdoc.Item
	for _, x := range snap.Doc.Items {
		if x.NewPath == "bin/tool" {
			it = x
			break
		}
	}
	if it == nil {
		t.Fatalf("premise: bin/tool item missing from review")
	}
	if len(it.Excerpts) != 1 || it.Excerpts[0].NewMode != changeset.ModeExec {
		t.Fatalf("premise: bin/tool NewMode = %o, want %o", it.Excerpts[0].NewMode, changeset.ModeExec)
	}
	heads := r81Heads(snap, it)
	if !slices.ContainsFunc(heads, func(h string) bool {
		return strings.Contains(h, "100755") || strings.Contains(strings.ToLower(h), "exec")
	}) {
		t.Errorf("bin/tool: added executable binary (0100755) shows no executable mode in pane: %q", heads)
	}
}
