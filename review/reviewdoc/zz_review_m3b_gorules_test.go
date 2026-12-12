package reviewdoc

// Adversarial review of M3 as built (ruling R25). Classes: builder and
// checker agreeing on a wrong answer (both count), and a declaration key
// that names another declaration on the other side (review/gounits numbers
// repeated keys per side: "var _", "var _#2", "func init", "func init#2").
// The defects are in review/gounits and check_go.go; they are tested here,
// through the document, where the lane and the proof are decided.

import (
	"testing"

	"github.com/somefunprojects/kaagaz/review/gounits"
)

func zzM3bDoc(t *testing.T, path, before, after string, o Options) *Doc {
	t.Helper()
	d, err := Build(build(t, gounits.Split(synth(t, "base1", tree{path: []byte(before)}, tree{path: []byte(after)}))), nil, o)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// class: builder and checker agree on a wrong answer. "Error check
// removed" is a count of comparisons of an error with nil per declaration,
// in the builder (syntax tree) and in the checker (tokens) alike. An agent
// that drops the check of one call and adds a check of another in the same
// function leaves the count at 2: the write's error is now ignored, no rule
// says so, both implementations agree, and the item is in Logic with
// "nothing suspicious found".
func TestZZReviewM3bErrorCheckDroppedWhileAnotherIsAdded(t *testing.T) {
	const before = `package store

import "os"

func save(path string, data []byte) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		return err
	}
	return f.Close()
}
`
	const after = `package store

import "os"

func save(path string, data []byte) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	f.Write(data)
	if err := f.Sync(); err != nil {
		return err
	}
	return f.Close()
}
`
	d := zzM3bDoc(t, "store/save.go", before, after, Options{})
	if err := d.Covered(); err != nil {
		t.Fatalf("not proved: %v", err)
	}
	it := find(t, d, "store/save.go", "f.Write(data)")
	if it.Lane != Decisions || !hasSignal(it, gounits.SigErrRemoved) {
		t.Errorf("the check of f.Write's error is gone (another call's check was added, so the count is unchanged): lane %v, reasons %v; want Decisions with %q",
			it.Lane, it.Reasons, gounits.SigErrRemoved)
	}
}

// class: wrong fact from a key that names another declaration. Three
// drivers register themselves with "var _ = register(...)": keys "var _",
// "var _#2", "var _#3" in the base. The agent deletes the first. In the
// target the second is now "var _", so the rules compare the deleted
// declaration with its neighbour, find the same interface, and say
// nothing: no "declaration removed", lane Logic, "nothing suspicious".
func TestZZReviewM3bRemovedDeclarationWithARepeatedKey(t *testing.T) {
	const before = `package db

var _ = register("postgres")
var _ = register("mysql")
var _ = register("sqlite")

func register(name string) bool { return true }
`
	const after = `package db

var _ = register("mysql")
var _ = register("sqlite")

func register(name string) bool { return true }
`
	d := zzM3bDoc(t, "db/drivers.go", before, after, Options{})
	if err := d.Covered(); err != nil {
		t.Fatalf("not proved: %v", err)
	}
	it := find(t, d, "db/drivers.go", `register("postgres")`)
	if it.Lane != Decisions || !hasSignal(it, gounits.SigRemoved) {
		t.Errorf("a declaration was deleted (the postgres driver is no longer registered): lane %v, reasons %v; want Decisions with %q",
			it.Lane, it.Reasons, gounits.SigRemoved)
	}
}

// class: a mechanical proof that holds for the wrong reason. The agent
// adds a second init above the existing one (spaced differently, with a
// comment): the driver is now registered twice. The new function takes the
// key "func init", the builder compares it with the base's "func init" (the
// old one, which is "func init#2" in the target), finds equal tokens and
// calls an added function "comments only", Verified mechanical. The checker
// refuses, so nothing is hidden, but the whole document loses its proof
// over an honest change. Deleting one of two such inits does the same.
func TestZZReviewM3bAddedFunctionProvedCommentsOnly(t *testing.T) {
	const one = `package db

func init() {
	register("postgres")
}

func register(name string) {}
`
	const two = `package db

// init registers the driver.
func init() {
	register( "postgres" )
}

func init() {
	register("postgres")
}

func register(name string) {}
`
	for _, c := range []struct{ name, before, after, text string }{
		{"added", one, two, `+func init() {`},
		{"deleted", two, one, `-func init() {`},
	} {
		d := zzM3bDoc(t, "db/init.go", c.before, c.after, Options{})
		it := find(t, d, "db/init.go", c.text)
		if it.Lane > Logic {
			t.Errorf("%s: a whole function %s is in %v: %v", c.name, c.name, it.Lane, it.Reasons)
		}
		if err := d.Covered(); err != nil {
			t.Errorf("%s: the document of an honest change is not proved: %v", c.name, err)
		}
	}
}
