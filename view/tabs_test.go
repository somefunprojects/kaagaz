package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Where a line's indentation ends decides guide or glyph (tabs.go).
func TestTabLead(t *testing.T) {
	for _, c := range []struct {
		s    string
		sign bool
		want int
	}{
		{"\tx := 1\t// mid", false, 1},
		{"    \ty", false, 5},
		{"\t\t", false, 2},
		{"-\treturn x", false, 0},
		{"-\treturn x", true, 2},
		{"+ \tx", true, 3},
		{"x\t", true, 0},
		{"", true, 0},
	} {
		if got := leadOf(c.s, c.sign); got != c.want {
			t.Errorf("leadOf(%q, %v) = %d, want %d", c.s, c.sign, got, c.want)
		}
	}
}

// Tabs are listed by the layout, whichever path built it.
func TestLayoutListsTabs(t *testing.T) {
	c := NewShapeCache()
	s := fakeShaper{W: 8}
	for _, tc := range []struct {
		text string
		adv  float32
		want []int32
	}{
		{"a\tb\t", 32, []int32{1, 3}},
		{"\t\tx", 32, []int32{0, 1}},
		{"plain", 32, nil},
		{"a\tb", tabsAreBlanks, []int32{1}},
	} {
		ll := c.Layout(s, tc.text, port.FontSpec{Family: "Mono", Size: 14}, tc.adv)
		if len(ll.Tabs) != len(tc.want) {
			t.Fatalf("%q: tabs %v, want %v", tc.text, ll.Tabs, tc.want)
		}
		for i := range tc.want {
			if ll.Tabs[i] != tc.want[i] {
				t.Errorf("%q: tabs %v, want %v", tc.text, ll.Tabs, tc.want)
			}
		}
	}
}
