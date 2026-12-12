package goplsclient

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// SMALL: Client.Rename deduplicates documentChanges by raw URI string only and
// never merges or checks overlaps across two distinct URIs resolving to the
// same absPath (e.g. file:///dir/a.go and file://localhost/dir/a.go).
func TestZZRevRenameRejectsOverlappingEditsAcrossAliasURIs(t *testing.T) {
	dir := evalTempDir(t)
	f := filepath.Join(dir, "a.go")
	src := "package p\nfunc Foo() {}\n"
	if err := os.WriteFile(f, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	uri1, err := PathToURI(f)
	if err != nil {
		t.Fatal(err)
	}
	uri2 := strings.Replace(uri1, "file:///", "file://localhost/", 1)

	c := startRenameMock(t, func(json.RawMessage) (any, *RPCError) {
		return map[string]any{
			"changes": map[string]any{
				uri1: []map[string]any{{
					"range":   map[string]any{"start": map[string]any{"line": 1, "character": 5}, "end": map[string]any{"line": 1, "character": 8}},
					"newText": "Bar",
				}},
				uri2: []map[string]any{{
					"range":   map[string]any{"start": map[string]any{"line": 1, "character": 6}, "end": map[string]any{"line": 1, "character": 8}},
					"newText": "Baz",
				}},
			},
		}, nil
	})
	defer func() { _ = c.Close() }()

	edits, err := c.Rename(context.Background(), Position{Path: f, Line: 1, Col: 5}, "Bar")
	if err == nil {
		t.Fatalf("expected overlapping edits across alias URIs to be rejected, got %+v", edits)
	}
}
