package reviewdoc

// Third adversarial review of M3 (ruling R25: an honest but careless agent
// on a cheap model). Round 2 found "error check removed" to be a count that
// cancels, and repeated declaration keys ("func init", "var _") naming the
// wrong declaration; the fix counts per error source and pairs repeats by
// content. These are siblings of the same two classes: did the fix close
// the class or the case?

import (
	"testing"
)

// class: an error that was handled is now lost, and no rule says so
// (builder and checker agree, the item is in Logic with "nothing
// suspicious found"). The rule is still a count of comparisons of an error
// with nil, now per source. Every case below loses an error while each
// source's count stays what it was. Each is one line a cheap model writes
// to "make it pass". None needs types to see: the comparison's operator,
// what its branch returns, a blank assignment and the wrap verb are tokens.
func TestZZReviewM3cErrorLostWithoutACountChange(t *testing.T) {
	wrap := func(body string) string {
		return "package store\n\nfunc save(f file, head, data, foot []byte) error {\n" + body + "}\n"
	}
	const checked = "\tif err := f.Write(data); err != nil {\n\t\treturn err\n\t}\n\treturn f.Close()\n"
	for _, c := range []struct{ name, before, after, text, what string }{
		{"the branch returns nil", checked,
			"\tif err := f.Write(data); err != nil {\n\t\treturn nil\n\t}\n\treturn f.Close()\n",
			"return nil", "the write's error is checked and then dropped: the function reports success"},
		{"the comparison is inverted", checked,
			"\tif err := f.Write(data); err == nil {\n\t\treturn err\n\t}\n\treturn f.Close()\n",
			"err == nil", "!= became ==: a failed write goes on, a good one returns early"},
		{"the check is narrowed with errors.Is", checked,
			"\tif err := f.Write(data); err != nil && errors.Is(err, errFull) {\n\t\treturn err\n\t}\n\treturn f.Close()\n",
			"errors.Is", "every error but one is now ignored"},
		{"a returned error is assigned to blank", checked,
			"\tif err := f.Write(data); err != nil {\n\t\treturn err\n\t}\n\t_ = f.Close()\n\treturn nil\n",
			"_ = f.Close()", "Close's error was returned and is now thrown away"},
		{"the wrap verb changes", "\tif err := f.Write(data); err != nil {\n\t\treturn fmt.Errorf(\"save: %w\", err)\n\t}\n\treturn f.Close()\n",
			"\tif err := f.Write(data); err != nil {\n\t\treturn fmt.Errorf(\"save: %v\", err)\n\t}\n\treturn f.Close()\n",
			"save: %v", "%w became %v: callers' errors.Is and errors.As stop matching"},
		// The round-2 case itself, with the two calls being of one callee:
		// the source is the text up to "(", so f.Write is one source and
		// the count still cancels (DECISIONS.md lists it as a doubt).
		{"dropped and added checks of the same callee",
			"\tif _, err := f.Write(head); err != nil {\n\t\treturn err\n\t}\n\tif _, err := f.Write(data); err != nil {\n\t\treturn err\n\t}\n\treturn f.Close()\n",
			"\tif _, err := f.Write(head); err != nil {\n\t\treturn err\n\t}\n\tf.Write(data)\n\tif _, err := f.Write(foot); err != nil {\n\t\treturn err\n\t}\n\treturn f.Close()\n",
			"f.Write(data)", "the check of the data write is gone; a check of a new write of the same method keeps the count at 2"},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := zzM3bDoc(t, "store/save.go", wrap(c.before), wrap(c.after), Options{})
			if err := d.Covered(); err != nil {
				t.Fatalf("not proved: %v", err)
			}
			it := find(t, d, "store/save.go", c.text)
			if it.Lane != Decisions {
				t.Errorf("%s: lane %v, reasons %v; want a suspicion about the error (Decisions)", c.what, it.Lane, it.Reasons)
			}
		})
	}
}

// class: a repeated key, paired by content, proves the wrong thing. Go
// runs a file's init functions, and its "var _ = register(..)"
// initializers, in the order they are written. The agent moves one above
// the other (the default is now set before the driver it names is
// registered). Pairing by content finds each function unchanged, so the
// builder calls both items "format only", Verified mechanical: a change of
// behaviour demoted. The checker refuses, so nothing is hidden, but, as in
// round 2, the whole document of an honest change loses its proof. Content
// pairing forgot what the key's number stood for: the order.
func TestZZReviewM3cReorderedRepeatedDeclarationsProvedFormatOnly(t *testing.T) {
	const reg = "func init() {\n\tregister(\"postgres\")\n}\n"
	const def = "func init() {\n\tsetDefault(\"postgres\")\n}\n"
	const va, vb, vc = "var _ = register(\"postgres\")\n", "var _ = register(\"mysql\")\n", "var _ = register(\"sqlite\")\n"
	for _, c := range []struct{ name, before, after string }{
		{"func init", "package db\n\n" + reg + "\n" + def, "package db\n\n" + def + "\n" + reg},
		{"var _", "package db\n\n" + va + vb + vc, "package db\n\n" + vc + va + vb},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := zzM3bDoc(t, "db/init.go", c.before, c.after, Options{})
			for _, it := range d.Items {
				if it.Lane > Logic {
					t.Errorf("the order of initialization changed and item %v is in %v: %v", it.Decls, it.Lane, it.Reasons)
				}
			}
			if err := d.Covered(); err != nil {
				t.Errorf("the document of an honest change is not proved: %v", err)
			}
		})
	}
}
