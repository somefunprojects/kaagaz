package reviewcomp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

const r102hFrameBudget = 50 * time.Millisecond

func buildMultiFileReviewDoc(t *testing.T, nFiles, linesPerFile int) (*reviewdoc.Doc, Buffers) {
	t.Helper()
	root := t.TempDir()
	var oldBuf strings.Builder
	for l := 0; l < linesPerFile; l++ {
		fmt.Fprintf(&oldBuf, "package p\n// line %05d original content padding text here\n", l)
	}
	oldBytes := []byte(oldBuf.String())
	for i := 0; i < nFiles; i++ {
		dir := filepath.Join(root, fmt.Sprintf("dir%02d", i/100))
		if i%100 == 0 {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		p := filepath.Join(dir, fmt.Sprintf("f%05d.go", i))
		if err := os.WriteFile(p, oldBytes, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	baseID := gitCommitBase(t, root)
	texts := make(map[string]string, nFiles)
	for i := 0; i < nFiles; i++ {
		rel := fmt.Sprintf("dir%02d/f%05d.go", i/100, i)
		p := filepath.Join(root, rel)
		newStr := fmt.Sprintf("package p\n// modified file %05d\n", i) + string(oldBytes)
		if err := os.WriteFile(p, []byte(newStr), 0o644); err != nil {
			t.Fatal(err)
		}
		texts[rel] = newStr
	}
	cs, err := changeset.Load(context.Background(), root, baseID, "", changeset.Options{Git: diskGit})
	if err != nil {
		t.Fatal(err)
	}
	l, err := ledger.Build(cs)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := reviewdoc.Build(l, nil, reviewdoc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	lb := &lazyMemBuffers{t: t, texts: texts, docs: map[string]*view.Document{}}
	t.Cleanup(func() {
		for _, vd := range lb.docs {
			vd.Close()
		}
	})
	return doc, lb
}

type lazyMemBuffers struct {
	t     *testing.T
	texts map[string]string
	docs  map[string]*view.Document
}

func (m *lazyMemBuffers) Name(p string) (string, error) { return p, nil }
func (m *lazyMemBuffers) Acquire(name string) (*view.Document, error) {
	if vd := m.docs[name]; vd != nil {
		return vd, nil
	}
	vd := view.NewDocument(m.texts[name], buffer.Options{})
	m.docs[name] = vd
	return vd, nil
}
func (m *lazyMemBuffers) Release(string)                  {}
func (m *lazyMemBuffers) Open(name string) *view.Document { return m.docs[name] }

// Promise (R102): no per-Frame work grows O(N^2) or exceeds 50ms with 2000 or 10000 changed files.
func TestZZRevR102HSnapshotScale2000And10000(t *testing.T) {
	loadbudget.Watch(t)
	for _, nFiles := range []int{2000, 10000} {
		t.Run(fmt.Sprintf("files_%d", nFiles), func(t *testing.T) {
			doc, bufs := buildMultiFileReviewDoc(t, nFiles, 2)
			src := New(bufs)
			defer src.Close()

			t0 := time.Now()
			src.Begin(doc, Options{})
			beginDur := time.Since(t0)

			var maxStep time.Duration
			steps := 0
			for {
				st := time.Now()
				done := src.Step(2048, 8*time.Millisecond)
				d := time.Since(st)
				steps++
				if d > maxStep {
					maxStep = d
				}
				if done || steps > 50000 {
					break
				}
			}

			snap := src.Current()
			// Simulate one Frame's Snapshot reads performed by ui:
			// 1. laneSegs() scans all items calling snap.Item(i)
			st := time.Now()
			for i := 0; i < snap.Len(); i++ {
				_ = snap.Item(i)
			}
			scanItemDur := time.Since(st)

			// 2. ui.(*Workspace).codeHeads() calls snap.ItemOf(it.ID) for every HeadItem
			st = time.Now()
			heads := 0
			for i := 0; i < snap.Len(); i++ {
				if it := snap.Item(i); it.Head != nil && it.Head.Kind == view.HeadItem && snap.ItemOf(it.ID) != nil {
					heads++
				}
			}
			codeHeadsDur := time.Since(st)

			t.Logf("files=%d snapLen=%d heads=%d Begin=%v steps=%d maxStep=%v scanItem=%v codeHeads=%v",
				nFiles, snap.Len(), heads, beginDur, steps, maxStep, scanItemDur, codeHeadsDur)

			if beginDur > loadbudget.Budget(r102hFrameBudget) {
				t.Errorf("Begin(%d files) took %v > %v", nFiles, beginDur, r102hFrameBudget)
			}
			if maxStep > loadbudget.Budget(r102hFrameBudget) {
				t.Errorf("maxStep(%d files) took %v > %v", nFiles, maxStep, r102hFrameBudget)
			}
			if scanItemDur > loadbudget.Budget(r102hFrameBudget) {
				t.Errorf("per-Frame Item scan(%d files) took %v > %v", nFiles, scanItemDur, r102hFrameBudget)
			}
			if codeHeadsDur > loadbudget.Budget(r102hFrameBudget) {
				t.Fatalf("codeHeads ItemOf scan(%d files) took %v > %v", nFiles, codeHeadsDur, r102hFrameBudget)
			}
		})
	}
}
