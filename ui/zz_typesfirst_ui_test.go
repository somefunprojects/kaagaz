package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/view"
)

// Reviewer (types first, Opus 5.5). A review whose type sits in a file with
// a function the call order puts later: by calls, the type leaves its
// file's run (the file shows two runs). Every file head names the file of
// the items under it, an item's sticky head (PinHead) is the head of its
// own run, and Order Review by Rank brings back the rank's rows exactly.

func typesFirstFiles(v int) map[string]string {
	return map[string]string{
		"cmd/main.go":    fmt.Sprintf("package main\n\nimport \"x/srv\"\n\nfunc main() { srv.Handle(%d) }\n", v),
		"srv/handler.go": fmt.Sprintf("package srv\n\nfunc Handle(n int) { var c Conf; helper(n + c.n + %d) }\n", v),
		"srv/types.go":   fmt.Sprintf("package srv\n\ntype Conf struct {\n\tn int\n\tm [%d]byte\n}\n\nfunc helper(n int) int { return n * %d }\n", v, v),
	}
}

// tfSnapRows is every row of the code view: id, kind, card, fold and the
// head's cells, one line each.
func (r *callRig) tfSnapRows() []string {
	snap := r.w.rv.code.src.Current()
	var out []string
	for i := range snap.Len() {
		it := snap.Item(i)
		s := fmt.Sprintf("%d %v card=%d fold=%v", it.ID, it.Kind, it.Card, it.Folded)
		if it.Head != nil {
			s += fmt.Sprintf(" head=%v", it.Head.Kind)
			for _, c := range it.Head.Cells {
				s += " |" + c.Text
			}
		}
		out = append(out, s)
	}
	return out
}

// tfHeadText is a head's cells' texts joined (a path is crumbs: "srv/" "types.go").
func tfHeadText(h *view.HeadRow) string {
	var b strings.Builder
	for _, c := range h.Cells {
		b.WriteString(c.Text)
	}
	return b.String()
}

func TestZZTypesFirstFileHeadsAndBack(t *testing.T) {
	r := newLayoutRig(t, typesFirstFiles, 4)
	rank, rankDecls := r.tfSnapRows(), r.viewDecls()
	r.layout(CmdOrderByCalls, 4)
	if got := r.viewDecls(); len(got) != 4 || got[0] != "type Conf" || got[1] != "func main" {
		t.Fatalf("by calls %q, want type Conf then func main first", got)
	}
	snap := r.w.rv.code.src.Current()
	heads := map[string]int{}
	lastFile := -1 // index of the last file head
	for i := range snap.Len() {
		it := snap.Item(i)
		if it.Head == nil {
			continue
		}
		switch it.Head.Kind {
		case view.HeadFile:
			lastFile = i
			heads[tfHeadText(it.Head)]++
		case view.HeadItem:
			ri := snap.ItemOf(it.ID)
			if ri == nil {
				t.Fatalf("row %d: item head with no item", i)
			}
			if lastFile < 0 {
				t.Fatalf("row %d (%s): no file head before it", i, ri.Header.Title)
			}
			fh := snap.Item(lastFile).Head
			if !strings.Contains(tfHeadText(fh), ri.Header.Title) {
				t.Fatalf("row %d (%s) under the head of another file: %+v", i, ri.Header.Title, fh.Cells)
			}
			if j, ok := snap.PinHead(i); !ok || j != lastFile {
				t.Fatalf("row %d (%s): sticky head %d %v, want its run's head %d", i, ri.Header.Title, j, ok, lastFile)
			}
		}
	}
	// the type's file is two runs (its type, then helper), each with its head
	n := func(f string) (k int) {
		for h, c := range heads {
			if strings.Contains(h, f) {
				k += c
			}
		}
		return k
	}
	if n("srv/types.go") != 2 || n("srv/handler.go") != 1 || n("cmd/main.go") != 1 {
		t.Fatalf("file heads %v", heads)
	}
	r.layout(CmdOrderDefault, 4)
	if got := r.viewDecls(); !slices.Equal(got, rankDecls) {
		t.Fatalf("back to default %q, want %q", got, rankDecls)
	}
	if got := r.tfSnapRows(); !slices.Equal(got, rank) {
		t.Fatalf("back to default, rows differ:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(rank, "\n"))
	}
}
