package main

import (
	"os"
	"path/filepath"
	"testing"
)

// TestRouteDocumentedForms: every kgz form the embed README, notes/write-a-tour.md and the
// to-host notes show (what harness agents type) routes as it did before unknown commands
// were refused: client commands to the client, bare kgz / kgz FILE to the window.
func TestRouteDocumentedForms(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		args []string
		want mainRoute
	}{
		{nil, routeWindow},
		{[]string{"a.go"}, routeWindow},
		{[]string{"./a.go"}, routeWindow},
		{[]string{"."}, routeWindow},
		{[]string{"-h"}, routeWindow},
		{[]string{"-keys", "jetbrains", "a.go"}, routeWindow},
		{[]string{"-shots", "out"}, routeWindow},
		{[]string{"-demo"}, routeWindow},
		{[]string{"open", "a.go:3"}, routeClient},
		{[]string{"open", "a.go:3-9"}, routeClient},
		{[]string{"open", "-h"}, routeClient},
		{[]string{"show", "--refs", "refs.txt"}, routeClient},
		{[]string{"tour", "/tmp/t.txt"}, routeClient},
		{[]string{"tour", "-"}, routeClient},
		{[]string{"review"}, routeClient},
		{[]string{"review", "text"}, routeClient},
		{[]string{"review", "text", "--all"}, routeClient},
		{[]string{"review", "places"}, routeClient},
		{[]string{"review", "order", "/tmp/o.txt"}, routeClient},
		{[]string{"comment", "a.go:3", "fix this"}, routeClient},
		{[]string{"resolve", "a.go:3"}, routeClient},
		{[]string{"save-all"}, routeClient},
		{[]string{"discard-all"}, routeClient},
		{[]string{"search", "foo"}, routeClient},
		{[]string{"refs", "Foo"}, routeClient},
		{[]string{"refs", "--json", "Foo"}, routeClient},
		{[]string{"def", "pkg.Name"}, routeClient},
		{[]string{"def", "--budget-ms", "5000", "T.Name"}, routeClient},
	}
	for _, c := range cases {
		if got := routeMain(c.args, dir); got != c.want {
			t.Errorf("kgz %q routes %d, want %d", c.args, got, c.want)
		}
	}
}
