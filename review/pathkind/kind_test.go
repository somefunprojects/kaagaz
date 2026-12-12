package pathkind

import "testing"

// Kind is one rule, in one order: Generated, Data, Tests, Docs, Code.
func TestKind(t *testing.T) {
	for _, c := range []struct {
		p      string
		header bool
		want   Group
	}{
		{"a/b.go", false, Code},
		{"a/b.go", true, Generated},
		{"a/b_test.go", true, Generated}, // a generated test is generated
		{"api/openapi.json", false, Data},
		{"vendor/x/openapi.json", false, Generated}, // generated wins over data
		{"x.pb.go", false, Generated},
		{"a/b_test.go", false, Tests},
		{"README.md", false, Docs},
		{"docs/guide.md", false, Docs},
		{"tests/fixture.JSON", false, Data}, // data wins over tests
		{"a/testdata/in.txt", false, Data},  // non-source under testdata leaves tests
		{"a/testdata/out.golden", false, Data},
		{"a/TestData/x.input", false, Data},
		{"a/testdata/src/p/p.go", false, Tests}, // a source file there stays a test
		{"a/testdata/x.py", false, Tests},
		{"a/testdata", false, Tests}, // the folder's own row
		{"rows.csv", false, Data},
		{"x.tsv", false, Data},
		{"log.ndjson", false, Data},
		{"e.jsonl", false, Data},
		{"__snapshots__/a.snap", false, Data},
		{"config.yaml", false, Code}, // YAML and TOML stay code for now
		{"Cargo.toml", false, Code},
		{"package-lock.json", false, Generated},
		{"README.go", false, Code}, // a source file is never docs
		{"license_check.go", false, Code},
		{"docs/example.py", false, Code},
		{"COPYING.LESSER", false, Docs},
		{"COPYING", false, Docs},
	} {
		if got := Kind(c.p, c.header); got != c.want {
			t.Errorf("Kind(%q, %v) = %v, want %v", c.p, c.header, got, c.want)
		}
	}
}
