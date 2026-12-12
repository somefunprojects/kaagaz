package reviewcomp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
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

// groupedBlock is ui/keymap.go's shape: a const block of 70 names, skip
// left out.
func groupedBlock(skip string) string {
	var b strings.Builder
	b.WriteString("package ui\n\nconst (\n")
	for i := range 70 {
		name := fmt.Sprintf("CmdName%02d", i)
		switch i {
		case 0:
			name = "CmdComment"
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

// The owner's case ("uhhh what?"): one name removed from a 70-name const
// block. The item's head names it on one row, at a narrow pane too, and
// the whole list is on no row; the "in:" line, the full keys, is not a row
// either. The keys stay the identity: a tick made on the item holds over a
// reload, and the call order puts the block where its keys put it (before
// the function that mentions one of its names).
func TestGroupedConstHeadOneRow(t *testing.T) {
	root := t.TempDir()
	write := func(rel, s string) {
		if err := os.WriteFile(filepath.Join(root, rel), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const use0 = "package ui\n\nfunc Run() string {\n\treturn \"\"\n}\n"
	const use1 = "package ui\n\nfunc Run() string {\n\treturn CmdComment\n}\n"
	write("keymap.go", groupedBlock(""))
	write("run.go", use0)
	baseID := gitCommitBase(t, root)
	keymapNew := groupedBlock("CmdShowUnread")
	write("keymap.go", keymapNew)
	write("run.go", use1)
	load := func() *ledger.Ledger {
		cs, err := changeset.Load(context.Background(), root, baseID, "", changeset.Options{Git: diskGit})
		if err != nil {
			t.Fatal(err)
		}
		l, err := ledger.Build(gounits.Split(cs))
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	sess, err := reviewdoc.Open(reviewdoc.NewMemStore(), load(), reviewdoc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	find := func(doc *reviewdoc.Doc, p string) (*reviewdoc.Item, int) {
		for i, it := range reviewdoc.CallOrder(doc.Items) {
			if it.NewPath == p {
				return it, i
			}
		}
		t.Fatalf("premise: no item of %s", p)
		return nil, 0
	}
	doc := sess.Doc()
	it, at := find(doc, "keymap.go")
	_, runAt := find(doc, "run.go")
	if len(it.Decls) != 1 || !strings.HasPrefix(it.Decls[0], "const CmdComment,CmdName01,") || strings.Count(it.Decls[0], ",") != 69 {
		t.Fatalf("identity moved: Decls %q, want the base key of all 70 names", it.Decls)
	}
	if at > runAt {
		t.Errorf("call order: the block at %d after Run at %d, which mentions CmdComment", at, runAt)
	}
	orderKey := func(doc *reviewdoc.Doc, c reviewdoc.ContentID) string {
		ks := reviewdoc.OrderKeys(doc.Items)
		for i, x := range doc.Items {
			if x.Content == c {
				return ks[i]
			}
		}
		return ""
	}
	key0 := orderKey(doc, it.Content)
	if !strings.HasSuffix(key0, "\x00"+it.Decls[0]) {
		t.Errorf("order key %q is not the file and its keys", key0)
	}

	// the tick, over a reload
	if err := sess.Mark(it.Content); err != nil {
		t.Fatal(err)
	}
	if err := sess.Reload(load()); err != nil {
		t.Fatal(err)
	}
	doc = sess.Doc()
	it2, at2 := find(doc, "keymap.go")
	_, runAt2 := find(doc, "run.go")
	if it2.State != reviewdoc.Reviewed || it2.Content != it.Content {
		t.Errorf("the tick did not hold: state %v, content %v → %v", it2.State, it.Content, it2.Content)
	}
	if at2 != at || runAt2 != runAt || orderKey(doc, it2.Content) != key0 {
		t.Errorf("call order moved: %d,%d → %d,%d", at, runAt, at2, runAt2)
	}

	// the head
	vd := openFile(t, filepath.Join(t.TempDir(), "keymap.go"), keymapNew)
	rd := openFile(t, filepath.Join(t.TempDir(), "run.go"), use1)
	src := New(&memBuffers{docs: map[string]*view.Document{"keymap.go": vd, "run.go": rd}})
	t.Cleanup(src.Close)
	snap := src.Update(doc, Options{ClaimMore: claim.More}) // as the pane has it: the reasons behind More
	hid, ok := snap.Head(it2.Content)
	if !ok {
		t.Fatal("premise: no head for the block")
	}
	idx, _ := snap.Index(hid)
	var place string
	for _, c := range snap.Item(idx).Head.Cells {
		if c.Role == view.CellPlace {
			place = c.Text
		}
	}
	const want = "const CmdComment … 70 names"
	if place != want {
		t.Errorf("place %q, want %q", place, want)
	}
	for i := 0; i < snap.Len(); i++ {
		if hd := snap.Item(i).Head; hd != nil {
			for _, c := range hd.Cells {
				if strings.Contains(c.Text, "CmdName01") {
					t.Errorf("a row says the list: %q", c.Text)
				}
			}
		}
	}

	// one row at a narrow pane: the whole name on the row it starts on
	for _, cols := range []int{44, 60, 120} {
		l := view.NewList(src, port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14})
		sf := textsurface.New(l, textsurface.Options{Cols: cols, Rows: 30})
		sf.Frame(time.Unix(1_000_000, 0))
		var rows []string
		found := false
		for r := range sf.Grid().Rows {
			row := sf.Grid().RowText(r)
			rows = append(rows, row)
			if strings.Contains(row, "const CmdComment") {
				found = strings.Contains(row, want)
			}
		}
		l.Close()
		if !found {
			t.Errorf("at %d columns the name is not whole on one row:\n%s", cols, strings.Join(rows, "\n"))
		}
		if slices.ContainsFunc(rows, func(r string) bool { return strings.Contains(r, "CmdName01") && !strings.Contains(r, "=") }) {
			t.Errorf("at %d columns a row lists the names", cols)
		}
	}
}
