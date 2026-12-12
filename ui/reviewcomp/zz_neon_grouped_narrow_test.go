package reviewcomp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// At 36 and 40 columns, a grouped declaration whose Place is MaxPlace (36
// runes) wraps onto a second row ("const CommandPaletteOpens …" / "70 names"),
// violating the "one row" promise.
func TestZZNeonGroupedHeadNarrowWidthOneRow(t *testing.T) {
	block := func(skip string) string {
		var b strings.Builder
		b.WriteString("package ui\n\nconst (\n")
		for i := range 70 {
			name := fmt.Sprintf("CmdName%02d", i)
			switch i {
			case 0:
				name = "CommandPaletteOpens" // "const CommandPaletteOpens … 70 names" == 36 runes (MaxPlace)
			case 40:
				name = "CmdShowUnread"
			}
			if name != skip {
				fmt.Fprintf(&b, "\t%s = %q\n", name, strings.ToLower(name))
			}
		}
		b.WriteString(")\n")
		return b.String()
	}
	root := t.TempDir()
	write := func(rel, s string) {
		if err := os.WriteFile(filepath.Join(root, rel), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("keymap.go", block(""))
	baseID := gitCommitBase(t, root)
	newSrc := block("CmdShowUnread")
	write("keymap.go", newSrc)
	cs, err := changeset.Load(context.Background(), root, baseID, "", changeset.Options{Git: diskGit})
	if err != nil {
		t.Fatal(err)
	}
	l, err := ledger.Build(gounits.Split(cs))
	if err != nil {
		t.Fatal(err)
	}
	sess, err := reviewdoc.Open(reviewdoc.NewMemStore(), l, reviewdoc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	vd := openFile(t, filepath.Join(t.TempDir(), "keymap.go"), newSrc)
	src := New(&memBuffers{docs: map[string]*view.Document{"keymap.go": vd}})
	t.Cleanup(src.Close)
	src.Update(sess.Doc(), Options{ClaimMore: claim.More})

	for _, cols := range []int{36, 40} {
		list := view.NewList(src, port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14})
		sf := textsurface.New(list, textsurface.Options{Cols: cols, Rows: 30})
		sf.Frame(time.Unix(1_000_000, 0))
		nameRow := -1
		var rows []string
		for r := range sf.Grid().Rows {
			row := sf.Grid().RowText(r)
			rows = append(rows, row)
			if nameRow < 0 && strings.Contains(row, "const CommandPalette") {
				nameRow = r
			}
		}
		list.Close()
		if nameRow < 0 {
			t.Fatalf("premise: heading not rendered at %d cols:\n%s", cols, strings.Join(rows, "\n"))
		}
		for r := nameRow + 1; r < len(rows) && r <= nameRow+4; r++ {
			if strings.Contains(rows[r], "70 names") || strings.Contains(rows[r], "… 70") {
				t.Errorf("at %d columns, heading name wrapped onto another row:\n  row %d: %q\n  row %d: %q",
					cols, nameRow, strings.TrimSpace(rows[nameRow]), r, strings.TrimSpace(rows[r]))
				break
			}
		}
	}
}
