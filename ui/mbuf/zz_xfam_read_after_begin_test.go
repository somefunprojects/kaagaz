package mbuf

import "testing"

// TestZZXfamReadReflectsPatchFileAfterDroppedBegin: Builder.Read is documented
// as "file p's File as the build in progress, or the last one and the patches
// since, read it". Begin replaces b.files with a new empty map while leaving
// b.done on the previous build; if that build is abandoned (not Done),
// PatchFile writes into b.done while Read still looks up b.files and returns
// nil instead of the patched File.
func TestZZXfamReadReflectsPatchFileAfterDroppedBegin(t *testing.T) {
	d := newDisk(map[string]string{"a": five})
	b := NewBuilder[*live](d)
	t.Cleanup(b.Close)

	b.Begin(4)
	if f := b.File("a"); f.Err != nil {
		t.Fatalf("premise: File(a) err %v", f.Err)
	}
	b.Done()

	// Start a second build and abandon it (as reviewcomp Source.Drop does).
	b.Begin(4)

	pf := b.PatchFile("a")
	if pf.Err != nil {
		t.Fatalf("premise: PatchFile(a) err %v", pf.Err)
	}
	if got := b.Read("a"); got != pf {
		t.Errorf("Read(\"a\") = %v, want patched File %v (Read looked in detached b.files instead of b.done)", got, pf)
	}
}
