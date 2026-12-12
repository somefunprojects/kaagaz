package ui

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/giosurface"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

// The results' groups as a PNG (offscreen, no window), when
// KGZ_RESULTS_SHOTS names a folder: TestHitsGroupedByKind's hits, every
// group shown.
func TestResultsKindsShot(t *testing.T) {
	dir := os.Getenv("KGZ_RESULTS_SHOTS")
	if dir == "" {
		t.Skip("KGZ_RESULTS_SHOTS not set")
	}
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range kindsFiles() {
		p := filepath.Join(repo, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	w := emptyWorkspace(t, nil, func(c *Config) { c.Root, c.Store = repo, filestore.Local{Poll: 300 * time.Millisecond} })
	o, err := giosurface.NewOffscreen(w, giosurface.OffscreenOptions{Width: 900, Height: 1500, Scale: 2, SystemFonts: true})
	if err != nil {
		t.Skip("no offscreen surface:", err)
	}
	defer o.Release()
	refs := []wire.Ref{refLine("a.go", 3), refLine("a.go", 4), refLine("a.go", 5), refLine("a.go", 9), refLine("a.go", 12),
		refLine("a_test.go", 3), refLine("a_test.go", 4), refLine("gen.go", 5), refLine("api/openapi.json", 1),
		refLine("pkg/testdata/in.txt", 1), refLine("README.md", 3), refLine("script.py", 1), refLine("pkg/testdata/p/p.go", 3),
		refLine("vendor/x/openapi.json", 1)}
	cols := [][]int{{4}, {6}, {10, 17, 27}, {1}, {4}, {4}, {18}, {4}, {3, 10}, {1}, {2}, {3}, {4}, {3}}
	done := make(chan error, 1)
	go func() {
		_, err := NewControl(w, wire.NewHub(nil)).Show(context.Background(), wire.ShowRequest{Kind: wire.ShowRefs, Refs: refs, Hits: true, Cols: cols, Width: 3})
		done <- err
	}()
	shown := false
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end) && !shown; time.Sleep(10 * time.Millisecond) {
		o.Frame(time.Now())
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			shown = true
		default:
		}
	}
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		o.Frame(time.Now())
	}
	img, _, err := o.Render()
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, "results-kinds.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}
