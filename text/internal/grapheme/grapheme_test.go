package grapheme

import "testing"

func TestJoined(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"e", "́", true},                   // combining acute
		{" ", "́", true},                   // a mark joins whatever precedes it
		{"क", "ि", true},                   // Devanagari spacing mark (Mc)
		{"👍", "\U0001F3FD", true},          // skin tone modifier
		{"👨‍", "👩", true},                  // ZWJ sequence
		{"👨", "‍", true},                   // ZWJ extends
		{"\U0001F1EB", "\U0001F1F7", true}, // regional indicators (flag)
		{"\r", "\n", true},
		{"ᄀ", "ᅡ", true},  // Hangul L + V
		{"가", "ᆨ", true},  // LV + T
		{"각", "ᆨ", true},  // LVT + T
		{"각", "ᅡ", false}, // LVT + V breaks
		{"a", "b", false},
		{"a", " ", false},
		{"\n", "a", false},
		{"", "́", false},
		{"✓", "x", false},
	} {
		if got := Joined(c.a, c.b); got != c.want {
			t.Errorf("Joined(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestSameWord(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"a", "b", true}, {"_", "x", true}, {"9", "a", true}, {"e\u0301", "x", true},
		{"a", " ", false}, {"(", "a", false}, {"a", "-", false}, {"😀", "a", false},
		{"", "a", false}, {"e", "\u0301", true},
	} {
		if got := SameWord(c.a, c.b); got != c.want {
			t.Errorf("SameWord(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}
