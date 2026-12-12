package view

import (
	"os"
	"path/filepath"
	"testing"
)

// Last review of rule W (c11d29fef). BIG, a stuck
// state that editor does not have (there the second cmd-S writes).
//
// A tab is open on dir/a.go. The folder goes (a branch switch). The look
// asks "deleted"; the person reloads, which loads the absence and, under
// rule W, leaves the document with no base while it still holds the old
// folder. They take the text back (undo) and press cmd-S.
//
// With no base the save is an exclusive create by the path; the path has
// no folder, so the store answers "no such file or directory": a plain
// failure, no question, nothing armed. The look after it then raises the
// away question, whose words are "Save again to write it to dir/a.go",
// unarmed. The next cmd-S is not its answer (no base, not armed: the same
// exclusive create, the same failure), and so on for every press: the
// text can never be saved from the editor, under a question that says how.
func TestZZRWFReloadOfARemovedFolderThenCmdSNeverWrites(t *testing.T) {
	for _, c := range []struct {
		name string
		undo bool
		want string
	}{
		{"undo brings the text back", true, "mine theirs\n"},
		{"new text typed after the reload", false, "mine "},
	} {
		t.Run(c.name, func(t *testing.T) {
			top, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(top, "dir")
			p := filepath.Join(dir, "a.go")
			if err := os.Mkdir(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			writeAside(t, p, "theirs\n")
			d, _ := slOpen(t, p)

			if err := os.Rename(dir, filepath.Join(top, "dirOld")); err != nil {
				t.Fatal(err)
			}
			d.CheckDisk()
			d.WaitSave()
			if !d.DiskConflict() {
				sv, why := d.Status()
				t.Fatalf("premise: the look asks about the missing file: (%v, %q)", sv, why)
			}
			if err := d.TryReload(); err != nil {
				t.Fatalf("premise: the reload starts: %v", err)
			}
			d.WaitSave()
			if c.undo {
				if _, err := d.Hist.Undo(Human); err != nil {
					t.Fatal(err)
				}
				r39Type(t, d, "theirs", "mine ")
			} else {
				r39Type(t, d, "", "mine ")
			}

			// cmd-S, as often as a person would try, a look after each (the
			// watcher's).
			var said []string
			for range 4 {
				d.Save(false)
				d.WaitSave()
				d.CheckDisk()
				d.WaitSave()
				_, why := d.Status()
				said = append(said, why+" | "+d.SaveFailure())
			}
			got, err := os.ReadFile(p)
			if err != nil || string(got) != c.want {
				t.Fatalf("four cmd-S never wrote %s (%q, %v); modified=%v; what was said after each:\n%q", p, got, err, d.Modified(), said)
			}
		})
	}
}
