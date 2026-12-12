package view

import (
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/selection"
)

// Review (select2, promise 3): a caret just before an opening quote or just
// after a closing one gets the quoted string as a step. In everyday code
// the quote touches a bracket or a comma, and the first press takes the
// punctuation run across the quote ("(\"", "\","): the string is never a
// step on the way out.
func TestRevSelect2QuoteNextToPunctuation(t *testing.T) {
	for _, c := range []struct{ src, want string }{
		{`fmt.Println(|"hi")`, `"hi"`},
		{`fmt.Println("hi"|)`, `"hi"`},
		{`return "a"|, nil`, `"a"`},
		{`m[|"k"]`, `"k"`},
		{`x = "a"|;`, `"a"`},
		{`a := []string{|"x", "y"}`, `"x"`},
		{`os.Getenv(|"HOME")`, `"HOME"`},
	} {
		at := strings.Index(c.src, "|")
		text := strings.Replace(c.src, "|", "", 1) + "\n"
		x := newHarness(t, text)
		x.setSel(0, selection.Caret(at))
		var steps []string
		for range 6 {
			if x.doArgs("select.expand", Args{}) != Done {
				break
			}
			r := x.ed.Selections().Main()
			steps = append(steps, text[r.From():r.To()])
		}
		inner := c.want[1 : len(c.want)-1]
		if !slices.Contains(steps, c.want) && !slices.Contains(steps, inner) {
			t.Errorf("%s: expand steps %q never give the string %s", c.src, steps, c.want)
		}
	}
}
