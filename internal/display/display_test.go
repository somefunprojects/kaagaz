package display

import (
	"testing"
	"unicode"
)

func TestSafe(t *testing.T) {
	for in, want := range map[string]string{
		"plain\ttext\nnext":            "plain\ttext\nnext",
		"\x1b]0;pwned\x07ok":           `\x1b]0;pwned\x07ok`,
		"rm -rf \u202efdp.txt":         `rm -rf \u{202e}fdp.txt`,
		"a\x00b\x7fc\u0085d":           `a\x00b\x7fc\x85d`,
		"bad \xff byte":                `bad \xff byte`,
		"tag \U000E0041 bom \ufeff":    `tag \u{e0041} bom \u{feff}`,
		"sep\u2028para\u2029shy\u00ad": `sep\u{2028}para\u{2029}shy\u{00ad}`,
		`C:\path` + "\r":               `C:\path\x0d`,
		"héllo 世界":                     "héllo 世界",
	} {
		if got := Safe(in); got != want {
			t.Errorf("Safe(%q) = %q, want %q", in, got, want)
		}
		if got := Safe(Safe(in)); got != Safe(in) {
			t.Errorf("Safe is not idempotent on %q: %q", in, got)
		}
	}
}

func TestSafeLeavesNothingUnsafe(t *testing.T) {
	var all []rune
	for r := rune(0); r < 0x30000; r++ {
		all = append(all, r)
	}
	all = append(all, 0xe0001, 0xe007f)
	for _, r := range Safe(string(all)) {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || unicode.Is(unicode.Cf, r)) {
			t.Fatalf("Safe left %U", r)
		}
	}
}
