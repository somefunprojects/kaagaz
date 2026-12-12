package reviewcomp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// Restated from TestZZB3LabelEveryStatus under the front's 2026-12-05 git-rule
// ruling: NUL-binary files use the "binary" label across every status (added,
// removed, modified, text -> binary, binary -> text, mixed NUL/Latin-1, copied),
// while Latin-1 files without NUL (added, removed, modified, text <-> Latin-1,
// copied) are diffed as text with no R81a row and show their lines escaped.
func TestBinaryGitRuleLabelEveryStatus(t *testing.T) {
	nul := "\x00\x01bin " + b3Body(30, "")
	nul2 := "\x00\x02bin " + b3Body(30, "x\n")
	lat := b3Body(30, "caf\xe9\n")
	lat2 := b3Body(30, "caf\xe9 changed\n")
	txt := b3Body(30, "cafe\n")
	oldFiles := map[string]string{
		"del/nul.bin": nul, "del/lat.dat": lat,
		"mod/nul.bin": nul, "mod/lat.dat": lat, "mod/mix1.dat": nul, "mod/mix2.dat": lat,
		"mod/txt2nul.bin": txt, "mod/nul2txt.bin": nul,
		"mod/txt2lat.dat": txt, "mod/lat2txt.dat": lat,
		"cp/nul_src.bin": nul, "cp/lat_src.dat": lat,
	}
	newFiles := map[string]string{
		"add/nul.bin": "\x00add " + b3Body(9, ""), "add/lat.dat": b3Body(9, "caf\xe9 add\n"),
		"del/nul.bin": "\x00gone", "del/lat.dat": "\x00gone",
		"mod/nul.bin": nul2, "mod/lat.dat": lat2, "mod/mix1.dat": lat2, "mod/mix2.dat": nul2,
		"mod/txt2nul.bin": nul2, "mod/nul2txt.bin": txt,
		"mod/txt2lat.dat": lat, "mod/lat2txt.dat": txt,
		"cp/nul_src.bin": nul, "cp/nul_cp.bin": nul2,
		"cp/lat_src.dat": lat, "cp/lat_cp.dat": lat2,
	}
	doc := buildReviewDocWithDeletes(t, oldFiles, newFiles)
	src := New(&b4Buffers{docs: map[string]*view.Document{}})
	t.Cleanup(src.Close)
	opts := tintOpts(tintTheme())
	src.Update(doc, opts)
	snap := ubSettle(t, src, doc, opts)

	wantBin := []struct {
		path, status, kind string
	}{
		{"add/nul.bin", "added", "binary"},
		{"del/nul.bin", "removed", "binary"},
		{"mod/nul.bin", "modified", "binary"},
		{"mod/mix1.dat", "modified", "binary → text"},
		{"mod/mix2.dat", "modified", "text → binary"},
		{"mod/txt2nul.bin", "modified", "text → binary"},
		{"mod/nul2txt.bin", "modified", "binary → text"},
		{"cp/nul_cp.bin", "added", "binary"},
	}
	for _, w := range wantBin {
		its := b3Items(doc, w.path)
		if len(its) == 0 {
			t.Errorf("%s: no item", w.path)
			continue
		}
		var facts []string
		for _, it := range its {
			facts = append(facts, b3Facts(it)...)
		}
		prefix := w.status + " · " + w.kind + " · "
		if len(facts) != 1 || !strings.HasPrefix(facts[0], prefix) {
			t.Errorf("%s: rows %q, want one starting %q", w.path, facts, prefix)
		}
	}
	wantLat := map[string]string{
		"add/lat.dat":     `caf\xE9 add`,
		"del/lat.dat":     `caf\xE9`,
		"mod/lat.dat":     `caf\xE9 changed`,
		"mod/txt2lat.dat": `caf\xE9`,
		"mod/lat2txt.dat": `caf\xE9`,
		"cp/lat_cp.dat":   `caf\xE9 changed`,
	}
	for p, needle := range wantLat {
		its := b3Items(doc, p)
		if len(its) == 0 {
			t.Errorf("%s: no item", p)
			continue
		}
		text, rows := b4Shown(snap, doc, p)
		if len(rows) != 0 {
			t.Errorf("%s: Latin-1 text file got R81a row %q", p, rows)
		}
		if !strings.Contains(text, needle) {
			t.Errorf("%s: Latin-1 line %q missing from shown text %q", p, needle, text)
		}
		if strings.ContainsRune(text, '\uFFFD') {
			t.Errorf("%s: invalid byte shown as U+FFFD instead of escaped: %q", p, text)
		}
	}
}

