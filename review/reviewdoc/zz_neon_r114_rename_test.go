package reviewdoc

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/gounits"
)

// BIG: Item.Section() checks pathkind.IsGenerated on OldPath as well as
// NewPath, unlike isTestPath (which uses itemPath, i.e., NewPath when
// present) and gitlist (which checks the target path). Renaming a generated
// or vendored file into a hand-written production path (or into a test path)
// therefore leaves the new live production file buried in SectionGenerated.
func TestZZNeonR114RenameOutOfGeneratedStaysInGenerated(t *testing.T) {
	src := "package app\n\nfunc Serve() int { return 1 }\n"
	edited := strings.Replace(src, "1", "2", 1)

	cs := synth(t, "base-r114-rename",
		tree{"main.go": []byte("package main\n")},
		tree{"main.go": []byte("package main\n\nvar v = 1\n")},
	)
	cs.Files = append(cs.Files,
		hydRenamedFile(t, "vendor/lib/client.go", "internal/client.go", src, edited),
		hydRenamedFile(t, "gen/foo_gen.go", "app/foo.go", src, edited),
		hydRenamedFile(t, "gen/bar_gen.go", "app/bar_test.go", src, edited),
	)
	d, err := Build(build(t, gounits.Split(cs)), nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Covered(); err != nil {
		t.Fatalf("premise: not covered: %v", err)
	}

	for p, want := range map[string]Section{
		"internal/client.go": SectionCode,
		"app/foo.go":         SectionCode,
		"app/bar_test.go":    SectionTests,
	} {
		it := byPath(t, d, p)
		if got := it.Section(); got != want {
			t.Errorf("renamed to %s (from %s): Item.Section() = %v, want %v", p, it.OldPath, got, want)
		}
	}
}
