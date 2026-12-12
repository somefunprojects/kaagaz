package reviewdoc

import (
	"fmt"
	"testing"
)

// A type named in a composite literal inside an array length expression
// (e.g. [unsafe.Sizeof(Header{})]byte) is a type reference of the declaration
// and must place Header before Buf.
func TestZZTypesFirstR2ArrayLenCompositeLit(t *testing.T) {
	ver := func(v int) tree {
		return tree{
			"p/a.go": goFile("p", `import "unsafe"`, fmt.Sprintf("type Buf [unsafe.Sizeof(Header{})]byte // %d", v)),
			"p/z.go": goFile("p", fmt.Sprintf("type Header struct{ n int } // %d", v)),
		}
	}
	rows := tfOpen(t, ver(1), ver(2))
	tfBefore(t, rows, "p/z.go:type Header", "p/a.go:type Buf")
}
