package goplsclient

import "testing"

func TestPathURIRoundTrip(t *testing.T) {
	paths := []string{
		"/",
		"/tmp/project/main.go",
		"/tmp/my project/file name.go",
		"/tmp/special#?%/file.go",
		"/tmp/café/日本語/😀.go",
	}

	for _, p := range paths {
		uri, err := PathToURI(p)
		if err != nil {
			t.Fatalf("PathToURI(%q) error: %v", p, err)
		}
		got, err := URIToPath(uri)
		if err != nil {
			t.Fatalf("URIToPath(%q) error: %v", uri, err)
		}
		if got != p {
			t.Fatalf("round-trip %q -> %q -> %q", p, uri, got)
		}
	}

	// Verify PathToURI cleans dirty paths.
	uri, err := PathToURI("/tmp/a/../b/./c.go")
	if err != nil {
		t.Fatalf("PathToURI dirty error: %v", err)
	}
	if uri != "file:///tmp/b/c.go" {
		t.Fatalf("got %q, want file:///tmp/b/c.go", uri)
	}

	// Verify localhost authority is accepted.
	got, err := URIToPath("file://localhost/tmp/test.go")
	if err != nil || got != "/tmp/test.go" {
		t.Fatalf("localhost URI: got (%q, %v), want (/tmp/test.go, nil)", got, err)
	}
}

func TestPathURIErrors(t *testing.T) {
	if _, err := PathToURI("relative/path.go"); err == nil {
		t.Fatal("PathToURI accepted relative path")
	}
	if _, err := PathToURI(""); err == nil {
		t.Fatal("PathToURI accepted empty path")
	}

	badURIs := []string{
		"",
		"http://example.com/a.go",
		"file://remote-host/tmp/a.go",
		"file://",
		"://bad",
	}
	for _, u := range badURIs {
		if _, err := URIToPath(u); err == nil {
			t.Fatalf("URIToPath(%q) expected error, got nil", u)
		}
	}
}
