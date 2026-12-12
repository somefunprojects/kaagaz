package testgit

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const (
	testgitImportPath       = "github.com/somefunprojects/kaagaz/internal/testgit"
	changesettestImportPath = "github.com/somefunprojects/kaagaz/review/changeset/changesettest"
	testrigImportPath       = "github.com/somefunprojects/kaagaz/testrig"
)

// gitShellWord matches an invocation of `git` inside a shell command string.
var gitShellWord = regexp.MustCompile(`(^|[;&|(\s'"` + "`" + `$])git(\s|$|[;&|)'"` + "`" + `])`)

// gitScriptWord matches a non-comment invocation of `git` in a shell test script
// (kept for package tests that reference it directly).
var gitScriptWord = regexp.MustCompile(`(^|[;&|(\s])git(\s|$|[;&|)])`)

// gitWordRe matches the plain word `git` anywhere in a shell script.
var gitWordRe = regexp.MustCompile(`\bgit\b`)

// shellSourcesGitenvRe matches a real `.` or `source` command sourcing internal/gitenv.sh
// (allowing command substitutions such as "$(CDPATH= cd -- ... && pwd)/internal/gitenv.sh").
var shellSourcesGitenvRe = regexp.MustCompile(`(^|[;&|(\s])(\.|source)\s+.*internal/gitenv\.sh\b`)

// stripShellComment removes a leading or whitespace/separator-preceded # comment from line.
func stripShellComment(line string) string {
	inSingle, inDouble := false, false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if c == '\\' && !inSingle && i+1 < len(line) {
			i++
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
		} else if c == '"' && !inSingle {
			inDouble = !inDouble
		} else if c == '#' && !inSingle && !inDouble && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t' || line[i-1] == ';' || line[i-1] == '(') {
			return line[:i]
		}
	}
	return line
}

// shellLineSourcesGitenv reports whether a shell line actually runs `.` or
// `source` on internal/gitenv.sh (ignoring comments).
func shellLineSourcesGitenv(line string) bool {
	code := strings.TrimSpace(stripShellComment(line))
	if code == "" {
		return false
	}
	return shellSourcesGitenvRe.MatchString(code)
}

// goFileCompiledByDefaultBuild reports whether the go tool compiles file name
// in dir under build.Default (rejects leading _ / ., mismatched GOOS/GOARCH
// suffixes, and unsatisfied //go:build tags).
func goFileCompiledByDefaultBuild(p, name string) (bool, error) {
	if strings.HasPrefix(name, "_") || strings.HasPrefix(name, ".") {
		return false, nil
	}
	return build.Default.MatchFile(filepath.Dir(p), name)
}

// shellShebangRe matches a #! line naming a POSIX/Bourne shell interpreter.
var shellShebangRe = regexp.MustCompile(`^#!\s*(/usr/bin/env\s+(-S\s+)?)?([^\s]*/)?(sh|bash|zsh|dash|ksh)(\s|$)`)

// interpShebangRe matches a #! line naming a non-shell scripting interpreter
// (python, perl, ruby, node) that can spawn git via subprocesses.
var interpShebangRe = regexp.MustCompile(`^#!\s*(/usr/bin/env\s+(-S\s+)?)?([^\s]*/)?(python[0-9.]*|perl[0-9.]*|ruby[0-9.]*|node)(\s|$)`)

// shellScanExclusions lists the only shell scripts excluded from the
// scripts/internal/gitenv.sh requirement, each with its one-line reason.
var shellScanExclusions = map[string]string{
	"testrig/vm/review/guest.sh":             "runs inside the sealed Linux review guest where scripts/internal/gitenv.sh is not present",
	"testrig/vm/provision.sh":                "runs as root inside the Ubuntu guest during VM/container provisioning without the host repo",
	"scripts/githooks/reference-transaction": "git hook that invokes no git subprocess (echoes \"git stash\" only); sourcing gitenv.sh would fork awk on every ref update",
	"scripts/githooks/pre-commit":            "git hook that must read the repository git chose for this commit, which git passes in GIT_DIR; gitenv.sh drops it",
	"scripts/githooks/pre-merge-commit":      "git hook that only runs scripts/githooks/pre-commit, which must keep git's GIT_DIR (see above)",
}

func isExcludedShellScript(rel, relDir string) bool {
	// scripts/internal/ holds gitenv.sh itself and sourced helper libraries (callers source gitenv.sh).
	if relDir == "scripts/internal" {
		return true
	}
	_, ok := shellScanExclusions[rel]
	return ok
}

func readShebangLine(p string) (string, bool, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", false, err
	}
	var buf [128]byte
	n, _ := f.Read(buf[:])
	_ = f.Close()
	if n < 2 || buf[0] != '#' || buf[1] != '!' {
		return "", false, nil
	}
	line, _, _ := strings.Cut(string(buf[:n]), "\n")
	return strings.TrimRight(line, "\r"), true, nil
}

// isShellScript reports whether p is a *.sh file or starts with a shell #! shebang.
func isShellScript(p, name string) (bool, error) {
	if strings.HasSuffix(name, ".sh") {
		return true, nil
	}
	line, ok, err := readShebangLine(p)
	if err != nil || !ok {
		return false, err
	}
	return shellShebangRe.MatchString(line), nil
}

