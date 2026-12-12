//go:build darwin || cgo

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestZZOrdDuplicateAllFlag checks that passing --all twice to kgz review order
// succeeds as kgz review text --all --all does.
func TestZZOrdDuplicateAllFlag(t *testing.T) {
	x := startLive(t)
	g := filepath.Join(x.root, "geometry.go")
	b, err := os.ReadFile(g)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(g, append(b, "\nfunc Added() {}\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := x.dt(t, nil, x.root, "review"); code != exitOK || out != "review shown\n" {
		t.Fatalf("kgz review: %d %q", code, out)
	}
	for end := time.Now().Add(20 * time.Second); len(x.l.W.ReviewItems()) == 0 || x.l.W.Busy(); {
		if time.Now().After(end) {
			t.Fatal("no review")
		}
		x.off.Frame(time.Now())
		time.Sleep(2 * time.Millisecond)
	}
	file := filepath.Join(t.TempDir(), "order.txt")
	if err := os.WriteFile(file, []byte("geometry.go:1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	ce := clientEnv{getenv: func(string) string { return "" }, cwd: x.root, stdin: strings.NewReader(""), stdout: &out, stderr: &errb, dir: filepath.Dir(x.sock)}
	done := make(chan int, 1)
	go func() {
		done <- runClient([]string{"review", "order", "--all", "--all", file}, ce)
	}()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); {
		select {
		case code := <-done:
			if code != exitOK {
				t.Fatalf("review order --all --all returned %d (%q)", code, errb.String())
			}
			return
		default:
		}
		x.off.Frame(time.Now())
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("timed out")
}
