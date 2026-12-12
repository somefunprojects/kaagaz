package lookup_test

// Failing review tests for t3/cold-outside round 2 (e38f04283).
//
// Each case is an import under a module path of the build (by prefix) whose
// package the index can never hold: its dir is not in the worktree's index.
// beyond() judges it inside, so a cold click answers by name with the
// same-named definitions found elsewhere (a wrong INSIDE) instead of waiting
// for gopls. One cheap rule covers all three: an import is inside only when
// the dir it names (under the module's dir) holds an indexed .go file.

import (
	"testing"
	"time"

	. "github.com/somefunprojects/kaagaz/index/lookup"
)

func coR2Waits(t *testing.T, files map[string]string, file, needle, word string) {
	t.Helper()
	res, _ := coWalk(t, files, file, needle, word, true, 5*time.Second, false)
	if places(res) != "other/o.go:3:6" || res.Notes[len(res.Notes)-1] != NoteWalkedLoading {
		t.Fatalf("got %q %q, want gopls's place and %q", places(res), res.Notes, NoteWalkedLoading)
	}
}

// A gitignored generated package (protobuf, mocks, sqlc output: on disk for
// gopls and the build, left out of the index by the ignore rules) under the
// module's own path. The index can never hold it, as with encoding/json, yet
// the click lists every other Config in the repo.
func TestZZColdOutsideR2GitignoredGeneratedPackage(t *testing.T) {
	coR2Waits(t, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.22\n",
		".gitignore":  "gen/\n",
		"gen/pb/p.go": "package pb\n\ntype Config struct{}\n",
		"other/o.go":  "package other\n\ntype Config struct{}\n",
		"a.go":        "package m\n\nimport \"example.com/m/gen/pb\"\n\nvar _ pb.Config\n",
	}, "a.go", "pb.Config", "Config")
}

// A v1 module importing its own next major version (a compatibility shim):
// example.com/m/v2/json is under "example.com/m" by prefix, but no v2 dir is
// in the worktree; go resolves it to the dependency example.com/m/v2.
func TestZZColdOutsideR2V1ImportsOwnV2(t *testing.T) {
	coR2Waits(t, map[string]string{
		"go.mod":     "module example.com/m\n\ngo 1.22\n\nrequire example.com/m/v2 v2.0.0\n",
		"other/o.go": "package other\n\nfunc Marshal() {}\n",
		"a.go":       "package m\n\nimport \"example.com/m/v2/json\"\n\nfunc f() { json.Marshal() }\n",
	}, "a.go", "json.Marshal()", "Marshal")
}

// A dotless module path that is a standard library root ("net", "image",
// "database", "log" for an in-house service): go resolves net/http to the
// standard library (checked: go list net/http in such a module gives
// GOROOT's dir), but beyond() calls it inside by prefix.
func TestZZColdOutsideR2ModuleNamedLikeStdRoot(t *testing.T) {
	coR2Waits(t, map[string]string{
		"go.mod":      "module net\n\ngo 1.22\n",
		"other/o.go":  "package other\n\nfunc Get() {}\n",
		"cmd/main.go": "package main\n\nimport \"net/http\"\n\nfunc main() { _ = http.Get }\n",
	}, "cmd/main.go", "http.Get", "Get")
}

// The same with a single-element standard library path: a module named
// "fmt" and import "fmt" (p == mp).
func TestZZColdOutsideR2ModuleNamedFmt(t *testing.T) {
	coR2Waits(t, map[string]string{
		"go.mod":     "module fmt\n\ngo 1.22\n",
		"other/o.go": "package other\n\nfunc Println() {}\n",
		"cmd/x.go":   "package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println() }\n",
	}, "cmd/x.go", "fmt.Println()", "Println")
}
