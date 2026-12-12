package ui

import "testing"

// Reviewer (rev-tabs-b), promise 4's classify rules read as globs:
// *_test.* is any name ending "_test" before an extension, wherever the
// dots are; README/LICENSE/CHANGELOG-like names include the common
// LICENSE-MIT, LICENSE.APACHE, COPYING.LESSER forms.
func TestRevTabsBClassifyGlobs(t *testing.T) {
	for p, want := range map[string]resultClass{
		"pkg/my.module_test.go": classTests, // *_test.*
		"a.b_test.py":           classTests, // *_test.*
		"LICENSE-MIT":           classDocs,
		"LICENSE-APACHE":        classDocs,
		"COPYING.LESSER":        classDocs,
		"spec.md":               classDocs, // not *.spec.*: docs
		"testdata/README.md":    classData, // pathkind.Kind: non-source under testdata
		"contest/latest.go":     classCode,
		"testament/x.go":        classCode,
	} {
		if got := classify(p); got != want {
			t.Errorf("%s: %s, want %s", p, classNames[got], classNames[want])
		}
	}
}
