package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Agreed interface: a binary file prints as "path\tbinary: not a stop" (or
// names "binary: not a stop"), not "whole file: not a stop".
func TestZZNeonOrderBinaryPlaces(t *testing.T) {
	base := map[string]string{"keep.txt": "ok\n"}
	r := newCustomOrderRig(t, base, "keep.txt", func(root string) {
		if err := os.WriteFile(filepath.Join(root, "img.bin"), []byte{0, 1, 2, 0xff, 0xfe}, 0o644); err != nil {
			t.Fatal(err)
		}
	})
	got := r.places()
	if !strings.Contains(got, "binary: not a stop") {
		t.Fatalf("binary place did not print \"binary: not a stop\": got %q", got)
	}
}
