package ui

// Review of R81 option N (rev-r81-n): the one run-time check must pass on
// ordinary trees. A check that fails on real input puts the warning up for
// good and counts every mark as not read (promise 4: "one run-time test:
// every changed hunk is in exactly one item").

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// A file the editor cannot read (no permission), put
// there before the window opened and never changed, raises the warning on
// every build: it never clears, and every mark of every other item counts
// as not read for good. The item for that file already says it cannot be
// read and cannot be marked; the builder's reading ("ledger.Verify failure
// also raises the warning") makes it a second run-time test that fails on
// ordinary trees. (A FIFO, a special file, is the control: it does not
// warn.)
func TestZZRevR81NUnreadableFileDoesNotWarnForever(t *testing.T) {
	for name, put := range map[string]func(r *r77Rig, p string) error{
		"no permission": func(r *r77Rig, p string) error {
			r.write("locked", "secret\n")
			return os.Chmod(p, 0)
		},
		"fifo": func(r *r77Rig, p string) error { return syscall.Mkfifo(p, 0o644) },
	} {
		t.Run(name, func(t *testing.T) {
			r := newR77(t, func(r *r77Rig) {
				p := filepath.Join(r.o.Root, "locked")
				if err := put(r, p); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { os.Chmod(p, 0o644) })
			})
			r.change(1)
			r.reload()
			d := r.w.rv.shown
			if d == nil {
				t.Fatalf("no review: %q", r.w.rv.err)
			}
			if err := d.Covered(); err != nil {
				t.Errorf("%s, never changed, raises the warning: %v", name, err)
			}
		})
	}
}
