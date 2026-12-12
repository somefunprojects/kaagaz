package main

import (
	"context"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/wire"
)

// slowEditor answers refs and def after a delay.
type slowEditor struct {
	*lookupEditor
	delay time.Duration
}

func (e *slowEditor) Refs(ctx context.Context, r wire.SymbolRequest) (wire.LookupResult, error) {
	time.Sleep(e.delay)
	return e.lookupEditor.Refs(ctx, r)
}

// gopls-wait (2026-12-01): a budget that runs out is "not ready": exit 1,
// one line, nothing on stdout; the default budget is wire.DefaultBudget.
func TestDtNotReady(t *testing.T) {
	ed := &lookupEditor{Hub: wire.NewHub(nil), res: wire.LookupResult{TimedOut: true, Fallback: "gopls not ready within 5ms: ask again"}}
	env, dir := serveFake(t, ed)
	code, out, errs := runDt(env, dir, "refs", "Control", "--budget-ms=5")
	if code != exitEditor || out != "" || errs == "" || len(errs) > 120 {
		t.Fatalf("exit %d out %q err %q", code, out, errs)
	}
	if code, out, _ := runDt(env, dir, "def", "Control", "--json"); code != exitEditor || out != "" {
		t.Fatalf("--json: exit %d out %q", code, out)
	}
}

// A slow answer says on stderr that it waits for gopls; stdout stays the answer.
func TestDtSaysWaiting(t *testing.T) {
	old := waitSaid
	waitSaid = 10 * time.Millisecond
	t.Cleanup(func() { waitSaid = old })
	ed := &slowEditor{&lookupEditor{Hub: wire.NewHub(nil), res: goplsAnswer()}, 100 * time.Millisecond}
	env, dir := serveFake(t, ed)
	code, out, errs := runDt(env, dir, "refs", "Control")
	if code != exitOK || errs != "waiting for gopls…\n" || out == "" {
		t.Fatalf("exit %d out %q err %q", code, out, errs)
	}
}
