package view

import (
	"os"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/view/filestore"
)

// SMALL: Rule W promises that with no base, anything already at the path
// asks, "a symlink included, and is never followed". Local.Replace calls
// l.resolve(s, name) before namedAsIs, which follows a symlink at the final
// component: for a dangling symlink into a missing folder, a symlink loop,
// or a symlink to a directory, resolve returns ENOENT/ELOOP/ErrNotRegular
// instead of ErrOtherFile, so Document.write sets SaveFailed instead of
// raising the away question (DiskConflict is false and saving again never
// answers it).
func TestZZRWNobaseSymlinkToMissingDirOrLoopAsks(t *testing.T) {
	cases := []struct {
		name string
		mk   func(t *testing.T, p string)
	}{
		{"dangling symlink into missing dir", func(t *testing.T, p string) {
			if err := os.Symlink("no_such_subdir/target.go", p); err != nil {
				t.Fatal(err)
			}
		}},
		{"symlink loop", func(t *testing.T, p string) {
			if err := os.Symlink("a.go", p); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := filestore.Local{Poll: time.Hour}
			_, p, d := nbOpen(t, st)
			tc.mk(t, p)

			d.Save(false)
			d.WaitSave()

			if !d.DiskConflict() || !zzAsking(d) {
				sv, why := d.Status()
				t.Fatalf("SMALL: no-base save over %s did not raise the away question: Status=(%v, %q), DiskConflict=%v",
					tc.name, sv, why, d.DiskConflict())
			}
		})
	}
}