// Restated from TestZZB3StrayByteReasonsSayNotUTF8 under the front's
// 2026-12-05 git-rule ruling: a UTF-8 Go file with one stray Latin-1 byte
// reads as text (escaped \xE9, R14 "hidden or unusual characters" naming \xe9,
// not U+FFFD), never as "binary" or "text file became binary".
func TestBinaryGitRuleStrayByteReadsAsEscapedText(t *testing.T) {
	doc := buildReviewDocWithDeletes(t,
		map[string]string{"src/main.go": b3Stray(100, false)},
		map[string]string{"src/main.go": b3Stray(100, true)})
	its := b3Items(doc, "src/main.go")
	if len(its) == 0 {
		t.Fatal("no item")
	}
	sawHidden, sawByte, sawEscaped := false, false, false
	for _, it := range its {
		if f := b3Facts(it); len(f) != 0 {
			t.Errorf("stray-byte Go file got R81a row %q", f)
		}
		for _, r := range it.Reasons {
			if r.Plain() == "hidden or unusual characters" {
				sawHidden = true
				if strings.Contains(r.Evidence, `\xe9`) && !strings.Contains(r.Evidence, "U+FFFD") {
					sawByte = true
				} else {
					t.Errorf("hidden-char reason evidence = %q, want \\xe9 (not U+FFFD)", r.Evidence)
				}
			}
			if r.Plain() == "text file became binary" || r.Plain() == "binary file" {
				t.Errorf("stray-byte Go file got binary reason %q", r.Plain())
			}
		}
		if strings.Contains(reviewdoc.Text(it.PaneLines()), `\xE9`) {
			sawEscaped = true
		}
	}
	if !sawHidden || !sawByte {
		t.Errorf("stray-byte Go file missing R14 \"hidden or unusual characters\" reason with \\xe9 (sawHidden=%v sawByte=%v)", sawHidden, sawByte)
	}
	if !sawEscaped {
		t.Error("stray-byte Go file missing escaped \\xE9 in PaneLines")
	}
}

// Restated from TestZZB3PastCapMixedSides under the front's 2026-12-05
// git-rule ruling: past the cap (MaxFiles=1), mixed NUL-binary / text files
// show R81a "binary" rows at once with no green/red or "loading" and build 0
// owned copies, while stray-byte text files (valid <-> stray) past the cap show
// their escaped text change with no R81a row and no "loading".
func TestBinaryGitRulePastCapMixedNulSides(t *testing.T) {
	nulSide := func(n int) string { return "\x00\x01" + b3Body(n, "") }
	oldFiles := map[string]string{
		"a_cap.go":    "package p\n\nfunc Cap() int { return 1 }\n",
		"z_mix.go":    b3Body(40, ""),
		"z_mix2.go":   nulSide(40),
		"z_stray1.go": b3Stray(40, false),
		"z_stray2.go": b3Stray(40, true),
	}
	newFiles := map[string]string{
		"a_cap.go":    "package p\n\nfunc Cap() int { return 2 }\n",
		"z_mix.go":    nulSide(40),
		"z_mix2.go":   b3Body(41, ""),
		"z_stray1.go": b3Stray(40, true),
		"z_stray2.go": b3Stray(41, false),
	}
	doc := buildReviewDocWithDeletes(t, oldFiles, newFiles)
	dCap := view.NewDocument(newFiles["a_cap.go"], buffer.Options{})
	t.Cleanup(dCap.Close)
	dMix2 := view.NewDocument(newFiles["z_mix2.go"], buffer.Options{})
	t.Cleanup(dMix2.Close)
	dStray2 := view.NewDocument(newFiles["z_stray2.go"], buffer.Options{})
	t.Cleanup(dStray2.Close)
	src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap, "z_mix2.go": dMix2, "z_stray2.go": dStray2}})
	t.Cleanup(src.Close)
	opts := tintOpts(tintTheme())
	opts.MaxFiles = 1
	snap := src.Update(doc, opts)
	want := map[string]string{
		"z_mix.go":  "text → binary",
		"z_mix2.go": "binary → text",
	}
	for p, kind := range want {
		its := b3Items(doc, p)
		if len(its) == 0 {
			t.Fatalf("no item for %s", p)
		}
		var heads []string
		for _, it := range its {
			heads = append(heads, bbItemHead(snap, it.Content))
		}
		if !strings.Contains(strings.Join(heads, "|"), kind) {
			t.Errorf("%s: past-cap heads %q, want %q", p, heads, kind)
		}
		for _, it := range its {
			bbAssertNoGreenRedOrLoading(t, snap, it)
		}
	}
	for _, p := range []string{"z_stray1.go", "z_stray2.go"} {
		its := b3Items(doc, p)
		if len(its) == 0 {
			t.Fatalf("no item for %s", p)
		}
		text, rows := b4Shown(snap, doc, p)
		if len(rows) != 0 {
			t.Errorf("%s: stray-byte text file past cap got R81a row %q", p, rows)
		}
		if !strings.Contains(text, `caf\xE9`) {
			t.Errorf("%s: stray-byte text file past cap missing escaped caf\\xE9 in %q", p, text)
		}
		if strings.ContainsRune(text, '\uFFFD') {
			t.Errorf("%s: invalid byte shown as U+FFFD in %q", p, text)
		}
		for _, it := range its {
			if strings.Contains(strings.ToLower(bbItemHead(snap, it.Content)), "loading") {
				t.Errorf("%s: past-cap stray-byte item says loading: %q", p, bbItemHead(snap, it.Content))
			}
		}
	}
	if n := ownedCopyCount(src); n != 0 {
		t.Errorf("ownedCopyCount = %d past the cap, want 0", n)
	}
}

