package view

import "testing"

// Reviewer (be-enter, promise 2: "the file's own unit"). A file indented
// with four spaces throughout, with one continuation line aligned by two:
// the file's unit is four, and enter after "h() {" must add four. The unit
// is the smallest run of spaces (detectIndent), so it adds two. VS Code and
// Sublime count the steps between lines and take the most common.
func TestZZEnterRevUnitIsTheCommonStep(t *testing.T) {
	src := "const x = a\n  .b()\nclass A {\n    f() {\n        return a\n    }\n    g() {\n        return 1\n    }\n    h() {|\n    }\n}\n"
	x := enterAt(t, src)
	x.wantAt("const x = a\n  .b()\nclass A {\n    f() {\n        return a\n    }\n    g() {\n        return 1\n    }\n    h() {\n        |\n    }\n}\n")
}
