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
	"github.com/somefunprojects/kaagaz/text/rope"
)

// TestZZGutLCR2CRLFBlameNoWholeFileCopy: loneCRs copies the entire rope into a
// growing bytes.Buffer (~4.2 MiB for a 1.9 MiB file) whenever any '\r' byte
// exists — including normal Windows CRLF (\r\n) files with zero lone CRs.
// Because loneMemo is a single global 1-slot cache inside mapBufLineToBase,
// alternating two edited 1.9 MiB CRLF files (e.g. two resting workspaces, or
// switching tabs / editing then resting) copies the full rope on the UI thread.
func TestZZGutLCR2CRLFBlameNoWholeFileCopy(t *testing.T) {
	t.Run("mapBufLineToBase_two_crlf_files_zero_allocs", func(t *testing.T) {
		makeBigCRLF := func(tag string) rope.Rope {
			var sb strings.Builder
			for i := range 55000 {
				fmt.Fprintf(&sb, "func %s%05d() int { return %d }\r\n", tag, i, i)
			}
			b, err := buffer.Open(bytes.NewReader([]byte(sb.String())), buffer.Options{})
			if err != nil {
				t.Fatal(err)
			}
			return b.Snapshot().Text()
		}
		textA := makeBigCRLF("A")
		textB := makeBigCRLF("B")
		spansA := []chgRange{{0, textA.LineStart(1)}}
		spansB := []chgRange{{0, textB.LineStart(1)}}
		bl := [][2]int{{0, 1}}
		lastA := textA.LineCount() - 2
		lastB := textB.LineCount() - 2

		allocs := testing.AllocsPerRun(5, func() {
			if h, changed := mapBufLineToBase(textA, spansA, bl, lastA); changed || h != lastA {
				t.Fatalf("A: (%d, %v)", h, changed)
			}
			if h, changed := mapBufLineToBase(textB, spansB, bl, lastB); changed || h != lastB {
				t.Fatalf("B: (%d, %v)", h, changed)
			}
		})
		if allocs > 0 {
			t.Errorf("mapBufLineToBase alternating two 1.9 MiB CRLF files (zero lone CRs, 1 hunk each) made %.0f allocs/pair (want 0; must not copy whole rope)", allocs)
		}
	})

	t.Run("two_resting_workspaces_1.9MiB_crlf_edited_flat", func(t *testing.T) {
		dir, _ := newBlameGitRepo(t)
		makeFile := func(name, tag string, lines int) {
			var sb strings.Builder
			sb.WriteString("package gen\r\n\r\n")
			for i := range lines {
				fmt.Fprintf(&sb, "func %s%05d() int { return %d }\r\n", tag, i, i)
			}
			if err := os.WriteFile(filepath.Join(dir, name), []byte(sb.String()), 0o644); err != nil {
				t.Fatal(err)
			}
			gitBlameExec(t, dir, nil, "add", name)
		}
		makeFile("smallA.go", "SA", 500)
		makeFile("smallB.go", "SB", 500)
		makeFile("bigA.go", "BA", 55000) // ~1.9 MiB CRLF, zero lone CRs
		makeFile("bigB.go", "BB", 55000) // ~1.9 MiB CRLF, zero lone CRs
		gitBlameExec(t, dir, []string{
			"GIT_AUTHOR_NAME=A. Author",
			"GIT_AUTHOR_DATE=1795176000 +0000",
			"GIT_COMMITTER_DATE=1795176000 +0000",
		}, "commit", "-q", "-m", "add small and 1.9MiB CRLF files")
		for _, name := range []string{"smallA.go", "smallB.go", "bigA.go", "bigB.go"} {
			p := filepath.Join(dir, name)
			raw, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			raw = bytes.Replace(raw, []byte("package gen\r\n"), []byte("package gen2\r\n"), 1)
			if err := os.WriteFile(p, raw, 0o644); err != nil {
				t.Fatal(err)
			}
		}

		openResting := func(name string) (*Workspace, *blameHost) {
			now := time.Unix(1795176000, 0).Add(3 * 24 * time.Hour)
			w, h, frameAt := openBlameWS(t, Config{Root: dir, Base: "HEAD"}, name)
			ed := w.FileEditor()
			lastLine := ed.TextView().Text.LineCount() - 2
			ed.SelectRange(h, ed.TextView().Text.LineStart(lastLine), ed.TextView().Text.LineStart(lastLine))
			frameAt(now)
			now = now.Add(blameRest + 50*time.Millisecond)
			waitBlame(t, w, now, frameAt)
			if !strings.Contains(w.blame.text, "add small and 1.9MiB CRLF files") {
				t.Fatalf("%s blame = %q", name, w.blame.text)
			}
			return w, h
		}

		wsA, hsA := openResting("smallA.go")
		wsB, hsB := openResting("smallB.go")
		aSmall := testing.AllocsPerRun(5, func() {
			wsA.stepBlame(hsA)
			wsB.stepBlame(hsB)
		})

		wbA, hbA := openResting("bigA.go")
		wbB, hbB := openResting("bigB.go")
		aBig := testing.AllocsPerRun(5, func() {
			wbA.stepBlame(hbA)
			wbB.stepBlame(hbB)
		})

		if aBig > aSmall+2 {
			t.Errorf("two resting workspaces on edited CRLF files (zero lone CRs) grew allocs with file size: 1.9 MiB made %.0f allocs/pair vs 17 KiB %.0f allocs/pair",
				aBig, aSmall)
		}
	})
}