// Restated from TestZZB3MixedSides2000ItemsR102Flat under the front's
// 2026-12-05 git-rule ruling: 2000 mixed NUL-binary / text items (half
// text -> binary, half binary -> text) keep build slices flat (R102).
func TestBinaryGitRuleMixedNulSides2000ItemsR102Flat(t *testing.T) {
	const (
		nFiles = 2000
		budget = 512 * 64 // ui.codeStep
	)
	oldFiles := make(map[string]string, nFiles)
	newFiles := make(map[string]string, nFiles)
	docs := map[string]*view.Document{}
	for i := range nFiles {
		p := fmt.Sprintf("src/f%04d.go", i)
		txt := b3Stray(40+i%7, false)
		nul := "\x00\x01" + txt
		if i%2 == 0 {
			oldFiles[p], newFiles[p] = txt, nul
			continue
		}
		oldFiles[p], newFiles[p] = nul, b3Stray(41+i%7, false)
		d := view.NewDocument(newFiles[p], buffer.Options{})
		t.Cleanup(d.Close)
		docs[p] = d
	}
	doc := buildReviewDocWithDeletes(t, oldFiles, newFiles)
	if len(doc.Items) < nFiles {
		t.Fatalf("premise: %d items", len(doc.Items))
	}
	n := 0
	for _, it := range doc.Items {
		if len(b3Facts(it)) > 0 {
			n++
		}
	}
	if n < nFiles {
		t.Fatalf("premise: %d R81a rows of %d files", n, nFiles)
	}
	src := New(&memBuffers{docs: docs})
	t.Cleanup(src.Close)
	opts := tintOpts(tintTheme())
	src.Begin(doc, opts)
	maxTicks := 0
	for {
		done := src.Step(budget, 0)
		if tk := src.Ticks(); tk > maxTicks {
			maxTicks = tk
		}
		if done {
			break
		}
	}
	if maxTicks > 2*budget {
		t.Errorf("2000 mixed-kind items: a step spiked to %d ticks (budget %d)", maxTicks, budget)
	}
}

// Restated from TestZZPO4BinaryBaseWithBOMPrefixGetsBOMBadge under the front's
// 2026-12-05 git-rule ruling: a NUL-binary base whose first bytes happen to be
// EF BB BF has no byte order mark and gets no BOM badge (live or past-cap copy).
func TestBinaryGitRuleNulBinaryBaseWithBOMPrefixNoBOMBadge(t *testing.T) {
	oldS := "\xef\xbb\xbf\x00\x01\x02\x03a\n"
	newS := "a\n"
	dLive := po4Doc(t, []byte(newS))
	docLive := buildReviewDocWithDeletes(t, map[string]string{"z_file.txt": oldS}, map[string]string{"z_file.txt": newS})
	srcLive := New(&memBuffers{docs: map[string]*view.Document{"z_file.txt": dLive}})
	t.Cleanup(srcLive.Close)
	opts := tintOpts(tintTheme())
	srcLive.Update(docLive, opts)
	settle(t, srcLive, docLive, opts)
	if got := badgeInHead(srcLive.Current(), "z_file.txt"); got != "" {
		t.Errorf("live file, NUL binary base -> text: head says %q, want no badge", got)
	}

	dCap := view.NewDocument(po4CapNew, buffer.Options{})
	t.Cleanup(dCap.Close)
	docPast := buildReviewDocWithDeletes(t,
		map[string]string{"a_cap.go": po4CapOld, "z_file.txt": oldS},
		map[string]string{"a_cap.go": po4CapNew, "z_file.txt": newS})
	srcPast := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap, "z_file.txt": dLive}})
	t.Cleanup(srcPast.Close)
	past := tintOpts(tintTheme())
	past.MaxFiles = 1
	srcPast.Update(docPast, past)
	settle(t, srcPast, docPast, past)
	if got := badgeInHead(srcPast.Current(), "z_file.txt"); got != "" {
		t.Errorf("copy past the cap, NUL binary base -> text: head says %q, want no badge", got)
	}
}
