package workspace

import (
	"flag"
	"os"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

func TestMain(m *testing.M) {
	testgit.ClearInherited()
	flag.Parse()
	if f := flag.Lookup("test.skip"); f != nil { // the skip list (zz_skips_test.go)
		v := f.Value.String()
		for _, name := range skipped {
			if v != "" {
				v += "|"
			}
			v += "^" + name + "$"
		}
		_ = f.Value.Set(v)
	}
	os.Exit(m.Run())
}
