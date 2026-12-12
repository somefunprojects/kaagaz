package goid

import (
	"sync"
	"testing"
)

func TestIDIsRuntimeStacks(t *testing.T) {
	if !Fast() && asmGetg {
		t.Fatalf("calibration found no single place for the number on this build")
	}
	if got, want := ID(), Slow(); got != want {
		t.Fatalf("ID() = %d, runtime.Stack says %d", got, want)
	}
	var wg sync.WaitGroup
	errs := make(chan string, 200)
	for range 200 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var deep func(int)
			deep = func(n int) {
				if n > 0 {
					deep(n - 1)
					return
				}
				if got, want := ID(), Slow(); got != want {
					errs <- "mismatch"
				}
			}
			deep(50) // a grown stack: the record does not move with it
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatal(e)
	}
}

func TestIDZeroAllocs(t *testing.T) {
	if !Fast() {
		t.Skip("slow path on this build")
	}
	if n := testing.AllocsPerRun(100, func() { _ = ID() }); n != 0 {
		t.Fatalf("ID allocates %.0f times", n)
	}
}

func BenchmarkID(b *testing.B) {
	for range b.N {
		_ = ID()
	}
}

func BenchmarkSlow(b *testing.B) {
	for range b.N {
		_ = Slow()
	}
}
