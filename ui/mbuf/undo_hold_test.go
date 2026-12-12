package mbuf

import (
	"strings"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
)

func rowOf(g *textsurface.Grid, needle string) int {
	for r := 0; r < g.Rows; r++ {
		if strings.Contains(g.RowText(r), needle) {
			return r
		}
	}
	return -1
}
