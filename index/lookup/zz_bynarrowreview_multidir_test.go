package lookup_test

import "testing"

// Multiple candidate dirs for one import (go.work module beside vendor/, or
// overlapping module paths in go.work): when the real workspace module dir has
// a secondary build-tagged package main file (e.g. //go:build tools), pkgName
// returns "" and silently drops that dir from `in`, leaving len(in)==1 on the
// wrong dir.

func TestZZByNarrowReviewVendorBesideWorkModuleWithToolsFile(t *testing.T) {
	files := map[string]string{
		"go.work":                     "go 1.22\n\nuse (\n\t.\n\t./dep\n)\n",
		"go.mod":                      "module example.com/w\n\ngo 1.22\n",
		"dep/go.mod":                  "module example.com/dep\n",
		"dep/d.go":                    "package dep\n\nfunc New() {}\n",
		"dep/gen.go":                  "//go:build tools\n\npackage main\n\nfunc main() {}\n",
		"vendor/modules.txt":          "# example.com/dep v1.0.0\n## explicit\nexample.com/dep\n",
		"vendor/example.com/dep/d.go": "package dep\n\nfunc New() {}\n",
		"other/o.go":                  "package other\n\nfunc New() {}\n",
		"cmd/main.go": `package main

import "example.com/dep"

func main() { dep.New() }
`,
	}
	g, fast := nrRepo(t, files)
	got := nrClick(t, g, fast, files, "cmd/main.go", "dep.New()", "New", 1)
	if got == "vendor/example.com/dep/d.go" {
		t.Fatalf("dropped workspace module dir and narrowed to vendor copy: got %q", got)
	}
}

func TestZZByNarrowReviewWorkOverlapWithToolsFile(t *testing.T) {
	files := map[string]string{
		"go.work":              "go 1.22\n\nuse (\n\t.\n\t./staging/api\n\t./staging/two\n)\n",
		"go.mod":               "module example.com/w\n\ngo 1.22\n",
		"staging/api/go.mod":   "module example.com/api\n",
		"staging/api/two/t.go": "package two\n\nfunc Two() {}\n",
		"staging/two/go.mod":   "module example.com/api/two\n",
		"staging/two/t.go":     "package two\n\nfunc Two() {}\n",
		"staging/two/gen.go":   "//go:build tools\n\npackage main\n\nfunc main() {}\n",
		"cmd/main.go": `package main

import "example.com/api/two"

func main() { two.Two() }
`,
	}
	g, fast := nrRepo(t, files)
	got := nrClick(t, g, fast, files, "cmd/main.go", "two.Two()", "Two", 1)
	if got == "staging/api/two/t.go" {
		t.Fatalf("dropped staging/two and narrowed to wrong module staging/api/two: got %q", got)
	}
}
