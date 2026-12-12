// Command vetcopy is a deliberately wrong program, outside the build (Go
// ignores testdata directories), that shows go vet catching a copied
// Mutable:
//
//	go vet ./sumtree/testdata/vetcopy
//
// must report "assignment copies lock value".
package main

import "github.com/somefunprojects/kaagaz/sumtree"

type item int

type sum struct{ n int }

func (a sum) Add(b sum) sum { return sum{a.n + b.n} }

func (item) Summary() sum { return sum{1} }

func main() {
	m := sumtree.FromSlice([]item{1, 2, 3}).Mutable()
	c := *m // the bug vet must flag
	c.Splice(0, 1)
}
