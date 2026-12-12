package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// checkDiskGateStore wraps filestore.Local with Watch disabled (a host store
// that relies on CheckDisk) and an optional one-shot Read gate on one basename,
// either before reading disk (holdAfter=false) or after reading disk bytes
// (holdAfter=true).
type checkDiskGateStore struct {
	filestore.Local
	target    string
	holdAfter bool

	once    sync.Once
	entered chan struct{}
	release chan struct{}
}

func newCheckDiskGateStore(target string, holdAfter bool) *checkDiskGateStore {
	return &checkDiskGateStore{
		Local:     filestore.Local{Poll: 250 * time.Millisecond},
		target:    target,
		holdAfter: holdAfter,
		entered:   make(chan struct{}),
		release:   make(chan struct{}),
	}
}

func (s *checkDiskGateStore) Unwrap() filestore.Store { return s.Local }

func (s *checkDiskGateStore) Watch(string, func(filestore.Identity)) (func(), error) {
	return nil, filestore.ErrNoWatch
}

func (s *checkDiskGateStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	gate := s.target != "" && filepath.Base(name) == s.target
	if gate && !s.holdAfter {
		s.once.Do(func() {
			close(s.entered)
			select {
			case <-s.release:
			case <-ctx.Done():
			}
		})
	}
	data, id, err := s.Local.Read(ctx, name)
	if gate && s.holdAfter {
		s.once.Do(func() {
			close(s.entered)
			select {
			case <-s.release:
			case <-ctx.Done():
			}
		})
	}
	return data, id, err
}

type wakeHost struct {
	testHost
	wake chan struct{}
}

