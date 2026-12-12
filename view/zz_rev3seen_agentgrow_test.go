package view

import (
	"fmt"
	"strings"
)

// rev3-tf-seen1: text no frame painted, quoted under a selection that is
// "his" by the one rule.

func rev3sLines(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "line %03d\n", i)
	}
	return b.String()
}
