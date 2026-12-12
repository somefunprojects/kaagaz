package index_test

import (
	"context"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index"
	"github.com/somefunprojects/kaagaz/index/internal/fixture"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

// TestLinesAgreesWithOffset: Lines (finish's per-call line table) answers
// exactly as Offset, HitAt and IdentAt do, at every line and column of
// edge-case files and a few real ones, in any order of asking.
func TestLinesAgreesWithOffset(t *testing.T) {
	files := map[string]string{
		"crlf.go":      "package a\r\n\r\nvar ObjectMeta = 1\r\n\tx := ObjectMeta\r\n",
		"lonecr.go":    "package a\rvar x = 1\n\rvar y\r= 2\r",
		"nofinal.go":   "package a\n\nvar ObjectMeta = 1",
		"empty.go":     "",
		"onlynl.go":    "\n\n",
		"runes.go":     "package a\n\nvar é世界 = \"ü\" // 世界\n\tvar\tβ, ObjectMeta = 1, 2\n",
		"tabs.go":      "package a\n\n\t\tfunc\tF(\tx int) {}\n",
		"badutf8.go":   "package a\n\nvar x\xff\xfe = 1 \xc3\n\xe4\xb8\n",
		"notes.txt":    "ObjectMeta\r\nlone\rcr\n\xff é\n",
		"trailing.txt": "a\n\n\n",
	}
	for _, real := range []string{"at.go", "index.go", "lookup/finish.go"} {
		b, err := os.ReadFile(real)
		if err != nil {
			t.Fatal(err)
		}
		files["real/"+strings.ReplaceAll(real, "/", "_")] = string(b)
	}
	root := t.TempDir()
	fixture.MainRepo(t, root)
	fixture.Write(t, root, files)
	w, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	s, err := w.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	type pos struct {
		p         string
		line, col int
	}
	var all []pos
	for p, text := range files {
		if _, ok := s.Files[p]; !ok {
			t.Fatalf("%s not in the snapshot", p)
		}
		lines := strings.Split(text, "\n")
		for line := -1; line <= len(lines)+2; line++ {
			width := 3
			if line >= 1 && line <= len(lines) {
				width = len(lines[line-1]) + 3
			}
			for col := -1; col <= width; col++ {
				all = append(all, pos{p, line, col})
			}
		}
		all = append(all, pos{p, 1, 1 << 62}, pos{p, 1 << 40, 1}) // overflow guards
	}
	all = append(all, pos{"absent.go", 1, 1})
	// One table asked in file order, one in reverse: lazily built either way.
	fwd, rev := index.NewLines(s), index.NewLines(s)
	check := func(tab *index.Lines, q pos) {
		src, off, ok := index.Offset(s, q.p, q.line, q.col)
		src2, off2, ok2 := tab.Offset(q.p, q.line, q.col)
		if ok != ok2 || off != off2 || string(src) != string(src2) || (src == nil) != (src2 == nil) {
			t.Fatalf("%s:%d:%d Offset (%d %v) table (%d %v)", q.p, q.line, q.col, off, ok, off2, ok2)
		}
		h, hok := index.HitAt(s, q.p, q.line, q.col)
		h2, hok2 := tab.HitAt(q.p, q.line, q.col)
		if hok != hok2 || !reflect.DeepEqual(h, h2) {
			t.Fatalf("%s:%d:%d HitAt\n %+v %v\n %+v %v", q.p, q.line, q.col, h, hok, h2, hok2)
		}
		if a, b := index.IdentAt(s, q.p, q.line, q.col), tab.IdentAt(q.p, q.line, q.col); a != b {
			t.Fatalf("%s:%d:%d IdentAt %q table %q", q.p, q.line, q.col, a, b)
		}
	}
	for i := range all {
		check(fwd, all[i])
		check(rev, all[len(all)-1-i])
	}
	t.Logf("%d positions agree", len(all))
}
