package mbuf

import (
	"strings"
)

func (v *revView) hasAAA() bool { return strings.Contains(v.text("f4"), "AAA ") }
