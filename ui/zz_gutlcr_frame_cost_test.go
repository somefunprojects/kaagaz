package ui

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
)

// TestZZGutLCRMapBufLineToBaseNoWholeFileCopy: mapBufLineToBase runs on the UI
// goroutine inside stepBlameIn on every resting frame. On an LF-only file with
// no lone CRs (even when spans is empty), calling loneCRs(text, end) copies
// [0, end) of the rope into a new bytes.Buffer on every call, scaling linearly
// with file size (up to blameMaxBytes = 2 MiB) instead of O(len(spans)) with
// zero heap allocations as on base 974aaf8d6.
func TestZZGutLCRMapBufLineToBaseNoWholeFileCopy(t *testing.T) {
	var sb strings.Builder
	for i := range 55000 {
		fmt.Fprintf(&sb, "func f%05d() int { return %d }\n", i, i)
	}
	raw := []byte(sb.String()) // ~1.9 MiB, under blameMaxBytes (2 MiB)
	b, err := buffer.Open(bytes.NewReader(raw), buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	text := b.Snapshot().Text()
	lastLine := text.LineCount() - 2

	t.Run("unchanged", func(t *testing.T) {
		allocs := testing.AllocsPerRun(5, func() {
			h, changed := mapBufLineToBase(text, nil, nil, lastLine)
			if changed || h != lastLine {
				t.Fatalf("mapBufLineToBase(%d) = (%d, %v), want (%d, false)", lastLine, h, changed, lastLine)
			}
		})
		if allocs > 0 {
			t.Errorf("mapBufLineToBase on unchanged 1.9 MiB LF-only file made %.0f allocs/call (want 0; must not copy [0, end) of the rope)", allocs)
		}
	})

	t.Run("one_hunk_lf_only", func(t *testing.T) {
		spans := []chgRange{{0, text.LineStart(1)}}
		baseLines := [][2]int{{0, 1}}
		allocs := testing.AllocsPerRun(5, func() {
			h, changed := mapBufLineToBase(text, spans, baseLines, lastLine)
			if changed || h != lastLine {
				t.Fatalf("mapBufLineToBase(%d) = (%d, %v), want (%d, false)", lastLine, h, changed, lastLine)
			}
		})
		if allocs > 0 {
			t.Errorf("mapBufLineToBase with 1 hunk on 1.9 MiB LF-only file made %.0f allocs/call (want 0; must not copy [0, end) of the rope)", allocs)
		}
	})
}

// TestZZGutLCRStepBlameSteadyFrameFlatUpTo2MiB: while the caret rests on a
// committed LF-only file up to blameMaxBytes (2 MiB), steady-frame stepBlame
// on the UI goroutine must stay flat vs a small file (not copy the whole rope
// on every frame).
func TestZZGutLCRStepBlameSteadyFrameFlatUpTo2MiB(t *testing.T) {
	dir, _ := newBlameGitRepo(t)
	makeFile := func(name string, lines int) {
		var sb strings.Builder
		sb.WriteString("package gen\n\n")
		for i := range lines {
			fmt.Fprintf(&sb, "func F%05d() int { return %d }\n", i, i)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(sb.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		gitBlameExec(t, dir, nil, "add", name)
	}
	makeFile("small.go", 500) // ~17 KiB
	makeFile("big.go", 55000) // ~1.9 MiB, under blameMaxBytes (2 MiB)
	gitBlameExec(t, dir, []string{
		"GIT_AUTHOR_NAME=A. Author",
		"GIT_AUTHOR_DATE=1795176000 +0000",
		"GIT_COMMITTER_DATE=1795176000 +0000",
	}, "commit", "-q", "-m", "add small and 1.9MiB files")

	measure := func(name string) float64 {
		now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)
		w, h, frameAt := openBlameWS(t, Config{Root: dir, Base: "HEAD"}, name)
		ed := w.FileEditor()
		lastLine := ed.TextView().Text.LineCount() - 2
		ed.SelectRange(h, ed.TextView().Text.LineStart(lastLine), ed.TextView().Text.LineStart(lastLine))
		frameAt(now)
		now = now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now, frameAt)
		if !strings.Contains(w.blame.text, "add small and 1.9MiB files") {
			t.Fatalf("%s blame = %q", name, w.blame.text)
		}
		snap := w.cur.doc.Buf.Snapshot()
		return testing.AllocsPerRun(5, func() {
			w.stepBlame(h)
			_, _ = w.blameDecor(w.cur, ed, snap, 0, snap.Text().Len())
		})
	}

	aSmall := measure("small.go")
	aBig := measure("big.go")
	if aBig > aSmall+2 {
		t.Errorf("steady-frame UI blame allocs grew with file size: 1.9 MiB made %.0f allocs/frame vs 17 KiB %.0f allocs/frame (must stay flat)",
			aBig, aSmall)
	}
}
