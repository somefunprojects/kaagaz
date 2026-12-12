package pathkind

import "testing"

func TestGroupOf(t *testing.T) {
	for p, want := range map[string]Group{
		"a/b_test.go": Tests, "test_x.py": Tests, "web/x.spec.ts": Tests, "x.test.js": Tests,
		"src/__tests__/a.js": Tests, "pkg/TestData/x.bin": Tests, "testdata/": Tests,
		"README.md": Docs, "docs/x.go": Code, "docs/guide.html": Docs, "README.MD": Docs, "LICENSE": Docs,
		"LICENSE-MIT": Docs, "CHANGELOG": Docs, "x.markdown": Docs, "g.adoc": Docs, "CMakeLists.txt": Code,
		"requirements.txt": Code, "requirements-dev.txt": Code, "Makefile": Code, "Dockerfile": Code,
		"tests/x.go": Tests, "test/helper.js": Tests, "spec/a_spec.rb": Tests, "foo_test.py": Tests,
		"test_util.go": Code, "x.test.go": Code, "Foo.Test.tsx": Tests, "a_test.GO": Code, "contest.go": Code, "a/notes.rst": Docs, "x.txt": Docs,
		"main.go": Code, "contest/x.go": Code, "latest.go": Code, "a/docs/x.go": Code,
		"bad\xff_test.go": Tests,
	} {
		if got := GroupOf(p); got != want {
			t.Errorf("%q: %v, want %v", p, got, want)
		}
	}
}

func TestIsGenerated(t *testing.T) {
	for p, want := range map[string]bool{
		"api/x.pb.go": true, "x.pb.gw.go": true, "c/x.pb.cc": true, "c/x.pb.h": true, "py/x_pb2.py": true,
		"py/x_pb2_grpc.py": true, "a/b_gen.go": true, "zz_generated.deepcopy.go": true, "vendor/x/y.go": true,
		"a/node_modules/": true, "node_modules/x/index.js": true, "app.min.js": true, "go.sum": true,
		"web/package-lock.json": true, "yarn.lock": true, "bun.lock": true, "Cargo.lock": true,
		"main.go": false, "vendor": false, "vendors/x.go": false, "gen.go": false, "pb.go": false,
		"x.proto": false, "a/vendor.go": false, "min.js": false, "api/foo.PB.go": true, "web/app.MIN.JS": true,
		// protobuf: the source is code; its output in every language is
		// generated (Go's also by its header, gounits.HeaderNow)
		"api/v1/svc.proto": false, "api/v1/svc_grpc.pb.go": true, "api/v1/svc.pb.validate.go": true,
		"py/svc_pb2.py": true, "py/svc_pb2_grpc.py": true, "cc/svc.pb.cc": true, "cc/svc.pb.h": true,
		"web/svc_pb.js": true, "web/svc_grpc_pb.js": true, "web/svc_pb.d.ts": true, "web/svc.pb.ts": true,
		// OpenAPI: generated only under a gen or generated folder
		"api/svc.swagger.json": false, "api/svc.openapi.json": false, "gen/api/svc.swagger.json": true,
		"api/generated/svc.openapi.json": true, "api/Gen/svc.swagger.json": true, "gen/svc.json": false,
		"web/pb.js": false, "web/svc_pb.ts": true, "web/svc.ts": false,
	} {
		if got := IsGenerated(p); got != want {
			t.Errorf("%q: %v, want %v", p, got, want)
		}
	}
}

func TestIsProtobuf(t *testing.T) {
	for p, want := range map[string]bool{
		"api/svc.pb.go": true, "api/svc_grpc.pb.go": true, "api/svc.pb.gw.go": true, "py/svc_pb2.py": true,
		"py/svc_pb2_grpc.py": true, "web/svc_pb.js": true, "web/svc_pb.d.ts": true, "web/svc_pb.ts": true, "cc/svc.pb.h": true,
		"api/svc.proto": false, "a/b_gen.go": false, "zz_generated.deepcopy.go": false, "pb.go": false,
	} {
		if got := IsProtobuf(p); got != want {
			t.Errorf("%q: %v, want %v", p, got, want)
		}
	}
}
