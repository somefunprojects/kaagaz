package reviewdoc

import (
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/safego"
)

// TestHyd5WriterPanicReportsSafegoUnowned checks Claim (3): the marks writer
// goroutine reports panics via safego.Unowned and never crashes the host.
func TestHyd5WriterPanicReportsSafegoUnowned(t *testing.T) {
	t.Run("panic_in_write_hook_reports_unowned", func(t *testing.T) {
		var reported atomic.Bool
		safego.SetUnowned(func(service, what string, r any, stack []byte) {
			reported.Store(true)
		})
		t.Cleanup(func() {
			safego.SetUnowned(nil)
			storeWriteHook.Store(nil)
		})

		path := filepath.Join(t.TempDir(), "marks.json")
		st := OpenResolvedFileStore(path)

		var panicked atomic.Bool
		h := func(p string) error {
			if !panicked.Swap(true) {
				panic("injected write panic")
			}
			return errors.New("still failing")
		}
		storeWriteHook.Store(&h)

		if err := st.Put(Mark{Scope: "s", Content: ContentID{0x61}, Title: "p1"}); err != nil {
			t.Fatal(err)
		}
		err := st.Flush(2 * time.Second)
		if !errors.Is(err, ErrMarksNotWritten) {
			t.Fatalf("Flush = %v, want ErrMarksNotWritten", err)
		}
		if !reported.Load() {
			t.Fatalf("safego.Unowned was not called when marks writer panicked in write")
		}
	})

	t.Run("panic_in_wake_callback_reports_unowned_and_recovers", func(t *testing.T) {
		reported := make(chan string, 4)
		safego.SetUnowned(func(service, what string, r any, stack []byte) {
			reported <- what
		})
		t.Cleanup(func() {
			safego.SetUnowned(nil)
			storeWriteHook.Store(nil)
		})

		path := filepath.Join(t.TempDir(), "marks.json")
		st := OpenResolvedFileStore(path)

		stop := st.OnFailure(func() {
			panic("injected wake panic")
		})
		defer stop()

		h := func(p string) error {
			return errors.New("disk error")
		}
		storeWriteHook.Store(&h)

		if err := st.Put(Mark{Scope: "s", Content: ContentID{0x62}, Title: "p2"}); err != nil {
			t.Fatal(err)
		}

		select {
		case what := <-reported:
			if what != "review marks writer" {
				t.Fatalf("reported what = %q, want %q", what, "review marks writer")
			}
		case <-time.After(3 * time.Second):
			t.Fatal("timeout waiting for safego.Unowned report")
		}

		// Clearing the error allows subsequent Flush to succeed (writer not wedged).
		storeWriteHook.Store(nil)
		if err := st.Flush(3 * time.Second); err != nil {
			t.Fatalf("Flush after clearing error = %v", err)
		}
	})
}
