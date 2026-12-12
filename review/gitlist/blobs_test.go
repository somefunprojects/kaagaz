package gitlist

import (
	"bytes"
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
)

func blobIDs(t *testing.T, dir string) map[string]string {
	t.Helper()
	ids := map[string]string{}
	for _, e := range strings.Split(git(t, dir, "ls-tree", "-r", "-z", "HEAD"), "\x00") {
		head, p, ok := strings.Cut(e, "\t")
		if ok {
			ids[p] = strings.Fields(head)[2]
		}
	}
	return ids
}

// Twenty concurrent readers each get their own blob's bytes, through one
// process.
func TestBlobConcurrent(t *testing.T) {
	dir := newRepo(t)
	for i := range 20 {
		write(t, dir, fmt.Sprintf("f%d", i), strings.Repeat(fmt.Sprintf("blob %d\n", i), 1000+i))
	}
	commitAll(t, dir)
	ids := blobIDs(t, dir)
	ps := newPids()
	l, err := New(context.Background(), dir, Options{started: ps.hook()})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	ps.all() // New's own calls
	before := 0
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b, err := l.Blob(context.Background(), ids[fmt.Sprintf("f%d", i)], 1<<20)
			if err != nil || string(b) != strings.Repeat(fmt.Sprintf("blob %d\n", i), 1000+i) {
				t.Errorf("f%d: %v (%d bytes)", i, err, len(b))
			}
		}()
	}
	wg.Wait()
	if n := len(ps.all()); before != 0 || n != 1 {
		t.Fatalf("processes started for the reads: %d (before %d)", n, before)
	}
}

// Missing ids, ids of other objects and ids not in full form are refused
// with a sentence; the process lives on for the next read.
func TestBlobMissingAndNotBlob(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "d/f", "content\n")
	commitAll(t, dir)
	ids := blobIDs(t, dir)
	tree := strings.TrimSpace(git(t, dir, "rev-parse", "HEAD:d"))
	ps := newPids()
	l, err := New(context.Background(), dir, Options{started: ps.hook()})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	ps.all()
	if _, err := l.Blob(context.Background(), "HEAD:d/f", 100); KindOf(err) != Missing || !strings.Contains(err.Error(), "not a full object id") {
		t.Fatalf("name: %v", err)
	}
	if len(ps.all()) != 0 {
		t.Fatal("a process started for an id refused by its form")
	}
	_, err = l.Blob(context.Background(), strings.Repeat("ab", 20), 100)
	if KindOf(err) != Missing || err.Error() != "the repository has no blob "+strings.Repeat("ab", 20)+" (missing)." {
		t.Fatalf("missing: %v", err)
	}
	if _, err := l.Blob(context.Background(), tree, 100); KindOf(err) != Missing || !strings.Contains(err.Error(), "(it is a tree, not a blob)") {
		t.Fatalf("tree: %v", err)
	}
	if _, err := l.Blob(context.Background(), ids["d/f"], 3); KindOf(err) != TooBig {
		t.Fatalf("too big: %v", err)
	}
	b, err := l.Blob(context.Background(), ids["d/f"], 100)
	if err != nil || string(b) != "content\n" {
		t.Fatalf("after refusals: %q %v", b, err)
	}
	if n := len(ps.all()); n != 1 {
		t.Fatalf("%d processes; the refusals should have kept the first", n)
	}
}

// A 50 MB blob comes back whole, and readers queued behind it wait for
// that read and no longer.
func TestBlobLarge(t *testing.T) {
	loadbudget.Watch(t)
	dir := newRepo(t)
	write(t, dir, "small", "s\n")
	big := make([]byte, 50<<20)
	r := rand.New(rand.NewPCG(1, 2))
	for i := 0; i < len(big); i += 8 {
		v := r.Uint64()
		for j := 0; j < 8 && i+j < len(big); j++ {
			big[i+j] = byte(v >> (8 * j))
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "big.bin"), big, 0o644); err != nil {
		t.Fatal(err)
	}
	commitAll(t, dir)
	ids := blobIDs(t, dir)
	os.Remove(filepath.Join(dir, "big.bin"))
	l, err := New(context.Background(), dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, err := l.Blob(context.Background(), ids["small"], 10); err != nil { // start the process
		t.Fatal(err)
	}
	if _, err := l.Blob(context.Background(), ids["big.bin"], 1<<20); KindOf(err) != TooBig {
		t.Fatalf("over the limit: %v", err)
	}
	var bigTook time.Duration
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		t0 := time.Now()
		b, err := l.Blob(context.Background(), ids["big.bin"], 64<<20)
		bigTook = time.Since(t0)
		if err != nil || !bytes.Equal(b, big) {
			t.Errorf("big: %v, %d bytes", err, len(b))
		}
	}()
	time.Sleep(time.Millisecond)
	waits := make([]time.Duration, 8)
	for i := range waits {
		wg.Add(1)
		go func() {
			defer wg.Done()
			t0 := time.Now()
			if b, err := l.Blob(context.Background(), ids["small"], 10); err != nil || string(b) != "s\n" {
				t.Errorf("small: %q %v", b, err)
			}
			waits[i] = time.Since(t0)
		}()
	}
	wg.Wait()
	for _, w := range waits {
		if w > bigTook+loadbudget.Budget(250*time.Millisecond) {
			t.Errorf("a small read waited %v; the big read took %v", w, bigTook)
		}
	}
	t.Logf("50 MB read %v; small reads waited at most %v", bigTook, maxWait(waits))
}