// isInterpreterScript reports whether p starts with a #! line naming python, perl, ruby, or node.
func isInterpreterScript(p string) (bool, error) {
	line, ok, err := readShebangLine(p)
	if err != nil || !ok {
		return false, err
	}
	return interpShebangRe.MatchString(line), nil
}

func skipScanDir(name string) bool {
	return name == "refs" || name == "testdata" || name == "node_modules" || name == "vendor" ||
		(strings.HasPrefix(name, ".") && name != ".") || strings.HasPrefix(name, "_")
}

func isTestHelperDir(relDir string) bool {
	relDir = filepath.ToSlash(relDir)
	return relDir == "review/changeset/changesettest" ||
		relDir == "testrig" ||
		relDir == "cmd/miniharness"
}

func looksLikeGitVar(name string) bool {
	l := strings.ToLower(name)
	return l == "git" || l == "gitbin" || l == "gitcmd" || l == "gitpath" || l == "gitexe" || l == "realgit" || l == "gitprog"
}

func isGitLiteral(s string) bool {
	return s == "git" || strings.HasSuffix(s, "/git") || strings.HasSuffix(s, `\git`) || strings.HasSuffix(s, "/git.exe") || s == "git.exe"
}

func isShellOrEnvLiteral(s string) bool {
	base := filepath.Base(s)
	switch base {
	case "sh", "bash", "zsh", "dash", "ksh", "env":
		return true
	}
	return false
}

func stringLitValue(e ast.Expr) (string, bool) {
	switch x := e.(type) {
	case *ast.BasicLit:
		if x.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(x.Value)
		if err != nil {
			return "", false
		}
		return s, true
	case *ast.BinaryExpr:
		if x.Op != token.ADD {
			return "", false
		}
		l, lok := stringLitValue(x.X)
		r, rok := stringLitValue(x.Y)
		if lok && rok {
			return l + r, true
		}
	}
	return "", false
}

func collectStrings(e ast.Expr, strVars map[string]string) []string {
	var out []string
	ast.Inspect(e, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.BasicLit:
			if x.Kind == token.STRING {
				if s, err := strconv.Unquote(x.Value); err == nil {
					out = append(out, s)
				}
			}
		case *ast.Ident:
			if s, ok := strVars[x.Name]; ok {
				out = append(out, s)
			}
		}
		return true
	})
	return out
}

func isGitBinaryExpr(e ast.Expr, gitVars, gitSliceVars map[string]bool, strVars map[string]string) bool {
	if s, ok := stringLitValue(e); ok {
		return isGitLiteral(s)
	}
	switch x := e.(type) {
	case *ast.Ident:
		if gitVars[x.Name] || looksLikeGitVar(x.Name) {
			return true
		}
		if s, ok := strVars[x.Name]; ok && isGitLiteral(s) {
			return true
		}
	case *ast.IndexExpr:
		if id, ok := x.X.(*ast.Ident); ok && gitSliceVars[id.Name] {
			if bl, ok := x.Index.(*ast.BasicLit); ok && bl.Kind == token.INT && bl.Value == "0" {
				return true
			}
		}
	case *ast.CallExpr:
		if sel, ok := x.Fun.(*ast.SelectorExpr); ok && (sel.Sel.Name == "Join") && len(x.Args) > 0 {
			if s, ok := stringLitValue(x.Args[len(x.Args)-1]); ok && isGitLiteral(s) {
				return true
			}
		}
	}
	return false
}

func exprCallsOSEnviron(e ast.Expr, osAliases map[string]bool) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		if found {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if id, ok := sel.X.(*ast.Ident); ok && osAliases[id.Name] && sel.Sel.Name == "Environ" {
			found = true
			return false
		}
		return true
	})
	return found
}

func exprCallsTestgitCommand(e ast.Expr, tgAliases map[string]bool) bool {
	_, _, ok := testgitCommandArgLayout(e, tgAliases)
	return ok
}

// testgitCommandArgLayout returns (dirIdx, argsStart, true) if e is a call to
// testgit.Command, CommandContext, CommandPath, or CommandPathContext.
func testgitCommandArgLayout(e ast.Expr, tgAliases map[string]bool) (dirIdx, argsStart int, ok bool) {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return 0, 0, false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return 0, 0, false
	}
	id, ok := sel.X.(*ast.Ident)
	if !ok || !tgAliases[id.Name] {
		return 0, 0, false
	}
	switch sel.Sel.Name {
	case "Command":
		return 0, 1, true
	case "CommandContext", "CommandPath":
		return 1, 2, true
	case "CommandPathContext":
		return 2, 3, true
	}
	return 0, 0, false
}

// isExplicitDirExpr reports whether e specifies an explicit directory (not "" or ".").
func isExplicitDirExpr(e ast.Expr, strVars map[string]string) bool {
	if s, ok := stringLitValue(e); ok {
		return s != "" && s != "."
	}
	if id, ok := e.(*ast.Ident); ok {
		if s, ok := strVars[id.Name]; ok {
			return s != "" && s != "."
		}
	}
	return true
}

