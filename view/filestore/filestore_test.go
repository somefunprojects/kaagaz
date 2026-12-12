package filestore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLocal(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	p := filepath.Join(dir, "f")
	var l Local

	data, id, err := l.Read(ctx, p)
	if err != nil || id.Exists || len(data) != 0 {
		t.Fatalf("missing file: %q %+v %v", data, id, err)
	}
	// conditional create: fine while the file is still missing
	id, err = l.Write(ctx, p, []byte("one"), &id)
	if err != nil || !id.Exists || id.Size != 3 || !id.Hashed {
		t.Fatalf("create: %+v %v", id, err)
	}
	if _, got, _ := l.Read(ctx, p); !got.SameContent(id) {
		t.Errorf("read identity %+v differs from written %+v", got, id)
	}
	if st, _ := l.Stat(ctx, p); !st.Exists || st.Size != 3 || st.Hashed || st.SameContent(id) {
		t.Errorf("stat identity %+v: it has no hash, so it can never vouch for content", st)
	}
	// someone else writes: same size, so only the hash can tell
	os.WriteFile(p, []byte("two"), 0o644)
	later := time.Now().Add(time.Minute)
	os.Chtimes(p, later, later)
	if _, err := l.Write(ctx, p, []byte("mine"), &id); !errors.Is(err, ErrChanged) {
		t.Fatalf("conditional write over a changed file: %v", err)
	}
	if b, _ := os.ReadFile(p); string(b) != "two" {
		t.Errorf("file %q", b)
	}
	if _, err := l.Write(ctx, p, []byte("mine"), nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "mine" {
		t.Errorf("file %q", b)
	}
	if _, _, err := l.Read(ctx, dir); err == nil {
		t.Error("read a directory")
	}
	// an unwritable directory: the file cannot be replaced, so the save is
	// refused with that reason (ruling R15: no automatic in-place write).
	// The explicit overwrite writes it (R43: keeping no copy).
	os.Chmod(dir, 0o500)
	defer os.Chmod(dir, 0o700)
	if os.Getuid() != 0 {
		_, id, _ = l.Read(ctx, p)
		if _, err := l.Write(ctx, p, []byte("in place"), &id); !errors.Is(err, ErrNeedsOverwrite) {
			t.Errorf("write in a read-only directory: %v, want ErrNeedsOverwrite", err)
		}
		if b, _ := os.ReadFile(p); string(b) != "mine" {
			t.Errorf("a refused write changed the file: %q", b)
		}
		res, err := l.write(ctx, p, []byte("in place"), &id, Options{Overwrite: true})
		if err != nil || res.How != Overwritten {
			t.Errorf("explicit overwrite in a read-only directory: %+v %v", res, err)
		}
		if b, _ := os.ReadFile(p); string(b) != "in place" {
			t.Errorf("file %q", b)
		}
		// and a conditional overwrite still refuses changed content
		os.WriteFile(p, []byte("IN PLACE"), 0o644)
		if _, err := l.write(ctx, p, []byte("mine"), &id, Options{Overwrite: true}); !errors.Is(err, ErrChanged) {
			t.Errorf("in place over changed content: %v", err)
		}
		if b, _ := os.ReadFile(p); string(b) != "IN PLACE" {
			t.Errorf("a refused overwrite changed the file: %q", b)
		}
	}
}

func TestReadOnlyFileIsRefusedEvenWhenForced(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root")
	}
	p := filepath.Join(t.TempDir(), "ro")
	os.WriteFile(p, []byte("keep"), 0o444)
	if _, err := (Local{}).Write(context.Background(), p, []byte("x"), nil); !errors.Is(err, ErrReadOnly) {
		t.Errorf("forced write to a 0444 file: %v", err)
	}
	if b, _ := os.ReadFile(p); string(b) != "keep" {
		t.Errorf("file %q", b)
	}
}

func TestLocalWatch(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	os.WriteFile(p, []byte("a"), 0o644)
	got := make(chan Identity, 16) // the truncated moment and the written file both fit
	cancel, err := Local{Poll: 5 * time.Millisecond}.Watch(p, func(id Identity) {
		select {
		case got <- id:
		default:
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(p, []byte("longer"), 0o644)
	// WriteFile truncates, then writes: a poll between the two sees the
	// empty file, a true identity of that moment; the written one follows
	for done := false; !done; {
		select {
		case id := <-got:
			switch id.Size {
			case 6:
				done = true
			case 0:
			default:
				t.Fatalf("identity %+v", id)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no notification of the written file")
		}
	}
	cancel()
	cancel()
}
