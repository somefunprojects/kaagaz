package changeset

import (
	"strings"
	"testing"
)

func TestIsBinaryGitRuleAndWindow(t *testing.T) {
	lateNul := append([]byte(strings.Repeat("line of ascii text\n", 500)), 0, '\n') // NUL past byte 8000
	bomAt8000 := append([]byte("\xef\xbb\xbf"), []byte(strings.Repeat("x", 7997))...)
	bomAt8000 = append(bomAt8000, 0, '\n') // NUL at raw byte 8000
	bomAt7999 := append([]byte("\xef\xbb\xbf"), []byte(strings.Repeat("x", 7996))...)
	bomAt7999 = append(bomAt7999, 0, '\n') // NUL at raw byte 7999

	cases := []struct {
		name string
		data []byte
		want bool
	}{
		{"empty", nil, false},
		{"ascii_lf", []byte("hello\nworld\n"), false},
		{"utf8_crlf", []byte("hello\r\ncafé\r\n"), false},
		{"utf8_bom", []byte("\xef\xbb\xbfhello\n"), false},
		{"utf8_lone_cr", []byte("a\rb\n"), false},
		{"early_nul", []byte("hello\x00world"), true},
		{"png", []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"), true},
		{"late_nul_past_8000", lateNul, false},
		{"bom_nul_at_raw_8000", bomAt8000, false},
		{"bom_nul_at_raw_7999", bomAt7999, true},
		{"ctrl_over_30pct_no_nul", []byte("\x01\x02\x03\x04\x05\x06a\n"), false},
		{"utf8_bom_then_ctrl_no_nul", []byte("\xef\xbb\xbf\x01\x02\x03\x04\x05\x06a\n"), false},
		{"latin1_no_nul", []byte("package p\n// caf\xe9\n"), false},
		{"utf16le_bom_ascii_has_nul", []byte{0xff, 0xfe, 'h', 0, 'i', 0, '\n', 0}, true},
		{"utf16be_bom_nonascii_no_nul", []byte{0xfe, 0xff, 0x65, 0xe5, 0x67, 0x2c}, false},
	}
	for _, tc := range cases {
		if got := IsBinary(tc.data); got != tc.want {
			t.Errorf("%s: IsBinary = %v, want %v", tc.name, got, tc.want)
		}
	}
}
