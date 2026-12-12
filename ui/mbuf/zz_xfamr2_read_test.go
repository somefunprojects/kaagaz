package mbuf

import "testing"

// TestZZXfamR2ReadPrefersPatchFileOverDroppedBuild: if a build begun by Begin
// reads file "a" via File("a") (putting f2 in b.files["a"]) and is then
// dropped without Done, a subsequent PatchFile("a") writes the newer File pf
// into b.done["a"]. Read("a") checks b.files first and returns the dropped
// build's older f2 instead of pf.
func TestZZXfamR2ReadPrefersPatchFileOverDroppedBuild(t *testing.T) {
	d := newDisk(map[string]string{"a": five})
	b := NewBuilder[*live](d)
	t.Cleanup(b.Close)

	b.Begin(4)
	if f := b.File("a"); f.Err != nil {
		t.Fatalf("premise: build 1 File(a) err %v", f.Err)
	}
	b.Done()

	// Start a second (stepped) build, read "a" in an early slice, then drop it.
	b.Begin(4)
	f2 := b.File("a")
	if f2.Err != nil {
		t.Fatalf("premise: dropped build File(a) err %v", f2.Err)
	}

	// PatchFile writes the newer File into b.done["a"].
	pf := b.PatchFile("a")
	if pf.Err != nil {
		t.Fatalf("premise: PatchFile(a) err %v", pf.Err)
	}
	if pf == f2 {
		t.Fatal("premise: PatchFile returned same File pointer as dropped build")
	}
	if got := b.Read("a"); got != pf {
		t.Errorf("Read(\"a\") = %p (dropped build %p), want PatchFile result %p", got, f2, pf)
	}
}
