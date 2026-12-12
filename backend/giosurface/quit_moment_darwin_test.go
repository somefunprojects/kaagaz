//go:build darwin && !ios

package giosurface

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// R73, promise 4: input from after the quit's moment is never delivered,
// and all of it from before is, in order. The quit's moment is when Quit was
// called, cmd-Q was pressed or the menu's Quit was released on, not when
// the main thread got round to it. A click in the window is no such moment:
// the cmd-S behind it and before the Dock's Quit is taken.
//
// The real quit_darwin.m in a small program (testdata/quitmoment): a test
// binary cannot give its main thread to AppKit. It has no window, never
// activates, and posts events to its own queue alone.
func TestInputFromAfterTheQuitsMomentIsNeverDelivered(t *testing.T) {
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Skip("no clang")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "_cgo_export.h"), []byte("extern void dtqWillTerminate(void);\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "quitmoment")
	if out, err := exec.Command(clang, "-fobjc-arc", "-framework", "AppKit", "-I", dir, "-I", ".",
		filepath.Join("testdata", "quitmoment", "main.m"), "quit_darwin.m", "-o", bin).CombinedOutput(); err != nil {
		t.Fatalf("building the probe: %v\n%s", err, out)
	}
	for _, route := range []string{"quit, idle", "quit, busy", "cmd-Q, busy", "cmd-Q, then a signal", "a signal, then cmd-Q",
		"menu, idle", "menu, busy", "menu by two clicks, idle", "menu by two clicks, busy", "menu, then cmd-Q", "menu, then a signal", "a signal, then the menu",
		"a click in the window, then the Dock"} {
		want := "7 click 9 1" // text, a click, paste, save
		if strings.HasPrefix(route, "a click in the window") {
			want = "1" // the save
		}
		t.Run(route, func(t *testing.T) {
			for range 5 { // which the run loop serves first varies
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				cmd := exec.CommandContext(ctx, bin, route)
				cmd.Env = append(os.Environ(), "HOME="+dir)
				out, err := cmd.Output()
				cancel()
				if err != nil {
					t.Fatalf("the probe: %v %s", err, out)
				}
				if got := strings.TrimSpace(string(out)); got != want {
					t.Fatalf("delivered %q, want %q", got, want)
				}
			}
		})
	}
}