// isBareGitInitArgs reports whether git arguments invoke `git init` without
// an explicit directory (neither `-C <dir>` before `init` nor a positional
// non-dot directory argument after `init`).
func isBareGitInitArgs(args []ast.Expr, strVars map[string]string) bool {
	hasDashC := false
	initIdx := -1
	for i := 0; i < len(args); i++ {
		s, ok := stringLitValue(args[i])
		if !ok {
			// Dynamic/variadic argument before subcommand: cannot assume init.
			return false
		}
		if s == "-C" {
			if i+1 < len(args) && isExplicitDirExpr(args[i+1], strVars) {
				hasDashC = true
			}
			i++
			continue
		}
		if strings.HasPrefix(s, "-C") && len(s) > 2 && s[2:] != "." {
			hasDashC = true
			continue
		}
		if s == "-c" || s == "--git-dir" || s == "--work-tree" || s == "--namespace" || s == "--config-env" {
			i++
			continue
		}
		if strings.HasPrefix(s, "-") {
			continue
		}
		if s == "init" {
			initIdx = i
		}
		break
	}
	if initIdx < 0 || hasDashC {
		return false
	}
	// Inspect arguments after "init" for a positional directory target.
	for i := initIdx + 1; i < len(args); i++ {
		s, ok := stringLitValue(args[i])
		if !ok {
			// Non-literal expression (e.g. repo, t.TempDir(), filepath.Join(...)):
			// check it is not a string flag concatenation like "--object-format="+fmt.
			if bin, isBin := args[i].(*ast.BinaryExpr); isBin && bin.Op == token.ADD {
				if lhs, lok := stringLitValue(bin.X); lok && strings.HasPrefix(lhs, "-") {
					continue
				}
			}
			if isExplicitDirExpr(args[i], strVars) {
				return false
			}
			continue
		}
		if s == "--" {
			if i+1 < len(args) && isExplicitDirExpr(args[i+1], strVars) {
				return false
			}
			return true
		}
		if s == "-b" || s == "--initial-branch" || s == "--object-format" || s == "--ref-format" || s == "--separate-git-dir" || s == "--template" {
			i++
			continue
		}
		if strings.HasPrefix(s, "-") {
			continue
		}
		// Positional directory argument: "." still relies on cwd.
		if s != "" && s != "." {
			return false
		}
	}
	return true
}

// shellLineHasBareGitInit reports whether a non-comment shell line runs a bare
// `git init` without `-C <dir>` and without an explicit non-dot directory arg.
func shellLineHasBareGitInit(line string) bool {
	// Split simple command separators (; && ||) outside quotes roughly by checking
	// each `git ` invocation segment.
	parts := regexp.MustCompile(`[;&|]+`).Split(line, -1)
	for _, part := range parts {
		fields := strings.Fields(part)
		gitIdx := -1
		for i, f := range fields {
			if f == "git" {
				gitIdx = i
				break
			}
		}
		if gitIdx < 0 {
			continue
		}
		hasDashC := false
		initIdx := -1
		for i := gitIdx + 1; i < len(fields); i++ {
			f := fields[i]
			if f == "-C" {
				if i+1 < len(fields) && fields[i+1] != "." && fields[i+1] != `"."` {
					hasDashC = true
				}
				i++
				continue
			}
			if f == "-c" || f == "--git-dir" || f == "--work-tree" {
				i++
				continue
			}
			if strings.HasPrefix(f, "-") {
				continue
			}
			if f == "init" {
				initIdx = i
			}
			break
		}
		if initIdx < 0 || hasDashC {
			continue
		}
		hasDir := false
		for i := initIdx + 1; i < len(fields); i++ {
			f := fields[i]
			if f == "-b" || f == "--initial-branch" || f == "--object-format" || f == "--ref-format" || f == "--separate-git-dir" || f == "--template" {
				i++
				continue
			}
			if strings.HasPrefix(f, "-") {
				continue
			}
			if f != "." && f != `"."` && f != `'.'` {
				hasDir = true
				break
			}
		}
		if !hasDir {
			return true
		}
	}
	return false
}

