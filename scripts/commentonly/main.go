// Command commentonly proves that a change to Go files touched only comments: for each .go
// file that differs between BASE and the work tree (or HEAD with -head), the file parsed
// without comments and printed again must be byte-identical on both sides.
//
//	go run ./scripts/commentonly [-head] BASE
//
// Exit 1 names each file whose code changed (or that was added, removed or renamed);
// exit 0 prints "commentonly: N files, comments only".
package main

import (
	"bytes"
	"flag"
	"fmt"
	"go/parser"
	"go/printer"
	"go/token"
	"os"
	"os/exec"
	"strings"
)

func strip(name string, src []byte) ([]byte, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution) // no ParseComments
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	if err := (&printer.Config{Mode: printer.RawFormat}).Fprint(&b, fset, f); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func git(args ...string) ([]byte, error) { return exec.Command("git", args...).Output() }

func main() {
	head := flag.Bool("head", false, "compare BASE with HEAD instead of the work tree")
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: commentonly [-head] BASE")
		os.Exit(2)
	}
	base := flag.Arg(0)
	args := []string{"diff", "--name-status", "--no-renames", base}
	if *head {
		args = append(args, "HEAD")
	}
	out, err := git(append(args, "--", "*.go")...)
	if err != nil {
		fmt.Fprintln(os.Stderr, "commentonly: git diff:", err)
		os.Exit(2)
	}
	bad, n := 0, 0
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		st, path, _ := strings.Cut(line, "\t")
		n++
		if st != "M" {
			fmt.Printf("commentonly: %s: %s (not a modification)\n", path, st)
			bad++
			continue
		}
		old, err1 := git("show", base+":"+path)
		var cur []byte
		var err2 error
		if *head {
			cur, err2 = git("show", "HEAD:"+path)
		} else {
			cur, err2 = os.ReadFile(path)
		}
		if err1 != nil || err2 != nil {
			fmt.Printf("commentonly: %s: cannot read (%v %v)\n", path, err1, err2)
			bad++
			continue
		}
		a, e1 := strip(path, old)
		b, e2 := strip(path, cur)
		if e1 != nil || e2 != nil || !bytes.Equal(a, b) {
			fmt.Printf("commentonly: %s: code changed (%v %v)\n", path, e1, e2)
			bad++
		}
	}
	if bad > 0 {
		os.Exit(1)
	}
	fmt.Printf("commentonly: %d files, comments only\n", n)
}
