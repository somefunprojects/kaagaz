package goscan

import (
	"strings"
	"testing"
)

// Array/slice keyed literals ([...]Style{Plain: ...}, []string{idx: ...})
// and nested elided map literals (map[K]map[K2]V{"a": {k: 1}}) have value
// keys, not struct fields (classes.go:111 only skips direct *ast.MapType).
func TestZZGC_ArrayAndNestedMapCompositeKeysPlain(t *testing.T) {
	src := `package p

const (
	idxA = 0
	idxB = 1
	mapK = "k"
)

var (
	a = [...]string{idxA: "a", idxB: "b"}
	b = []string{idxA: "a"}
	c = map[string]map[string]int{"x": {mapK: 1}}
)
`
	check(t, "composite-keys", src, []want{
		{"idxA", 1, P},
		{"idxB", 1, P},
		{"idxA", 2, P},
		{"mapK", 1, P},
	})
}

// Indexed function calls fns[i](1) and fns[i+1](1) are slice/map indexing,
// not generic type instantiation; parameters and arithmetic operands must
// stay Plain rather than Type (classes.go:75-80,122-125).
func TestZZGC_IndexedCallIndexStaysPlain(t *testing.T) {
	src := `package p

func g(fns []func(int), i int) {
	fns[i+1](1)
	fns[-i](1)
	fns[i](1)
}
`
	t.Run("arithmetic_index", func(t *testing.T) {
		check(t, "arith", src, []want{
			{"i", 1, P},
			{"i", 2, P},
		})
	})
	t.Run("param_index", func(t *testing.T) {
		check(t, "param", src, []want{
			{"i", 3, P},
		})
	})
}

// case nil: in a type switch is the predeclared constant nil (Keyword),
// not a Type (classes.go:50-51,152-159).
func TestZZGC_TypeSwitchCaseNilIsKeyword(t *testing.T) {
	src := `package p

func f(x any) {
	switch x.(type) {
	case int:
	case nil:
	}
}
`
	check(t, "type-switch-nil", src, []want{
		{"int", 0, T},
		{"nil", 0, K},
	})
}

// Standalone generic instantiation (IndexListExpr, which in Go is always
// type arguments and never indexing) leaves type arguments Plain, even
// predeclared basic types (classes.go:120-131,160-161).
func TestZZGC_GenericValueInstantiationTypeArgs(t *testing.T) {
	src := `package p

func Map[T any, U any](x T) U { var u U; return u }

func use[T any]() {
	f := Map[T, string]
	_ = f
}
`
	check(t, "generic-val", src, []want{
		{"T", 3, T},
		{"string", 0, T},
	})
}

// Blank identifier "_" skipped by parseClasses (classes.go:37) falls
// through to contextClasses (goscan.go:77-79) and gets coloured Type/Func.
func TestZZGC_BlankIdentStaysPlain(t *testing.T) {
	src := strings.Join([]string{
		"package p",
		"type _ int",
		"func _() {}",
	}, "\n") + "\n"
	check(t, "blank", src, []want{
		{"_", 0, P},
		{"_", 1, P},
	})
}
