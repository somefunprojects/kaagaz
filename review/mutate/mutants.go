package main

const (
	obj = "./review/gitobj/"
	cs  = "./review/changeset/"
	led = "./review/ledger/"
)

// mutants disable, one at a time, each defence of the ledger: the object
// reader's verification and limits, reads that cannot block, the walk as
// the truth, the cache's rule, the classification that may not drop
// anything, and the ledger's fingerprints and units.
var mutants = []mutant{
	// The object reader (review/gitobj).
	{Name: "objects not checked against their ids", File: "review/gitobj/gitobj.go",
		Find: "\tif got != id {", Replace: "\tif false && got != id {",
		Pkgs: []string{obj, cs}, Run: "TestDamageIsAnError|TestObjectsAreVerified"},
	{Name: "duplicate tree entries accepted", File: "review/gitobj/gitobj.go",
		Find: `case seen[name]:`, Replace: `case false && seen[name]:`,
		Pkgs: []string{obj}, Run: "TestParseTreeStrict"},
	{Name: "unsorted trees accepted", File: "review/gitobj/gitobj.go",
		Find: `if len(out) > 0 && key <= prev {`, Replace: `if len(out) > 0 && key <= prev && false {`,
		Pkgs: []string{obj, cs}, Run: "TestParseTreeStrict|TestZZReview3_DuplicateTreeEntries"},
	{Name: "unsafe tree names accepted", File: "review/gitobj/gitobj.go",
		Find: `case name == "" || name == "." || name == ".." || strings.Contains(name, "/"):`, Replace: `case false:`,
		Pkgs: []string{obj}, Run: "TestParseTreeStrict"},
	{Name: ".git accepted in trees", File: "review/gitobj/gitobj.go",
		Find: `case !allowDotGit && strings.EqualFold(name, ".git"):`, Replace: `case false:`,
		Pkgs: []string{obj}, Run: "TestParseTreeStrict"},
	{Name: "loose object size not bounded", File: "review/gitobj/gitobj.go",
		Find: "\tif size > s.lim.maxObject() {", Replace: "\tif false {",
		Pkgs: []string{obj}, Run: "TestDamageIsAnError"},
	{Name: "delta chains not bounded", File: "review/gitobj/gitobj.go",
		Find: `if depth+len(deltas) > s.lim.maxChain() {`, Replace: `if false {`,
		Pkgs: []string{obj}, Run: "TestDamageIsAnError"},
	{Name: "delta copies not checked", File: "review/gitobj/gitobj.go",
		Find: `if off+n > int64(len(base)) || int64(len(out))+n > dstSize {`, Replace: `if false {`,
		Pkgs: []string{obj}, Run: "TestApplyDeltaBounds"},
	{Name: "id format of the wrong length accepted", File: "review/gitobj/gitobj.go",
		Find: `if a, ok := AlgoOf(id); !ok || a != s.algo {`, Replace: `if _, ok := AlgoOf(id); !ok {`,
		Pkgs: []string{obj}, Run: "TestFormatIsTheCallers"},

	// Reads cannot block.
	{Name: "special files opened as files", File: "review/gitobj/dir.go",
		Find: "\tif !fi.Mode().IsRegular() {\n\t\tf.Close()\n\t\treturn nil, nil, ErrNotRegular", Replace: "\tif false {\n\t\tf.Close()\n\t\treturn nil, nil, ErrNotRegular",
		Pkgs: []string{obj}, Run: "TestSafeOpen"},
	{Name: "blocking open", File: "review/gitobj/safe_unix.go",
		Find: `const openFlags = os.O_RDONLY | syscall.O_NONBLOCK | syscall.O_NOFOLLOW`, Replace: `const openFlags = os.O_RDONLY | syscall.O_NOFOLLOW`,
		Also: []edit{{"review/gitobj/safe_unix.go", `const openFlagsFollow = os.O_RDONLY | syscall.O_NONBLOCK`, `const openFlagsFollow = os.O_RDONLY`}},
		Pkgs: []string{obj}, Run: "TestSafeOpen"},
	{Name: "no time limit on reads", File: "review/gitobj/budget.go",
		Find: "\tcase <-t.C:\n", Replace: "\tcase <-make(chan int):\n",
		Pkgs: []string{obj}, Run: "TestSafeOpen"},

	// The label of a change of line endings (review/reviewdoc demotes on
	// it only what the tokens of a Go file prove; ruling R36).
	{Name: "a lone CR is a change of line endings", File: "review/changeset/content.go",
		Find: `if ea, eb := a.EOL(i), b.EOL(i); ea != bytetext.LF && ea != bytetext.CRLF || eb != bytetext.LF && eb != bytetext.CRLF ||`, Replace: `if ea, eb := a.EOL(i), b.EOL(i); ea == bytetext.NoEOL || eb == bytetext.NoEOL ||`,
		Pkgs: []string{cs}, Run: "TestLoneCRIsNotALineEndingChange"},

	// Nothing at a base path is dropped, and labels drop nothing.
	{Name: "submodule kept when its directory is gone", File: "review/changeset/view.go",
		Find: "\t\tif b.mode == ModeGitlink {\n", Replace: "\t\tif b.mode == ModeGitlink {\n\t\t\tv.view[p] = side{mode: ModeGitlink, oid: b.oid}\n\t\t\tcontinue\n\t\t}\n\t\tif false {\n",
		Pkgs: []string{cs}, Run: "TestZZReview3Oracle_SubmoduleDirRemoved|TestZZReview3Oracle_UnreadableAtSubmodulePath"},
	{Name: "unreadable directory at a base path dropped", File: "review/changeset/view.go",
		Find: "\t\t\t\tv.view[p] = side{err: d.err}\n", Replace: "",
		Pkgs: []string{cs}, Run: "TestZZReview3Oracle_UnreadableAtSubmodulePath"},
	{Name: "unreadable base blob not shown", File: "review/changeset/load.go",
		Find: `t.err = "the base's content here cannot be read (" + msg + ")"`, Replace: `_ = msg`,
		Pkgs: []string{cs}, Run: "TestObjectsAreVerified|TestMissingBaseObjectsAreAtoms"},
	{Name: "unreadable base subtree not shown", File: "review/changeset/load.go",
		Find: "\t\tproblemFiles = append(problemFiles, &FileChange{Status: Unreadable, NewPath: d,\n\t\t\tChanges: []Change{{Kind: KindUnreadable, Path: d, Detail: why}}})", Replace: "\t\t_, _ = d, why",
		Pkgs: []string{cs}, Run: "TestMissingBaseObjectsAreAtoms"},
	{Name: "ignored files dropped", File: "review/changeset/extra.go",
		Find: "\t\tg := v.groupOf(o.path)\n", Replace: "\t\tg := v.groupOf(o.path)\n\t\tif g.ignored != \"\" {\n\t\t\tcontinue\n\t\t}\n",
		Pkgs: []string{cs}, Run: "TestReview2HoleBackdatedIgnored|TestReview2HoleIgnoredDir|TestAdversary"},
	{Name: "nested repository files dropped", File: "review/changeset/view.go",
		Find: `if _, was := v.baseExtra[p]; was || v.underNested(p) != "" || v.ign.file(p).ignored {`, Replace: `if v.underNested(p) != "" { v.covered[p] = true }; if _, was := v.baseExtra[p]; was || v.ign.file(p).ignored {`,
		Pkgs: []string{cs}, Run: "TestEveryObjectIsAnAtom|TestReview2HoleDotGitDirectory|TestZZReview3Oracle_SelfCheck"},
	{Name: "directory not rebuilt in Verify", File: "review/changeset/apply.go",
		Find: `errs = append(errs, cs.verifyDisk()...)`, Replace: ``,
		Pkgs: []string{cs}, Run: "TestVerifyDetectsMissingDiskChange"},
	{Name: "new file limit off", File: "review/changeset/load.go",
		Find: "\t\tif newFiles > maxNew {", Replace: "\t\tif false {",
		Pkgs: []string{cs}, Run: "TestNewFileLimit"},
	{Name: "load budget off", File: "review/changeset/load.go",
		Find: "\t\t\tif *budget < n {", Replace: "\t\t\tif false {",
		Pkgs: []string{cs}, Run: "TestNewFileLimit"},

	// The ledger.
	{Name: "fingerprint without blob ids", File: "review/ledger/ledger.go",
		Find: `w([]byte(c.NewOID))`, Replace: `_ = c.NewOID`,
		Pkgs: []string{led}, Run: "TestFingerprintCoversIDs"},
	{Name: "groups split into atoms", File: "review/ledger/ledger.go",
		Find: `if !f.Grouped {`, Replace: `if true {`,
		Pkgs: []string{led}, Run: "TestGroupedUnits"},
}

// redundant lists mutants that remove one of two defences against the same
// thing, with what still stops it; they may survive.
var redundant = map[string]string{
	"id format of the wrong length accepted": "the object found under the longer id is hashed with the store's own format and does not match: the read fails as corrupt instead of as malformed",
}
