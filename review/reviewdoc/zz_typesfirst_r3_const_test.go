package reviewdoc

import (
	"slices"
	"testing"
)

// Reviewer r3 (Opus 5.5). The promise moves "const blocks that are
// clearly an enum of Kind or pkg.Kind". A single typed constant (a
// permission, a timeout, a size limit) is not an enum, and a section whose
// only changes are such a constant and functions has no changed type: it
// must be byFiles' layout row for row.
func TestZZTypesFirstR3SingleTypedConstNotEnum(t *testing.T) {
	for name, z := range map[string][]string{
		"file mode": {`import "os"`, "func Other() {}", "const perm os.FileMode = 0o644"},
		"duration":  {`import "time"`, "func Other() {}", "const timeout time.Duration = 5 * time.Second"},
		"local":     {"func Other() {}", "const limit Size = 1 << 20"},
	} {
		t.Run(name, func(t *testing.T) {
			base, target := tfCase("println(1)", z...)
			got, want := tfOpen(t, base, target), tfByFiles(t, base, target)
			if !slices.Equal(got, want) {
				t.Fatalf("a single typed const moved as an enum:\ngot:  %q\nwant: %q", got, want)
			}
		})
	}
}
