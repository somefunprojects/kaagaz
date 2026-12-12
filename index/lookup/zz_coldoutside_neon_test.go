package lookup_test

// Failing review tests for t3/cold-outside (d2ee361ed).
//
// Each case below is valid Go where a cold click on pkg.Name refers to an
// import outside the build's module paths ("encoding/json"), yet beyond()
// returns false and LookupFast answers by name instead of waiting for gopls.

import (
	"testing"
	"time"

	. "github.com/somefunprojects/kaagaz/index/lookup"
)

// Explicit alias to an outside import alongside an unaliased inside import
// whose path suggests the same qualifier (valid Go: the inside package's
// clause is myjson, not json). beyond() checks assumed() on the inside import
// and returns false, overriding the explicit alias to "encoding/json".
func TestZZColdOutsideNeonExplicitAliasOutsideWithCollidingInsideImport(t *testing.T) {
	files := map[string]string{
		"go.mod":     "module example.com/m\n\ngo 1.22\n",
		"json/j.go":  "package myjson\n\nfunc Keep() {}\n",
		"other/o.go": "package other\n\nfunc Marshal() {}\n",
		"a.go": `package m

import (
	json "encoding/json"
	"example.com/m/json"
)

func f() {
	json.Marshal(nil)
	myjson.Keep()
}
`,
	}
	res, _ := coWalk(t, files, "a.go", "json.Marshal(nil)", "Marshal", true, 5*time.Second, false)
	if places(res) != "other/o.go:3:6" || res.Notes[len(res.Notes)-1] != NoteWalkedLoading {
		t.Fatalf("explicit alias outside: got %q %q, want gopls place and %q", places(res), res.Notes, NoteWalkedLoading)
	}
}

// Unaliased stdlib "encoding/json" alongside an inside /v1 package whose
// package clause is v1 (valid Go, common in k8s-style trees). assumed() maps
// "example.com/m/json/v1" to "json", and beyond() returns false on the first
// inside match instead of taking the safe side (waiting for gopls).
func TestZZColdOutsideNeonStdlibWithInsideV1CollidingAssumed(t *testing.T) {
	files := map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.22\n",
		"json/v1/j.go": "package v1\n\nfunc Keep() {}\n",
		"other/o.go":   "package other\n\nfunc Marshal() {}\n",
		"a.go": `package m

import (
	"encoding/json"
	"example.com/m/json/v1"
)

func f() {
	json.Marshal(nil)
	v1.Keep()
}
`,
	}
	res, _ := coWalk(t, files, "a.go", "json.Marshal(nil)", "Marshal", true, 5*time.Second, false)
	if places(res) != "other/o.go:3:6" || res.Notes[len(res.Notes)-1] != NoteWalkedLoading {
		t.Fatalf("stdlib with inside /v1: got %q %q, want gopls place and %q", places(res), res.Notes, NoteWalkedLoading)
	}
}

// Unaliased stdlib "encoding/json" alongside an inside dashed package whose
// package clause is jsonutil (valid Go). assumed() truncates "json-util" at
// '-' to "json", and beyond() returns false instead of waiting for gopls.
func TestZZColdOutsideNeonStdlibWithInsideDashedCollidingAssumed(t *testing.T) {
	files := map[string]string{
		"go.mod":         "module example.com/m\n\ngo 1.22\n",
		"json-util/u.go": "package jsonutil\n\nfunc Keep() {}\n",
		"other/o.go":     "package other\n\nfunc Marshal() {}\n",
		"a.go": `package m

import (
	"encoding/json"
	"example.com/m/json-util"
)

func f() {
	json.Marshal(nil)
	jsonutil.Keep()
}
`,
	}
	res, _ := coWalk(t, files, "a.go", "json.Marshal(nil)", "Marshal", true, 5*time.Second, false)
	if places(res) != "other/o.go:3:6" || res.Notes[len(res.Notes)-1] != NoteWalkedLoading {
		t.Fatalf("stdlib with inside dashed: got %q %q, want gopls place and %q", places(res), res.Notes, NoteWalkedLoading)
	}
}

// A worktree with go.work having no use directives (e.g. `go work init` ->
// "go 1.22") alongside go.mod: workUses() returns a non-nil empty map, so
// mains() ignores go.mod and returns len(mods)==0, causing beyond() to return
// false and answer stdlib "encoding/json" by name instead of waiting.
func TestZZColdOutsideNeonEmptyGoWorkWaitsForStdlib(t *testing.T) {
	files := map[string]string{
		"go.work":    "go 1.22\n",
		"go.mod":     "module example.com/m\n\ngo 1.22\n",
		"other/o.go": "package other\n\nfunc Marshal() {}\n",
		"a.go":       "package m\n\nimport \"encoding/json\"\n\nfunc f() { json.Marshal(nil) }\n",
	}
	res, _ := coWalk(t, files, "a.go", "json.Marshal(nil)", "Marshal", true, 5*time.Second, false)
	if places(res) != "other/o.go:3:6" || res.Notes[len(res.Notes)-1] != NoteWalkedLoading {
		t.Fatalf("empty go.work: got %q %q, want gopls place and %q", places(res), res.Notes, NoteWalkedLoading)
	}
}
