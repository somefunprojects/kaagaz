package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestZZOrdPlacesGroupedConstDropsEllipsis checks that kgz review places
// keeps an ellipsis before the name count when a grouped const's first name is
// 19-20 runes (e.g. "const LongFirstConstName00" + "30 names" in MaxPlace 36).
func TestZZOrdPlacesGroupedConstDropsEllipsis(t *testing.T) {
	var b strings.Builder
	b.WriteString("package p\n\nconst (\n\tLongFirstConstName00 = 0\n")
	for i := 1; i < 30; i++ {
		fmt.Fprintf(&b, "\tLongC%02d = %d\n", i, i)
	}
	b.WriteString(")\n")
	r := newCustomOrderRig(t, map[string]string{"keys.go": b.String(), "keep.txt": "ok\n"}, "keep.txt", func(root string) {
		now := strings.Replace(b.String(), "LongC15 = 15", "LongC15 = 150", 1)
		if err := os.WriteFile(filepath.Join(root, "keys.go"), []byte(now), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	got := r.places()
	for _, line := range strings.Split(strings.TrimSpace(got), "\n") {
		cols := strings.Split(line, "\t")
		if len(cols) < 3 {
			t.Fatalf("bad places line: %q", line)
		}
		if !strings.Contains(cols[1], "…") {
			t.Errorf("grouped const decl %q dropped ellipsis before count", cols[1])
		}
	}
}
