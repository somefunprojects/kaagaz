package changeset

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestSSRefreshConfineSubdirAndRefusals(t *testing.T) {
	r := newRepoT(t)
	r.write("sub/a.go", "package sub\n\nvar A = 1\n")
	r.write("top.go", "package top\n")
	base := r.commit()

	r.write("sub/a.go", "package sub\n\nvar A = 2\n")
	ctx := context.Background()
	subDir := filepath.Join(r.dir, "sub")
	cs, err := Load(ctx, subDir, base, "", Options{Git: testGit, Confine: true})
	if err != nil {
		t.Fatal(err)
	}
	r.write("sub/a.go", "package sub\n\nvar A = 3\n")
	got, err := cs.Refresh(ctx, []string{"a.go"}, nil, nil)
	if err != nil {
		t.Fatalf("confined Refresh: %v", err)
	}
	cold, err := Load(ctx, subDir, base, "", Options{Git: testGit, Confine: true})
	if err != nil {
		t.Fatal(err)
	}
	got.IgnoredAsOf, cold.IgnoredAsOf = time.Time{}, time.Time{}
	if !reflect.DeepEqual(got, cold) {
		t.Fatalf("confined Refresh differs from cold:\nrefresh: %s\ncold:    %s", csSummary(got), csSummary(cold))
	}

	// File deleted between cs and Refresh refuses.
	os.Remove(filepath.Join(subDir, "a.go"))
	if _, err := cs.Refresh(ctx, []string{"a.go"}, nil, nil); !errors.Is(err, ErrNoRefresh) {
		t.Fatalf("deleted file Refresh: %v, want ErrNoRefresh", err)
	}
}
