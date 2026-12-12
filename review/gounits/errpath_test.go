package gounits

import (
	"strings"
	"testing"
)

// The class rule for error handling (ruling R36): a statement of an error
// path changed or gone, or a result newly assigned to blank, is a
// suspicion; statements gained are points; a local renamed throughout,
// and code that names no error, are nothing.
func TestErrChange(t *testing.T) {
	wrap := func(body string) []byte {
		return []byte("func save(f file, head, data, foot []byte) error {\n" + body + "}\n")
	}
	const checked = "\tif err := f.Write(data); err != nil {\n\t\treturn err\n\t}\n\treturn f.Close()\n"
	for _, c := range []struct {
		name, before, after, signal string
		suspect                     bool
	}{
		{"unchanged", checked, checked, "", false},
		{"respaced", checked, strings.ReplaceAll(checked, "; ", ";   "), "", false},
		{"branch returns nil", checked, strings.Replace(checked, "return err", "return nil", 1), SigErrHandling, true},
		{"comparison inverted", checked, strings.Replace(checked, "!=", "==", 1), SigErrHandling, true},
		{"check narrowed", checked, strings.Replace(checked, "err != nil {", "err != nil && errors.Is(err, errFull) {", 1), SigErrHandling, true},
		{"result to blank", checked, strings.Replace(checked, "\treturn f.Close()\n", "\t_ = f.Close()\n\treturn nil\n", 1), SigErrHandling, true},
		{"blank in a range is no discard", "\tuse(data)\n", "\tfor _, b := range bytesOf(data) {\n\t\tuse(b)\n\t}\n", "", false},
		{"wrap verb", "\tif err := f.Write(data); err != nil {\n\t\treturn fmt.Errorf(\"save: %w\", err)\n\t}\n", "\tif err := f.Write(data); err != nil {\n\t\treturn fmt.Errorf(\"save: %v\", err)\n\t}\n", SigErrHandling, true},
		{"another existing name checked", checked, strings.Replace(checked, "f.Write(data)", "f.Write(foot)", 1), SigErrHandling, true},
		{"check removed", checked, "\tf.Write(data)\n\treturn f.Close()\n", SigErrHandling, true},
		{"else of an error branch", "\tif err != nil {\n\t\treturn err\n\t} else {\n\t\tlog(1)\n\t}\n", "\tif err != nil {\n\t\treturn err\n\t} else {\n\t\tlog(2)\n\t}\n", SigErrHandling, true},
		{"check added", "\tf.Write(data)\n\treturn f.Close()\n", checked, SigErrAdded, false},
		{"check added before another", checked, "\tif err := f.Write(head); err != nil {\n\t\treturn err\n\t}\n" + checked, SigErrAdded, false},
		{"local renamed throughout", "\tn, err := f.Write(data)\n\tif err != nil {\n\t\treturn wrap(n, err)\n\t}\n\tlog(n)\n", "\tcount, err := f.Write(data)\n\tif err != nil {\n\t\treturn wrap(count, err)\n\t}\n\tlog(count)\n", "", false},
		{"no error named", "\tlog(1)\n\treturn f.Close()\n", "\tlog(2)\n\treturn f.Close()\n", "", false},
		{"literal in a header", "\tif err := f.Do(func() error { return nil }); err != nil {\n\t\treturn err\n\t}\n", "\tif err := f.Do(func() error { return errStop }); err != nil {\n\t\treturn err\n\t}\n", SigErrHandling, true},
	} {
		sig, suspect, ev := errChange(wrap(c.before), wrap(c.after))
		if sig != c.signal || suspect != c.suspect {
			t.Errorf("%s: %q suspect=%v (%s); want %q suspect=%v", c.name, sig, suspect, ev, c.signal, c.suspect)
		}
	}
	// The signature is not an error path: its change has its own signal.
	if sig, _, _ := errChange([]byte("func f(a int) error {\n\treturn nil\n}\n"), []byte("func f(a, b int) error {\n\treturn nil\n}\n")); sig != "" {
		t.Errorf("a changed signature is %q", sig)
	}
}