func maxWait(d []time.Duration) time.Duration {
	m := time.Duration(0)
	for _, x := range d {
		m = max(m, x)
	}
	return m
}

// hungCatFile is a fake git whose cat-file answers "info" and then never
// sends the contents.
func hungCatFile(t *testing.T, top string) string {
	return fakeGit(t, answers(top, "2.50.0")+`
case "$*" in *cat-file*)
	while read cmd id; do
		if [ "$cmd" = info ]; then echo "$id blob 5"; else /bin/sleep 1000; fi
	done;;
esac
exit 0`)
}

// Close while a read is in flight: the read returns Closed at once, the
// process is killed and reaped, and later calls say Closed.
func TestBlobCloseInFlight(t *testing.T) {
	loadbudget.Watch(t)
	isolate(t)
	top := t.TempDir()
	ps := newPids()
	l, err := New(context.Background(), top, Options{Git: hungCatFile(t, top), started: ps.hook()})
	if err != nil {
		t.Fatal(err)
	}
	ps.all()
	id := strings.Repeat("cd", 20)
	done := make(chan error, 1)
	go func() {
		_, err := l.Blob(context.Background(), id, 100)
		done <- err
	}()
	var pid int
	select {
	case pid = <-ps.ch:
	case <-time.After(5 * time.Second):
		t.Fatal("cat-file never started")
	}
	time.Sleep(200 * time.Millisecond) // the read is waiting on contents
	t0 := time.Now()
	l.Close()
	select {
	case err := <-done:
		if KindOf(err) != Closed || err.Error() != "the git reader was closed." {
			t.Fatalf("in flight: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the read in flight did not return after Close")
	}
	if took := time.Since(t0); took > loadbudget.Budget(2*time.Second) {
		t.Fatalf("Close took %v", took)
	}
	if !gone(t, pid, 2*time.Second) {
		t.Fatalf("cat-file %d not reaped", pid)
	}
	if _, err := l.Blob(context.Background(), id, 100); KindOf(err) != Closed {
		t.Fatalf("after Close: %v", err)
	}
	if _, err := l.List(context.Background(), ""); KindOf(err) != Closed {
		t.Fatalf("List after Close: %v", err)
	}
}

// A read that passes the time limit: Timeout, the process killed and
// reaped; the next read starts a new one.
func TestBlobTimeout(t *testing.T) {
	isolate(t)
	top := t.TempDir()
	ps := newPids()
	l, err := New(context.Background(), top, Options{Git: hungCatFile(t, top), started: ps.hook()})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	l.opt.Timeout = 300 * time.Millisecond // New's calls ran with the default
	ps.all()
	id := strings.Repeat("cd", 20)
	_, err = l.Blob(context.Background(), id, 100)
	if KindOf(err) != Timeout || !strings.HasPrefix(err.Error(), "git cat-file did not finish within") {
		t.Fatalf("%v", err)
	}
	first := ps.all()
	if len(first) != 1 || !gone(t, first[0], 2*time.Second) {
		t.Fatalf("first process %v not reaped", first)
	}
	if l.blobs.running() {
		t.Fatal("a timed-out process is still the current one")
	}
	_, _ = l.Blob(context.Background(), id, 100)
	if second := ps.all(); len(second) != 1 || second[0] == first[0] {
		t.Fatalf("second read's process %v (first %v)", second, first)
	}
}

// The process ends after IdleBlobs without a call, and comes back.
func TestBlobIdleEnd(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "f", "x\n")
	commitAll(t, dir)
	ids := blobIDs(t, dir)
	ps := newPids()
	l, err := New(context.Background(), dir, Options{IdleBlobs: 150 * time.Millisecond, started: ps.hook()})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	ps.all()
	if _, err := l.Blob(context.Background(), ids["f"], 10); err != nil {
		t.Fatal(err)
	}
	pid := ps.all()[0]
	deadline := time.Now().Add(3 * time.Second)
	for l.blobs.running() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if l.blobs.running() || !gone(t, pid, 2*time.Second) {
		t.Fatal("idle process not ended")
	}
	if b, err := l.Blob(context.Background(), ids["f"], 10); err != nil || string(b) != "x\n" {
		t.Fatalf("after idle: %q %v", b, err)
	}
}
