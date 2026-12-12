package testrig

import (
	"strings"
	"testing"
)

// h5: the comment box's limit line shows at 320 px (40 cells of 8 px):
// a paste over the limit is refused and the box's head says so, whole
// (wrapped: the file pane is half the window).
func TestH5LimitLineAtNarrowWidth(t *testing.T) {
	over := strings.Repeat("a", 64<<10+5)
	sc, err := ParseText("h5-limit.txt", `size 40 16
loop
goto "package geometry"
key cmd-k
expect caret-in == comment
paste "`+over+`"
expect frame ~ "64 KB"
expect frame ~ "limit: 5 B"
expect frame ~ "    over"
expect frame !~ "lim…"
expect message ~ "64 KB limit"
type "short"
expect frame !~ "limit: 5 B"
`)
	if err != nil {
		t.Fatal(err)
	}
	RunScenario(t, sc, Options{})
}
