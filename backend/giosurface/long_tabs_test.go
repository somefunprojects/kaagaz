package giosurface

import (
	"math/rand"
	"strings"
	"testing"
)

// Real shaper: tabs in a long line go to the line's tab stops in every
// piece, not only in the first (they were up to a tab width off), and a
// line of decomposed Hangul or of flags in runs is where the whole line's
// layout puts it.
func TestLongLineTabsAndClustersCaretX(t *testing.T) {
	r := rand.New(rand.NewSource(2))
	var tabs strings.Builder
	words := strings.Fields("the quick brown fox jumps over a lazy dog, étude naïve 中文 and more")
	for tabs.Len() < 20<<10 {
		tabs.WriteString(words[r.Intn(len(words))])
		if r.Intn(12) == 0 {
			tabs.WriteByte('\t')
		} else {
			tabs.WriteByte(' ')
		}
	}
	var flags strings.Builder
	for flags.Len() < 12<<10 {
		for k := r.Intn(700); k > 0; k-- {
			flags.WriteRune(rune(0x1f1e6 + r.Intn(26)))
		}
		flags.WriteString("x")
	}
	for name, line := range map[string]string{
		"tabs":              tabs.String(),
		"decomposed Hangul": strings.Repeat("한글", 700),
		"flags in runs":     flags.String(),
	} {
		bad, total, worst, at := zzr3Compare(t, line, len(line))
		if bad > 0 {
			t.Errorf("%s: %d of %d sampled caret stops are more than 0.75 px from where the whole line's layout puts them; worst %.2f px at column %d", name, bad, total, worst, at)
		}
	}
}
