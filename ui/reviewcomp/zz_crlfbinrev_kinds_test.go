package reviewcomp

import (
	"strings"
	"testing"
)

const cbrBOM = "\xef\xbb\xbf"

// TestZZCrlfBinRevBOMToBinary: a file that lost its byte order mark
// (badged once settled) turns binary: no badge, both sides.
func TestZZCrlfBinRevBOMToBinary(t *testing.T) {
	old, now := map[string]string{}, map[string]string{}
	for i, p := range badgeFiles {
		old[p] = badgeBody(i, "unchanged")
		v := "unchanged"
		if i < 4 {
			v = "changed"
		}
		now[p] = badgeBody(i, v)
	}
	old["a3.go"] = cbrBOM + badgeBody(3, "unchanged")
	now["a3.go"] = badgeBody(3, "changed")
	r := cbrNew(t, old, now, nil, Options{MaxFiles: 7})
	r.settle()
	r.want("premise", "a3.go", []string{"byte order mark changed"})
	r.write("a3.go", badgeBody(3, "binary"), badgeBody(3, "binary"))
	r.want("binary", "a3.go", []string{""})
	r.settle()
	r.want("binary, settled", "a3.go", []string{""})
}

// TestZZCrlfBinRevCopyToBinary: a3.go past MaxFiles (a copy), crlf and
// painted (badged), then binary: no badge, both sides; then crlf again.
func TestZZCrlfBinRevCopyToBinary(t *testing.T) {
	old, now := map[string]string{}, map[string]string{}
	for i, p := range badgeFiles {
		old[p] = badgeBody(i, "unchanged")
		v := "unchanged"
		if i < 4 {
			v = "changed"
		}
		now[p] = badgeBody(i, v)
	}
	r := cbrNew(t, old, now, nil, Options{MaxFiles: 1})
	r.write("a3.go", cbrChangedCRLF(3), cbrChangedCRLF(3))
	paint := func() {
		po5PaintCopy(t, r.patched.Current(), "a3.go")
		po5PaintCopy(t, r.whole.Current(), "a3.go")
		r.settle()
	}
	paint()
	r.want("premise, copy painted", "a3.go", []string{"line endings changed"})
	r.write("a3.go", badgeBody(3, "binary"), badgeBody(3, "binary"))
	r.want("binary copy", "a3.go", []string{""})
	r.settle()
	r.want("binary copy, settled", "a3.go", []string{""})
	r.write("a3.go", cbrChangedCRLF(3), cbrChangedCRLF(3))
	paint()
	r.want("crlf copy again, painted", "a3.go", []string{"line endings changed"})
}

// TestZZCrlfBinRevApproxToBinary: a3.go's diff is a verified fallback
// ("diff approximate, line endings changed"), then a3.go turns binary:
// no badge, both sides.
func TestZZCrlfBinRevApproxToBinary(t *testing.T) {
	withDiff(t, replaceAll)
	r := cbrSeven(t)
	r.write("a3.go", cbrChangedCRLF(3), cbrChangedCRLF(3))
	r.settle()
	got := cbrBadges(r.whole.Current(), "a3.go")
	if len(got) != 1 || !strings.HasPrefix(got[0], "diff approximate") {
		t.Fatalf("premise: a3.go head badges %q, want diff approximate", got)
	}
	r.want("premise", "a3.go", got)
	r.write("a3.go", badgeBody(3, "binary"), badgeBody(3, "binary"))
	r.wantBadges("binary, before settle (diffs off the UI goroutine)", "a3.go", []string{""})
	r.settle()
	r.want("binary, settled", "a3.go", []string{""})
}

// TestZZCrlfBinRevHugeAfterCRLF: a3.go crlf (badged) then past the
// change set's HugeBytes (not read as text): no badge, both sides.
func TestZZCrlfBinRevHugeAfterCRLF(t *testing.T) {
	r := cbrSeven(t)
	r.write("a3.go", badgeBody(3, "crlf"), badgeBody(3, "crlf"))
	r.settle()
	r.want("premise", "a3.go", []string{"line endings changed"})
	big := strings.Repeat("// pad pad pad pad pad pad pad pad pad pad pad pad pad pad pad pad\r\n", (21<<20)/68)
	r.write("a3.go", badgeBody(3, "crlf")+big, badgeBody(3, "crlf")+big)
	r.want("huge", "a3.go", []string{""})
	r.settle()
	r.want("huge, settled", "a3.go", []string{""})
}
