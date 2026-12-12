package serve

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/lookup/front"
)

type midWaitHookFast struct {
	lookup.Fast
	beforeConfirm func()
}

func (m midWaitHookFast) LookupFast(ctx context.Context, r lookup.Request) (*lookup.Result, lookup.Confirm, error) {
	res, conf, err := m.Fast.LookupFast(ctx, r)
	if conf == nil || err != nil {
		return res, conf, err
	}
	return res, func(ctx context.Context) (*lookup.Result, bool, error) {
		if m.beforeConfirm != nil {
			m.beforeConfirm()
		}
		return conf(ctx)
	}, nil
}

// SMALL: Turning lookups to ModeOff mid-wait (after offGate's pre-confirm
// check, before Handle.Definition checks h.gate) causes byName's confirm to
// see ErrIndexOnly from Handle.gate (which returns ErrIndexOnly for both
// ModeIndex and ModeOff). Because byName's confirm returns that non-nil error,
// offGate skips its post-confirm same() check (if err == nil { err = same() })
// and reports "gopls is off for this editor (index only)" instead of
// NoteLookupsOff ("lookups are off for this editor").
func TestZZByNameReviewModeOffMidWaitSaysLookupsOff(t *testing.T) {
	top := gwr3Repo(t, map[string]string{
		"go.mod": afMod,
		"a.go":   "package p\n\nvar _ = Helper\n",
		"b.go":   "package p\n\nfunc Helper() {}\n",
	})
	ws, err := workspace.Open(context.Background(), top)
	if err != nil {
		t.Fatal(err)
	}
	// Dummy executable path so front.usable() passes (gopls is never started).
	bin := filepath.Join(t.TempDir(), "fake-gopls")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	fr := front.New(front.Options{Binary: bin})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = fr.Shutdown(ctx)
	})
	h := fr.Handle(ws.ID().Root, front.ModeGopls, nil)
	svc := midWaitHookFast{
		Fast:          lookup.New(ws, h).(lookup.Fast),
		beforeConfirm: func() { h.SetMode(front.ModeOff) },
	}
	gate := offGate{svc, h}

	req := lookup.Request{Kind: lookup.KindDef, Pos: &lookup.Pos{Path: "a.go", Line: 3, Col: 9}, Name: "Helper", Budget: 5 * time.Second}
	res, conf, err := gate.LookupFast(context.Background(), req)
	if err != nil || conf == nil || res.Fallback != lookup.NoteByName {
		t.Fatalf("leg 1: res=%+v conf=%v err=%v", res, conf != nil, err)
	}
	_, same, cerr := conf(context.Background())
	if same || cerr == nil {
		t.Fatalf("expected confirm refusal after ModeOff, got same=%v err=%v", same, cerr)
	}
	if !strings.Contains(cerr.Error(), lookup.NoteLookupsOff) {
		t.Fatalf("ModeOff mid-wait reported %q, want %q", cerr.Error(), lookup.NoteLookupsOff)
	}
}