func scanGoFile(fset *token.FileSet, f *ast.File, relPath string) (findings []string, importsTestgit, importsHelper, dynamicExec, hasClearInTestMain, hasClearInMain bool) {
	execAliases := map[string]bool{}
	osAliases := map[string]bool{}
	syscallAliases := map[string]bool{}
	tgAliases := map[string]bool{}

	for _, imp := range f.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		name := filepath.Base(path)
		if imp.Name != nil {
			name = imp.Name.Name
		}
		switch path {
		case "os/exec":
			execAliases[name] = true
		case "os":
			osAliases[name] = true
		case "syscall":
			syscallAliases[name] = true
		case testgitImportPath:
			importsTestgit = true
			tgAliases[name] = true
		case changesettestImportPath, testrigImportPath:
			importsHelper = true
		}
	}

	// File-level string constants/vars and git path vars.
	fileGitVars := map[string]bool{}
	fileGitSliceVars := map[string]bool{}
	fileStrVars := map[string]string{}
	for _, decl := range f.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range gd.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, name := range vs.Names {
				if i < len(vs.Values) {
					if s, ok := stringLitValue(vs.Values[i]); ok {
						fileStrVars[name.Name] = s
						if isGitLiteral(s) {
							fileGitVars[name.Name] = true
						}
					}
					if cl, ok := vs.Values[i].(*ast.CompositeLit); ok && len(cl.Elts) > 0 {
						if s, ok := stringLitValue(cl.Elts[0]); ok && isGitLiteral(s) {
							fileGitSliceVars[name.Name] = true
						}
					}
				}
			}
		}
	}

	// Pass 1: find functions in this file that forward a parameter index directly
	// to exec.Command(param, ...) or exec.CommandContext(ctx, param, ...).
	helperExecParam := map[string][]int{}
	for _, decl := range f.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok || fd.Body == nil || fd.Type.Params == nil {
			continue
		}
		paramIdx := map[string]int{}
		idx := 0
		for _, fl := range fd.Type.Params.List {
			if len(fl.Names) == 0 {
				idx++
				continue
			}
			for _, nm := range fl.Names {
				paramIdx[nm.Name] = idx
				idx++
			}
		}
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkgID, ok := sel.X.(*ast.Ident)
			if !ok || !execAliases[pkgID.Name] {
				return true
			}
			argIdx := -1
			if sel.Sel.Name == "Command" {
				argIdx = 0
			} else if sel.Sel.Name == "CommandContext" {
				argIdx = 1
			}
			if argIdx < 0 || len(call.Args) <= argIdx {
				return true
			}
			if id, ok := call.Args[argIdx].(*ast.Ident); ok {
				if pi, ok := paramIdx[id.Name]; ok {
					helperExecParam[fd.Name.Name] = append(helperExecParam[fd.Name.Name], pi)
				}
			}
			return true
		})
	}

	checkFuncBody := func(body *ast.BlockStmt, params *ast.FieldList) {
		if body == nil {
			return
		}
		gitVars := map[string]bool{}
		gitSliceVars := map[string]bool{}
		strVars := map[string]string{}
		tgCmdVars := map[string]bool{}
		tgCmdDirSet := map[string]bool{}
		type pendingInit struct {
			varName string
			line    int
		}
		var pendingInits []pendingInit
		assignedTGCalls := map[*ast.CallExpr]string{}
		for k, v := range fileGitVars {
			gitVars[k] = v
		}
		for k, v := range fileGitSliceVars {
			gitSliceVars[k] = v
		}
		for k, v := range fileStrVars {
			strVars[k] = v
		}
		if params != nil {
			for _, fl := range params.List {
				for _, nm := range fl.Names {
					if looksLikeGitVar(nm.Name) {
						gitVars[nm.Name] = true
					}
				}
			}
		}

		ast.Inspect(body, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.AssignStmt:
				for i, rhs := range x.Rhs {
					var lhsIdent *ast.Ident
					if i < len(x.Lhs) {
						lhsIdent, _ = x.Lhs[i].(*ast.Ident)
					} else if len(x.Rhs) == 1 && len(x.Lhs) >= 1 {
						lhsIdent, _ = x.Lhs[0].(*ast.Ident)
					}
					if lhsIdent != nil {
						if s, ok := stringLitValue(rhs); ok {
							strVars[lhsIdent.Name] = s
							if isGitLiteral(s) {
								gitVars[lhsIdent.Name] = true
							}
						}
						if cl, ok := rhs.(*ast.CompositeLit); ok && len(cl.Elts) > 0 {
							if s, ok := stringLitValue(cl.Elts[0]); ok && isGitLiteral(s) {
								gitSliceVars[lhsIdent.Name] = true
							}
						}
						if call, ok := rhs.(*ast.CallExpr); ok {
							if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
								if id, ok := sel.X.(*ast.Ident); ok && execAliases[id.Name] && sel.Sel.Name == "LookPath" && len(call.Args) == 1 {
									if s, ok := stringLitValue(call.Args[0]); ok && isGitLiteral(s) {
										gitVars[lhsIdent.Name] = true
									}
								}
							}
							if exprCallsTestgitCommand(call, tgAliases) {
								tgCmdVars[lhsIdent.Name] = true
								assignedTGCalls[call] = lhsIdent.Name
							}
						}
					}
					// Check cmd.Env = ... os.Environ() ... and cmd.Dir = ... on a testgit.Command* var.
					if i < len(x.Lhs) {
						if sel, ok := x.Lhs[i].(*ast.SelectorExpr); ok {
							if id, ok := sel.X.(*ast.Ident); ok && tgCmdVars[id.Name] {
								if sel.Sel.Name == "Env" && exprCallsOSEnviron(rhs, osAliases) {
									pos := fset.Position(x.Pos())
									findings = append(findings, fmt.Sprintf("%s:%d: overwrites testgit command Env with os.Environ(); use testgit.Env(...) or append(cmd.Env, ...)", relPath, pos.Line))
								}
								if sel.Sel.Name == "Dir" && isExplicitDirExpr(rhs, strVars) {
									tgCmdDirSet[id.Name] = true
								}
							}
						}
					}
				}
			case *ast.CallExpr:
				// Check calls to file-local run helpers that forward a binary parameter to exec.Command*.
				if fnID, ok := x.Fun.(*ast.Ident); ok {
					for _, pi := range helperExecParam[fnID.Name] {
						if pi < len(x.Args) && isGitBinaryExpr(x.Args[pi], gitVars, gitSliceVars, strVars) {
							pos := fset.Position(x.Pos())
							findings = append(findings, fmt.Sprintf("%s:%d: spawns git via helper %s instead of internal/testgit", relPath, pos.Line, fnID.Name))
						}
					}
				}
				// Check bare `git init` via testgit.Command* without an explicit directory.
				if dirIdx, argsStart, ok := testgitCommandArgLayout(x, tgAliases); ok && len(x.Args) > argsStart {
					if !isExplicitDirExpr(x.Args[dirIdx], strVars) && isBareGitInitArgs(x.Args[argsStart:], strVars) {
						pos := fset.Position(x.Pos())
						if varName, assigned := assignedTGCalls[x]; assigned {
							pendingInits = append(pendingInits, pendingInit{varName: varName, line: pos.Line})
						} else {
							findings = append(findings, fmt.Sprintf("%s:%d: bare git init without an explicit directory (pass dir to testgit.Command, set cmd.Dir, or pass a target dir argument)", relPath, pos.Line))
						}
					}
				}
				// Catch helper funcs like append(os.Environ(), "GIT_...") in test files.
				if id, ok := x.Fun.(*ast.Ident); ok && id.Name == "append" && len(x.Args) >= 2 && exprCallsOSEnviron(x.Args[0], osAliases) {
					for _, arg := range x.Args[1:] {
						for _, s := range collectStrings(arg, strVars) {
							if strings.HasPrefix(s, "GIT_") && strings.Contains(s, "=") {
								pos := fset.Position(x.Pos())
								findings = append(findings, fmt.Sprintf("%s:%d: builds GIT_* env from raw os.Environ(); use testgit.Env(...)", relPath, pos.Line))
								break
							}
						}
					}
				}
				sel, ok := x.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				pkgID, ok := sel.X.(*ast.Ident)
				if !ok {
					return true
				}
				pos := fset.Position(x.Pos())
				switch {
				case execAliases[pkgID.Name] && (sel.Sel.Name == "Command" || sel.Sel.Name == "CommandContext"):
					argIdx := 0
					if sel.Sel.Name == "CommandContext" {
						argIdx = 1
					}
					if len(x.Args) <= argIdx {
						return true
					}
					binExpr := x.Args[argIdx]
					rest := x.Args[argIdx+1:]
					if isGitBinaryExpr(binExpr, gitVars, gitSliceVars, strVars) {
						findings = append(findings, fmt.Sprintf("%s:%d: spawns git via %s.%s instead of internal/testgit", relPath, pos.Line, pkgID.Name, sel.Sel.Name))
					} else if binStr, ok := stringLitValue(binExpr); ok && isShellOrEnvLiteral(binStr) {
						for _, arg := range rest {
							for _, s := range collectStrings(arg, strVars) {
								if gitShellWord.MatchString(s) {
									findings = append(findings, fmt.Sprintf("%s:%d: spawns git via %s (%q) instead of internal/testgit", relPath, pos.Line, binStr, s))
									break
								}
							}
						}
					}
				case osAliases[pkgID.Name] && sel.Sel.Name == "StartProcess":
					if len(x.Args) >= 1 && isGitBinaryExpr(x.Args[0], gitVars, gitSliceVars, strVars) {
						findings = append(findings, fmt.Sprintf("%s:%d: spawns git via os.StartProcess instead of internal/testgit", relPath, pos.Line))
					}
				case syscallAliases[pkgID.Name] && (sel.Sel.Name == "Exec" || sel.Sel.Name == "ForkExec"):
					if len(x.Args) >= 1 && isGitBinaryExpr(x.Args[0], gitVars, gitSliceVars, strVars) {
						findings = append(findings, fmt.Sprintf("%s:%d: spawns git via syscall.%s instead of internal/testgit", relPath, pos.Line, sel.Sel.Name))
					}
				}
			case *ast.CompositeLit:
				sel, ok := x.Type.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				pkgID, ok := sel.X.(*ast.Ident)
				if !ok || !execAliases[pkgID.Name] || sel.Sel.Name != "Cmd" {
					return true
				}
				for _, elt := range x.Elts {
					kv, ok := elt.(*ast.KeyValueExpr)
					if !ok {
						continue
					}
					key, ok := kv.Key.(*ast.Ident)
					if !ok {
						continue
					}
					if key.Name == "Path" && isGitBinaryExpr(kv.Value, gitVars, gitSliceVars, strVars) {
						pos := fset.Position(x.Pos())
						findings = append(findings, fmt.Sprintf("%s:%d: builds exec.Cmd for git directly instead of internal/testgit", relPath, pos.Line))
					}
				}
			}
			return true
		})
		for _, pi := range pendingInits {
			if !tgCmdDirSet[pi.varName] {
				findings = append(findings, fmt.Sprintf("%s:%d: bare git init without an explicit directory (pass dir to testgit.Command, set cmd.Dir, or pass a target dir argument)", relPath, pi.line))
			}
		}
	}

	callsClearFirst := func(body *ast.BlockStmt) bool {
		if body == nil || len(body.List) == 0 {
			return false
		}
		es, ok := body.List[0].(*ast.ExprStmt)
		if !ok {
			return false
		}
		call, ok := es.X.(*ast.CallExpr)
		if !ok {
			return false
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "ClearInherited" {
			if id, ok := sel.X.(*ast.Ident); ok && tgAliases[id.Name] {
				return true
			}
		}
		if id, ok := call.Fun.(*ast.Ident); ok && f.Name.Name == "testgit" && id.Name == "ClearInherited" {
			return true
		}
		return false
	}

	callsClear := func(body *ast.BlockStmt) bool {
		found := false
		ast.Inspect(body, func(n ast.Node) bool {
			if found {
				return false
			}
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "ClearInherited" {
				if id, ok := sel.X.(*ast.Ident); ok && tgAliases[id.Name] {
					found = true
					return false
				}
			}
			if id, ok := call.Fun.(*ast.Ident); ok && (id.Name == "clearInheritedGitEnv" || (f.Name.Name == "testgit" && id.Name == "ClearInherited")) {
				found = true
				return false
			}
			return true
		})
		return found
	}

	for _, decl := range f.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		if fd.Recv == nil && fd.Name.Name == "TestMain" && callsClearFirst(fd.Body) {
			hasClearInTestMain = true
		}
		if fd.Recv == nil && fd.Name.Name == "main" && callsClear(fd.Body) {
			hasClearInMain = true
		}
		checkFuncBody(fd.Body, fd.Type.Params)
	}
	// Also inspect package-level var initializers (e.g. table-driven func literals).
	for _, decl := range f.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range gd.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for _, v := range vs.Values {
				ast.Inspect(v, func(n ast.Node) bool {
					if fl, ok := n.(*ast.FuncLit); ok {
						checkFuncBody(fl.Body, fl.Type.Params)
						return false
					}
					return true
				})
			}
		}
	}
	return findings, importsTestgit, importsHelper, dynamicExec, hasClearInTestMain, hasClearInMain
}

