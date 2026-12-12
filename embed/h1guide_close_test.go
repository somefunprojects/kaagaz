package embed

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// README section 6, step 2, and Close's doc: SaveAll saves as cmd-S does
// (R39(1)): the person's text wins over a change made on disk, Err stays
// nil; a file found deleted may be left unsaved, and is then reported.
func TestH1GuideCloseOverDisk(t *testing.T) {
	edit := func(t *testing.T) (*rig, string) {
		r := newRig(t, Options{Root: localRoot(t)})
		r.open("a.go", Lines{From: 1, To: 1})
		r.sf.key(port.KeyUp, port.ModCmd)
		r.typeOK("// edit\n")
		r.state("dirty", func(s State) bool { return s.Dirty })
		return r, filepath.Join(r.ed.root, "a.go")
	}
	t.Run("changed on disk: the person's text wins", func(t *testing.T) {
		r, p := edit(t)
		if err := os.WriteFile(p, []byte("package a // theirs\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		rep := r.saveAllClose() // R95: SaveAll, then Close
		if rep.err != nil {
			t.Fatalf("Err = %v, want nil (R39(1): the save goes over the change)", rep.err)
		}
		if len(rep.unsaved) != 0 {
			t.Fatalf("Unsaved() after Done = %q, want none", rep.unsaved)
		}
		b, _ := os.ReadFile(p)
		if !strings.HasPrefix(string(b), "// edit\n") || strings.Contains(string(b), "theirs") {
			t.Fatalf("file after Close = %q, want the person's text, not the other writer's line", b)
		}
	})
	t.Run("deleted on disk: reported if not saved", func(t *testing.T) {
		r, p := edit(t)
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
		rep := r.saveAllClose() // R95: SaveAll, then Close
		b, rerr := os.ReadFile(p)
		switch {
		case rerr == nil: // the editor saw the deletion first: cmd-S's answer "mine" creates it
			if !strings.HasPrefix(string(b), "// edit\n") || rep.err != nil {
				t.Fatalf("recreated %q, Err %v", b, rep.err)
			}
		default:
			if !errors.Is(rep.err, ErrUnsaved) {
				t.Fatalf("not saved, Err = %v, want ErrUnsaved", rep.err)
			}
			if len(rep.unsaved) != 1 || !strings.HasSuffix(rep.unsaved[0], "a.go") {
				t.Fatalf("Unsaved() = %q, want a.go", rep.unsaved)
			}
		}
	})
}
