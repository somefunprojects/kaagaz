package fyneembed

import (
	"flag"
	"os"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// skipped is reviewer tests whose premise a ruling removed, skipped by name
// (the files stay byte-identical). Each has its reason here and in
// embed/fyne/DECISIONS.md.
var skipped = []string{}

func TestMain(m *testing.M) {
	testgit.ClearInherited()
	flag.Parse()
	if f := flag.Lookup("test.skip"); f != nil {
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