func (h *wakeHost) signal() {
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

func (h *wakeHost) Invalidate()            { h.signal() }
func (h *wakeHost) InvalidateAt(time.Time) { h.signal() }

type checkDiskRig struct {
	t    *testing.T
	l    *Loop
	w    *Workspace
	h    *wakeHost
	c    *tintCanvas
	root string
	wake chan struct{}
}

func newCheckDiskRig(t *testing.T, base, now map[string]string, store filestore.Store) *checkDiskRig {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	baseCopy := map[string]string{"main.go": "package main\n\nfunc main() {}\n"}
	for k, v := range base {
		baseCopy[k] = v
	}
	commit, err := NewScratchWorkspace(root, baseCopy)
	if err != nil {
		t.Fatal(err)
	}
	for p, text := range now {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	l, err := OpenLoop(LoopOptions{
		Root:        root,
		StateDir:    filepath.Join(dir, "state"),
		Base:        commit,
		Open:        "main.go",
		Font:        testFont(),
		ManualAgent: true,
		Strict:      true,
		Store:       store,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	wake := make(chan struct{}, 1)
	h := &wakeHost{wake: wake}
	r := &checkDiskRig{
		t:    t,
		l:    l,
		w:    l.W,
		h:    h,
		c:    newTintCanvas(),
		root: root,
		wake: wake,
	}
	r.w.SetWake(h.signal)
	r.frame()
	r.w.Event(r.h, port.FocusEvent{Focused: true})
	return r
}

func (r *checkDiskRig) frame() {
	r.c.reset()
	r.w.Frame(r.h, port.FrameInfo{Now: time.Now(), Size: port.Point{X: 1100, Y: 1400}, Scale: 2}, r.c, testShaper{W: 8})
}

func (r *checkDiskRig) pumpUntil(what string, cond func() bool) {
	r.t.Helper()
	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	for {
		r.frame()
		if cond() {
			return
		}
		select {
		case <-r.wake:
		case <-timer.C:
			r.t.Fatalf("timed out waiting for %s (loads=%d busy=%v loading=%v dirty=%v building=%v)\nCodeDump:\n%s",
				what, r.w.ReviewLoads(), r.w.Busy(), r.w.rv.loading, r.w.reviewDirty.Load(), r.w.codeBuilding(), r.w.CodeDump())
		}
	}
}

func (r *checkDiskRig) pumpUntilChan(what string, ch <-chan struct{}) {
	r.t.Helper()
	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	for {
		r.frame()
		select {
		case <-ch:
			return
		default:
		}
		select {
		case <-ch:
			return
		case <-r.wake:
		case <-timer.C:
			r.t.Fatalf("timed out waiting for %s (loads=%d busy=%v loading=%v)\nCodeDump:\n%s",
				what, r.w.ReviewLoads(), r.w.Busy(), r.w.rv.loading, r.w.CodeDump())
		}
	}
}

func (r *checkDiskRig) writeFile(rel, body string) {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.root, filepath.FromSlash(rel)), []byte(body), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func TestCheckDiskReviewOrderings(t *testing.T) {
	baseA := "package main\n\nfunc A() int { return 1 }\n"
	v1A := "package main\n\nfunc A() int { return 2 }\n"
	v2A := "package main\n\nfunc A() int { return 333 }\n"

	t.Run("hold_before_read_write_checkdisk_release", func(t *testing.T) {
		st := newCheckDiskGateStore("a.go", false)
		released := false
		defer func() {
			if !released {
				close(st.release)
			}
		}()
		r := newCheckDiskRig(t, map[string]string{"a.go": baseA}, map[string]string{"a.go": v1A}, st)

		// First review load completes and review composite starts first Read of a.go, blocking before disk read.
		r.pumpUntilChan("a.go first read entered", st.entered)
		if r.w.tabs["a.go"] != nil {
			t.Fatal("premise: a.go tab already installed while first read is blocked")
		}
		if !r.w.inReview("a.go") {
			t.Fatal("premise: a.go not in loaded review")
		}

		// Write new bytes and notify via CheckDisk while first read is still in flight.
		r.writeFile("a.go", v2A)
		r.w.CheckDisk("a.go")

		// Release the blocked first read (reads v2A from disk).
		released = true
		close(st.release)

		r.pumpUntil("review settled with v2A", func() bool {
			return !r.w.Busy() && !r.w.rv.loading && !r.w.codeBuilding() &&
				strings.Contains(r.w.CodeDump(), "return 333")
		})
		dump := r.w.CodeDump()
		if strings.Contains(dump, "read-only copy") || strings.Contains(dump, "changed on disk") {
			t.Fatalf("review stayed on read-only copy after CheckDisk:\n%s", dump)
		}
		if tab := r.w.tabs["a.go"]; tab == nil || !strings.Contains(tab.doc.Buf.Snapshot().Text().String(), "return 333") {
			t.Fatalf("a.go buffer does not hold v2A (tab=%v)", tab)
		}
		// Verify no reload loop on subsequent frames.
		loads := r.w.ReviewLoads()
		for range 5 {
			r.frame()
		}
		// under load a background job can still be running after 5 frames: wait for
		// quiet, then no load past the one counted (a reload loop would add loads)
		r.pumpUntil("quiet after the reload", func() bool { return !r.w.Busy() })
		if r.w.ReviewLoads() != loads || r.w.reviewDirty.Load() || r.w.Busy() {
			t.Fatalf("unexpected reload loop: loads %d->%d dirty=%v busy=%v", loads, r.w.ReviewLoads(), r.w.reviewDirty.Load(), r.w.Busy())
		}
	})

	t.Run("hold_after_old_read_write_checkdisk_release", func(t *testing.T) {
		st := newCheckDiskGateStore("a.go", true)
		released := false
		defer func() {
			if !released {
				close(st.release)
			}
		}()
		r := newCheckDiskRig(t, map[string]string{"a.go": baseA}, map[string]string{"a.go": v1A}, st)

		// First read has already read v1A from disk and is blocked before returning/landing.
		r.pumpUntilChan("a.go first read captured v1A", st.entered)
		if r.w.tabs["a.go"] != nil {
			t.Fatal("premise: a.go tab already installed while first read is blocked")
		}
		if !r.w.inReview("a.go") {
			t.Fatal("premise: a.go not in loaded review")
		}

		// Write new bytes and notify via CheckDisk before the first read lands.
		r.writeFile("a.go", v2A)
		r.w.CheckDisk("a.go")

		// Release the blocked read (lands holding stale v1A!).
		released = true
		close(st.release)

		r.pumpUntil("review settled with v2A live", func() bool {
			return !r.w.Busy() && !r.w.rv.loading && !r.w.codeBuilding() &&
				strings.Contains(r.w.CodeDump(), "return 333")
		})
		dump := r.w.CodeDump()
		if strings.Contains(dump, "read-only copy") || strings.Contains(dump, "changed on disk") {
			t.Fatalf("review stuck on read-only copy when first read landed stale v1A:\n%s", dump)
		}
		if tab := r.w.tabs["a.go"]; tab == nil || !strings.Contains(tab.doc.Buf.Snapshot().Text().String(), "return 333") {
			t.Fatalf("a.go buffer stuck on stale bytes after read landed: got %q", func() string {
				if tab == nil {
					return "<nil>"
				}
				return tab.doc.Buf.Snapshot().Text().String()
			}())
		}
		loads := r.w.ReviewLoads()
		for range 5 {
			r.frame()
		}
		// under load a background job can still be running after 5 frames: wait for
		// quiet, then no load past the one counted (a reload loop would add loads)
		r.pumpUntil("quiet after the reload", func() bool { return !r.w.Busy() })
		if r.w.ReviewLoads() != loads || r.w.reviewDirty.Load() || r.w.Busy() {
			t.Fatalf("unexpected reload loop: loads %d->%d dirty=%v busy=%v", loads, r.w.ReviewLoads(), r.w.reviewDirty.Load(), r.w.Busy())
		}
	})

	t.Run("read_lands_already_holding_new_bytes_then_checkdisk", func(t *testing.T) {
		st := newCheckDiskGateStore("a.go", false)
		released := false
		defer func() {
			if !released {
				close(st.release)
			}
		}()
		r := newCheckDiskRig(t, map[string]string{"a.go": baseA}, map[string]string{"a.go": v1A}, st)

		// Hold first read before disk read, write v2A, then release read BEFORE CheckDisk.
		r.pumpUntilChan("a.go first read entered", st.entered)
		r.writeFile("a.go", v2A)
		released = true
		close(st.release)

		r.pumpUntil("first read landed holding v2A", func() bool {
			return r.w.tabs["a.go"] != nil && !r.w.Busy() && !r.w.rv.loading && !r.w.codeBuilding()
		})
		if got := r.w.tabs["a.go"].doc.Buf.Snapshot().Text().String(); !strings.Contains(got, "return 333") {
			t.Fatalf("premise: expected a.go tab to already hold v2A, got %q", got)
		}
		if dump := r.w.CodeDump(); !strings.Contains(dump, "changed on disk") {
			t.Fatalf("premise: expected stale review to show changed on disk before CheckDisk:\n%s", dump)
		}

		loadsBefore := r.w.ReviewLoads()
		r.w.CheckDisk("a.go")

		r.pumpUntil("review reloaded with v2A", func() bool {
			return r.w.ReviewLoads() > loadsBefore && !r.w.Busy() && !r.w.rv.loading && !r.w.codeBuilding()
		})
		dump := r.w.CodeDump()
		if !strings.Contains(dump, "return 333") || strings.Contains(dump, "read-only copy") || strings.Contains(dump, "changed on disk") {
			t.Fatalf("review did not show live v2A after CheckDisk:\n%s", dump)
		}
		loads := r.w.ReviewLoads()
		for range 5 {
			r.frame()
		}
		// under load a background job can still be running after 5 frames: wait for
		// quiet, then no load past the one counted (a reload loop would add loads)
		r.pumpUntil("quiet after the reload", func() bool { return !r.w.Busy() })
		if r.w.ReviewLoads() != loads || r.w.reviewDirty.Load() || r.w.Busy() {
			t.Fatalf("unexpected reload loop: loads %d->%d dirty=%v busy=%v", loads, r.w.ReviewLoads(), r.w.reviewDirty.Load(), r.w.Busy())
		}
	})

	t.Run("folded_review_file_no_tab_no_flight", func(t *testing.T) {
		genBase := "// Code generated by tool. DO NOT EDIT.\npackage main\n\nfunc Gen() int { return 1 }\n"
		genV1 := "// Code generated by tool. DO NOT EDIT.\npackage main\n\nfunc Gen() int { return 2 }\n"
		genV2 := "// Code generated by tool. DO NOT EDIT.\npackage main\n\nfunc Gen() int { return 999 }\n"
		st := newCheckDiskGateStore("", false)
		r := newCheckDiskRig(t, map[string]string{"gen.go": genBase}, map[string]string{"gen.go": genV1}, st)

		r.pumpUntil("initial review settled", func() bool {
			return r.w.ReviewLoads() > 0 && !r.w.Busy() && !r.w.rv.loading && !r.w.codeBuilding()
		})
		if r.w.tabs["gen.go"] != nil {
			t.Fatal("premise: generated file started folded and should not have an open tab")
		}
		if !r.w.inReview("gen.go") {
			t.Fatal("premise: gen.go should be in the loaded review")
		}

		// Unchanged folded file must not reload the review.
		loadsBefore := r.w.ReviewLoads()
		r.w.CheckDisk("gen.go")
		r.pumpUntil("unchanged folded check drained", func() bool {
			return !r.w.Busy() && !r.w.rv.loading && !r.w.codeBuilding()
		})
		for range 5 {
			r.frame()
		}
		if r.w.ReviewLoads() != loadsBefore {
			t.Fatalf("CheckDisk on unchanged folded file reloaded review: loads %d->%d", loadsBefore, r.w.ReviewLoads())
		}

		r.writeFile("gen.go", genV2)
		r.w.CheckDisk("gen.go")

		r.pumpUntil("review reloaded for folded file", func() bool {
			return r.w.ReviewLoads() > loadsBefore && !r.w.Busy() && !r.w.rv.loading && !r.w.codeBuilding()
		})
		// Unhide the Generated section and unfold gen.go, then verify it shows current disk bytes.
		r.w.hideSection(reviewdoc.SectionGenerated, false)
		r.w.setFileFold(r.h, false, "gen.go")
		r.pumpUntil("unfolded gen.go shows v2", func() bool {
			return !r.w.Busy() && !r.w.rv.loading && !r.w.codeBuilding() &&
				strings.Contains(r.w.CodeDump(), "return 999")
		})
	})

	t.Run("deleted_open_review_file_reloads_review", func(t *testing.T) {
		st := newCheckDiskGateStore("", false)
		r := newCheckDiskRig(t, map[string]string{"a.go": baseA}, map[string]string{"a.go": v1A}, st)

		r.pumpUntil("initial review settled with a.go tab", func() bool {
			return r.w.tabs["a.go"] != nil && !r.w.Busy() && !r.w.rv.loading && !r.w.codeBuilding()
		})
		loadsBefore := r.w.ReviewLoads()
		if err := os.Remove(filepath.Join(r.root, "a.go")); err != nil {
			t.Fatal(err)
		}
		r.w.CheckDisk("a.go")

		r.pumpUntil("review reloaded after delete", func() bool {
			return r.w.ReviewLoads() > loadsBefore && !r.w.Busy() && !r.w.rv.loading && !r.w.codeBuilding()
		})
		if strings.Contains(r.w.CodeDump(), "return 2") {
			t.Fatalf("review still showed deleted v1A bytes:\n%s", r.w.CodeDump())
		}
	})

	t.Run("path_neither_open_nor_in_review_ignored", func(t *testing.T) {
		st := newCheckDiskGateStore("", false)
		r := newCheckDiskRig(t,
			map[string]string{"a.go": baseA, "other.go": "package main\n\nfunc Other() {}\n"},
			map[string]string{"a.go": v1A},
			st,
		)
		r.pumpUntil("initial review settled", func() bool {
			return r.w.tabs["a.go"] != nil && !r.w.Busy() && !r.w.rv.loading && !r.w.codeBuilding()
		})
		if r.w.inReview("other.go") || r.w.tabs["other.go"] != nil {
			t.Fatal("premise: other.go must be neither open nor in the review")
		}
		loadsBefore := r.w.ReviewLoads()
		r.w.CheckDisk("other.go")
		r.w.CheckDisk("does_not_exist.go")
		r.pumpUntil("checks drained", func() bool { return !r.w.Busy() })
		for range 5 {
			r.frame()
		}
		if r.w.ReviewLoads() != loadsBefore || r.w.ReviewDue() || r.w.reviewDirty.Load() {
			t.Fatalf("ignored path triggered review reload: loads %d->%d due=%v dirty=%v",
				loadsBefore, r.w.ReviewLoads(), r.w.ReviewDue(), r.w.reviewDirty.Load())
		}
		if r.w.tabs["other.go"] != nil {
			t.Fatal("ignored path opened a tab")
		}
	})
}
