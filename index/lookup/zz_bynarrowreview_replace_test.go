package lookup_test

import "testing"

// go.mod and go.work replace directives with vendor/: skipping replace lines
// and checking only "." prefixes in vendor/modules.txt lets narrow jump to the
// stale or duplicate vendor/ copy instead of keeping the list.

func TestZZByNarrowReviewReplaceAbsVendor(t *testing.T) {
	files := map[string]string{
		"go.mod":                      "module example.com/m\n\ngo 1.22\n\nreplace example.com/dep => /abs/path/third/dep\n",
		"vendor/modules.txt":          "# example.com/dep v0.0.0-00010101000000-000000000000 => /abs/path/third/dep\n## explicit\nexample.com/dep\n",
		"vendor/example.com/dep/d.go": "package dep\n\nfunc New() {}\n",
		"third/dep/go.mod":            "module example.com/dep\n",
		"third/dep/d.go":              "package dep\n\nfunc New() {}\n",
		"other/o.go":                  "package other\n\nfunc New() {}\n",
		"a.go": `package m

import "example.com/dep"

func f() { dep.New() }
`,
	}
	g, fast := nrRepo(t, files)
	got := nrClick(t, g, fast, files, "a.go", "dep.New()", "New", 1)
	if got == "vendor/example.com/dep/d.go" {
		t.Fatalf("narrowed to vendor copy despite absolute-path local replace in vendor/modules.txt: got %q", got)
	}
}

func TestZZByNarrowReviewReplaceGoModStaleVendor(t *testing.T) {
	files := map[string]string{
		"go.mod":                      "module example.com/m\n\ngo 1.22\n\nreplace example.com/dep => ./third/dep\n",
		"vendor/modules.txt":          "# example.com/dep v1.0.0\n## explicit\nexample.com/dep\n",
		"vendor/example.com/dep/d.go": "package dep\n\nfunc New() {}\n",
		"third/dep/go.mod":            "module example.com/dep\n",
		"third/dep/d.go":              "package dep\n\nfunc New() {}\n",
		"other/o.go":                  "package other\n\nfunc New() {}\n",
		"a.go": `package m

import "example.com/dep"

func f() { dep.New() }
`,
	}
	g, fast := nrRepo(t, files)
	got := nrClick(t, g, fast, files, "a.go", "dep.New()", "New", 1)
	if got == "vendor/example.com/dep/d.go" {
		t.Fatalf("narrowed to stale vendor copy despite go.mod local replace: got %q", got)
	}
}

func TestZZByNarrowReviewReplaceGoWorkWithVendor(t *testing.T) {
	files := map[string]string{
		"go.work":                     "go 1.22\n\nuse .\n\nreplace example.com/dep => ./third/dep\n",
		"go.mod":                      "module example.com/m\n\ngo 1.22\n",
		"vendor/modules.txt":          "# example.com/dep v1.0.0\n## explicit\nexample.com/dep\n",
		"vendor/example.com/dep/d.go": "package dep\n\nfunc New() {}\n",
		"third/dep/go.mod":            "module example.com/dep\n",
		"third/dep/d.go":              "package dep\n\nfunc New() {}\n",
		"other/o.go":                  "package other\n\nfunc New() {}\n",
		"a.go": `package m

import "example.com/dep"

func f() { dep.New() }
`,
	}
	g, fast := nrRepo(t, files)
	got := nrClick(t, g, fast, files, "a.go", "dep.New()", "New", 1)
	if got == "vendor/example.com/dep/d.go" {
		t.Fatalf("narrowed to vendor copy despite go.work local replace: got %q", got)
	}
}
