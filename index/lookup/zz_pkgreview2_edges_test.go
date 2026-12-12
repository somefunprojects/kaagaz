package lookup

// Round 2 review: importOf on hostile inputs, and its cost on a file at
// the size cap. Each case says what a safe answer is: true only where the
// spec of the name truly starts at that physical line and byte column with
// an ASCII prefix (so gopls's UTF-16 column is the same number).

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/testgit"
)

func zzPR2Snap(t testing.TB, files map[string]string) *workspace.Snapshot {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := testgit.Command("", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	ws, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := ws.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func TestZZPkgReview2ImportOfEdges(t *testing.T) {
	long := strings.Repeat("a", 1<<20)
	type tc struct {
		name, src string
		line, col int
		word      string
		want      bool
	}
	for _, c := range []tc{
		{"cgo preamble", "package p\n\n/*\n#include <stdio.h>\n*/\nimport \"C\"\n", 6, 8, "C", true},
		{"cgo preamble holding //line ", "package p\n\n/*\n//line x.c:1\n*/\nimport \"C\"\n", 6, 8, "C", false},
		{"build tag", "//go:build linux\n\npackage p\n\nimport \"x/types\"\n", 5, 8, "types", true},
		{"syntax error after imports", "package p\n\nimport \"x/types\"\n\nfunc {{{ (\n", 3, 8, "types", true},
		{"misplaced import after a decl", "package p\n\nimport \"a\"\n\nvar x int\n\nimport \"x/types\"\n", 7, 8, "types", false},
		{"long ASCII prefix", "package p\n\nimport (/*" + long + "*/ \"x/types\")\n", 3, 14 + len(long), "types", true},
		{"long ASCII prefix, col one short", "package p\n\nimport (/*" + long + "*/ \"x/types\")\n", 3, 13 + len(long), "types", false},
		{"NUL in a comment before", "package p\n\nimport (/*\x00*/ \"x/types\")\n", 3, 15, "types", false},
		{"NUL after the imports", "package p\n\nimport \"x/types\"\n\nvar s = \"\x00\"\n", 3, 8, "types", true},
		{"non-UTF-8 byte before, byte col", "package p\n\nimport (/*\xff*/ \"x/types\")\n", 3, 15, "types", false},
		{"non-UTF-8 in the header (scanner error: walks)", "// \xff\xfe\npackage p\n\nimport \"x/types\"\n", 4, 8, "types", false},
		{"BOM, one-line, byte col", "\xef\xbb\xbfpackage p; import \"x/types\"\n", 1, 3 + 19, "types", false},
		{"BOM, one-line, UTF-16 col", "\xef\xbb\xbfpackage p; import \"x/types\"\n", 1, 1 + 19, "types", false},
		{"BOM, spec on line 3", "\xef\xbb\xbfpackage p\n\nimport \"x/types\"\n", 3, 8, "types", true},
		{"//line without a space is no directive", "package p\n\n//line\nimport \"x/types\"\n", 4, 8, "types", true},
		{"/*line with a tab is no directive", "package p\n\n/*line\tx.go:9*/ import \"x/types\"\n", 3, 24, "types", true},
		{"directive text in a string (false positive)", "package p\n\nimport \"x/types\"\n\nvar s = \"//line x.go:1\"\n", 3, 8, "types", false},
		{"lone CR is no line break", "package p;\r\rimport \"x/types\"\n", 1, 20, "types", true},
		{"keyword last element", "package p\n\nimport \"x/func\"\n", 3, 8, "func", false},
		{"raw-string path", "package p\n\nimport `x/types`\n", 3, 8, "types", true},
		{"path ending in a slash", "package p\n\nimport \"x/\"\n", 3, 8, "", false},
		{"bad escape in the path", "package p\n\nimport \"x/\\q\"\n", 3, 8, "q", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			snap := zzPR2Snap(t, map[string]string{"a.go": c.src})
			var got bool
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Fatalf("importOf panicked: %v", r)
					}
				}()
				got = importOf(snap, "a.go", c.line, c.col, c.word)
			}()
			if got != c.want {
				t.Fatalf("importOf(%d:%d %q) = %v, want %v", c.line, c.col, c.word, got, c.want)
			}
		})
	}
}

// One cmd-click on a qualifier in a file at the cap: importOf parses
// imports only, but the import section itself may be the whole file.
func TestZZPkgReview2ImportOfCost(t *testing.T) {
	if testing.Short() {
		t.Skip("16 MiB files")
	}
	// A fast answer is ~15-50 ms at the pane. Measured on an M-series Mac: a
	// 16 MiB import block (1.9M specs) takes ~0.3 s and ~560 MiB allocated;
	// no real file is shaped so (gopls would be slower still), so the bound
	// here only catches a blow-up, not that.
	const budget = time.Second
	mk := func(head, tail string) string {
		pad := workspace.MaxFile - len(head) - len(tail)
		return head + pad16(pad) + tail
	}
	var specs strings.Builder
	specs.WriteString("package p\n\nimport (\n")
	n := 0
	for specs.Len() < workspace.MaxFile-64 {
		specs.WriteString("\t_ \"x/a\"\n")
		n++
	}
	specs.WriteString("\t\"x/types\"\n)\n")
	specLine := 3 + n + 1
	commentFirst := mk("/*", "*/\npackage p\n\nimport \"x/types\"\n")
	for _, c := range []struct {
		name, src string
		line, col int
	}{
		{"16 MiB import block, spec last", specs.String(), specLine, 2},
		{"16 MiB comment before package", commentFirst, strings.Count(commentFirst, "\n"), 8},
		{"small imports, 16 MiB body", mk("package p\n\nimport \"x/types\"\n\nvar s = `", "`\n"), 3, 8},
	} {
		t.Run(c.name, func(t *testing.T) {
			if len(c.src) > workspace.MaxFile {
				t.Fatalf("%d bytes over the cap", len(c.src))
			}
			snap := zzPR2Snap(t, map[string]string{"a.go": c.src})
			if _, ok := snap.Content("a.go"); !ok {
				t.Skip("file not in the snapshot")
			}
			var m0, m1 runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&m0)
			start := time.Now()
			ok := importOf(snap, "a.go", c.line, c.col, "types")
			d := time.Since(start)
			runtime.ReadMemStats(&m1)
			t.Logf("%d bytes: %v, %v, %d MiB allocated", len(c.src), ok, d, (m1.TotalAlloc-m0.TotalAlloc)>>20)
			if !ok {
				t.Errorf("not proved")
			}
			if d > budget {
				t.Errorf("importOf took %v on one click, over %v", d, budget)
			}
		})
	}
}

func pad16(n int) string {
	var b strings.Builder
	for b.Len()+65 <= n {
		b.WriteString(strings.Repeat("x", 63) + "\n")
	}
	b.WriteString(strings.Repeat("x", n-b.Len()))
	return b.String()
}