func scanRepo(root string) ([]string, error) {
	type pkgInfo struct {
		needsTestMain bool
		hasTestMain   bool
		hasMainClear  bool
		isMiniharness bool
	}
	pkgs := map[string]*pkgInfo{}
	getPkg := func(dir string) *pkgInfo {
		p := pkgs[dir]
		if p == nil {
			p = &pkgInfo{}
			pkgs[dir] = p
		}
		return p
	}

	var findings []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if p != root && (name == "refs" || name == "node_modules" || name == "vendor" || name == "notes" ||
				(strings.HasPrefix(name, ".") && name != ".") || strings.HasPrefix(name, "_")) {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		relDir := filepath.ToSlash(filepath.Dir(rel))

		// Every shell script (*.sh or #! naming sh/bash/zsh/dash/ksh) outside
		// refs/ and notes/ (including testdata/) that mentions the word `git`
		// anywhere must source scripts/internal/gitenv.sh and must not run a
		// bare `git init` relying on cwd.
		if !strings.HasSuffix(d.Name(), ".go") {
			isSh, err := isShellScript(p, d.Name())
			if err != nil {
				return err
			}
			if isSh {
				if isExcludedShellScript(rel, relDir) {
					return nil
				}
				b, err := os.ReadFile(p)
				if err != nil {
					return err
				}
				text := string(b)
				hasMktemp := false
				cdIntoTemp := false
				sourcesGitenv := false
				for i, line := range strings.Split(text, "\n") {
					trimmed := strings.TrimSpace(line)
					if trimmed == "" || strings.HasPrefix(trimmed, "#") {
						continue
					}
					if shellLineSourcesGitenv(trimmed) {
						sourcesGitenv = true
					}
					if strings.Contains(trimmed, "mktemp -d") {
						hasMktemp = true
					}
					if hasMktemp && regexp.MustCompile(`(^|[;&|(\s])cd\s+"?\$[A-Za-z_][A-Za-z0-9_]*`).MatchString(trimmed) {
						cdIntoTemp = true
					}
					if !cdIntoTemp && shellLineHasBareGitInit(trimmed) {
						findings = append(findings, fmt.Sprintf("%s:%d: bare git init without an explicit directory or temp-dir cd", rel, i+1))
					}
				}
				if gitWordRe.MatchString(text) && !sourcesGitenv {
					findings = append(findings, fmt.Sprintf("%s: shell script mentions git without sourcing scripts/internal/gitenv.sh", rel))
				}
				return nil
			}
			isInterp, err := isInterpreterScript(p)
			if err != nil {
				return err
			}
			if isInterp {
				b, err := os.ReadFile(p)
				if err != nil {
					return err
				}
				text := string(b)
				if gitWordRe.MatchString(text) && !strings.Contains(text, "gitenv: cleared") {
					findings = append(findings, fmt.Sprintf("%s: interpreter script mentions git without clearing GIT_* (missing 'gitenv: cleared' marker)", rel))
				}
				return nil
			}
		}

		// Do not parse .go files under testdata/ as live Go packages.
		if strings.Contains("/"+relDir+"/", "/testdata/") {
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") {
			return nil
		}
		if relDir == "internal/testgit" {
			return nil
		}
		isTest := strings.HasSuffix(d.Name(), "_test.go")
		isHelper := isTestHelperDir(relDir)

		fset := token.NewFileSet()
		af, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			return fmt.Errorf("parse %s: %w", rel, err)
		}

		// Enforce "Only tests import internal/testgit" on non-test Go files
		// (review/changeset/changesettest is a test-only fixture package).
		if !isTest && relDir != "review/changeset/changesettest" {
			for _, imp := range af.Imports {
				if ip, err := strconv.Unquote(imp.Path.Value); err == nil && ip == testgitImportPath {
					findings = append(findings, fmt.Sprintf("%s: non-test file imports internal/testgit; product code must use review/gitguard", rel))
				}
			}
		}
		if !isTest && !isHelper {
			return nil
		}

		fileFindings, _, _, _, hasClearTM, hasClearMain := scanGoFile(fset, af, rel)
		findings = append(findings, fileFindings...)

		pi := getPkg(relDir)
		if relDir == "cmd/miniharness" {
			pi.isMiniharness = true
			if hasClearMain {
				pi.hasMainClear = true
			}
		}
		if isTest {
			compiled, err := goFileCompiledByDefaultBuild(p, d.Name())
			if err != nil {
				return fmt.Errorf("match %s: %w", rel, err)
			}
			if compiled {
				pi.needsTestMain = true
				if hasClearTM {
					pi.hasTestMain = true
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	var dirs []string
	for d := range pkgs {
		dirs = append(dirs, d)
	}
	slices.Sort(dirs)
	for _, d := range dirs {
		pi := pkgs[d]
		if pi.needsTestMain && !pi.hasTestMain {
			findings = append(findings, fmt.Sprintf("package %s: has tests without calling testgit.ClearInherited() first in TestMain", d))
		}
		if pi.isMiniharness && !pi.hasMainClear {
			findings = append(findings, fmt.Sprintf("package %s: main() does not call clearInheritedGitEnv() for -selftest", d))
		}
	}
	slices.Sort(findings)
	return findings, nil
}

func TestCoverageEveryGitTestUsesTestgit(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	findings, err := scanRepo(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) > 0 {
		t.Fatalf("found %d git-environment guard violation(s):\n%s", len(findings), strings.Join(findings, "\n"))
	}
}

func TestCoverageGuardCatchesBypasses(t *testing.T) {
	cases := []struct {
		name      string
		files     map[string]string
		wantMatch string
	}{
		{
			name: "direct exec.Command git",
			files: map[string]string{
				"pkg/a_test.go": `package p
import ("os/exec"; "testing")
func TestA(t *testing.T) { _ = exec.Command("git", "init").Run() }
`,
			},
			wantMatch: "spawns git via exec.Command",
		},
		{
			name: "exec.CommandContext git",
			files: map[string]string{
				"pkg/a_test.go": `package p
import ("context"; "os/exec"; "testing")
func TestA(t *testing.T) { _ = exec.CommandContext(context.Background(), "git", "status").Run() }
`,
			},
			wantMatch: "spawns git via exec.CommandContext",
		},
		{
			name: "git path variable from LookPath",
			files: map[string]string{
				"pkg/a_test.go": `package p
import ("os/exec"; "testing")
func TestA(t *testing.T) {
	g, _ := exec.LookPath("git")
	_ = exec.Command(g, "init").Run()
}
`,
			},
			wantMatch: "spawns git via exec.Command",
		},
		{
			name: "sh -c git",
			files: map[string]string{
				"pkg/a_test.go": `package p
import ("os/exec"; "testing")
func TestA(t *testing.T) { _ = exec.Command("/bin/sh", "-c", "cd /tmp && git init").Run() }
`,
			},
			wantMatch: "spawns git via /bin/sh",
		},
		{
			name: "overwriting testgit cmd.Env with os.Environ",
			files: map[string]string{
				"pkg/a_test.go": `package p
import ("os"; "testing"; "github.com/somefunprojects/kaagaz/internal/testgit")
func TestMain(m *testing.M) { testgit.ClearInherited(); os.Exit(m.Run()) }
func TestA(t *testing.T) {
	cmd := testgit.Command(".", "status")
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=a")
	_ = cmd.Run()
}
`,
			},
			wantMatch: "overwrites testgit command Env with os.Environ()",
		},
		{
			name: "missing TestMain ClearInherited",
			files: map[string]string{
				"pkg/a_test.go": `package p
import ("testing"; "github.com/somefunprojects/kaagaz/internal/testgit")
func TestA(t *testing.T) { _ = testgit.Command(".", "status").Run() }
`,
			},
			wantMatch: "without calling testgit.ClearInherited() first in TestMain",
		},
		{
			name: "shell test script without gitenv.sh",
			files: map[string]string{
				"scripts/foo_test.sh": "#!/usr/bin/env bash\ngit init -q .\n",
			},
			wantMatch: "without sourcing scripts/internal/gitenv.sh",
		},
		{
			name: "refs excluded",
			files: map[string]string{
				"refs/other/a_test.go": `package p
import ("os/exec"; "testing")
func TestA(t *testing.T) { _ = exec.Command("git", "init").Run() }
`,
			},
			wantMatch: "",
		},
		{
			name: "concatenated git binary path",
			files: map[string]string{
				"pkg/a_test.go": `package p
import ("os/exec"; "testing")
func TestA(t *testing.T) { _ = exec.Command("/usr/bin/"+"git", "status").Run() }
`,
			},
			wantMatch: "spawns git via exec.Command",
		},
		{
			name: "helper appending GIT_ to os.Environ",
			files: map[string]string{
				"pkg/a_test.go": `package p
import ("os"; "testing"; "github.com/somefunprojects/kaagaz/internal/testgit")
func TestMain(m *testing.M) { testgit.ClearInherited(); os.Exit(m.Run()) }
func badEnv() []string { return append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1") }
`,
			},
			wantMatch: "builds GIT_* env from raw os.Environ()",
		},
		{
			name: "bare git init via testgit.Command with empty dir",
			files: map[string]string{
				"pkg/a_test.go": `package p
import ("os"; "testing"; "github.com/somefunprojects/kaagaz/internal/testgit")
func TestMain(m *testing.M) { testgit.ClearInherited(); os.Exit(m.Run()) }
func TestA(t *testing.T) { _ = testgit.Command("", "init", "-q", "--bare").Run() }
`,
			},
			wantMatch: "bare git init without an explicit directory",
		},
		{
			name: "bare git init via testgit.Command with dot dir",
			files: map[string]string{
				"pkg/a_test.go": `package p
import ("os"; "testing"; "github.com/somefunprojects/kaagaz/internal/testgit")
func TestMain(m *testing.M) { testgit.ClearInherited(); os.Exit(m.Run()) }
func TestA(t *testing.T) { _ = testgit.Command("", "init", "-q", "-b", "main", ".").Run() }
`,
			},
			wantMatch: "bare git init without an explicit directory",
		},
		{
			name: "bare git init in shell test without dir or temp cd",
			files: map[string]string{
				"scripts/bare_test.sh": "#!/usr/bin/env bash\n. \"$ROOT/scripts/internal/gitenv.sh\"\ngit init -q\n",
			},
			wantMatch: "bare git init without an explicit directory",
		},
		{
			name: "go build without TestMain ClearInherited",
			files: map[string]string{
				"pkg/a_test.go": `package p
import ("os/exec"; "testing")
func TestA(t *testing.T) { _ = exec.Command("go", "build", ".").Run() }
`,
			},
			wantMatch: "without calling testgit.ClearInherited() first in TestMain",
		},
		{
			name: "plain test package without TestMain ClearInherited",
			files: map[string]string{
				"pkg/a_test.go": `package p
import "testing"
func TestA(t *testing.T) {}
`,
			},
			wantMatch: "without calling testgit.ClearInherited() first in TestMain",
		},
		{
			name: "python script mentioning git without marker",
			files: map[string]string{
				"scripts/tool": "#!/usr/bin/env python3\nimport subprocess\nsubprocess.run(['git', 'status'])\n",
			},
			wantMatch: "missing 'gitenv: cleared' marker",
		},
		{
			name: "python script mentioning git with marker passes",
			files: map[string]string{
				"scripts/tool": "#!/usr/bin/env python3\n# gitenv: cleared\nimport subprocess\nsubprocess.run(['git', 'status'])\n",
			},
			wantMatch: "",
		},
		{
			name: "clean package passes",
			files: map[string]string{
				"pkg/a_test.go": `package p
import ("os"; "testing"; "github.com/somefunprojects/kaagaz/internal/testgit")
func TestMain(m *testing.M) { testgit.ClearInherited(); os.Exit(m.Run()) }
func TestA(t *testing.T) {
	dir := t.TempDir()
	_ = testgit.Command(dir, "init", "-q").Run()
	_ = testgit.Command("", "init", "-q", dir).Run()
	_ = testgit.Command(dir, "sparse-checkout", "init", "--cone").Run()
	cmd := testgit.Command(dir, "status")
	cmd.Env = testgit.Env("GIT_AUTHOR_NAME=a")
	_ = cmd.Run()
}
`,
			},
			wantMatch: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for rel, body := range tc.files {
				p := filepath.Join(root, filepath.FromSlash(rel))
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			got, err := scanRepo(root)
			if err != nil {
				t.Fatal(err)
			}
			joined := strings.Join(got, "\n")
			if tc.wantMatch == "" {
				if len(got) > 0 {
					t.Fatalf("unexpected findings:\n%s", joined)
				}
				return
			}
			if !strings.Contains(joined, tc.wantMatch) {
				t.Fatalf("findings = %q, want substring %q", joined, tc.wantMatch)
			}
		})
	}
}
