package view

import (
	"fmt"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// The text view's key strings read and write F1..F12 with any modifiers;
// "f10" is never "f1" and a "0".
func TestFKeyStrokesRoundTrip(t *testing.T) {
	mods := []string{"", "shift-", "cmd-", "alt-", "ctrl-", "cmd-alt-", "ctrl-alt-shift-cmd-"}
	for n := 1; n <= 12; n++ {
		for _, m := range mods {
			spec := fmt.Sprintf("%sf%d", m, n)
			st, err := parseStroke(spec)
			if err != nil || st.key != port.FKeys[n-1] {
				t.Fatalf("parseStroke(%q) = %+v %v", spec, st, err)
			}
			back, err := parseStroke(st.String())
			if err != nil || back != st {
				t.Fatalf("%q -> %q -> %+v %v", spec, st.String(), back, err)
			}
			upper, err := parseStroke(fmt.Sprintf("%sF%d", m, n))
			if err != nil || upper != st {
				t.Fatalf("upper case %q: %+v %v", spec, upper, err)
			}
		}
	}
	if st, err := parseStroke("f13"); err == nil {
		t.Errorf("f13 read as %+v", st)
	}
}
