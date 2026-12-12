package ui

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/somefunprojects/kaagaz/text/buffer"
)

// TestZZGutLCR3UTF8BOMBeforeUTF16BOMUnchangedFile: chgText strips a leading
// UTF-8 BOM before chgDiffBytes checks utf16BOM(base). For a non-binary
// read-only file starting with UTF-8 BOM + UTF-16 BOM (EF BB BF FF FE or
// EF BB BF FE FF) and a lone CR, buffer.Open sets Format().Encoding = UTF8
// (crs = true) so nowLF goes through CRLines, while base has its UTF-8 BOM
// stripped so utf16BOM(base) is true and base skips CRLines. An unchanged file
// then gets a false gutter mark, a bogus removed row, false "Uncommitted"
// blame on the lone-CR line, and +1-shifted wrong-commit blame below it.
func TestZZGutLCR3UTF8BOMBeforeUTF16BOMUnchangedFile(t *testing.T) {
	t.Run("diff_and_removed_rows_unchanged", func(t *testing.T) {
		for _, inner := range [][]byte{{0xFF, 0xFE}, {0xFE, 0xFF}} {
			raw := append(append([]byte("\xef\xbb\xbf"), inner...), []byte("\na\rb\nc\nd\n")...)
			bt, none := chgText(raw)
			if none {
				t.Fatal("premise: non-binary under git's rule")
			}
			b, err := buffer.Open(bytes.NewReader(raw), buffer.Options{})
			if err != nil {
				t.Fatal(err)
			}
			snap := b.Snapshot()
			spans, baseLines, ok := chgDiffSnap(context.Background(), bt, snap)
			if !ok {
				t.Fatal("premise: chgDiffSnap ok")
			}
			if len(spans) != 0 || len(baseLines) != 0 {
				t.Errorf("unchanged UTF-8 BOM + %x file: spans=%v baseLines=%v, want none", inner, spans, baseLines)
			}
		}
	})

	t.Run("workspace_blame_unchanged_line_below_lone_cr", func(t *testing.T) {
		dir, _ := newBlameGitRepo(t)
		p := filepath.Join(dir, "raw.txt")
		// Commit 1 adds lines 0..2; commit 2 appends line 3 so lines 2 and 3 have distinct commits.
		v1 := append([]byte("\xef\xbb\xbf\xff\xfe"), []byte("\na\rb\nc\n")...)
		if err := os.WriteFile(p, v1, 0o644); err != nil {
			t.Fatal(err)
		}
		gitBlameExec(t, dir, nil, "add", "raw.txt")
		gitBlameExec(t, dir, []string{
			"GIT_AUTHOR_NAME=Alice",
			"GIT_AUTHOR_DATE=1795176000 +0000",
			"GIT_COMMITTER_DATE=1795176000 +0000",
		}, "commit", "-q", "-m", "commit-C")

		v2 := append(v1, []byte("d\n")...)
		if err := os.WriteFile(p, v2, 0o644); err != nil {
			t.Fatal(err)
		}
		gitBlameExec(t, dir, nil, "add", "raw.txt")
		gitBlameExec(t, dir, []string{
			"GIT_AUTHOR_NAME=Bob",
			"GIT_AUTHOR_DATE=1795179600 +0000",
			"GIT_COMMITTER_DATE=1795179600 +0000",
		}, "commit", "-q", "-m", "commit-D")

		now := time.Unix(1795179600, 0).Add(2 * 24 * time.Hour)
		w, h, frameAt := openBlameWS(t, Config{Root: dir, Base: "HEAD"}, "raw.txt")
		ed := w.FileEditor()
		text := ed.TextView().Text

		// Line 1 ("a\rb\n") is unchanged from HEAD: must show commit-C, not "Uncommitted".
		ed.SelectRange(h, text.LineStart(1), text.LineStart(1))
		frameAt(now)
		now = now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now, frameAt)
		if !strings.Contains(w.blame.text, "commit-C") {
			t.Errorf("unchanged line 1 (\"a\\rb\\n\") blame = %q, want commit-C", w.blame.text)
		}

		// Line 2 ("c\n") is unchanged from HEAD: must show commit-C, not commit-D.
		ed.SelectRange(h, text.LineStart(2), text.LineStart(2))
		frameAt(now)
		now = now.Add(blameRest + 50*time.Millisecond)
		waitBlame(t, w, now, frameAt)
		if !strings.Contains(w.blame.text, "commit-C") {
			t.Errorf("unchanged line 2 (\"c\\n\") blame = %q, want commit-C (not shifted to commit-D)", w.blame.text)
		}
	})
}

// TestZZGutLCR3BOMLessUTF16UnchangedFile: for a BOM-less UTF-16 buffer opened
// via buffer.Options{Encoding: UTF16LE/UTF16BE} whose raw bytes contain 0x0D
// (e.g. U+0D4E), utf16BOM(base) is false so chgDiffBytes runs CRLines on base,
// while crs is false so nowLF skips CRLines. An unchanged file gets false marks.
func TestZZGutLCR3BOMLessUTF16UnchangedFile(t *testing.T) {
	encodeNoBOM := func(s string, be bool) []byte {
		var out []byte
		for _, u := range utf16.Encode([]rune(s)) {
			if be {
				out = append(out, byte(u>>8), byte(u))
			} else {
				out = append(out, byte(u), byte(u>>8))
			}
		}
		return out
	}
	pad := strings.Repeat("丁", 4100) // >8000 non-NUL bytes so '\n' past byte 8000 stays non-binary
	for _, tc := range []struct {
		name string
		be   bool
		enc  buffer.Encoding
	}{
		{"utf16le", false, buffer.UTF16LE},
		{"utf16be", true, buffer.UTF16BE},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := encodeNoBOM("\u0d4e\u0a0d"+pad+"\nalpha\nbeta\n", tc.be)
			bt, none := chgText(raw)
			if none {
				t.Fatal("premise: non-binary under git's rule")
			}
			b, err := buffer.Open(bytes.NewReader(raw), buffer.Options{Encoding: tc.enc})
			if err != nil {
				t.Fatal(err)
			}
			snap := b.Snapshot()
			if snap.ReadOnly() || snap.Format().Encoding != tc.enc || isBinarySnap(snap) {
				t.Fatalf("premise: editable non-binary %s buffer (ro=%v enc=%v bin=%v)", tc.name, snap.ReadOnly(), snap.Format().Encoding, isBinarySnap(snap))
			}
			spans, baseLines, ok := chgDiffSnap(context.Background(), bt, snap)
			if !ok {
				t.Fatal("premise: chgDiffSnap ok")
			}
			if len(spans) != 0 || len(baseLines) != 0 {
				t.Errorf("unchanged BOM-less %s file: spans=%v baseLines=%v, want none", tc.name, spans, baseLines)
			}
		})
	}
}
