//go:build darwin || cgo

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/sock"
)

// Attack case 6: kgz tour and the raw editor socket agree on the refusal
// reasons (limit, parse, and per-stop problems all reported once in one answer).
func TestKgzTourAllReasonsMatchesSocket(t *testing.T) {
	x := startLive(t)
	env := map[string]string{sock.EnvSocket: x.sock, sock.EnvSession: "term-tour"}

	write := func(name, content string) string {
		p := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	askSocket := func(title string, parts []wire.TourPart) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		rw, err := sock.Dial(ctx, x.sock)
		if err != nil {
			t.Fatal(err)
		}
		c, err := wire.NewClient(ctx, rw, wire.Options{Peer: "socket-check"})
		if err != nil {
			rw.Close()
			t.Fatal(err)
		}
		defer c.Close()
		_, err = c.Show(ctx, wire.ShowRequest{
			Kind:  wire.ShowTour,
			Title: title,
			Tour:  parts,
		})
		if err == nil {
			t.Fatal("expected socket refusal")
		}
		return err.Error()
	}

	t.Run("500_line_and_missing", func(t *testing.T) {
		text := "# T\n\nlong.\n" + uiSample() + ":1-500\n\nmiss.\nmissing.go:1-2\n"
		file := write("t1.txt", text)
		code, out, errs := x.dt(t, env, x.root, "tour", file)
		if code != exitUsage || out != "" {
			t.Fatalf("exit=%d out=%q errs=%q", code, out, errs)
		}
		title, parts, _, uerr := readTour(file, clientEnv{cwd: x.root})
		if uerr != nil {
			t.Fatal(uerr)
		}
		sockErr := askSocket(title, parts)
		got := strings.TrimSuffix(strings.TrimPrefix(errs, "kgz tour: "), "\n")
		if got != sockErr {
			t.Fatalf("kgz and socket disagree:\nkgz:\n%s\nsocket:\n%s", got, sockErr)
		}
		for _, want := range []string{"names 500 lines (limit 60)", "missing      missing.go:1-2: no such file"} {
			if !strings.Contains(got, want) {
				t.Fatalf("missing %q in:\n%s", want, got)
			}
		}
	})

	t.Run("13_stops_and_missing", func(t *testing.T) {
		var lines strings.Builder
		for range 15 {
			lines.WriteString("line\n")
		}
		if err := os.WriteFile(filepath.Join(x.root, "many.go"), []byte(lines.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		b.WriteString("# T\n\n")
		for i := 1; i <= wire.TourMaxStops; i++ {
			fmt.Fprintf(&b, "why\nmany.go:%d-%d\n\n", i, i)
		}
		b.WriteString("miss\nmissing.go:1-1\n")
		file := write("t2.txt", b.String())
		code, out, errs := x.dt(t, env, x.root, "tour", file)
		if code != exitUsage || out != "" {
			t.Fatalf("exit=%d out=%q errs=%q", code, out, errs)
		}
		got := strings.TrimSuffix(strings.TrimPrefix(errs, "kgz tour: "), "\n")
		if !strings.Contains(got, "13 stops (limit 12)") || !strings.Contains(got, "missing      missing.go:1: no such file") {
			t.Fatalf("unexpected refusal:\n%s", got)
		}
	})

	t.Run("both_too_long_and_missing", func(t *testing.T) {
		file := write("t3.txt", "# T\n\nboth\nmissing.go:1-500\n")
		code, out, errs := x.dt(t, env, x.root, "tour", file)
		if code != exitUsage || out != "" {
			t.Fatalf("exit=%d out=%q errs=%q", code, out, errs)
		}
		title, parts, _, uerr := readTour(file, clientEnv{cwd: x.root})
		if uerr != nil {
			t.Fatal(uerr)
		}
		sockErr := askSocket(title, parts)
		got := strings.TrimSuffix(strings.TrimPrefix(errs, "kgz tour: "), "\n")
		if got != sockErr {
			t.Fatalf("kgz and socket disagree:\nkgz:\n%s\nsocket:\n%s", got, sockErr)
		}
		if strings.Count(errs, "names 500 lines (limit 60)") != 1 || strings.Count(errs, "no such file") != 1 {
			t.Fatalf("expected each reason once, got:\n%s", errs)
		}
	})

	t.Run("parse_error_and_missing_and_valid_stop_shows_nothing", func(t *testing.T) {
		file := write("t4.txt", "# T\n\nbad\n"+uiSample()+":5-3\n\ngood\n"+uiSample()+":1-2\n\nmiss\nmissing.go:1-2\n")
		code, out, errs := x.dt(t, env, x.root, "tour", file)
		if code != exitUsage || out != "" {
			t.Fatalf("exit=%d out=%q errs=%q", code, out, errs)
		}
		for _, want := range []string{"must not run backwards", "missing      missing.go:1-2: no such file"} {
			if !strings.Contains(errs, want) {
				t.Fatalf("missing %q in:\n%s", want, errs)
			}
		}
		if x.l.W.Multibuffer() != nil {
			t.Fatal("refused tour with parse error opened a multibuffer")
		}
	})

	t.Run("workspace_mismatch_not_hidden_by_local_refusal", func(t *testing.T) {
		file := write("t5.txt", "# T\n\nboth\nmissing.go:1-500\n")
		badEnv := map[string]string{
			sock.EnvSocket:    x.sock,
			sock.EnvWorkspace: "wrong-workspace",
		}
		code, out, errs := x.dt(t, badEnv, x.root, "tour", file)
		if code != exitNoInstance || out != "" || !strings.Contains(errs, "Could not connect to editor") {
			t.Fatalf("expected workspace mismatch error, got exit=%d out=%q errs=%q", code, out, errs)
		}
	})
}

func uiSample() string { return "geometry.go" }
