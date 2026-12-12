package pathkind

import "testing"

// HasSegment is case-insensitive, so TestData/x.bin is Tests and
// VENDOR/x.go is Generated, but IsDoc, IsTest, and IsGenerated are
// case-sensitive and misclassify common uppercase filenames like
// README.MD, NOTES.TXT, DOCS/guide.go, Foo.Test.tsx, and foo.PB.go.
func TestUppercaseDocsTestsAndGeneratedMisclassified(t *testing.T) {
	for p, want := range map[string]Group{
		"README.MD":     Docs,
		"CHANGELOG.MD":  Docs,
		"NOTES.TXT":     Docs,
		"INSTALL.RST":   Docs,
		"DOCS/guide.go": Code, // manager ruling (3), 2026-11-26: a .go file under docs/ is Code (superseded Docs)
		"Foo.Test.tsx":  Tests,
		"Bar.Spec.ts":   Tests,
		"Test_foo.py":   Tests,
	} {
		if got := GroupOf(p); got != want {
			t.Errorf("GroupOf(%q) = %v, want %v", p, got, want)
		}
	}
	for _, p := range []string{"api/foo.PB.go", "web/app.MIN.JS"} {
		if !IsGenerated(p) {
			t.Errorf("IsGenerated(%q) = false, want true", p)
		}
	}
}
