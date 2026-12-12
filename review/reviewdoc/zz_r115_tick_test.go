package reviewdoc

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Ruling R115: a tick is a tick. A mark file written between R55 and R115
// (version 2, marks with "unread": true) still loads without error, and
// such a mark is a plain tick: the item is Reviewed. The next write is
// version 1 without the field.
func TestR115OldUnreadMarkIsATick(t *testing.T) {
	for _, version := range []int{storeVersionUnread, storeVersion} {
		path := filepath.Join(t.TempDir(), "marks.json")
		st := flushed(t, NewFileStore(path))
		s := session(t, st, fixedBase(), fixedTarget(), Options{})
		items := s.Doc().Items
		if len(items) < 2 {
			t.Fatalf("fixture has %d items", len(items))
		}
		if err := s.Mark(items[0].Content); err != nil {
			t.Fatal(err)
		}
		if err := st.Flush(5 * time.Second); err != nil {
			t.Fatal(err)
		}
		// Make it the file an R55 editor wrote for a mark "marked, not read".
		var f map[string]any
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &f); err != nil {
			t.Fatal(err)
		}
		f["version"] = version
		f["marks"].([]any)[0].(map[string]any)["unread"] = true
		if data, err = json.Marshal(f); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}

		st2 := flushed(t, NewFileStore(path))
		s2 := session(t, st2, fixedBase(), fixedTarget(), Options{})
		if it, _ := s2.Doc().Item(items[0].Content); it.State != Reviewed || it.Mark == nil {
			t.Fatalf("version %d: an old unread mark reads as %v, want a plain tick (Reviewed)", version, it.State)
		}
		if p := s2.Doc().Progress(); p.Reviewed != 1 {
			t.Fatalf("version %d: progress %+v", version, p)
		}
		// The next write drops the field and the old version.
		if err := s2.Mark(items[1].Content); err != nil {
			t.Fatal(err)
		}
		if err := st2.Flush(5 * time.Second); err != nil {
			t.Fatal(err)
		}
		data, err = os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte(`"unread"`)) || !strings.Contains(string(data), `"version": 1`) {
			t.Fatalf("version %d: rewritten as:\n%s", version, data)
		}
		ms, err := NewFileStore(path).Marks(s2.Doc().Scope)
		if err != nil || len(ms) != 2 {
			t.Fatalf("version %d: %d marks read back, %v", version, len(ms), err)
		}
	}
}

// R115: MarkAll ticks every item it names, each Reviewed, and a change to
// one item's text lapses only that one ("changed since tick" in the text);
// ticking the changed item again works.
func TestR115BulkTickThenOneChanges(t *testing.T) {
	base := tree{"a.go": []byte("package a\n\nvar A = 1\n"), "b.go": []byte("package a\n\nvar B = 1\n")}
	target := tree{"a.go": []byte("package a\n\nvar A = 2\n"), "b.go": []byte("package a\n\nvar B = 2\n")}
	s := session(t, NewMemStore(), base, target, Options{})
	var cs []ContentID
	for _, it := range s.Doc().Items {
		cs = append(cs, it.Content)
	}
	if n, err := s.MarkAll(cs); err != nil || n != len(cs) {
		t.Fatalf("MarkAll: %d of %d, %v", n, len(cs), err)
	}
	if p := s.Doc().Progress(); p.Reviewed != len(cs) || !p.Done() {
		t.Fatalf("after the bulk tick: %+v", p)
	}
	t2 := target.clone()
	t2["b.go"] = []byte("package a\n\nvar B = 3\n")
	d := reload(t, s, base, t2)
	a, b := find(t, d, "a.go", ""), find(t, d, "b.go", "")
	if a.State != Reviewed {
		t.Errorf("the unchanged item is %v", a.State)
	}
	if b.State != Lapsed || !strings.Contains(Text(b.Lines()), "[!] b.go") || !strings.Contains(Text(b.Lines()), "changed since tick") {
		t.Errorf("the changed item is %v:\n%s", b.State, Text(b.Lines()))
	}
	if err := s.Mark(b.Content); err != nil {
		t.Fatal(err)
	}
	if it, _ := s.Doc().Item(b.Content); it.State != Reviewed || s.Doc().Progress().Lapsed != 0 {
		t.Fatalf("ticked again: %v, %+v", it.State, s.Doc().Progress())
	}
}
