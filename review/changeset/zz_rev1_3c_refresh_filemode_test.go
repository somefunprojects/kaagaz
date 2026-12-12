package changeset

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func rev1Seen(cs *ChangeSet) string {
	var b strings.Builder
	for _, fc := range cs.Files {
		b.WriteString(fmt.Sprintf("%v %s->%s mode=%o->%o changes=%d",
			fc.Status, fc.OldPath, fc.NewPath, fc.Old.Mode, fc.New.Mode, len(fc.Changes)))
		for _, c := range fc.Changes {
			b.WriteString(fmt.Sprintf(" [%v]", c.Kind))
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// R117 B 3c review (round 1): Refresh under core.fileMode=false disagrees with
// cold Load. Load honours git's mode (core.fileMode=false -> 100644), whereas
// Refresh reads raw disk permission bits (100755) via w.readEntry and compares
// e.Mode == base.Entries[p].Mode, emitting a phantom mode change on edit and a
// phantom mode-only row when reverted to base content.
func TestZZRev1_3c_RefreshFileModeFalse(t *testing.T) {
	r := newRepoT(t)
	r.write("a.sh", "echo 1\n")
	base := r.commit()
	r.git("config", "core.fileMode", "false")
	if err := os.Chmod(filepath.Join(r.dir, "a.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.write("a.sh", "echo 2\n")

	ctx := context.Background()
	cs, err := Load(ctx, r.dir, base, "", Options{Git: testGit})
	if err != nil {
		t.Fatal(err)
	}

	r.write("a.sh", "echo 3\n")
	gotEdit, err := cs.Refresh(ctx, []string{"a.sh"}, nil, nil)
	if err != nil {
		t.Fatalf("Refresh on edit: %v", err)
	}
	coldEdit, err := Load(ctx, r.dir, base, "", Options{Git: testGit})
	if err != nil {
		t.Fatal(err)
	}
	if gs, cs := rev1Seen(gotEdit), rev1Seen(coldEdit); gs != cs {
		t.Errorf("core.fileMode=false edit differs from cold Load:\nrefresh:\n%scold:\n%s", gs, cs)
	}

	r.write("a.sh", "echo 1\n")
	gotRev, err := cs.Refresh(ctx, []string{"a.sh"}, nil, nil)
	if err != nil {
		t.Fatalf("Refresh on revert: %v", err)
	}
	coldRev, err := Load(ctx, r.dir, base, "", Options{Git: testGit})
	if err != nil {
		t.Fatal(err)
	}
	if gs, cs := rev1Seen(gotRev), rev1Seen(coldRev); gs != cs {
		t.Errorf("core.fileMode=false revert differs from cold Load:\nrefresh:\n%scold:\n%s", gs, cs)
	}
}
