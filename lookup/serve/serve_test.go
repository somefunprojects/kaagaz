package serve

import (
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// An editor rooted at sub/ of the worktree: hits under it become
// root-relative, the others External with their full path, and said.
func TestRootedPaths(t *testing.T) {
	r := rooted{top: "/w", sub: "sub/"}
	v, _ := r.fix(wire.LookupResult{
		Groups: []wire.HitGroup{{Hits: []wire.LookupHit{{Path: "sub/x.go"}, {Path: "other/y.go"}, {Path: "/go/src/fmt/print.go", External: true}, {Path: "subway/z.go"}}}},
	}, nil)
	h := v.Groups[0].Hits
	if h[0].Path != "x.go" || h[0].External ||
		h[1].Path != filepath.Join("/w", "other", "y.go") || !h[1].External ||
		h[2].Path != "/go/src/fmt/print.go" ||
		h[3].Path != filepath.Join("/w", "subway", "z.go") || !h[3].External ||
		len(v.Notes) != 1 {
		t.Fatalf("%+v %q", h, v.Notes)
	}
}
