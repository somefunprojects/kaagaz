package reviewdoc

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gounits"
)

// TestRepositoryHistorySplit runs this repository's own history through
// the Go units: every change set split by declaration, the ledger verified
// (the pieces rebuild the target byte for byte), and the document proved,
// so the checker's token-scanning second implementation agrees with the
// builder's syntax trees on thousands of real declarations.
func TestRepositoryHistorySplit(t *testing.T) {
	if testing.Short() {
		t.Skip("loads the whole history")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	out, err := testgit.Command("", "rev-parse", "HEAD").Output()
	if err != nil {
		t.Skip("not a clone")
	}
	head := strings.TrimSpace(string(out))
	for _, r := range [][2]string{{realBase, realFirst}, {realFirst, realSecond}, {realSecond, head}} {
		if err := testgit.Command("", "cat-file", "-e", r[0]+"^{commit}").Run(); err != nil {
			t.Skipf("commit %s is not in this clone", r[0])
		}
		cs, err := changeset.Load(context.Background(), filepath.Join("..", ".."), r[0], r[1], changeset.Options{})
		if err != nil {
			t.Fatal(err)
		}
		split := gounits.Split(cs)
		l := build(t, split)
		d, err := Build(l, nil, Options{Task: "reviewdoc rank Check"})
		if err != nil {
			t.Fatal(err)
		}
		if err := d.Covered(); err != nil {
			t.Fatalf("%.7s..%.7s: not proved: %v", r[0], r[1], err)
		}
		lanes, goItems, cut := map[Lane]int{}, 0, len(split.Changes())-len(cs.Changes())
		for _, it := range d.Items {
			lanes[it.Lane]++
			if len(it.Decls) > 0 {
				goItems++
			}
		}
		t.Logf("%.7s..%.7s: %d items (%d in Go declarations), %d hunks cut more, lanes %v", r[0], r[1], len(d.Items), goItems, cut, lanes)
		if goItems == 0 {
			t.Errorf("%.7s..%.7s: no item has a Go declaration", r[0], r[1])
		}
	}
}
