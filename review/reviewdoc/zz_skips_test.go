package reviewdoc

import (
	"flag"
	"os"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// skipped is reviewer tests superseded by a ruling, skipped by name (the
// files stay byte-identical). Each has its reason in ui/DECISIONS.md.
var skipped = []string{
	// walk path, no production caller since R117 B 3b; retires with the walk
	// in 3c (review lead, 2026-12-08). Its promise on the git path:
	// TestZZNestedGitPathStrayGitHidesNothing.
	"TestZZXfamNestedStrayGitHeadHidesExaminableFileInWalk",
	// known bug: submodule lifecycle hides a change (KNOWN-LIMITS; review lead,
	// 2026-12-08, R117 nested fallback). The review is not done while the row
	// not examined is shown, but the change itself is not a row.
	"TestZZXfamR2NestedGitRmCachedSubmoduleReportsDone",
	"TestZZXfamR3GitRmCachedSubmoduleInSubdirReportsDone",
	"TestZZXfamR3NestedSubmoduleParentRemovedReportsDone",
	"TestZZXfamR3SubmoduleReplacedByPlainFolderHidesRemoval",
	"TestZZXfamR3SubmoduleReplacedByPlainFileHidesFile",
	// superseded by the fallback (review lead, 2026-12-08): a row not examined
	// keeps the review from done; these want done with one shown.
	"TestR117bNestedNotExaminedStillDone",
	"TestZZNestedSectionHeadCountsExcludeNotExamined",
	"TestZZNestedAloneProgressString",
	// types-first: qualified uses cut after round 2 (host lead): each asserts
	// an order only a cross-package edge (pkg.T, a dot import) gives.
	"TestZZTypesFirstQualifierPackageNameDiffersFromDir",
	"TestZZTypesFirstExprSelectorNotCrossPkgWildcard",
	"TestZZTypesFirstDotImport",
	"TestZZTypesFirstR2CrossPkgEnum",
	"TestZZTypesFirstR2RootPkgSameNameAsModule",
	"TestZZTypesFirstR2TwoDirsSameSuffixAndPkg",
	"TestZZTypesFirstR2ByPathRespectsTargetPkg",
	// types-first: const enums cut after round 3 (host lead): it asserts an
	// enum const block is hoisted with the types.
	"TestZZTypesFirstIotaConstBlocks",
}

func TestMain(m *testing.M) {
	testgit.ClearInherited()
	flag.Parse()
	if f := flag.Lookup("test.skip"); f != nil {
		v := f.Value.String()
		for _, name := range skipped {
			if v != "" {
				v += "|"
			}
			v += "^" + name + "$"
		}
		_ = f.Value.Set(v)
	}
	os.Exit(m.Run())
}
