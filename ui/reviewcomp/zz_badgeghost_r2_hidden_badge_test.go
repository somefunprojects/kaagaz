package reviewcomp

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZBadgeGhostR2DroppedBuildUTF16HidesTrueBadgeOnPatchReload: the symmetric
// direction of skipped tests TestZZXfamR2SteppedDropReadThenPatchReloadClosedUTF16KeepsStaleBadge
// and TestZZXfamR2ReadPrefersPatchFileOverDroppedBuild.
//
// When a stepped build reads a file while it is UTF-16 into mb.files[p] and is
// then dropped (Source.Drop), mb.files remains detached from mb.done holding
// that stale UTF-16 File. When the file is actually UTF-8 CRLF (true
// "line endings changed" badge) and its header is rebuilt by PatchReload (or
// Patch) before any tint is entered in b.tints — e.g. an unfolded 2-item live
// file whose first item is a fallbackCopy (look-alike letters) and whose second
// item binds live — badgeOf calls mb.Read and receives the dropped build's
// UTF-16 File (even shadowing mb.Open for an open tab). badgeOf sees !tintable
// and skips the file's real tint, emitting "". Because Item 2 then reuses the
// settled tint (whose saidBadge is already "line endings changed"), SettleTints
// never fires and the true badge stays permanently hidden until a full rebuild.
func TestZZBadgeGhostR2DroppedBuildUTF16HidesTrueBadgeOnPatchReload(t *testing.T) {
	oldFile := "package z\n\nfunc One() int {\n\t// old\n\treturn 1\n}\n\nfunc two() int {\n\treturn 1\n}\n"
	crlf1 := "package z\r\n\nfunc One() int {\n\t// p\u0430y //nolint\n\treturn 2\n}\n\nfunc two() int {\n\treturn 10\n}\n"
	crlf2 := "package z\r\n\nfunc One() int {\n\t// p\u0430y //nolint\n\treturn 2\n}\n\nfunc two() int {\n\treturn 20\n}\n"

	for _, tc := range []struct {
		name   string
		closed bool
	}{
		{"closed", true},
		{"open_tab", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := map[string]string{"a0.go": "package p\n\nfunc A() int { return 1 }\n", "z_file.go": oldFile}
			now := map[string]string{"a0.go": "package p\n\nfunc A() int { return 2 }\n", "z_file.go": crlf1}
			dA0 := view.NewDocument(now["a0.go"], buffer.Options{})
			t.Cleanup(dA0.Close)
			dZ1 := po4Doc(t, []byte(crlf1))
			bufs := &memBuffers{docs: map[string]*view.Document{"a0.go": dA0, "z_file.go": dZ1}}

			opts := Options{MaxFiles: 7}
			var files Buffers = bufs
			if tc.closed {
				files = zzBLClosed{bufs}
			}
			src := New(files)
			t.Cleanup(src.Close)

			// Build 1: z_file.go is UTF-8 CRLF (base is LF) -> badged "line endings changed".
			doc1 := buildReviewDocWithDeletes(t, old, now)
			src.Update(doc1, opts)
			settle(t, src, doc1, opts)
			src.Update(doc1, opts)
			if got := cbrBadges(src.Current(), "z_file.go"); len(got) == 0 || got[0] != "line endings changed" {
				t.Fatalf("premise: initial z_file.go badges %q, want [line endings changed]", got)
			}

			// Stepped build starts while z_file.go is temporarily UTF-16 (no final NL so
			// badgeTint calls b.file("z_file.go"), populating mb.files["z_file.go"] with UTF-16),
			// then is dropped before committing.
			d16, u16 := zzR3UTF16(t)
			bufs.docs["z_file.go"] = d16
			now["z_file.go"] = u16
			docUTF16 := buildReviewDocWithDeletes(t, old, now)

			src.Begin(docUTF16, opts)
			readUTF16 := false
			for src.Building() {
				src.Step(1, 0)
				if f := src.mb.Read("z_file.go"); f != nil && f.Now != nil && f.Now.Format().Encoding != buffer.UTF8 {
					readUTF16 = true
					break
				}
			}
			if !readUTF16 || !src.Building() {
				t.Fatalf("premise: stepped build did not pause after reading UTF-16 z_file.go into mb.files (readUTF16=%v building=%v)", readUTF16, src.Building())
			}
			src.Drop()

			// Now z_file.go is UTF-8 CRLF (edited in two() so PatchReload patches z_file.go).
			// Reuse the same Document (edited in place, or a fresh doc with same CRLF):
			// even a fresh doc settles and calls Patch, which still hits mb.Read -> UTF-16!
			dZ2 := po4Doc(t, []byte(crlf2))
			bufs.docs["z_file.go"] = dZ2
			now["z_file.go"] = crlf2
			doc2 := buildReviewDocWithDeletes(t, old, now)

			if _, ok := src.PatchReload(opts, PlanReload(doc1, doc2)); !ok {
				t.Fatalf("premise: PatchReload refused (%q)", src.Refusal())
			}
			if names := src.SettleTints(); len(names) > 0 {
				src.Patch(doc2, opts, Change{Tail: -1, Names: names})
			}
			if names := src.SettleTints(); len(names) > 0 {
				src.Patch(doc2, opts, Change{Tail: -1, Names: names})
			}
			if got := cbrBadges(src.Current(), "z_file.go"); len(got) == 0 || got[0] != "line endings changed" {
				t.Errorf("%s unfolded 2-item live z_file.go (UTF-8 CRLF) via PatchReload after dropped UTF-16 stepped read: head badges = %q, want [line endings changed] (true badge permanently hidden)", tc.name, got)
			}
		})
	}
}
