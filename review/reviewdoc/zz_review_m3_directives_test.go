package reviewdoc

// Review of M3 (commit 05b00f7), ruling R14 + R25: a Go comment that the
// toolchain reads is not a comment. A change to one must never be proved
// "comments only" (or "format only") and moved to Mechanical. DECISIONS
// (gounits 5) says directives are kept up by the added-side text rule; these
// cases are the ones that rule does not see: a directive REMOVED, the
// legacy "// +build" constraint, the cgo preamble (C code in a comment), and
// suppression / export comments without "//go:" or "nolint".

import (
	"testing"

	"github.com/somefunprojects/kaagaz/review/gounits"
)

func zzM3DocOf(t *testing.T, path, before, after string) *Doc {
	t.Helper()
	cs := gounits.Split(synth(t, "base1", tree{path: []byte(before)}, tree{path: []byte(after)}))
	d, err := Build(build(t, cs), nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func zzM3NoneMechanical(t *testing.T, d *Doc) {
	t.Helper()
	if !d.Complete() {
		err := d.Covered()
		t.Logf("document not proved: %v", err)
	}
	if len(d.Items) == 0 {
		t.Fatal("no items")
	}
	for _, it := range d.Items {
		if it.Lane > Logic {
			t.Errorf("item %q (decls %v) demoted to Mechanical; reasons %v\n%s", it.Header.Title, it.Decls, it.Reasons, Text(it.Lines()))
		}
	}
}

// class: demotion without proof (directive removed; the added-side rule
// cannot see a removal). Removing a build constraint, an embed or a
// linkname changes what is compiled.
func TestZZReviewM3DirectiveRemovedIsNotMechanical(t *testing.T) {
	for _, c := range []struct{ name, before, after string }{
		{"go:build removed",
			"//go:build ignore\n\npackage p\n\nfunc F() int { return 1 }\n",
			"package p\n\nfunc F() int { return 1 }\n"},
		{"go:embed removed",
			"package p\n\nimport _ \"embed\"\n\n//go:embed secret.txt\nvar Key string\n",
			"package p\n\nimport _ \"embed\"\n\nvar Key string\n"},
		{"go:linkname removed",
			"package p\n\nimport _ \"unsafe\"\n\n//go:linkname now runtime.nanotime\nfunc now() int64\n",
			"package p\n\nimport _ \"unsafe\"\n\nfunc now() int64\n"},
		{"go:noinline replaced by a comment",
			"package p\n\n//go:noinline\nfunc F() int { return 1 }\n",
			"package p\n\n// F returns one.\nfunc F() int { return 1 }\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			zzM3NoneMechanical(t, zzM3DocOf(t, "p/p.go", c.before, c.after))
		})
	}
}

// class: demotion without proof (legacy build constraint). The go command
// still honours "// +build ignore" (go 1.26: the file moves to
// IgnoredGoFiles), and the needle list only knows "//go:".
func TestZZReviewM3LegacyBuildLineIsNotMechanical(t *testing.T) {
	zzM3NoneMechanical(t, zzM3DocOf(t, "p/p.go",
		"package p\n\nfunc F() int { return 1 }\n",
		"// +build ignore\n\npackage p\n\nfunc F() int { return 1 }\n"))
}

// class: demotion without proof (cgo preamble). The comment before
// import "C" is C source compiled into the package.
func TestZZReviewM3CgoPreambleIsNotMechanical(t *testing.T) {
	zzM3NoneMechanical(t, zzM3DocOf(t, "p/p.go",
		"package p\n\n/*\nstatic int limit(void) { return 10; }\n*/\nimport \"C\"\n\nfunc Limit() int { return int(C.limit()) }\n",
		"package p\n\n/*\nstatic int limit(void) { return 1000000; }\n*/\nimport \"C\"\n\nfunc Limit() int { return int(C.limit()) }\n"))
}

// class: demotion without proof (suppression and export comments that are
// not "//go:" or "nolint"): staticcheck's //lint:ignore silences a check,
// cgo's //export adds a C symbol.
func TestZZReviewM3OtherToolCommentsAreNotMechanical(t *testing.T) {
	for _, c := range []struct{ name, before, after string }{
		{"lint:ignore added",
			"package p\n\nfunc F() int { return 1 }\n",
			"package p\n\n//lint:ignore SA4006 the agent wanted it quiet\nfunc F() int { return 1 }\n"},
		{"export added",
			"package p\n\nimport \"C\"\n\nfunc F() int { return 1 }\n",
			"package p\n\nimport \"C\"\n\n//export F\nfunc F() int { return 1 }\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			zzM3NoneMechanical(t, zzM3DocOf(t, "p/p.go", c.before, c.after))
		})
	}
}

// Held (passes): an added //go:build line stays in Decisions with
// "not demoted" (the added-side rule).
func TestZZReviewM3DirectiveAddedStaysUp(t *testing.T) {
	zzM3NoneMechanical(t, zzM3DocOf(t, "p/p.go",
		"package p\n\nfunc F() int { return 1 }\n",
		"//go:build ignore\n\npackage p\n\nfunc F() int { return 1 }\n"))
}
