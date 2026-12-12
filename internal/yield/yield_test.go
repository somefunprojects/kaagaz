package yield

import "testing"

func TestPointCallsTheHandlerUntilCleanup(t *testing.T) {
	var got []string
	t.Run("set", func(t *testing.T) {
		Set(t, func(p string) { got = append(got, p) })
		Point("a")
		Point("b")
	})
	Point("c") // after the subtest's cleanup: no handler
	if len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("got %v, want [a b]", got)
	}
	if handler.Load() != nil {
		t.Fatal("handler left installed after the test")
	}
}

func TestSetRefusesASecondHandler(t *testing.T) {
	Set(t, func(string) {})
	ft := &fakeT{}
	Set(ft, func(string) {})
	if !ft.failed {
		t.Fatal("a second Set while one is installed did not fail")
	}
}

type fakeT struct{ failed bool }

func (*fakeT) Helper()                  {}
func (f *fakeT) Fatalf(string, ...any)  { f.failed = true }
func (*fakeT) Cleanup(func())           {}
func (*fakeT) Setenv(key, value string) {}

func BenchmarkPointNoHandler(b *testing.B) {
	for range b.N {
		Point("bench")
	}
}

func TestRemoveThenSetAgain(t *testing.T) {
	n := 0
	remove := Set(t, func(string) { n++ })
	Point("a")
	remove()
	Point("b")
	remove2 := Set(t, func(string) { n += 10 })
	remove() // a stale remove does not clear the new handler
	Point("c")
	remove2()
	if n != 11 {
		t.Fatalf("n = %d, want 11", n)
	}
}

// A test with a handler cannot go parallel: the handler sees every
// goroutine in the process, other tests' too.
func TestSetRefusesParallel(t *testing.T) {
	t.Run("sub", func(t *testing.T) {
		Set(t, func(string) {})
		defer func() {
			if recover() == nil {
				t.Error("t.Parallel after Set did not panic")
			}
		}()
		t.Parallel()
	})
}
