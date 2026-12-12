package safego

import (
	"errors"
	"testing"
)

func TestGoRecoversAndReports(t *testing.T) {
	got := make(chan any, 1)
	Go("t", func(what string, r any, stack []byte) {
		if what != "t" || len(stack) == 0 {
			t.Errorf("report %q with %d bytes of stack", what, len(stack))
		}
		got <- r
	}, func() { panic("boom") })
	if r := <-got; r != "boom" {
		t.Fatalf("recovered %v", r)
	}
}

func TestCallTurnsAPanicIntoAnError(t *testing.T) {
	err := Call("c", func() error { panic(7) })
	var e *Error
	if !errors.As(err, &e) || e.What != "c" || e.Val != 7 || len(e.Stack) == 0 {
		t.Fatalf("Call: %v", err)
	}
	if err := Call("c", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
}
