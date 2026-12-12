package embed

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// TestZZHydCloseWaitRestate restates
// TestZZHydDoneMarksWriteOneSecBlocksPastFlushWaitWritesAfterDone/CloseWait_50ms
// (embed/zz_hyd_done_statedir_test.go).
//
// With CloseWait 50 ms and two back-to-back 1 s marks writes, Done's bound is
// CloseWait + releaseWait (2.05 s). Both writes normally finish right around
// 2.0 s, before the bound; under disk load, the second write's sync/rename
// can run past 2.05 s, so Done closes at the bound while the unfenced marks
// writer (R111) still holds its .tmp file and completes the rename after Done.
//
// Asserts:
//  1. Done closes within CloseWait + releaseWait + 500 ms slack.
//  2. If Done closes before the bound with no error, marks.json already holds
//     both marks on disk (no .tmp leftover) and StateDir stays unchanged for 3 s.
//  3. If Done closes at the bound with a marks write still in flight, Err()
//     wraps ErrMarksNotWritten and names marks.json (and no other StateDir
//     error), non-marks files in StateDir stay unchanged for 3 s, and the
//     in-flight marks write completes within 3 s without corrupting
//     marks.json or leaving .tmp files behind.
func TestZZHydCloseWaitRestate(t *testing.T) {
	t.Run("CloseWait_50ms", func(t *testing.T) {
		cw := 50 * time.Millisecond
		bound := cw + releaseWait
		slack := 500 * time.Millisecond

		root := localRoot(t)
		dir := hydDoneTempDir(t, "hyd-closewait-restate-")
		canon, err := filepath.EvalSymlinks(dir)
		if err != nil {
			t.Fatal(err)
		}
		marksPath := filepath.Join(canon, "marks.json")

		h := func(p string) error {
			if filepath.Clean(p) == filepath.Clean(marksPath) {
				time.Sleep(1 * time.Second)
			}
			return nil
		}
		revStoreWriteHook.Store(&h)
		t.Cleanup(func() {
			revStoreWriteHook.Store(nil)
			reviewdoc.NewFileStore(marksPath).Flush(10 * time.Second)
		})

		r := newRig(t, Options{Root: root, StateDir: dir, CloseWait: cw})
		r.open("a.go", Lines{})
		r.settle()

		m1 := reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{1}, Title: "first"}
		m2 := reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{2}, Title: "second"}
		if err := r.ed.marks.Put(m1); err != nil {
			t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond) // write 1 is now inside the 1s hook
		if err := r.ed.marks.Put(m2); err != nil {
			t.Fatal(err)
		}

		t0 := time.Now()
		closeOK(t, r.ed)
		select {
		case <-r.ed.Done():
		case <-time.After(bound + slack):
			t.Fatalf("CloseWait=%v: Done overran bound %v (+%v slack)", cw, bound, slack)
		}
		doneAt := time.Since(t0)
		errAtDone := r.ed.Err()
		snapAtDone := hydDoneSnapDir(canon)

		if errAtDone == nil {
			if hasTmpMarks(snapAtDone) {
				t.Fatalf("CloseWait=%v (Done at %v): Err() == nil yet marks temp file on disk: %v", cw, doneAt, snapAtDone)
			}
			if err := verifyDiskMarks(marksPath, []string{"first", "second"}); err != nil {
				t.Fatalf("CloseWait=%v (Done at %v): Err() == nil yet marks.json on disk invalid: %v", cw, doneAt, err)
			}
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				if later := hydDoneSnapDir(canon); !maps.Equal(snapAtDone, later) {
					t.Fatalf("CloseWait=%v (Done at %v): StateDir changed after Done with nil Err:\n at Done: %v\n later:   %v",
						cw, doneAt, snapAtDone, later)
				}
				time.Sleep(50 * time.Millisecond)
			}
			return
		}

		if !errors.Is(errAtDone, ErrMarksNotWritten) || !strings.Contains(errAtDone.Error(), "marks.json") {
			t.Fatalf("CloseWait=%v (Done at %v): Err() = %v, want ErrMarksNotWritten naming marks.json", cw, doneAt, errAtDone)
		}
		for _, unexpected := range []error{ErrNotKept, ErrStopped, ErrUnsent, ErrDraftNotKept} {
			if errors.Is(errAtDone, unexpected) {
				t.Fatalf("CloseWait=%v (Done at %v): Err() unexpectedly wraps %v: %v", cw, doneAt, unexpected, errAtDone)
			}
		}

		nonMarksAtDone := snapWithoutMarks(snapAtDone)
		var snapAfterMarks map[string]string
		marksSettled := false
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			later := hydDoneSnapDir(canon)
			if nonMarksLater := snapWithoutMarks(later); !maps.Equal(nonMarksAtDone, nonMarksLater) {
				t.Fatalf("CloseWait=%v (Done at %v): non-marks StateDir changed after Done:\n at Done: %v\n later:   %v",
					cw, doneAt, nonMarksAtDone, nonMarksLater)
			}
			if !marksSettled {
				if !hasTmpMarks(later) && verifyDiskMarks(marksPath, []string{"first", "second"}) == nil {
					marksSettled = true
					snapAfterMarks = later
				}
			} else if !maps.Equal(snapAfterMarks, later) {
				t.Fatalf("CloseWait=%v (Done at %v): StateDir changed after marks settled:\n settled: %v\n later:   %v",
					cw, doneAt, snapAfterMarks, later)
			}
			time.Sleep(50 * time.Millisecond)
		}
		if !marksSettled {
			t.Fatalf("CloseWait=%v (Done at %v): in-flight marks write did not complete cleanly within 3s after Done (snap=%v)",
				cw, doneAt, hydDoneSnapDir(canon))
		}
		ms, merr := reviewdoc.NewFileStore(marksPath).Marks("s")
		if merr != nil || len(ms) != 2 {
			t.Fatalf("CloseWait=%v: FileStore.Marks after settle = %v, %v; want 2 marks", cw, ms, merr)
		}
	})
}

func snapWithoutMarks(snap map[string]string) map[string]string {
	out := make(map[string]string, len(snap))
	for k, v := range snap {
		if k == "marks.json" || strings.HasPrefix(k, "marks.json.tmp") {
			continue
		}
		out[k] = v
	}
	return out
}

func hasTmpMarks(snap map[string]string) bool {
	for k := range snap {
		if strings.HasPrefix(k, "marks.json.tmp") {
			return true
		}
	}
	return false
}

func verifyDiskMarks(marksPath string, wantTitles []string) error {
	data, err := os.ReadFile(marksPath)
	if err != nil {
		return err
	}
	var doc struct {
		Format string `json:"format"`
		Marks  []struct {
			Scope string `json:"scope"`
			Title string `json:"title"`
		} `json:"marks"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return err
	}
	if doc.Format != "kaagaz-review-marks" {
		return errors.New("unexpected format: " + doc.Format)
	}
	got := map[string]bool{}
	for _, m := range doc.Marks {
		if m.Scope == "s" {
			got[m.Title] = true
		}
	}
	for _, w := range wantTitles {
		if !got[w] {
			return errors.New("missing mark title: " + w)
		}
	}
	if len(doc.Marks) != len(wantTitles) {
		return errors.New("unexpected mark count on disk")
	}
	return nil
}
