package reviewcomp

import "testing"

// changed content, CR LF endings: endings changed and a line changed.
func cbrChangedCRLF(i int) string {
	return "package p\r\n\r\nfunc F" + string(rune('0'+i)) + "(x int) int { return " + string(rune('0'+i)) + " }\r\n"
}

// TestZZCrlfBinRevBinaryBackToCRLF: crlf -> binary -> crlf again. The
// head says "line endings changed" once the tint knows it, both sides.
func TestZZCrlfBinRevBinaryBackToCRLF(t *testing.T) {
	r := cbrSeven(t)
	r.write("a2.go", badgeBody(2, "crlf"), badgeBody(2, "crlf"))
	r.write("a3.go", badgeBody(3, "crlf"), badgeBody(3, "crlf"))
	r.write("a3.go", badgeBody(3, "binary"), badgeBody(3, "binary"))
	r.want("a3.go binary", "a3.go", []string{""})
	r.write("a3.go", badgeBody(3, "crlf"), badgeBody(3, "crlf"))
	r.settle()
	r.want("a3.go crlf again, settled", "a3.go", []string{"line endings changed"})
}

// TestZZCrlfBinRevBinaryBackToLF: crlf (settled, badged) -> binary -> a
// changed LF text: no badge, both sides, before and after settle.
func TestZZCrlfBinRevBinaryBackToLF(t *testing.T) {
	r := cbrSeven(t)
	r.write("a3.go", badgeBody(3, "crlf"), badgeBody(3, "crlf"))
	r.settle()
	r.want("premise", "a3.go", []string{"line endings changed"})
	r.write("a3.go", badgeBody(3, "binary"), badgeBody(3, "binary"))
	r.settle()
	r.want("binary, settled", "a3.go", []string{""})
	r.write("a3.go", badgeBody(3, "changed"), badgeBody(3, "changed"))
	r.want("lf again", "a3.go", []string{""})
	r.settle()
	r.want("lf again, settled", "a3.go", []string{""})
}

// TestZZCrlfBinRevTextBinTextTwice: text -> binary -> text over and
// over, settling in between, then two reloads with nothing changed.
func TestZZCrlfBinRevTextBinTextTwice(t *testing.T) {
	r := cbrSeven(t)
	for round := 0; round < 2; round++ {
		r.write("a3.go", cbrChangedCRLF(3), cbrChangedCRLF(3))
		r.settle()
		r.want("crlf+changed, settled", "a3.go", []string{"line endings changed"})
		r.write("a3.go", badgeBody(3, "binary"), badgeBody(3, "binary"))
		r.want("binary", "a3.go", []string{""})
		r.reload()
		r.reload()
		r.want("binary, two more reloads", "a3.go", []string{""})
		r.settle()
		r.want("binary, settled", "a3.go", []string{""})
	}
}

// TestZZCrlfBinRevLiveEndingsBack: a live tint reused across a reload
// (same base) while the endings changed back: crlf (badged) -> changed
// LF. Once settled no head says "line endings changed".
func TestZZCrlfBinRevLiveEndingsBack(t *testing.T) {
	r := cbrSeven(t)
	r.write("a3.go", cbrChangedCRLF(3), cbrChangedCRLF(3))
	r.settle()
	r.want("premise", "a3.go", []string{"line endings changed"})
	r.write("a3.go", badgeBody(3, "changed")+"// more\n", badgeBody(3, "changed")+"// more\n")
	r.settle()
	r.want("endings back, settled", "a3.go", []string{""})
}

// TestZZCrlfBinRevTwoRebuilds: the shrunk walk, then two rebuilds in a
// row with nothing changed.
func TestZZCrlfBinRevTwoRebuilds(t *testing.T) {
	r := cbrSeven(t)
	r.write("a2.go", badgeBody(2, "crlf"), badgeBody(2, "crlf"))
	r.write("a3.go", badgeBody(3, "crlf"), badgeBody(3, "crlf"))
	r.write("a3.go", badgeBody(3, "binary"), badgeBody(3, "binary"))
	r.whole.Update(r.doc, r.opts)
	r.whole.Update(r.doc, r.opts)
	r.want("two rebuilds", "a3.go", []string{""})
	r.want("two rebuilds, a2", "a2.go", cbrBadges(r.whole.Current(), "a2.go"))
	r.settle()
	r.want("settled", "a2.go", []string{"line endings changed"})
}
